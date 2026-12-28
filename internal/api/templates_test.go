package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"workbench/internal/store"
)

// Mẫu task: lưu phần đề bài và cách giao việc, rồi tạo task mới bằng một lần gọi.
func TestTaskTemplates(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	var list struct{ Templates []templateView }
	var bad struct{ Error string }

	// Mẫu được kiểm tra như một task: thiếu tiêu đề, giao cho agent mà không có project đều bị từ chối.
	if code := e.call("POST", "/api/task-templates", map[string]any{"name": "Rỗng"}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "tiêu đề") {
		t.Fatalf("mẫu thiếu tiêu đề: HTTP %d %q", code, bad.Error)
	}
	if code := e.call("POST", "/api/task-templates", map[string]any{"title": "Việc", "providerId": providerID}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "project") {
		t.Fatalf("mẫu giao agent thiếu project: HTTP %d %q", code, bad.Error)
	}

	// Tạo mẫu: thời gian gửi kèm bị bỏ; có provider mà không nói người nhận thì hiểu là giao cho agent.
	var tpl templateView
	if code := e.call("POST", "/api/task-templates", map[string]any{
		"name": " Kiểm tra log ", "title": "Kiểm tra log hằng ngày", "prompt": "Đọc log và tóm tắt lỗi.", "priority": "high",
		"projectId": projectID, "providerId": providerID, "model": "haiku", "autoAccept": true, "planFirst": true,
		"dueDate": "2027-01-01", "startAt": "2027-01-01T08:00:00+07:00",
	}, &tpl); code != http.StatusCreated {
		t.Fatalf("tạo mẫu: HTTP %d", code)
	}
	if tpl.Name != "Kiểm tra log" || tpl.Assignee != store.AssigneeAgent || tpl.ProviderID != providerID || tpl.ProjectID != projectID ||
		tpl.Model != "haiku" || !tpl.AutoAccept || !tpl.PlanFirst || tpl.Priority != "high" || tpl.Problem != "" || tpl.MCPIDs == nil || tpl.Skills == nil {
		t.Fatalf("mẫu vừa tạo: %+v", tpl)
	}
	// Tên trùng bị từ chối; không đặt tên thì mẫu mang tiêu đề của task.
	if code := e.call("POST", "/api/task-templates", map[string]any{"name": "Kiểm tra log", "title": "Khác"}, nil); code != http.StatusConflict {
		t.Fatalf("tên mẫu trùng: HTTP %d", code)
	}
	var mine templateView
	if code := e.call("POST", "/api/task-templates", map[string]any{"title": "Họp tuần", "assignee": "me", "autoAccept": true}, &mine); code != http.StatusCreated ||
		mine.Name != "Họp tuần" || mine.Assignee != store.AssigneeMe || mine.AutoAccept {
		t.Fatalf("mẫu việc tự làm: HTTP %d %+v", code, mine)
	}
	if e.call("GET", "/api/task-templates", nil, &list); len(list.Templates) != 2 || list.Templates[0].Name != "Họp tuần" {
		t.Fatalf("danh sách mẫu: %+v", list.Templates)
	}

	// Tạo task từ mẫu: giống hệt mẫu, nằm ở Cần làm và không tự chạy; mỗi lần bấm là một task mới.
	var task, again taskView
	if code := e.call("POST", "/api/task-templates/"+itoa(tpl.ID)+"/tasks", map[string]any{}, &task); code != http.StatusCreated {
		t.Fatalf("tạo task từ mẫu: HTTP %d", code)
	}
	if task.Title != "Kiểm tra log hằng ngày" || task.Prompt != "Đọc log và tóm tắt lỗi." || task.Status != store.StatusTodo || task.Assignee != store.AssigneeAgent ||
		task.Model != "haiku" || !task.AutoAccept || !task.PlanFirst || task.Priority != "high" || task.DueDate != "" || task.StartAt != nil {
		t.Fatalf("task tạo từ mẫu: %+v", task.Task)
	}
	if e.call("POST", "/api/task-templates/"+itoa(tpl.ID)+"/tasks", map[string]any{}, &again); again.ID == task.ID || again.ID == 0 {
		t.Fatalf("lần tạo thứ hai: #%d và #%d", task.ID, again.ID)
	}

	// Sửa mẫu: trường không gửi thì giữ nguyên; task đã tạo không đổi theo.
	if code := e.call("PUT", "/api/task-templates/"+itoa(tpl.ID), map[string]any{"prompt": "Đọc log, tóm tắt lỗi và đề xuất cách sửa."}, &tpl); code != http.StatusOK ||
		tpl.Name != "Kiểm tra log" || tpl.Title != "Kiểm tra log hằng ngày" || !strings.Contains(tpl.Prompt, "đề xuất") || tpl.ProviderID != providerID {
		t.Fatalf("sửa mẫu: HTTP %d %+v", code, tpl)
	}
	var d detail
	if e.call("GET", "/api/tasks/"+itoa(task.ID), nil, &d); d.Task.Prompt != "Đọc log và tóm tắt lỗi." {
		t.Errorf("task cũ phải giữ nội dung cũ: %q", d.Task.Prompt)
	}
	// Đổi sang agent khác: model của agent cũ không hợp nữa thì lấy theo yêu cầu gửi lên.
	if code := e.call("PUT", "/api/task-templates/"+itoa(mine.ID), map[string]any{"name": "Hỏi hub", "assignee": "agent", "providerId": hub.ID, "projectId": projectID, "model": "m1"}, &mine); code != http.StatusOK ||
		mine.Name != "Hỏi hub" || mine.ProviderID != hub.ID || mine.Model != "m1" || mine.Problem != "" {
		t.Fatalf("đổi người nhận của mẫu: HTTP %d %+v", code, mine)
	}

	// Thứ mẫu trỏ tới bị xóa: mẫu vẫn còn nhưng báo lý do, và không tạo được task cho tới khi sửa.
	if code := e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa provider: HTTP %d", code)
	}
	e.call("GET", "/api/task-templates", nil, &list)
	if i := slices.IndexFunc(list.Templates, func(v templateView) bool { return v.ID == mine.ID }); i < 0 || !strings.Contains(list.Templates[i].Problem, "provider") {
		t.Fatalf("mẫu trỏ tới provider đã xóa: %+v", list.Templates)
	}
	before := e.taskCount()
	if code := e.call("POST", "/api/task-templates/"+itoa(mine.ID)+"/tasks", map[string]any{}, &bad); code != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Hỏi hub") || !strings.Contains(bad.Error, "sửa mẫu") || e.taskCount() != before {
		t.Fatalf("tạo task từ mẫu hỏng: HTTP %d %q", code, bad.Error)
	}

	// Xóa mẫu không đụng tới task đã tạo từ nó.
	if code := e.call("DELETE", "/api/task-templates/"+itoa(tpl.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa mẫu: HTTP %d", code)
	}
	if code := e.call("POST", "/api/task-templates/"+itoa(tpl.ID)+"/tasks", map[string]any{}, nil); code != http.StatusNotFound {
		t.Errorf("tạo task từ mẫu đã xóa: HTTP %d", code)
	}
	if code := e.call("GET", "/api/tasks/"+itoa(task.ID), nil, &d); code != http.StatusOK {
		t.Errorf("task tạo từ mẫu đã xóa: HTTP %d", code)
	}
}
