package api

import (
	"context"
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

// Agent nối qua cổng MCP xem được các mẫu và tạo task từ mẫu, theo đúng nhóm tool đang bật.
func TestMCPTaskTemplates(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	c := e.mcp(MCPPath, "codex")
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	e.call("POST", "/api/task-templates", map[string]any{
		"name": "Kiểm tra log", "title": "Kiểm tra log hằng ngày", "prompt": "Đọc log và tóm tắt lỗi.", "priority": "high",
		"projectId": projectID, "providerId": providerID, "model": "haiku",
	}, nil)
	e.call("POST", "/api/task-templates", map[string]any{"title": "Họp tuần", "assignee": "me"}, nil)
	e.call("POST", "/api/task-templates", map[string]any{"name": "Hỏi hub", "title": "Tóm tắt", "projectId": projectID, "providerId": hub.ID, "model": "m1"}, nil)
	e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil)

	// Xem mẫu: người nhận và project viết bằng tên; mẫu hỏng mang lý do.
	text, failed := c.tool("list_templates", nil, nil)
	if failed || !strings.Contains(text, `"name":"Kiểm tra log"`) || !strings.Contains(text, `"assignee":"Claude Code (CLI) · haiku"`) ||
		!strings.Contains(text, `"project":"repo"`) || !strings.Contains(text, `"assignee":"Tôi"`) || !strings.Contains(text, "Hãy chọn một provider có sẵn.") {
		t.Fatalf("list_templates: %s", text)
	}

	// Tạo task từ mẫu: tên mẫu không phân biệt hoa thường; tiêu đề và nội dung riêng thay cho của mẫu; mặc định không chạy.
	var made struct {
		Task struct {
			ID                      int64
			Title, Status, Assignee string
			Project, Priority       string
		}
		Prompt string
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "kiểm tra LOG"}, &made); failed ||
		made.Task.Title != "Kiểm tra log hằng ngày" || made.Task.Status != store.StatusTodo || made.Task.Priority != "high" || made.Task.Project != "repo" {
		t.Fatalf("create_task_from_template: %s", text)
	}
	first := made.Task.ID
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Kiểm tra log", "title": "Kiểm tra log UAT", "prompt": "Chỉ xem log của UAT."}, &made); failed ||
		made.Task.Title != "Kiểm tra log UAT" || made.Task.ID == first {
		t.Fatalf("tạo với tiêu đề riêng: %s", text)
	}
	var d detail
	if e.call("GET", "/api/tasks/"+itoa(made.Task.ID), nil, &d); d.Task.Prompt != "Chỉ xem log của UAT." || d.Task.Assignee != store.AssigneeAgent || d.Task.Model != "haiku" {
		t.Errorf("task tạo từ mẫu: %+v", d.Task)
	}
	activity, _ := e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || !strings.Contains(activity[0].Message, "codex") || !strings.Contains(activity[0].Message, "tạo task") {
		t.Errorf("nhật ký: %+v", activity)
	}

	// Lỗi nói rõ cách sửa: mẫu không có, mẫu hỏng, run với mẫu việc tự làm. Không task nào được tạo.
	before := e.taskCount()
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Không có"}, nil); !failed || !strings.Contains(text, "list_templates") {
		t.Errorf("mẫu không có: %s", text)
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Hỏi hub"}, nil); !failed || !strings.Contains(text, "chưa dùng được") {
		t.Errorf("mẫu hỏng: %s", text)
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Họp tuần", "run": true}, nil); !failed || !strings.Contains(text, "run") {
		t.Errorf("run với mẫu việc tự làm: %s", text)
	}
	if e.taskCount() != before {
		t.Errorf("lời gọi lỗi mà vẫn tạo task: %d -> %d", before, e.taskCount())
	}

	// Tắt nhóm Task thì không tạo được từ mẫu, nhưng vẫn xem được mẫu.
	e.allowGroups(store.MCPGroupView)
	if _, failed = c.tool("create_task_from_template", map[string]any{"template": "Kiểm tra log"}, nil); !failed {
		t.Error("nhóm Task tắt mà vẫn tạo được task từ mẫu")
	}
	if _, failed = c.tool("list_templates", nil, nil); failed {
		t.Error("nhóm Xem bật mà không xem được mẫu")
	}
}
