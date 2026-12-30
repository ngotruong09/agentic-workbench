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

	"workbench/internal/engine"
	"workbench/internal/store"
)

// templateView là một mẫu task kèm lý do nó chưa dùng được, nếu có: thứ mẫu trỏ tới (project, agent, cụm agent) đã bị xóa.
// NeedsProject là mẫu giao cho agent hoặc cụm agent mà để trống project: mẫu không hỏng, nhưng tạo task từ nó thì
// phải chọn project.
type templateView struct {
	store.TaskTemplate
	Problem      string `json:"problem"`
	NeedsProject bool   `json:"needsProject"`
}

// checkTemplate trả lỗi nói vì sao chưa tạo được task với các trường f lấy từ một mẫu. Mẫu hỏng (thứ nó trỏ tới đã bị
// xóa) được báo trước; thiếu project báo sau, bằng một projectError.
func (s *server) checkTemplate(ctx context.Context, f store.TaskFields) error {
	loose := f
	if err := s.cleanTemplate(ctx, &loose); err != nil {
		return err
	}
	return s.cleanTask(ctx, &f)
}

func (s *server) templateView(ctx context.Context, t store.TaskTemplate) (templateView, error) {
	v := templateView{TaskTemplate: t}
	var bad badRequest
	switch err := s.checkTemplate(ctx, t.Fields()); {
	case needsProject(err):
		v.NeedsProject = true
	case errors.As(err, &bad):
		v.Problem = bad.Error()
	case err != nil:
		return v, err
	}
	return v, nil
}

func (s *server) listTaskTemplates(r *http.Request) (any, error) {
	ctx := r.Context()
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]templateView, 0, len(templates))
	for _, t := range templates {
		v, err := s.templateView(ctx, t)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return map[string]any{"templates": views}, nil
}

// templateReq là một mẫu gửi lên: tên mẫu cùng các trường của task. Thời gian, thứ tự và trạng thái không thuộc về mẫu
// nên bị bỏ qua.
type templateReq struct {
	Name *string `json:"name"`
	taskReq
}

