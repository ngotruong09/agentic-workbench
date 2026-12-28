package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"workbench/internal/store"
)

type backlogList struct {
	Items []store.BacklogItem `json:"items"`
}

// Backlog qua HTTP: ghi, sửa, đánh dấu xong, xóa; tạo task từ một hoặc nhiều mục thì ghi lại mối liên hệ.
func TestBacklogOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, _, _ := e.seed()
	var list backlogList
	var bad struct{ Error string }

	if code := e.call("GET", "/api/backlog", nil, &list); code != http.StatusOK || list.Items == nil || len(list.Items) != 0 {
		t.Fatalf("backlog trống: HTTP %d %+v", code, list)
	}
	// Nội dung trống, quá dài, project lạ đều bị từ chối.
	for name, body := range map[string]map[string]any{
		"trống":      {"content": "  \n "},
		"quá dài":    {"content": strings.Repeat("a", maxBacklogRunes+1)},
		"project lạ": {"content": "ý tưởng", "projectId": 999},
	} {
		if code := e.call("POST", "/api/backlog", body, &bad); code != http.StatusBadRequest || bad.Error == "" {
			t.Errorf("mục %s: HTTP %d %q", name, code, bad.Error)
		}
	}

	var a, b store.BacklogItem
	if code := e.call("POST", "/api/backlog", map[string]any{"content": "  Cho khách tự đổi mật khẩu\r\ndòng hai  "}, &a); code != http.StatusCreated ||
		a.Content != "Cho khách tự đổi mật khẩu\ndòng hai" || a.ProjectID != nil || a.Done || a.Tasks == nil {
		t.Fatalf("ghi mục không project: HTTP %d %+v", code, a)
	}
	if code := e.call("POST", "/api/backlog", map[string]any{"content": "Báo cáo theo quý", "projectId": projectID}, &b); code != http.StatusCreated ||
		b.ProjectID == nil || *b.ProjectID != projectID || b.ProjectName != "repo" {
		t.Fatalf("ghi mục có project: HTTP %d %+v", code, b)
	}

	// Sửa: chỉ đổi trường gửi lên; projectId 0 hoặc null là bỏ project.
	if code := e.call("PATCH", "/api/backlog/"+itoa(b.ID), map[string]any{"content": "Báo cáo theo quý và theo năm"}, &b); code != http.StatusOK ||
		b.Content != "Báo cáo theo quý và theo năm" || b.ProjectID == nil {
		t.Fatalf("sửa nội dung phải giữ project: HTTP %d %+v", code, b)
	}
	if code := e.call("PATCH", "/api/backlog/"+itoa(b.ID), map[string]any{"projectId": nil}, &b); code != http.StatusOK || b.ProjectID != nil || b.Content != "Báo cáo theo quý và theo năm" {
		t.Fatalf("bỏ project: HTTP %d %+v", code, b)
	}
	if code := e.call("PATCH", "/api/backlog/"+itoa(b.ID), map[string]any{"projectId": projectID}, &b); code != http.StatusOK || b.ProjectID == nil {
		t.Fatalf("gắn lại project: HTTP %d %+v", code, b)
	}
	if code := e.call("PATCH", "/api/backlog/"+itoa(b.ID), map[string]any{"content": " "}, &bad); code != http.StatusBadRequest {
		t.Errorf("sửa thành trống: HTTP %d", code)
	}
	if code := e.call("PATCH", "/api/backlog/999", map[string]any{"done": true}, nil); code != http.StatusNotFound {
		t.Errorf("sửa mục không có: HTTP %d", code)
	}

	// Tạo task từ backlog: số mục lạ thì không tạo gì; một task gom hai mục, một mục sinh thêm task thứ hai.
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Việc", "backlogIds": []int64{a.ID, 77}}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "77") {
		t.Fatalf("mục backlog lạ: HTTP %d %q", code, bad.Error)
	}
	if n := e.taskCount(); n != 0 {
		t.Fatalf("mục lạ mà vẫn tạo %d task", n)
	}
	var t1, t2 taskView
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Gom hai ý", "backlogIds": []int64{b.ID, a.ID, a.ID}}, &t1); code != http.StatusCreated {
		t.Fatalf("tạo task từ hai mục: HTTP %d", code)
	}
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Phần hai của ý A", "backlogIds": []int64{a.ID}, "status": "doing", "assignee": "me"}, &t2); code != http.StatusCreated {
		t.Fatalf("tạo task thứ hai: HTTP %d", code)
	}
	var d struct {
		Backlog []store.BacklogRef `json:"backlog"`
	}
	if e.call("GET", "/api/tasks/"+itoa(t1.ID), nil, &d); len(d.Backlog) != 2 || d.Backlog[0].ID != a.ID || d.Backlog[1].ID != b.ID {
		t.Fatalf("task phải ghi hai mục nguồn: %+v", d.Backlog)
	}
	e.call("GET", "/api/backlog", nil, &list)
	if len(list.Items) != 2 || list.Items[0].ID != b.ID || len(list.Items[0].Tasks) != 1 || len(list.Items[1].Tasks) != 2 ||
		list.Items[1].Tasks[1].ID != t2.ID || list.Items[1].Tasks[1].Status != store.StatusDoing || list.Items[1].Tasks[0].Title != "Gom hai ý" {
		t.Fatalf("mục phải ghi các task đã tạo, và vẫn nằm trong backlog: %+v", list.Items)
	}
	// Task tạo bình thường thì không có mục nguồn nào.
	var plain taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc thường"}, &plain)
	if e.call("GET", "/api/tasks/"+itoa(plain.ID), nil, &d); d.Backlog == nil || len(d.Backlog) != 0 {
		t.Fatalf("task thường: %+v", d.Backlog)
	}

	// Đánh dấu xong: mục rời danh sách đang mở, vẫn còn khi xin cả mục xong; mở lại được.
	if code := e.call("PATCH", "/api/backlog/"+itoa(a.ID), map[string]any{"done": true}, &a); code != http.StatusOK || !a.Done || a.DoneAt == nil || len(a.Tasks) != 2 {
		t.Fatalf("đánh dấu xong: HTTP %d %+v", code, a)
	}
	if e.call("GET", "/api/backlog", nil, &list); len(list.Items) != 1 || list.Items[0].ID != b.ID {
		t.Fatalf("danh sách đang mở: %+v", list.Items)
	}
	if e.call("GET", "/api/backlog?done=1", nil, &list); len(list.Items) != 2 {
		t.Fatalf("danh sách kể cả mục xong: %+v", list.Items)
	}
	if e.call("PATCH", "/api/backlog/"+itoa(a.ID), map[string]any{"done": false}, &a); a.Done {
		t.Fatalf("mở lại: %+v", a)
	}

	// Xóa mục: task đã tạo vẫn còn, chỉ mất mối liên hệ.
	if code := e.call("DELETE", "/api/backlog/"+itoa(a.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa mục: HTTP %d", code)
	}
	if code := e.call("DELETE", "/api/backlog/"+itoa(a.ID), nil, nil); code != http.StatusNotFound {
		t.Errorf("xóa mục lần hai: HTTP %d", code)
	}
	if e.call("GET", "/api/tasks/"+itoa(t1.ID), nil, &d); len(d.Backlog) != 1 || d.Backlog[0].ID != b.ID {
		t.Fatalf("task sau khi xóa mục nguồn: %+v", d.Backlog)
	}
	if n := e.taskCount(); n != 3 {
		t.Fatalf("xóa mục backlog không được xóa task: còn %d task", n)
	}
}

