package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"workbench/internal/store"
)

// Một chuỗi có ít nhất hai bước (một bước thì dùng mẫu độc lập) và không dài quá mức một người còn theo dõi được.
const (
	minChainSteps = 2
	maxChainSteps = 20
)

// chainView là một chuỗi task tuần tự kèm lý do nó chưa dùng được, nếu có: một bước trỏ tới mẫu đã bị xóa hoặc mẫu
// đang hỏng.
type chainView struct {
	store.TaskChain
	Problem string `json:"problem"`
	// NeedsProject: có bước giao cho agent hoặc cụm agent mà chưa có project, kể cả sau khi điền project chung của
	// chuỗi. Chuỗi không hỏng, nhưng tạo task từ nó thì phải chọn project chung.
	NeedsProject bool `json:"needsProject"`
}

// chainFields trả về các trường của từng task sẽ tạo từ chuỗi, theo thứ tự, đã kiểm tra như task mới. wide là lựa
// chọn chung cho cả chuỗi: c.Choice, hoặc thứ bạn chọn lại lúc tạo task. Lỗi badRequest nói rõ bước nào hỏng và vì sao.
// mustHaveProject là kiểm tra để tạo task thật: bước giao cho agent mà chưa có project thì trả projectError. Chỉ để xem
// hoặc lưu chuỗi thì không siết điều đó.
func (s *server) chainFields(ctx context.Context, c store.TaskChain, wide store.TaskChoice, mustHaveProject bool) ([]store.TaskFields, error) {
	if len(c.Steps) < minChainSteps {
		return nil, badRequest("Chuỗi cần ít nhất " + strconv.Itoa(minChainSteps) + " bước.")
	}
	out := make([]store.TaskFields, 0, len(c.Steps))
	for i, id := range c.Steps {
		t, err := s.store.GetTaskTemplate(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, badRequest(fmt.Sprintf("Bước %d trỏ tới một mẫu đã bị xóa.", i+1))
		}
		if err != nil {
			return nil, err
		}
		f := c.StepFields(i, t, wide)
		err = s.cleanFields(ctx, &f, mustHaveProject)
		var bad badRequest
		if needsProject(err) {
			return nil, projectError{badRequest(fmt.Sprintf("Bước %d (mẫu %q) giao cho agent mà chưa có project.", i+1, t.Name))}
		}
		if errors.As(err, &bad) {
			return nil, badRequest(fmt.Sprintf("Bước %d (mẫu %q) chưa dùng được: %s", i+1, t.Name, bad.Error()))
		}
		if err != nil {
			return nil, err
		}
		// Chạy liền mạch: các bước trước bước cuối tự nhận kết quả, để bước sau không phải chờ bạn duyệt. Bước cuối theo mẫu.
		if c.AutoAccept && i < len(c.Steps)-1 && store.Automated(f.Assignee) {
			f.AutoAccept = true
		}
		out = append(out, f)
	}
	return out, nil
}

// checkChain trả lỗi nói vì sao chưa tạo được task từ chuỗi với lựa chọn chung wide. Bước hỏng (mẫu đã xóa, thứ mẫu
// trỏ tới đã xóa) được báo trước; bước thiếu project báo sau, bằng một projectError.
func (s *server) checkChain(ctx context.Context, c store.TaskChain, wide store.TaskChoice) error {
	if _, err := s.chainFields(ctx, c, wide, false); err != nil {
		return err
	}
	_, err := s.chainFields(ctx, c, wide, true)
	return err
}

func (s *server) chainView(ctx context.Context, c store.TaskChain) (chainView, error) {
	v := chainView{TaskChain: c}
	var bad badRequest
	switch err := s.checkChain(ctx, c, c.Choice); {
	case needsProject(err):
		v.NeedsProject = true
	case errors.As(err, &bad):
		v.Problem = bad.Error()
	case err != nil:
		return v, err
	}
	return v, nil
}

func (s *server) listTaskChains(r *http.Request) (any, error) {
	ctx := r.Context()
	chains, err := s.store.ListTaskChains(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]chainView, 0, len(chains))
	for _, c := range chains {
		v, err := s.chainView(ctx, c)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return map[string]any{"chains": views}, nil
}

type chainReq struct {
	Name       *string  `json:"name"`
	Steps      *[]int64 `json:"steps"`
	AutoAccept *bool    `json:"autoAccept"`
	// ShareSession: task của mỗi bước nối tiếp phiên làm việc của bước gần nhất trước nó có cùng agent và cùng project.
	ShareSession *bool `json:"shareSession"`
	// CompactSession: bước nào nối tiếp phiên thì tóm gọn bản sao phiên của bước trước rồi mới làm. Chỉ dùng được cùng
	// shareSession.
	CompactSession *bool `json:"compactSession"`
	// Choice: project, người nhận, ưu tiên chọn chung cho cả chuỗi. StepChoices: phần chọn riêng của từng bước, đúng
	// thứ tự và số lượng của Steps.
	Choice      *store.TaskChoice   `json:"choice"`
	StepChoices *[]store.TaskChoice `json:"stepChoices"`
}