// fields áp các trường gửi lên vào f (và tên vào name), rồi kiểm tra như một task mới.
func (s *server) fields(ctx context.Context, req templateReq, name string, f store.TaskFields) (string, store.TaskFields, error) {
	if err := req.apply(&f); err != nil {
		return "", f, err
	}
	f.DueDate, f.StartAt = "", 0
	switch {
	case req.Assignee != nil:
	case req.CrewID != nil && f.CrewID != 0:
		f.Assignee = store.AssigneeCrew
	case req.ProviderID != nil && f.ProviderID != 0:
		f.Assignee = store.AssigneeAgent
	}
	if err := s.cleanTemplate(ctx, &f); err != nil {
		return "", f, err
	}
	if req.Name != nil {
		name = *req.Name
	}
	if name = strings.TrimSpace(name); name == "" {
		name = f.Title // không đặt tên thì mẫu mang tiêu đề của task
	}
	if utf8.RuneCountInString(name) > maxTitleRunes {
		return "", f, badRequest("Tên mẫu dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
	}
	return name, f, nil
}

func (s *server) createTaskTemplate(r *http.Request) (any, error) {
	var req templateReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	name, f, err := s.fields(ctx, req, "", store.TaskFields{})
	if err != nil {
		return nil, err
	}
	t, err := s.store.CreateTaskTemplate(ctx, name, f)
	if err != nil {
		return nil, err
	}
	s.note(ctx, "template.created", nil, fmt.Sprintf("Tạo mẫu task %q.", t.Name))
	v, err := s.templateView(ctx, t)
	return created{v}, err
}

// updateTaskTemplate sửa một mẫu; trường không gửi thì giữ nguyên.
func (s *server) updateTaskTemplate(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req templateReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	old, err := s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	name, f, err := s.fields(ctx, req, old.Name, old.Fields())
	if err != nil {
		return nil, err
	}
	t, err := s.store.UpdateTaskTemplate(ctx, id, name, f)
	if err != nil {
		return nil, err
	}
	s.note(ctx, "template.updated", nil, fmt.Sprintf("Sửa mẫu task %q.", t.Name))
	return s.templateView(ctx, t)
}

func (s *server) deleteTaskTemplate(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	t, err := s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteTaskTemplate(ctx, id); err != nil {
		return nil, err
	}
	s.note(ctx, "template.deleted", nil, fmt.Sprintf("Xóa mẫu task %q.", t.Name))
	return map[string]bool{"ok": true}, nil
}

// choiceReq là phần chọn lại gửi kèm lúc tạo task từ một mẫu hoặc một chuỗi: project, người nhận và ưu tiên. Trường
// không gửi là không chọn lại. Run là cho chạy ngay.
type choiceReq struct {
	ProjectID  *int64  `json:"projectId"`
	Assignee   *string `json:"assignee"`
	ProviderID *int64  `json:"providerId"`
	CrewID     *int64  `json:"crewId"`
	Model      *string `json:"model"`
	Priority   *string `json:"priority"`
	Run        bool    `json:"run"`
}

// onTemplate áp phần chọn lại vào các trường của một mẫu. Trường gửi lên thay hẳn giá trị của mẫu, kể cả khi rỗng
// (không project, chưa gán); riêng ưu tiên rỗng là giữ theo mẫu.
func (q choiceReq) onTemplate(f *store.TaskFields) {
	provider := f.ProviderID
	if q.ProjectID != nil {
		f.ProjectID = *q.ProjectID
	}
	if q.ProviderID != nil {
		f.ProviderID = *q.ProviderID
	}
	if q.CrewID != nil {
		f.CrewID = *q.CrewID
	}
	if q.Priority != nil && *q.Priority != "" {
		f.Priority = *q.Priority
	}
	switch {
	case q.Assignee != nil:
		f.Assignee = *q.Assignee
	case q.CrewID != nil && f.CrewID != 0:
		f.Assignee = store.AssigneeCrew
	case q.ProviderID != nil && f.ProviderID != 0:
		f.Assignee = store.AssigneeAgent
	}
	switch {
	case q.Model != nil:
		f.Model = *q.Model
	case f.ProviderID != provider:
		f.Model = "" // sang provider khác mà không nói model: dùng model đầu của provider đó, không mang model của mẫu sang
	}
	if f.ProviderID != provider || f.Assignee != store.AssigneeAgent {
		f.Effort = "" // mức effort của mẫu chỉ đi theo khi vẫn giao cho đúng provider đó
	}
}

// wide trả về lựa chọn chung của một chuỗi sau khi thay bằng những gì gửi lên. Người nhận đi cả cụm: gửi người nhận
// thì provider, cụm và model cũng lấy theo request.
func (q choiceReq) wide(c store.TaskChoice) store.TaskChoice {
	if q.ProjectID != nil {
		c.ProjectID = *q.ProjectID
	}
	if q.Priority != nil {
		c.Priority = *q.Priority
	}
	if q.Assignee != nil || q.ProviderID != nil || q.CrewID != nil {
		c.Assignee, c.ProviderID, c.CrewID, c.Model = "", 0, 0, ""
		if q.ProviderID != nil {
			c.ProviderID = *q.ProviderID
		}
		if q.CrewID != nil {
			c.CrewID = *q.CrewID
		}
		if q.Model != nil {
			c.Model = strings.TrimSpace(*q.Model)
		}
		switch {
		case q.Assignee != nil:
			c.Assignee = *q.Assignee
		case c.CrewID != 0:
			c.Assignee = store.AssigneeCrew
		case c.ProviderID != 0:
			c.Assignee = store.AssigneeAgent
		}
	}
	return c.Tidy()
}

// checkChoice chuẩn hóa một lựa chọn sắp lưu và kiểm tra những thứ nó trỏ tới còn đó.
func (s *server) checkChoice(ctx context.Context, c *store.TaskChoice) error {
	c.Model = strings.TrimSpace(c.Model)
	*c = c.Tidy()
	switch {
	case c.Priority != "" && !store.ValidPriority(c.Priority):
		return badRequest("độ ưu tiên phải là low, normal, high hoặc để trống.")
	case c.Assignee != "" && c.Assignee != store.AssigneeMe && !store.Automated(c.Assignee):
		return badRequest("người nhận phải là me, agent, crew hoặc để trống.")
	}
	if c.ProjectID != 0 {
		if _, err := s.store.GetProject(ctx, c.ProjectID); err != nil {
			return badRequest("hãy chọn một project có sẵn.")
		}
	}
	switch c.Assignee {
	case store.AssigneeAgent:
		if _, err := s.store.GetProvider(ctx, c.ProviderID); err != nil {
			return badRequest("hãy chọn một provider có sẵn.")
		}
	case store.AssigneeCrew:
		if _, err := s.store.GetCrew(ctx, c.CrewID); err != nil {
			return badRequest("hãy chọn một cụm agent có sẵn.")
		}
	}
	return nil
}

// createTaskFromTemplate tạo một task mới từ mẫu, ở Cần làm. Body (không bắt buộc) chọn lại project, người nhận, ưu
// tiên cho riêng task này và có thể cho chạy luôn; không gửi gì thì task giống hệt mẫu và không tự chạy.
func (s *server) createTaskFromTemplate(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req choiceReq
	if err := decodeOptional(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	t, err := s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	f := t.Fields()
	req.onTemplate(&f)
	task, err := s.templateTask(ctx, t, f, req.Run)
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, task)
	return created{v}, err
}

// templateTask tạo một task ở Cần làm từ mẫu t với các trường f (là t.Fields(), có thể đã chọn lại vài thứ). run là
// cho chạy ngay; việc bạn tự làm thì run không có tác dụng.
func (s *server) templateTask(ctx context.Context, t store.TaskTemplate, f store.TaskFields, run bool) (store.Task, error) {
	task, err := s.newTask(ctx, f, store.StatusTodo, run && store.Automated(f.Assignee), nil)
	var bad badRequest
	switch {
	case !errors.As(err, &bad):
		return task, err
	case needsProject(err):
		return store.Task{}, projectError{badRequest(fmt.Sprintf("Chưa tạo được task từ mẫu %q: giao cho agent hoặc cụm agent thì cần có project, là repo mà agent sẽ làm việc. Hãy chọn project cho task này.", t.Name))}
	case f != t.Fields():
		// Đã chọn lại thứ gì đó: lỗi có thể do lựa chọn, nên chỉ nói lỗi, không bảo sửa mẫu.
		return store.Task{}, badRequest(fmt.Sprintf("Chưa tạo được task từ mẫu %q: %s", t.Name, bad.Error()))
	}
	return store.Task{}, badRequest(fmt.Sprintf("Mẫu %q chưa dùng được: %s Hãy sửa mẫu rồi thử lại.", t.Name, bad.Error()))
}

// ---------- Mẫu và chuỗi cho kênh khác ngoài HTTP ----------

// Templates cho kênh nhận lệnh khác ngoài HTTP (bot Telegram) dùng mẫu task và chuỗi tuần tự theo đúng quy tắc của API.
type Templates struct{ s *server }

func NewTemplates(st *store.Store, eng *engine.Engine) Templates {
	return Templates{&server{store: st, engine: eng}}
}

// CheckTemplate trả lỗi nói vì sao chưa tạo được task từ mẫu với phần chọn lại pick (thứ mẫu hoặc lựa chọn trỏ tới
// đã bị xóa, giao cho agent mà thiếu project); nil là tạo được.
func (t Templates) CheckTemplate(ctx context.Context, tpl store.TaskTemplate, pick store.TaskChoice) error {
	f := tpl.Fields()
	pick.Tidy().Over(&f)
	return t.s.checkTemplate(ctx, f)
}

// NeedsProject cho biết lỗi của CheckTemplate, CheckChain, FromTemplate hoặc FromChain có phải chỉ là thiếu project:
// mẫu hoặc chuỗi không hỏng, chọn project là tạo được task.
func (Templates) NeedsProject(err error) bool { return needsProject(err) }

// CheckChain trả lỗi nói bước nào của chuỗi chưa dùng được và vì sao, khi cả chuỗi dùng lựa chọn chung wide; nil là
// dùng được.
func (t Templates) CheckChain(ctx context.Context, c store.TaskChain, wide store.TaskChoice) error {
	return t.s.checkChain(ctx, c, wide.Tidy())
}

// FromTemplate tạo một task từ mẫu, như POST /api/task-templates/{id}/tasks: thứ nào có trong pick thì thay cho giá
// trị của mẫu. run là cho chạy ngay.
func (t Templates) FromTemplate(ctx context.Context, id int64, pick store.TaskChoice, run bool) (store.Task, error) {
	tpl, err := t.s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	f := tpl.Fields()
	pick.Tidy().Over(&f)
	return t.s.templateTask(ctx, tpl, f, run)
}

// FromChain tạo các task của một chuỗi, như POST /api/task-chains/{id}/tasks, với lựa chọn chung wide thay cho lựa
// chọn chung đã lưu trong chuỗi. run là cho chạy ngay.
func (t Templates) FromChain(ctx context.Context, id int64, wide store.TaskChoice, run bool) ([]store.Task, error) {
	c, err := t.s.store.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	return t.s.newChainTasks(ctx, c, wide.Tidy(), run)
}

// ---------- Mẫu task qua cổng MCP ----------

// mcpTemplateView mô tả một mẫu cho agent: người nhận và project viết bằng tên, như các tool khác của cổng MCP.
func (s *server) mcpTemplateView(ctx context.Context, t store.TaskTemplate) (map[string]any, error) {
	v, err := s.templateView(ctx, t)
	if err != nil {
		return nil, err
	}
	assignee, project := s.mcpFieldNames(ctx, t.Fields())
	return map[string]any{
		"name": t.Name, "title": t.Title, "prompt": clip(t.Prompt, 500), "assignee": assignee, "project": project,
		"priority": t.Priority, "planFirst": t.PlanFirst, "autoAccept": t.AutoAccept, "skills": t.Skills, "problem": v.Problem,
		"needsProject": v.NeedsProject,
	}, nil
}

// mcpFieldNames viết người nhận và project của f bằng tên, như agent phải ghi khi gọi tool. Thứ đã bị xóa thì để rỗng.
func (s *server) mcpFieldNames(ctx context.Context, f store.TaskFields) (assignee, project string) {
	switch f.Assignee {
	case store.AssigneeMe:
		assignee = "Tôi"
	case store.AssigneeAgent:
		if p, err := s.store.GetProvider(ctx, f.ProviderID); err == nil {
			if assignee = p.Name; f.Model != "" {
				assignee += " · " + f.Model
			}
		}
	case store.AssigneeCrew:
		if c, err := s.store.GetCrew(ctx, f.CrewID); err == nil {
			assignee = "Cụm " + c.Name
		}
	}
	if p, err := s.store.GetProject(ctx, f.ProjectID); err == nil {
		project = p.Name
	}
	return assignee, project
}

// mcpChainView mô tả một chuỗi tuần tự cho agent: từng bước sẽ tạo task gì (theo lựa chọn chung đã lưu trong chuỗi),
// viết bằng tên. Chuỗi hỏng thì mang lý do và chỉ còn tên mẫu của từng bước.
func (s *server) mcpChainView(ctx context.Context, c store.TaskChain, templates map[int64]store.TaskTemplate) (map[string]any, error) {
	// Xem thì chưa siết project: bước thiếu project vẫn hiện đủ, kèm needsProject để agent biết phải gửi project.
	fields, err := s.chainFields(ctx, c, c.Choice, false)
	problem, lacks := "", false
	var bad badRequest
	switch {
	case errors.As(err, &bad):
		problem, fields = bad.Error(), nil
	case err != nil:
		return nil, err
	default:
		for _, f := range fields {
			lacks = lacks || (store.Automated(f.Assignee) && f.ProjectID == 0)
		}
	}
	steps := make([]map[string]any, 0, len(c.Steps))
	for i, id := range c.Steps {
		step := map[string]any{"step": i + 1, "template": templates[id].Name}
		if i < len(fields) {
			assignee, project := s.mcpFieldNames(ctx, fields[i])
			step["title"], step["assignee"], step["project"], step["priority"] = fields[i].Title, assignee, project, fields[i].Priority
		}
		steps = append(steps, step)
	}
	return map[string]any{"name": c.Name, "steps": steps, "autoAccept": c.AutoAccept, "shareSession": c.ShareSession, "compactSession": c.CompactSession, "problem": problem, "needsProject": lacks}, nil
}

// mcpChainNamed tìm một chuỗi theo tên. Tên đúng từng chữ được ưu tiên; không có thì so không phân biệt hoa thường.
func (s *server) mcpChainNamed(ctx context.Context, name string) (store.TaskChain, error) {
	if name == "" {
		return store.TaskChain{}, badRequest("Thiếu chain: tên của chuỗi tuần tự (xem list_templates).")
	}
	chains, err := s.store.ListTaskChains(ctx)
	if err != nil {
		return store.TaskChain{}, err
	}
	for _, c := range chains {
		if c.Name == name {
			return c, nil
		}
	}
	c, n := named(chains, name, func(c store.TaskChain) string { return c.Name })
	switch n {
	case 0:
		return c, badRequest(fmt.Sprintf("Không có chuỗi tuần tự nào tên %q. Gọi list_templates để xem tên các chuỗi.", name))
	case 1:
		return c, nil
	}
	return c, badRequest(fmt.Sprintf("Có %d chuỗi tên giống %q, chỉ khác chữ hoa chữ thường. Hãy ghi đúng từng chữ như trong list_templates.", n, name))
}

// mcpCreateFromChain tạo mỗi bước của chuỗi một task ở Cần làm, task sau chờ task trước. project, assignee, priority
// gửi kèm thay cho lựa chọn chung đã lưu trong chuỗi, chỉ ở lần tạo này.
func (s *server) mcpCreateFromChain(ctx context.Context, a mcpArgs) (any, int64, error) {
	c, err := s.mcpChainNamed(ctx, a.text("chain"))
	if err != nil {
		return nil, 0, err
	}
	im, err := s.newImporter(ctx)
	if err != nil {
		return nil, 0, err
	}
	wide := c.Choice
	if a.has("project") {
		wide.ProjectID = 0
		if v := a.text("project"); v != "" {
			p, n := named(im.projects, v, func(p store.Project) string { return p.Name })
			switch n {
			case 0:
				return nil, 0, badRequest(fmt.Sprintf("Không có project tên %q. Gọi list_projects để xem các project đang có.", v))
			case 1:
				wide.ProjectID = p.ID
			default:
				return nil, 0, badRequest(fmt.Sprintf("Có %d project cùng tên %q.", n, v))
			}
		}
	}
	if a.has("assignee") {
		var f store.TaskFields
		if _, problem := im.assignee(a.text("assignee"), &f); problem != "" {
			return nil, 0, badRequest(problem + " Gọi list_assignees để xem người nhận đang có.")
		}
		wide.Assignee, wide.ProviderID, wide.CrewID, wide.Model = "", 0, 0, ""
		if f.Assignee != store.AssigneeNone {
			wide.Assignee, wide.ProviderID, wide.CrewID, wide.Model = f.Assignee, f.ProviderID, f.CrewID, f.Model
		}
	}
	if a.has("priority") {
		wide.Priority = ""
		if v := a.text("priority"); v != "" {
			p, ok := importPriorities[fold(v)]
			if !ok {
				return nil, 0, badRequest(fmt.Sprintf("Ưu tiên %q không hợp lệ: hãy ghi high, normal hoặc low.", v))
			}
			wide.Priority = p
		}
	}
	tasks, err := s.newChainTasks(ctx, c, wide.Tidy(), a.flag("run"))
	if err != nil {
		return nil, 0, err
	}
	out := make([]mcpTask, 0, len(tasks))
	for _, t := range tasks {
		// Đọc lại để có đúng trạng thái và task đang chờ sau khi cả chuỗi đã tạo xong.
		if t, err = s.store.GetTask(ctx, t.ID); err != nil {
			return nil, 0, err
		}
		v, err := s.mcpTask(ctx, t)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	s.mcpNote(ctx, "create_tasks_from_chain", nil, fmt.Sprintf("tạo %d task từ chuỗi %q: #%d đến #%d.", len(tasks), c.Name, tasks[0].ID, tasks[len(tasks)-1].ID))
	return map[string]any{
		"chain": c.Name, "tasks": out,
		"note": "Các task chạy theo thứ tự trong danh sách: mỗi task chờ task đứng trước nó xong (dependsOn). Task của agent xong là khi người dùng nhận kết quả, trừ task đặt tự nhận kết quả.",
	}, 0, nil
}

func (s *server) mcpTemplates(ctx context.Context, a mcpArgs) (any, int64, error) {
	// Hỏi riêng một mẫu thì trả nội dung giao việc đầy đủ, để agent sửa mẫu không viết đè lên phần nó chưa đọc.
	if name := a.text("name"); name != "" {
		t, err := s.mcpTemplateNamed(ctx, name)
		if err != nil {
			return nil, 0, err
		}
		v, err := s.mcpTemplateView(ctx, t)
		if err != nil {
			return nil, 0, err
		}
		v["prompt"] = t.Prompt
		return map[string]any{"templates": []map[string]any{v}}, 0, nil
	}
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]map[string]any, 0, len(templates))
	byID := map[int64]store.TaskTemplate{}
	for _, t := range templates {
		v, err := s.mcpTemplateView(ctx, t)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
		byID[t.ID] = t
	}
	chains, err := s.store.ListTaskChains(ctx)
	if err != nil {
		return nil, 0, err
	}
	chainList := make([]map[string]any, 0, len(chains))
	for _, c := range chains {
		v, err := s.mcpChainView(ctx, c, byID)
		if err != nil {
			return nil, 0, err
		}
		chainList = append(chainList, v)
	}
	return map[string]any{"templates": out, "chains": chainList}, 0, nil
}