// Agent đọc backlog bằng list_backlog và ghi mục nguồn khi tạo task; không có tool nào sửa hay xóa mục.
func TestMCPBacklog(t *testing.T) {
	e := newEnv(t)
	projectID, _, _ := e.seed()
	var a, b, done store.BacklogItem
	e.call("POST", "/api/backlog", map[string]any{"content": "Cho khách tự đổi mật khẩu"}, &a)
	e.call("POST", "/api/backlog", map[string]any{"content": "Báo cáo theo quý", "projectId": projectID}, &b)
	e.call("POST", "/api/backlog", map[string]any{"content": "Ý đã xử lý"}, &done)
	e.call("PATCH", "/api/backlog/"+itoa(done.ID), map[string]any{"done": true}, nil)

	c := e.mcp(MCPPath, "codex-test")
	type out struct {
		Items []struct {
			ID      int64  `json:"id"`
			Content string `json:"content"`
			Project string `json:"project"`
			Done    bool   `json:"done"`
			Created string `json:"createdAt"`
			Tasks   []struct {
				ID     int64  `json:"id"`
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"tasks"`
		} `json:"items"`
		Total int `json:"total"`
		Pages int `json:"pages"`
	}
	var got out
	if text, failed := c.tool("list_backlog", nil, &got); failed || got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != b.ID || got.Items[0].Project != "repo" ||
		got.Items[1].Content != "Cho khách tự đổi mật khẩu" || got.Items[1].Project != "" || got.Items[1].Tasks == nil || got.Items[0].Created == "" {
		t.Fatalf("list_backlog: %s", text)
	}
	got = out{}
	if text, failed := c.tool("list_backlog", map[string]any{"includeDone": true, "pageSize": 2, "page": 2}, &got); failed || got.Total != 3 || got.Pages != 2 || len(got.Items) != 1 || got.Items[0].ID != a.ID {
		t.Fatalf("list_backlog kể cả mục xong, trang 2: %s", text)
	}
	got = out{}
	if text, failed := c.tool("list_backlog", map[string]any{"project": "REPO"}, &got); failed || len(got.Items) != 1 || got.Items[0].ID != b.ID {
		t.Fatalf("list_backlog theo project: %s", text)
	}
	got = out{}
	if text, failed := c.tool("list_backlog", map[string]any{"q": "MẬT  khẩu"}, &got); failed || len(got.Items) != 1 || got.Items[0].ID != a.ID {
		t.Fatalf("list_backlog theo từ khóa: %s", text)
	}
	if text, failed := c.tool("list_backlog", map[string]any{"project": "khong-co"}, nil); !failed || !strings.Contains(text, "list_projects") {
		t.Errorf("list_backlog project lạ: %s", text)
	}

	// create_task kèm backlog: mục lạ thì báo lỗi và không tạo; mục đúng thì ghi mối liên hệ, mục vẫn chưa xong.
	if text, failed := c.tool("create_task", map[string]any{"title": "Việc", "backlog": []int64{a.ID, 55}}, nil); !failed || !strings.Contains(text, "55") || !strings.Contains(text, "list_backlog") {
		t.Fatalf("create_task với mục lạ: %s", text)
	}
	if n := e.taskCount(); n != 0 {
		t.Fatalf("mục lạ mà vẫn tạo %d task", n)
	}
	var made struct {
		Task struct {
			ID int64 `json:"id"`
		} `json:"task"`
		Backlog []struct {
			ID      int64  `json:"id"`
			Content string `json:"content"`
		} `json:"backlog"`
	}
	if text, failed := c.tool("create_task", map[string]any{"title": "Gom hai ý", "backlog": []any{b.ID, "#" + itoa(a.ID)}}, &made); failed || made.Task.ID == 0 ||
		len(made.Backlog) != 2 || made.Backlog[0].ID != a.ID || made.Backlog[1].Content != "Báo cáo theo quý" {
		t.Fatalf("create_task từ hai mục: %s", text)
	}
	got = out{}
	if text, failed := c.tool("list_backlog", nil, &got); failed || len(got.Items) != 2 || len(got.Items[0].Tasks) != 1 || got.Items[0].Tasks[0].ID != made.Task.ID ||
		got.Items[0].Tasks[0].Title != "Gom hai ý" || got.Items[0].Tasks[0].Status != store.StatusTodo || got.Items[0].Done {
		t.Fatalf("list_backlog sau khi tạo task: %s", text)
	}

	// Agent chỉ đọc backlog: không có tool nào để ghi, sửa, xóa hay đánh dấu xong mục.
	for _, tool := range mcpTools {
		if strings.Contains(tool.name, "backlog") && tool.name != "list_backlog" {
			t.Errorf("không được có tool %s: agent không sửa backlog", tool.name)
		}
	}
	if i := slices.IndexFunc(mcpTools, func(t mcpTool) bool { return t.name == "list_backlog" }); i < 0 || mcpTools[i].group != store.MCPGroupView {
		t.Errorf("list_backlog phải thuộc nhóm Xem")
	}
}