// applyChain áp các trường gửi lên vào c rồi kiểm tra: tên, số bước, từng bước phải là một mẫu có thật, và các lựa
// chọn phải trỏ tới thứ có thật.
func (s *server) applyChain(ctx context.Context, req chainReq, c *store.TaskChain) error {
	if req.Name != nil {
		c.Name = strings.TrimSpace(*req.Name)
	}
	if req.Steps != nil {
		c.Steps = *req.Steps
		// Các bước đổi mà không gửi lại phần chọn riêng: phần cũ không còn khớp bước nào nên bỏ.
		c.StepChoices = nil
	}
	if req.AutoAccept != nil {
		c.AutoAccept = *req.AutoAccept
	}
	if req.ShareSession != nil {
		c.ShareSession = *req.ShareSession
	}
	if req.CompactSession != nil {
		c.CompactSession = *req.CompactSession
	}
	if !c.ShareSession {
		if req.CompactSession != nil && *req.CompactSession {
			return badRequest("Chỉ tóm gọn phiên được khi các bước của chuỗi nối tiếp phiên của nhau. Hãy tick ô nối tiếp phiên trước.")
		}
		c.CompactSession = false // thôi nối tiếp phiên thì không còn gì để tóm gọn
	}
	if req.Choice != nil {
		c.Choice = *req.Choice
	}
	if req.StepChoices != nil {
		if len(*req.StepChoices) != len(c.Steps) {
			return badRequest("stepChoices phải có đúng một mục cho mỗi bước của steps.")
		}
		c.StepChoices = slices.Clone(*req.StepChoices)
	}
	if len(c.StepChoices) != len(c.Steps) {
		c.StepChoices = make([]store.TaskChoice, len(c.Steps))
	}
	switch {
	case c.Name == "":
		return badRequest("Thiếu tên chuỗi.")
	case utf8.RuneCountInString(c.Name) > maxTitleRunes:
		return badRequest("Tên chuỗi dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
	case len(c.Steps) < minChainSteps:
		return badRequest("Chuỗi cần ít nhất " + strconv.Itoa(minChainSteps) + " bước. Việc chỉ có một bước thì dùng mẫu độc lập.")
	case len(c.Steps) > maxChainSteps:
		return badRequest("Chuỗi dài quá " + strconv.Itoa(maxChainSteps) + " bước.")
	}
	for i, id := range c.Steps {
		if _, err := s.store.GetTaskTemplate(ctx, id); errors.Is(err, store.ErrNotFound) {
			return badRequest(fmt.Sprintf("Bước %d: hãy chọn một mẫu có sẵn.", i+1))
		} else if err != nil {
			return err
		}
	}
	var bad badRequest
	if err := s.checkChoice(ctx, &c.Choice); errors.As(err, &bad) {
		return badRequest("Lựa chọn cho cả chuỗi: " + bad.Error())
	} else if err != nil {
		return err
	}
	for i := range c.StepChoices {
		if err := s.checkChoice(ctx, &c.StepChoices[i]); errors.As(err, &bad) {
			return badRequest(fmt.Sprintf("Lựa chọn riêng của bước %d: %s", i+1, bad.Error()))
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *server) createTaskChain(r *http.Request) (any, error) {
	var req chainReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var c store.TaskChain
	if err := s.applyChain(ctx, req, &c); err != nil {
		return nil, err
	}
	c, err := s.store.CreateTaskChain(ctx, c)
	if err != nil {
		return nil, err
	}
	s.note(ctx, "chain.created", nil, fmt.Sprintf("Tạo chuỗi task %q (%d bước).", c.Name, len(c.Steps)))
	v, err := s.chainView(ctx, c)
	return created{v}, err
}

// updateTaskChain sửa một chuỗi; trường không gửi thì giữ nguyên.
func (s *server) updateTaskChain(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req chainReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	c, err := s.store.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.applyChain(ctx, req, &c); err != nil {
		return nil, err
	}
	if c, err = s.store.UpdateTaskChain(ctx, c); err != nil {
		return nil, err
	}
	s.note(ctx, "chain.updated", nil, fmt.Sprintf("Sửa chuỗi task %q.", c.Name))
	return s.chainView(ctx, c)
}

func (s *server) deleteTaskChain(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	c, err := s.store.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteTaskChain(ctx, id); err != nil {
		return nil, err
	}
	s.note(ctx, "chain.deleted", nil, fmt.Sprintf("Xóa chuỗi task %q.", c.Name))
	return map[string]bool{"ok": true}, nil
}

// newChainTasks tạo mỗi bước của chuỗi một task ở Cần làm, task sau chờ task trước xong. wide là lựa chọn chung cho
// cả chuỗi ở lần tạo này. Mọi bước được kiểm tra trước khi tạo task đầu tiên, nên chuỗi hỏng thì không task nào được
// tạo. run là đưa các task của agent và cụm agent vào hàng chờ ngay: bước đầu chạy, các bước sau tự chạy khi bước
// trước xong.
func (s *server) newChainTasks(ctx context.Context, c store.TaskChain, wide store.TaskChoice, run bool) ([]store.Task, error) {
	err := s.checkChain(ctx, c, wide)
	var fields []store.TaskFields
	if err == nil {
		fields, err = s.chainFields(ctx, c, wide, true)
	}
	var bad badRequest
	if needsProject(err) {
		return nil, projectError{badRequest(fmt.Sprintf("Chưa tạo được task từ chuỗi %q: %s Hãy chọn project chung cho cả chuỗi ở lần tạo này, là repo mà agent sẽ làm việc.", c.Name, err.Error()))}
	}
	if errors.As(err, &bad) {
		return nil, badRequest(fmt.Sprintf("Chuỗi %q chưa dùng được: %s Hãy sửa rồi thử lại.", c.Name, bad.Error()))
	}
	if err != nil {
		return nil, err
	}
	tasks := make([]store.Task, 0, len(fields))
	// Lỗi giữa chừng (hiếm: mọi bước đã được kiểm tra) thì gỡ các task vừa tạo, để không còn một chuỗi dở dang.
	undo := func() {
		for _, t := range tasks {
			s.store.DeleteTask(ctx, t.ID)
		}
	}
	var fresh []string // các bước giao cho agent mà không có bước nào trước đó để nối tiếp phiên
	for i, f := range fields {
		var deps []int64
		if len(tasks) > 0 {
			deps = []int64{tasks[len(tasks)-1].ID}
		}
		// Chuỗi nối tiếp phiên: bước này chép phiên của bước gần nhất trước nó có cùng agent và cùng project.
		var continueFrom int64
		if c.ShareSession && f.Assignee == store.AssigneeAgent {
			for k := len(tasks) - 1; k >= 0 && continueFrom == 0; k-- {
				if s.engine.CheckContinue(ctx, f, 0, tasks[k].ID) == nil {
					continueFrom = tasks[k].ID
				}
			}
			if continueFrom == 0 && i > 0 {
				fresh = append(fresh, strconv.Itoa(i+1))
			}
		}
		// Chuỗi có tóm gọn: bước nào nối được phiên thì tóm gọn bản sao trước khi làm; bước chạy phiên mới thì không.
		task, err := s.newLinkedTask(ctx, f, store.StatusTodo, false, deps, continueFrom, c.CompactSession && continueFrom != 0)
		if err != nil {
			undo()
			return nil, err
		}
		tasks = append(tasks, task)
	}
	used := fmt.Sprintf("Tạo %d task từ chuỗi %q: #%d đến #%d.", len(tasks), c.Name, tasks[0].ID, tasks[len(tasks)-1].ID)
	if len(fresh) > 0 {
		used += " Bước " + strings.Join(fresh, ", ") + " chạy bằng phiên mới vì không có bước nào trước đó cùng agent và cùng project để nối tiếp phiên."
	}
	s.note(ctx, "chain.used", nil, used)
	if run {
		for i, t := range tasks {
			if !store.Automated(t.Assignee) {
				continue // bước bạn tự làm: các bước sau chờ bạn đánh dấu xong
			}
			if err := s.engine.Enqueue(ctx, t.ID, "manual"); err != nil {
				return nil, err
			}
			if tasks[i], err = s.store.GetTask(ctx, t.ID); err != nil {
				return nil, err
			}
		}
	}
	return tasks, nil
}

// createTasksFromChain tạo các task của một chuỗi. Body (không bắt buộc): `run` là cho chạy luôn; project, người
// nhận, ưu tiên gửi kèm thì thay cho lựa chọn chung đã lưu trong chuỗi, chỉ ở lần tạo này.
func (s *server) createTasksFromChain(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req choiceReq
	if err := decodeOptional(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	c, err := s.store.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	tasks, err := s.newChainTasks(ctx, c, req.wide(c.Choice), req.Run)
	if err != nil {
		return nil, err
	}
	views := make([]taskView, 0, len(tasks))
	for _, t := range tasks {
		v, err := s.view(ctx, t)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return created{map[string]any{"tasks": views}}, nil
}