// mcpTemplateNamed tìm một mẫu theo tên. Tên đúng từng chữ được ưu tiên; không có thì so không phân biệt hoa thường.
func (s *server) mcpTemplateNamed(ctx context.Context, name string) (store.TaskTemplate, error) {
	if name == "" {
		return store.TaskTemplate{}, badRequest("Thiếu tên của mẫu task (xem list_templates).")
	}
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return store.TaskTemplate{}, err
	}
	for _, t := range templates {
		if t.Name == name {
			return t, nil
		}
	}
	t, n := named(templates, name, func(t store.TaskTemplate) string { return t.Name })
	switch n {
	case 0:
		return t, badRequest(fmt.Sprintf("Không có mẫu task nào tên %q. Gọi list_templates để xem tên các mẫu.", name))
	case 1:
		return t, nil
	}
	return t, badRequest(fmt.Sprintf("Có %d mẫu task tên giống %q, chỉ khác chữ hoa chữ thường. Hãy ghi đúng từng chữ như trong list_templates.", n, name))
}

func (s *server) mcpCreateTemplate(ctx context.Context, a mcpArgs) (any, int64, error) {
	return s.mcpSaveTemplate(ctx, a, nil)
}

func (s *server) mcpUpdateTemplate(ctx context.Context, a mcpArgs) (any, int64, error) {
	old, err := s.mcpTemplateNamed(ctx, a.text("template"))
	if err != nil {
		return nil, 0, err
	}
	changed := false
	for _, key := range []string{"name", "title", "prompt", "assignee", "project", "priority", "skills"} {
		changed = changed || a.has(key)
	}
	if !changed {
		return nil, 0, badRequest("Chưa gửi gì để sửa: hãy gửi ít nhất một trong name, title, prompt, assignee, project, priority, skills.")
	}
	return s.mcpSaveTemplate(ctx, a, &old)
}

