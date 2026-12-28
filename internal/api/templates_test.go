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

func TestMCPManageTemplates(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	c := e.mcp(MCPPath, "codex")
	type view struct {
		Name, Title, Prompt, Assignee, Project, Priority, Problem string
		PlanFirst, AutoAccept                                     bool
	}
	var list struct{ Templates []view }
	count := func() int {
		t.Helper()
		var all struct{ Templates []templateView }
		e.call("GET", "/api/task-templates", nil, &all)
		return len(all.Templates)
	}
	long := strings.Repeat("Đọc kỹ từng file thay đổi. ", 40) + "Kết thúc bằng danh sách lỗi."

	// Soạn mẫu: người nhận và project ghi bằng tên; kết quả trả nội dung giao việc đầy đủ; không task nào được tạo.
	var got view
	text, failed := c.tool("create_template", map[string]any{
		"name": "Review PR", "title": "Review code", "prompt": long, "assignee": "Claude Code (CLI) · haiku", "project": "repo", "priority": "high",
	}, &got)
	if failed || got.Name != "Review PR" || got.Title != "Review code" || got.Prompt != long || got.Assignee != "Claude Code (CLI) · haiku" ||
		got.Project != "repo" || got.Priority != "high" || got.Problem != "" || got.PlanFirst || got.AutoAccept {
		t.Fatalf("create_template: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_template", map[string]any{"title": "Họp tuần", "assignee": "Tôi"}, &got); failed || got.Name != "Họp tuần" || got.Assignee != "Tôi" || got.Priority != "normal" {
		t.Fatalf("mẫu không đặt tên: failed=%v %s", failed, text)
	}
	if e.taskCount() != 0 || count() != 2 {
		t.Fatalf("sau khi soạn hai mẫu: %d task, %d mẫu", e.taskCount(), count())
	}
	activity, _ := e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || !strings.Contains(activity[0].Message, "codex") || !strings.Contains(activity[0].Message, `tạo mẫu task "Họp tuần"`) {
		t.Errorf("nhật ký: %+v", activity)
	}

	// Lỗi nói rõ cách sửa và không lưu gì: trùng tên, thiếu tiêu đề, project lạ, giao agent mà thiếu project.
	for want, args := range map[string]map[string]any{
		"Đã có mẫu task tên":       {"name": "review pr", "title": "Khác"},
		"tiêu đề":                  {"name": "Rỗng"},
		`Không có project tên "x"`: {"title": "Việc", "project": "x"},
		"project":                  {"title": "Việc", "assignee": "Claude Code (CLI) · haiku"},
		"không hợp lệ":             {"title": "Việc", "priority": "gấp"},
	} {
		if text, failed = c.tool("create_template", args, nil); !failed || !strings.Contains(text, want) {
			t.Errorf("create_template %v: failed=%v %s (muốn %q)", args, failed, text, want)
		}
	}
	if count() != 2 {
		t.Fatalf("lời gọi lỗi mà vẫn lưu mẫu: %d", count())
	}

	// Xem: cả danh sách thì nội dung dài bị cắt; hỏi riêng một mẫu thì đầy đủ.
	if text, failed = c.tool("list_templates", nil, &list); failed || len(list.Templates) != 2 || !strings.Contains(text, "đã cắt bớt") {
		t.Fatalf("list_templates: %s", text)
	}
	if text, failed = c.tool("list_templates", map[string]any{"name": "REVIEW pr"}, &list); failed || len(list.Templates) != 1 || list.Templates[0].Prompt != long {
		t.Fatalf("list_templates theo tên: %s", text)
	}
	if text, failed = c.tool("list_templates", map[string]any{"name": "Không có"}, nil); !failed || !strings.Contains(text, "Không có mẫu task nào tên") {
		t.Errorf("list_templates tên lạ: %s", text)
	}

	// Sửa: chỉ trường có gửi mới đổi; đổi tên được; tùy chọn người dùng đã bật trên web được giữ nguyên.
	var made store.TaskTemplate
	e.call("POST", "/api/task-templates", map[string]any{
		"name": "Viết test", "title": "Viết test", "prompt": "Viết test cho phần vừa sửa.", "projectId": projectID, "providerId": providerID,
		"model": "haiku", "planFirst": true, "autoAccept": true,
	}, &made)
	if text, failed = c.tool("update_template", map[string]any{"template": "viết TEST", "prompt": "Viết test và chạy thử.", "priority": "low"}, &got); failed ||
		got.Name != "Viết test" || got.Prompt != "Viết test và chạy thử." || got.Priority != "low" || got.Title != "Viết test" ||
		got.Assignee != "Claude Code (CLI) · haiku" || got.Project != "repo" || !got.PlanFirst || !got.AutoAccept {
		t.Fatalf("update_template: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_template", map[string]any{"template": "Họp tuần", "name": "Họp nhóm", "title": "Họp nhóm thứ Hai"}, &got); failed ||
		got.Name != "Họp nhóm" || got.Title != "Họp nhóm thứ Hai" || got.Assignee != "Tôi" {
		t.Fatalf("đổi tên mẫu: failed=%v %s", failed, text)
	}
	activity, _ = e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || !strings.Contains(activity[0].Message, `sửa mẫu task "Họp tuần", đổi tên thành "Họp nhóm"`) {
		t.Errorf("nhật ký đổi tên: %+v", activity)
	}
	for want, args := range map[string]map[string]any{
		"Chưa gửi gì để sửa":     {"template": "Review PR"},
		"list_templates":         {"template": "Không có", "title": "x"},
		"Đã có mẫu task tên":     {"template": "Review PR", "name": "Họp nhóm"},
		"Không có skill":         {"template": "Review PR", "skills": []string{"khong-co"}},
		"Thiếu tên của mẫu task": {"title": "x"},
		"project":                {"template": "Review PR", "project": ""},
	} {
		if text, failed = c.tool("update_template", args, nil); !failed || !strings.Contains(text, want) {
			t.Errorf("update_template %v: failed=%v %s (muốn %q)", args, failed, text, want)
		}
	}
	if c.tool("list_templates", map[string]any{"name": "Review PR"}, &list); len(list.Templates) != 1 || list.Templates[0].Prompt != long || list.Templates[0].Project != "repo" {
		t.Errorf("lời gọi sửa bị lỗi mà mẫu vẫn đổi: %+v", list.Templates)
	}

	// Mẫu vừa soạn dùng được ngay để tạo task.
	var task struct {
		Task struct{ Title, Project, Priority string }
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Review PR"}, &task); failed || task.Task.Title != "Review code" || task.Task.Project != "repo" || task.Task.Priority != "high" {
		t.Fatalf("tạo task từ mẫu vừa soạn: %s", text)
	}

	// Xóa mẫu nằm ở nhóm tắt sẵn: gọi thẳng tên cũng bị từ chối.
	if slices.Contains(c.toolNames(), "delete_template") {
		t.Error("delete_template hiện ra dù nhóm Duyệt và xóa task đang tắt")
	}
	if text, failed = c.tool("delete_template", map[string]any{"template": "Họp nhóm"}, nil); !failed || !strings.Contains(text, "đang tắt") || count() != 3 {
		t.Fatalf("delete_template khi nhóm tắt: failed=%v %s", failed, text)
	}
	e.allowGroups(store.MCPGroups...)

	// Mẫu đang là bước của một chuỗi thì không xóa; mẫu khác xóa được, task đã tạo từ mẫu vẫn còn.
	var all struct{ Templates []templateView }
	e.call("GET", "/api/task-templates", nil, &all)
	ids := map[string]int64{}
	for _, v := range all.Templates {
		ids[v.Name] = v.ID
	}
	if code := e.call("POST", "/api/task-chains", map[string]any{"name": "Làm rồi review", "steps": []int64{ids["Viết test"], ids["Review PR"]}}, nil); code != http.StatusCreated {
		t.Fatalf("tạo chuỗi: HTTP %d", code)
	}
	if text, failed = c.tool("delete_template", map[string]any{"template": "Review PR"}, nil); !failed || !strings.Contains(text, `"Làm rồi review"`) || count() != 3 {
		t.Fatalf("xóa mẫu đang nằm trong chuỗi: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("delete_template", map[string]any{"template": "Không có"}, nil); !failed || !strings.Contains(text, "list_templates") {
		t.Errorf("xóa mẫu không có: %s", text)
	}
	if text, failed = c.tool("delete_template", map[string]any{"template": "họp NHÓM"}, nil); failed || !strings.Contains(text, `"deleted":"Họp nhóm"`) || count() != 2 || e.taskCount() != 1 {
		t.Fatalf("delete_template: failed=%v %s", failed, text)
	}
	activity, _ = e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || !strings.Contains(activity[0].Message, "codex") || !strings.Contains(activity[0].Message, `xóa mẫu task "Họp nhóm"`) {
		t.Errorf("nhật ký xóa: %+v", activity)
	}
}
