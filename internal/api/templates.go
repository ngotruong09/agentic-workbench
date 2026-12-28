package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"workbench/internal/engine"
	"workbench/internal/store"
)

// templateView là một mẫu task kèm lý do nó chưa dùng được, nếu có: thứ mẫu trỏ tới (project, agent, cụm agent) đã bị xóa.
type templateView struct {
	store.TaskTemplate
	Problem string `json:"problem"`
}

// templateFields trả về các trường của task sẽ tạo từ mẫu, đã kiểm tra theo đúng quy tắc của một task mới.
func (s *server) templateFields(ctx context.Context, t store.TaskTemplate) (store.TaskFields, error) {
	f := t.Fields()
	return f, s.cleanTask(ctx, &f)
}

func (s *server) templateView(ctx context.Context, t store.TaskTemplate) (templateView, error) {
	v := templateView{TaskTemplate: t}
	var bad badRequest
	switch _, err := s.templateFields(ctx, t); {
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
	if err := s.cleanTask(ctx, &f); err != nil {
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

// createTaskFromTemplate tạo một task mới giống hệt mẫu, ở Cần làm. Task không tự chạy.
func (s *server) createTaskFromTemplate(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	t, err := s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	task, err := s.templateTask(ctx, t, false)
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, task)
	return created{v}, err
}

// templateTask tạo một task ở Cần làm từ mẫu. run là cho chạy ngay; mẫu của việc bạn tự làm thì run không có tác dụng.
func (s *server) templateTask(ctx context.Context, t store.TaskTemplate, run bool) (store.Task, error) {
	f := t.Fields()
	task, err := s.newTask(ctx, f, store.StatusTodo, run && store.Automated(f.Assignee), nil)
	var bad badRequest
	if errors.As(err, &bad) {
		return store.Task{}, badRequest(fmt.Sprintf("Mẫu %q chưa dùng được: %s Hãy sửa mẫu rồi thử lại.", t.Name, bad.Error()))
	}
	return task, err
}

// ---------- Mẫu và chuỗi cho kênh khác ngoài HTTP ----------

// Templates cho kênh nhận lệnh khác ngoài HTTP (bot Telegram) dùng mẫu task và chuỗi tuần tự theo đúng quy tắc của API.
type Templates struct{ s *server }

func NewTemplates(st *store.Store, eng *engine.Engine) Templates {
	return Templates{&server{store: st, engine: eng}}
}

// CheckTemplate trả lỗi nói vì sao mẫu chưa dùng được (thứ nó trỏ tới đã bị xóa); nil là dùng được.
func (t Templates) CheckTemplate(ctx context.Context, tpl store.TaskTemplate) error {
	_, err := t.s.templateFields(ctx, tpl)
	return err
}

// CheckChain trả lỗi nói bước nào của chuỗi chưa dùng được và vì sao; nil là dùng được.
func (t Templates) CheckChain(ctx context.Context, c store.TaskChain) error {
	_, err := t.s.chainFields(ctx, c)
	return err
}

// FromTemplate tạo một task từ mẫu, như POST /api/task-templates/{id}/tasks. run là cho chạy ngay.
func (t Templates) FromTemplate(ctx context.Context, id int64, run bool) (store.Task, error) {
	tpl, err := t.s.store.GetTaskTemplate(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	return t.s.templateTask(ctx, tpl, run)
}

// FromChain tạo các task của một chuỗi, như POST /api/task-chains/{id}/tasks. run là cho chạy ngay.
func (t Templates) FromChain(ctx context.Context, id int64, run bool) ([]store.Task, error) {
	c, err := t.s.store.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	return t.s.newChainTasks(ctx, c, run)
}

// ---------- Mẫu task qua cổng MCP ----------

// mcpTemplateView mô tả một mẫu cho agent: người nhận và project viết bằng tên, như các tool khác của cổng MCP.
func (s *server) mcpTemplateView(ctx context.Context, t store.TaskTemplate) (map[string]any, error) {
	v, err := s.templateView(ctx, t)
	if err != nil {
		return nil, err
	}
	assignee, project := "", ""
	switch t.Assignee {
	case store.AssigneeMe:
		assignee = "Tôi"
	case store.AssigneeAgent:
		if p, err := s.store.GetProvider(ctx, t.ProviderID); err == nil {
			if assignee = p.Name; t.Model != "" {
				assignee += " · " + t.Model
			}
		}
	case store.AssigneeCrew:
		if c, err := s.store.GetCrew(ctx, t.CrewID); err == nil {
			assignee = "Cụm " + c.Name
		}
	}
	if p, err := s.store.GetProject(ctx, t.ProjectID); err == nil {
		project = p.Name
	}
	return map[string]any{
		"name": t.Name, "title": t.Title, "prompt": clip(t.Prompt, 500), "assignee": assignee, "project": project,
		"priority": t.Priority, "planFirst": t.PlanFirst, "autoAccept": t.AutoAccept, "skills": t.Skills, "problem": v.Problem,
	}, nil
}

func (s *server) mcpTemplates(ctx context.Context, _ mcpArgs) (any, int64, error) {
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]map[string]any, 0, len(templates))
	for _, t := range templates {
		v, err := s.mcpTemplateView(ctx, t)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return map[string]any{"templates": out}, 0, nil
}

func (s *server) mcpCreateFromTemplate(ctx context.Context, a mcpArgs) (any, int64, error) {
	name := a.text("template")
	if name == "" {
		return nil, 0, badRequest("Thiếu template: tên của mẫu task (xem list_templates).")
	}
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}
	var tpl *store.TaskTemplate
	for i := range templates {
		if strings.EqualFold(templates[i].Name, name) {
			tpl = &templates[i]
			break
		}
	}
	if tpl == nil {
		return nil, 0, badRequest(fmt.Sprintf("Không có mẫu task nào tên %q. Gọi list_templates để xem tên các mẫu.", name))
	}
	f := tpl.Fields()
	if v := a.text("title"); v != "" {
		f.Title = v
	}
	if v := a.text("prompt"); v != "" {
		f.Prompt = v
	}
	run := a.flag("run")
	if run && !store.Automated(f.Assignee) {
		return nil, 0, badRequest("run chỉ dùng khi mẫu giao cho agent hoặc cụm agent. Hãy bỏ run.")
	}
	task, err := s.newTask(ctx, f, store.StatusTodo, run, nil)
	var bad badRequest
	if errors.As(err, &bad) {
		return nil, 0, badRequest(fmt.Sprintf("Mẫu %q chưa dùng được: %s Chỉ người dùng sửa được mẫu, ở trang Mẫu task.", tpl.Name, bad.Error()))
	}
	if err != nil {
		return nil, 0, err
	}
	out, err := s.mcpTaskDetail(ctx, task.ID)
	return out, task.ID, err
}