// mcpSaveTemplate tạo một mẫu mới (old là nil) hoặc ghi lại mẫu old với những trường agent có gửi. Mẫu được kiểm tra
// như một task và như mẫu soạn trên web: không mang giờ hẹn hay hạn chót. Tự nhận kết quả và lập plan trước không đặt
// được qua đây: mẫu mới thì tắt, mẫu cũ thì giữ nguyên như người dùng đã chọn.
func (s *server) mcpSaveTemplate(ctx context.Context, a mcpArgs, old *store.TaskTemplate) (any, int64, error) {
	im, err := s.newImporter(ctx)
	if err != nil {
		return nil, 0, err
	}
	f, name := store.TaskFields{}, ""
	if old != nil {
		f, name = old.Fields(), old.Name
	}
	var problems []string
	mcpApplyFields(a, im, &f, func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) })
	if len(problems) > 0 {
		return nil, 0, badRequest(strings.Join(problems, " "))
	}
	f.DueDate, f.StartAt = "", 0
	if err := s.cleanTemplate(ctx, &f); err != nil {
		return nil, 0, err
	}
	if a.has("name") {
		name = a.text("name")
	}
	if name = strings.TrimSpace(name); name == "" {
		name = f.Title // không đặt tên thì mẫu mang tiêu đề của task
	}
	if utf8.RuneCountInString(name) > maxTitleRunes {
		return nil, 0, badRequest("Tên mẫu dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
	}
	// Agent gọi mẫu theo tên, không phân biệt hoa thường, nên không để hai mẫu chỉ khác nhau ở chữ hoa chữ thường.
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}
	for _, other := range templates {
		if (old == nil || other.ID != old.ID) && fold(other.Name) == fold(name) {
			return nil, 0, badRequest(fmt.Sprintf("Đã có mẫu task tên %q, hãy chọn tên khác.", other.Name))
		}
	}
	var t store.TaskTemplate
	tool, what := "create_template", fmt.Sprintf("tạo mẫu task %q.", name)
	if old == nil {
		t, err = s.store.CreateTaskTemplate(ctx, name, f)
	} else {
		tool, what = "update_template", fmt.Sprintf("sửa mẫu task %q.", old.Name)
		if name != old.Name {
			what = fmt.Sprintf("sửa mẫu task %q, đổi tên thành %q.", old.Name, name)
		}
		t, err = s.store.UpdateTaskTemplate(ctx, old.ID, name, f)
	}
	if errors.Is(err, store.ErrDuplicate) {
		return nil, 0, badRequest(fmt.Sprintf("Đã có mẫu task tên %q, hãy chọn tên khác.", name))
	}
	if err != nil {
		return nil, 0, err
	}
	s.mcpNote(ctx, tool, nil, what)
	v, err := s.mcpTemplateView(ctx, t)
	if err != nil {
		return nil, 0, err
	}
	v["prompt"] = t.Prompt
	return v, 0, nil
}

