package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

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
	task, err := s.newTask(ctx, t.Fields(), store.StatusTodo, false, nil)
	var bad badRequest
	if errors.As(err, &bad) {
		return nil, badRequest(fmt.Sprintf("Mẫu %q chưa dùng được: %s Hãy sửa mẫu rồi thử lại.", t.Name, bad.Error()))
	}
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, task)
	return created{v}, err
}