// mcpDeleteTemplate xóa một mẫu. Mẫu còn nằm trong một chuỗi tuần tự thì không xóa: chuỗi đó sẽ hỏng, và việc gỡ
// mẫu khỏi chuỗi là của người dùng.
func (s *server) mcpDeleteTemplate(ctx context.Context, a mcpArgs) (any, int64, error) {
	t, err := s.mcpTemplateNamed(ctx, a.text("template"))
	if err != nil {
		return nil, 0, err
	}
	chains, err := s.store.ListTaskChains(ctx)
	if err != nil {
		return nil, 0, err
	}
	var used []string
	for _, c := range chains {
		if slices.Contains(c.Steps, t.ID) {
			used = append(used, strconv.Quote(c.Name))
		}
	}
	if len(used) > 0 {
		return nil, 0, badRequest(fmt.Sprintf("Mẫu %q đang là một bước của chuỗi tuần tự %s nên chưa xóa: xóa thì chuỗi đó hỏng. Người dùng gỡ mẫu khỏi chuỗi ở trang Mẫu task trước, hoặc tự xóa mẫu ở đó.", t.Name, strings.Join(used, ", ")))
	}
	if err := s.store.DeleteTaskTemplate(ctx, t.ID); err != nil {
		return nil, 0, err
	}
	s.mcpNote(ctx, "delete_template", nil, fmt.Sprintf("xóa mẫu task %q.", t.Name))
	return map[string]any{"deleted": t.Name}, 0, nil
}

func (s *server) mcpCreateFromTemplate(ctx context.Context, a mcpArgs) (any, int64, error) {
	found, err := s.mcpTemplateNamed(ctx, a.text("template"))
	if err != nil {
		return nil, 0, err
	}
	tpl := &found
	f := tpl.Fields()
	if v := a.text("title"); v != "" {
		f.Title = v
	}
	if v := a.text("prompt"); v != "" {
		f.Prompt = v
	}
	// Chọn lại project, người nhận, ưu tiên cho riêng task này; bỏ trống thì theo mẫu.
	im, err := s.newImporter(ctx)
	if err != nil {
		return nil, 0, err
	}
	picked := false
	if v := a.text("assignee"); v != "" {
		picked = true
		f.Assignee, f.ProviderID, f.CrewID, f.Model = store.AssigneeNone, 0, 0, ""
		if _, problem := im.assignee(v, &f); problem != "" {
			return nil, 0, badRequest(problem + " Gọi list_assignees để xem người nhận đang có.")
		}
	}
	if v := a.text("project"); v != "" {
		picked = true
		p, n := named(im.projects, v, func(p store.Project) string { return p.Name })
		switch n {
		case 0:
			return nil, 0, badRequest(fmt.Sprintf("Không có project tên %q. Gọi list_projects để xem các project đang có.", v))
		case 1:
			f.ProjectID = p.ID
		default:
			return nil, 0, badRequest(fmt.Sprintf("Có %d project cùng tên %q.", n, v))
		}
	}
	if v := a.text("priority"); v != "" {
		p, ok := importPriorities[fold(v)]
		if !ok {
			return nil, 0, badRequest(fmt.Sprintf("Ưu tiên %q không hợp lệ: hãy ghi high, normal hoặc low.", v))
		}
		f.Priority = p
	}
	run := a.flag("run")
	if run && !store.Automated(f.Assignee) {
		return nil, 0, badRequest("run chỉ dùng khi task giao cho agent hoặc cụm agent. Hãy bỏ run, hoặc chọn assignee là agent hay cụm agent.")
	}
	task, err := s.newTask(ctx, f, store.StatusTodo, run, nil)
	var bad badRequest
	switch {
	case needsProject(err):
		return nil, 0, badRequest(fmt.Sprintf("Chưa tạo được task từ mẫu %q: giao cho agent hoặc cụm agent thì cần có project, là repo mà agent sẽ làm việc. Hãy gửi kèm project (xem list_projects).", tpl.Name))
	case errors.As(err, &bad) && picked:
		return nil, 0, badRequest(fmt.Sprintf("Chưa tạo được task từ mẫu %q: %s", tpl.Name, bad.Error()))
	case errors.As(err, &bad):
		return nil, 0, badRequest(fmt.Sprintf("Mẫu %q chưa dùng được: %s Sửa mẫu bằng update_template, hoặc người dùng sửa ở trang Mẫu task.", tpl.Name, bad.Error()))
	}
	if err != nil {
		return nil, 0, err
	}
	out, err := s.mcpTaskDetail(ctx, task.ID)
	return out, task.ID, err
}
