package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"workbench/internal/skills"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// raw gửi request, kiểm tra mã HTTP, giải mã vào out (nếu có) và trả về nguyên văn phản hồi để soi giá trị bí mật.
func (e *env) raw(method, path string, body any, want int, out any) string {
	e.t.Helper()
	var msg json.RawMessage
	if code := e.call(method, path, body, &msg); code != want {
		e.t.Fatalf("%s %s: HTTP %d, muốn %d: %s", method, path, code, want, msg)
	}
	if out != nil {
		if err := json.Unmarshal(msg, out); err != nil {
			e.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return string(msg)
}

// Phase chọn lúc tạo task: task của người vào thẳng cột đã chọn; task của agent chỉ nằm chờ hoặc chạy ngay.
func TestTaskPhaseAtCreation(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	agent := func(extra map[string]any) map[string]any {
		body := map[string]any{"title": "Việc của agent", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku"}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}

	for _, phase := range []string{"todo", "doing", "review", "done"} {
		var task taskView
		if code := e.call("POST", "/api/tasks", map[string]any{"title": "Việc tay " + phase, "status": phase}, &task); code != http.StatusCreated || task.Status != phase {
			t.Fatalf("tạo task của người ở %s: HTTP %d, %+v", phase, code, task.Task)
		}
		if phase == "doing" && task.Assignee != store.AssigneeMe {
			t.Fatalf("task đang làm chưa gán phải về tay bạn: %+v", task.Task)
		}
	}
	for _, phase := range []string{"review", "done", "queued", "lạ"} {
		if code := e.call("POST", "/api/tasks", agent(map[string]any{"status": phase}), nil); code != http.StatusBadRequest {
			t.Fatalf("task của agent ở %s phải bị từ chối: HTTP %d", phase, code)
		}
	}

	var idle taskView
	e.call("POST", "/api/tasks", agent(map[string]any{"status": "todo"}), &idle)
	var running taskView
	if code := e.call("POST", "/api/tasks", agent(map[string]any{"status": "doing"}), &running); code != http.StatusCreated {
		t.Fatalf("tạo task chạy ngay: HTTP %d", code)
	}
	e.waitStatus(running.ID, store.StatusReview)
	if d := e.waitStatus(idle.ID, store.StatusTodo); len(d.Runs) != 0 {
		t.Fatalf("task ở cần làm không được chạy: %+v", d.Runs)
	}
	// Sửa một task đang nằm chờ rồi giao lại cho agent cũng không làm nó chạy.
	if code := e.call("PATCH", "/api/tasks/"+itoa(idle.ID), map[string]any{"title": "Đổi tên", "model": "sonnet"}, nil); code != http.StatusOK {
		t.Fatalf("sửa task: HTTP %d", code)
	}
	time.Sleep(150 * time.Millisecond)
	if d := e.waitStatus(idle.ID, store.StatusTodo); len(d.Runs) != 0 {
		t.Fatal("sửa task không được làm nó chạy")
	}
}

func TestStartTimeAndDependenciesOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()

	var first taskView
	start := time.Now().Add(48 * time.Hour).Truncate(time.Minute)
	code := e.call("POST", "/api/tasks", map[string]any{"title": "Bước một", "startAt": start.Format(time.RFC3339), "dueDate": "2031-05-02T17:30"}, &first)
	if code != http.StatusCreated || first.StartAt == nil || !first.StartAt.Equal(start) || first.DueDate != "2031-05-02T17:30" {
		t.Fatalf("giờ bắt đầu và hạn có giờ: HTTP %d, %+v", code, first.Task)
	}
	for name, body := range map[string]map[string]any{
		"giờ bắt đầu sai dạng": {"title": "x", "startAt": "mai 9 giờ"},
		"hạn sai dạng":         {"title": "x", "dueDate": "2031-05-02 17:30"},
		"phụ thuộc không có":   {"title": "x", "dependsOn": []int64{999}},
	} {
		if code := e.call("POST", "/api/tasks", body, nil); code != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d, muốn 400", name, code)
		}
	}
	var moved detail
	later := start.Add(3 * time.Hour)
	e.call("PATCH", "/api/tasks/"+itoa(first.ID), map[string]any{"startAt": later.Format(time.RFC3339)}, &moved)
	if moved.Task.StartAt == nil || !moved.Task.StartAt.Equal(later) {
		t.Fatalf("đổi giờ bắt đầu: %+v", moved.Task.StartAt)
	}
	var cleared detail
	e.call("PATCH", "/api/tasks/"+itoa(first.ID), map[string]any{"startAt": ""}, &cleared)
	if cleared.Task.ID != first.ID || cleared.Task.StartAt != nil {
		t.Fatalf("xóa giờ bắt đầu: %+v", cleared.Task.StartAt)
	}

	// Giờ đã qua: task của agent tự chạy ở nhịp kế tiếp, không cần ai bấm.
	var due taskView
	e.call("POST", "/api/tasks", map[string]any{
		"title": "Tới giờ", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku",
		"startAt": time.Now().Add(-time.Minute).Format(time.RFC3339),
	}, &due)
	if d := e.waitStatus(due.ID, store.StatusReview); len(d.Runs) != 1 || d.Runs[0].Cause != "start" {
		t.Fatalf("task tới giờ: %+v", d.Runs)
	}

	// Đặt và đổi "chạy sau task khác" sau khi tạo.
	var second, third taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Bước hai", "dependsOn": []int64{first.ID}}, &second)
	e.call("POST", "/api/tasks", map[string]any{"title": "Bước ba"}, &third)
	if !slices.Equal(second.BlockedBy, []int64{first.ID}) {
		t.Fatalf("task sau phải báo đang chờ task trước: %+v", second.BlockedBy)
	}
	var d detail
	if code := e.call("PATCH", "/api/tasks/"+itoa(third.ID), map[string]any{"dependsOn": []int64{second.ID}}, &d); code != http.StatusOK ||
		!slices.Equal(d.Task.DependsOn, []int64{second.ID}) || !slices.Equal(d.Task.BlockedBy, []int64{second.ID}) {
		t.Fatalf("đặt phụ thuộc: HTTP %d, %+v", code, d.Task.DependsOn)
	}
	var fail struct {
		Error string `json:"error"`
	}
	if code := e.call("PATCH", "/api/tasks/"+itoa(first.ID), map[string]any{"dependsOn": []int64{third.ID}}, &fail); code != http.StatusConflict || !strings.Contains(fail.Error, "không thể chờ ngược lại") {
		t.Fatalf("vòng phụ thuộc: HTTP %d, %q", code, fail.Error)
	}
	d = detail{}
	if code := e.call("PATCH", "/api/tasks/"+itoa(third.ID), map[string]any{"dependsOn": []int64{}}, &d); code != http.StatusOK || d.Task.ID != third.ID || len(d.Task.DependsOn) != 0 {
		t.Fatalf("bỏ phụ thuộc: HTTP %d, %+v", code, d.Task.DependsOn)
	}
}

// Duyệt plan qua HTTP: lần chạy đầu dừng ở chờ bạn, duyệt xong mới ra kết quả.
func TestPlanApprovalOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var task taskView
	e.call("POST", "/api/tasks", map[string]any{
		"title": "Có plan", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku",
		"planFirst": true, "autoAccept": true, "status": "doing",
	}, &task)
	if !task.PlanFirst || !task.AutoAccept {
		t.Fatalf("tùy chọn của task: %+v", task.Task)
	}
	d := e.waitStatus(task.ID, store.StatusWaiting)
	if d.Task.WaitingFor != store.WaitPlan {
		t.Fatalf("chờ duyệt plan: %+v", d.Task.Task)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/accept", nil, nil); code != http.StatusConflict {
		t.Fatalf("chưa duyệt plan thì không nhận kết quả được: HTTP %d", code)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/approve-plan", nil, nil); code != http.StatusOK {
		t.Fatalf("duyệt plan: HTTP %d", code)
	}
	done := e.waitStatus(task.ID, store.StatusDone) // tự nhận kết quả
	if len(done.Runs) != 2 || done.Runs[1].Cause != "plan" || !done.Task.PlanApproved {
		t.Fatalf("sau khi duyệt: %+v", done.Runs)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/approve-plan", nil, nil); code != http.StatusConflict {
		t.Fatalf("duyệt plan của task không chờ plan: HTTP %d", code)
	}

	// Task của người không giữ tùy chọn dành cho agent.
	var mine taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc tay", "planFirst": true, "autoAccept": true, "skills": []string{"x"}, "mcpIds": []int64{1}}, &mine)
	if mine.PlanFirst || mine.AutoAccept || len(mine.Skills) != 0 || len(mine.MCPIDs) != 0 {
		t.Fatalf("task của người: %+v", mine.Task)
	}
}

func TestMCPServersOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	const secret = "gia-tri-bi-mat-123"

	var m store.MCPServer
	raw := e.raw("POST", "/api/mcp-servers", map[string]any{
		"name": "oracle", "kind": "stdio", "command": " npx ", "args": []string{"-y", " pkg ", ""},
		"vars": map[string]string{"DB_TOKEN": secret, "REGION": "vn"},
	}, http.StatusCreated, &m)
	if strings.Contains(raw, secret) || m.Command != "npx" || !slices.Equal(m.Args, []string{"-y", "pkg"}) || !slices.Equal(m.VarKeys, []string{"DB_TOKEN", "REGION"}) {
		t.Fatalf("MCP server vừa tạo: %s", raw)
	}
	for name, body := range map[string]map[string]any{
		"tên có dấu cách":   {"name": "my server", "kind": "stdio", "command": "x"},
		"tên dành riêng":    {"name": "Workbench", "kind": "stdio", "command": "x"},
		"tên của chrome":    {"name": "claude-in-chrome", "kind": "stdio", "command": "x"},
		"thiếu lệnh":        {"name": "a", "kind": "stdio"},
		"url không hợp lệ":  {"name": "a", "kind": "http", "url": "ftp://x"},
		"loại lạ":           {"name": "a", "kind": "ws", "url": "http://x"},
		"tên biến có dấu =": {"name": "a", "kind": "stdio", "command": "x", "vars": map[string]string{"A=B": "1"}},
	} {
		if code := e.call("POST", "/api/mcp-servers", body, nil); code != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d, muốn 400", name, code)
		}
	}
	if code := e.call("POST", "/api/mcp-servers", map[string]any{"name": "oracle", "kind": "http", "url": "https://x/mcp"}, nil); code != http.StatusConflict {
		t.Fatalf("trùng tên: HTTP %d", code)
	}

	// Sửa: giá trị để trống nghĩa là giữ nguyên; khóa không gửi lên thì bị bỏ.
	raw = e.raw("PUT", "/api/mcp-servers/"+itoa(m.ID), map[string]any{
		"name": "oracle", "kind": "stdio", "command": "uvx", "vars": map[string]string{"DB_TOKEN": "", "MOI": "1", "KHONG_CO": ""},
	}, http.StatusOK, &m)
	if strings.Contains(raw, secret) || m.Command != "uvx" || !slices.Equal(m.VarKeys, []string{"DB_TOKEN", "MOI"}) {
		t.Fatalf("MCP server sau khi sửa: %s", raw)
	}
	stored, _ := e.st.GetMCPServer(t.Context(), m.ID)
	if stored.Vars["DB_TOKEN"] != secret || stored.Vars["MOI"] != "1" || len(stored.Vars) != 2 {
		t.Fatalf("giá trị đang lưu phải được giữ: %d khóa", len(stored.Vars))
	}
	if raw = e.raw("GET", "/api/mcp-servers", nil, http.StatusOK, nil); strings.Contains(raw, secret) || !strings.Contains(raw, `"varKeys":["DB_TOKEN","MOI"]`) {
		t.Fatalf("danh sách MCP server: %s", raw)
	}

	// Task chọn MCP server; server bị xóa thì task không còn giữ nó.
	var task taskView
	e.call("POST", "/api/tasks", map[string]any{
		"title": "Truy vấn", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku", "mcpIds": []int64{m.ID, 999},
	}, &task)
	if !slices.Equal(task.MCPIDs, []int64{m.ID}) {
		t.Fatalf("MCP server của task: %+v", task.MCPIDs)
	}
	if code := e.call("DELETE", "/api/mcp-servers/"+itoa(m.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa MCP server: HTTP %d", code)
	}
	var d detail
	if code := e.call("PATCH", "/api/tasks/"+itoa(task.ID), map[string]any{"title": "Truy vấn 2"}, &d); code != http.StatusOK || d.Task.Title != "Truy vấn 2" || len(d.Task.MCPIDs) != 0 {
		t.Fatalf("sau khi xóa server: HTTP %d, %+v", code, d.Task.MCPIDs)
	}
	if code := e.call("PUT", "/api/mcp-servers/"+itoa(m.ID), map[string]any{"name": "x", "kind": "stdio", "command": "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("sửa server đã xóa: HTTP %d", code)
	}

	// Danh sách tool cấp thêm và tool cấm trong cài đặt.
	var set store.Settings
	e.call("GET", "/api/settings", nil, &set)
	set.ClaudeExtraTools, set.ClaudeDeniedTools = " Bash(git log *) ,, mcp__x ", "WebSearch\nBash(rm *)"
	if code := e.call("PUT", "/api/settings", set, &set); code != http.StatusOK || set.ClaudeExtraTools != "Bash(git log *), mcp__x" || set.ClaudeDeniedTools != "WebSearch, Bash(rm *)" {
		t.Fatalf("danh sách tool sau khi lưu: HTTP %d, %q / %q", code, set.ClaudeExtraTools, set.ClaudeDeniedTools)
	}
}

func TestSkillsOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, repo := e.seed()
	source := t.TempDir()
	e.eng.Skills().Source = source
	testutil.Write(t, filepath.Join(source, "bao-cao", "SKILL.md"), "---\nname: bao-cao\ndescription: Viết báo cáo tuần\n---\n\nDùng mẫu ba phần.\n")
	testutil.Write(t, filepath.Join(source, "bao-cao", "mau", "tuan.md"), "# Mẫu\n")
	testutil.Write(t, filepath.Join(source, "khong-phai-skill", "README.md"), "x")

	var skill skills.Skill
	body := map[string]any{"name": "viet-api", "description": "  Cách viết\n API  ", "body": "Bước 1.\n"}
	if code := e.call("POST", "/api/skills", body, &skill); code != http.StatusCreated || skill.Description != "Cách viết API" {
		t.Fatalf("tạo skill: HTTP %d, %+v", code, skill)
	}
	for name, bad := range map[string]map[string]any{
		"trùng tên":      body,
		"tên có hoa":     {"name": "Viet", "description": "x", "body": "y"},
		"tên đi lạc":     {"name": "../x", "description": "x", "body": "y"},
		"thiếu mô tả":    {"name": "a", "description": " ", "body": "y"},
		"thiếu nội dung": {"name": "a", "description": "x", "body": " \n"},
	} {
		if code := e.call("POST", "/api/skills", bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d, muốn 400", name, code)
		}
	}
	if code := e.call("PUT", "/api/skills/viet-api", map[string]any{"description": "Mô tả mới", "body": "Bước 1 mới.\n"}, &skill); code != http.StatusOK || skill.Description != "Mô tả mới" {
		t.Fatalf("sửa skill: HTTP %d, %+v", code, skill)
	}
	if code := e.call("GET", "/api/skills/viet-api", nil, &skill); code != http.StatusOK || !strings.Contains(skill.Body, "Bước 1 mới.") {
		t.Fatalf("đọc skill: HTTP %d, %+v", code, skill)
	}
	if code := e.call("PUT", "/api/skills/chua-co", map[string]any{"description": "x", "body": "y"}, nil); code != http.StatusNotFound {
		t.Fatalf("sửa skill chưa có: HTTP %d", code)
	}

	// Nhập từ thư mục skill của Claude Code: là bản sao, kèm file đi theo.
	var imports struct {
		Skills []skills.Skill `json:"skills"`
		Source string         `json:"source"`
	}
	e.call("GET", "/api/skill-imports", nil, &imports)
	if imports.Source != source || len(imports.Skills) != 1 || imports.Skills[0].Name != "bao-cao" || imports.Skills[0].Imported {
		t.Fatalf("skill có thể nhập: %+v", imports)
	}
	if code := e.call("POST", "/api/skill-imports", map[string]any{"names": []string{}}, nil); code != http.StatusBadRequest {
		t.Fatalf("nhập mà không chọn gì: HTTP %d", code)
	}
	if code := e.call("POST", "/api/skill-imports", map[string]any{"names": []string{"bao-cao"}}, nil); code != http.StatusOK {
		t.Fatalf("nhập skill: HTTP %d", code)
	}
	var list struct {
		Skills []skills.Skill `json:"skills"`
	}
	e.call("GET", "/api/skills", nil, &list)
	if len(list.Skills) != 2 || list.Skills[0].Name != "bao-cao" || !slices.Equal(list.Skills[0].Files, []string{"mau/tuan.md"}) {
		t.Fatalf("thư viện skill sau khi nhập: %+v", list.Skills)
	}
	e.call("GET", "/api/skill-imports", nil, &imports)
	if !imports.Skills[0].Imported {
		t.Fatal("skill đã nhập phải được đánh dấu")
	}

	// Task dùng skill; skill bị xóa khỏi thư viện thì task không còn giữ nó.
	var task taskView
	e.call("POST", "/api/tasks", map[string]any{
		"title": "Viết báo cáo", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku",
		"skills": []string{"bao-cao", "viet-api", "khong-co"}, "skillsRequired": true, "status": "doing",
	}, &task)
	if !slices.Equal(task.Skills, []string{"bao-cao", "viet-api"}) || !task.SkillsMust {
		t.Fatalf("skill của task: %+v", task.Task)
	}
	d := e.waitStatus(task.ID, store.StatusReview)
	if d.Task.Worktree != "" || testutil.Exists(filepath.Join(repo, ".claude")) {
		t.Fatal("skill phải được gỡ khỏi thư mục dự án sau lần chạy")
	}
	if code := e.call("DELETE", "/api/skills/bao-cao", nil, nil); code != http.StatusOK {
		t.Fatalf("xóa skill: HTTP %d", code)
	}
	if code := e.call("DELETE", "/api/skills/bao-cao", nil, nil); code != http.StatusNotFound {
		t.Fatalf("xóa skill đã xóa: HTTP %d", code)
	}
	if _, err := os.Stat(filepath.Join(source, "bao-cao", "SKILL.md")); err != nil {
		t.Fatal("xóa skill trong thư viện không được đụng tới bản gốc của Claude Code")
	}
}

func TestOpenFolderOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, repo := e.seed()
	var opened []string
	e.eng.SetOpener(func(path string) error {
		opened = append(opened, path)
		return nil
	})
	var out struct {
		Path string `json:"path"`
	}
	if code := e.call("POST", "/api/projects/"+itoa(projectID)+"/open", nil, &out); code != http.StatusOK || !sameDir(out.Path, repo) {
		t.Fatalf("mở project: HTTP %d, %q", code, out.Path)
	}
	var task taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku"}, &task)
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/open", map[string]any{"worktree": true}, nil); code != http.StatusConflict {
		t.Fatalf("mở worktree khi chưa chạy: HTTP %d", code)
	}
	// Agent làm ngay trong thư mục dự án: chạy xong task vẫn không có worktree riêng, thư mục của task là thư mục dự án.
	e.call("POST", "/api/tasks/"+itoa(task.ID)+"/run", nil, nil)
	e.waitStatus(task.ID, store.StatusReview)
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/open", map[string]any{"worktree": true}, nil); code != http.StatusConflict {
		t.Fatalf("mở worktree của task chạy trong thư mục dự án: HTTP %d", code)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/open", map[string]any{"worktree": false}, &out); code != http.StatusOK || !sameDir(out.Path, repo) {
		t.Fatalf("mở thư mục của task: HTTP %d, %q", code, out.Path)
	}
	if code := e.call("POST", "/api/projects/999/open", nil, nil); code != http.StatusNotFound {
		t.Fatalf("mở project không có: HTTP %d", code)
	}
	if len(opened) != 2 || !sameDir(opened[0], repo) || !sameDir(opened[1], repo) {
		t.Fatalf("các thư mục đã mở: %v", opened)
	}

	// Mở bằng VS Code: có VS Code thì mở đúng thư mục của project, không có thì báo rõ.
	var inCode []string
	e.eng.SetVSCodeOpener(func(path string) error {
		inCode = append(inCode, path)
		return nil
	})
	out.Path = ""
	if code := e.call("POST", "/api/projects/"+itoa(projectID)+"/open-vscode", nil, &out); code != http.StatusOK || !sameDir(out.Path, repo) {
		t.Fatalf("mở project bằng VS Code: HTTP %d, %q", code, out.Path)
	}
	if len(inCode) != 1 || !sameDir(inCode[0], repo) || len(opened) != 2 {
		t.Fatalf("VS Code đã mở %v, trình quản lý file đã mở %v", inCode, opened)
	}
	if code := e.call("POST", "/api/projects/999/open-vscode", nil, nil); code != http.StatusNotFound {
		t.Fatalf("mở project không có bằng VS Code: HTTP %d", code)
	}

	// Mở phiên Claude Code của task: task chưa có phiên thì từ chối kèm lý do; có phiên thì mở một cửa sổ lệnh ở thư
	// mục của project chạy claude --resume, và task báo claudeSession để giao diện biết mà hiện nút.
	var terminals []string
	e.eng.SetTerminalOpener(func(dir, program string, args ...string) error {
		terminals = append(terminals, dir+" | "+strings.Join(args, " "))
		return nil
	})
	var bad struct{ Error string }
	var fresh taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc chưa chạy", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku"}, &fresh)
	if code := e.call("POST", "/api/tasks/"+itoa(fresh.ID)+"/open-session", nil, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "chưa có phiên làm việc nào") || fresh.ClaudeSession {
		t.Fatalf("task chưa có phiên: HTTP %d %q", code, bad.Error)
	}
	if err := e.st.SetTaskSession(context.Background(), task.ID, "abc-123", ""); err != nil {
		t.Fatal(err)
	}
	var d detail
	if code := e.call("GET", "/api/tasks/"+itoa(task.ID), nil, &d); code != http.StatusOK || !d.Task.ClaudeSession {
		t.Fatalf("task có phiên Claude Code phải báo claudeSession: HTTP %d %t", code, d.Task.ClaudeSession)
	}
	out.Path = ""
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/open-session", nil, &out); code != http.StatusOK || !sameDir(out.Path, repo) {
		t.Fatalf("mở phiên của task: HTTP %d, %q", code, out.Path)
	}
	if len(terminals) != 1 || !strings.HasSuffix(terminals[0], " | --resume abc-123") || len(inCode) != 1 {
		t.Fatalf("cửa sổ lệnh đã mở %v, VS Code đã mở %v", terminals, inCode)
	}
	if code := e.call("POST", "/api/chats/999/open-session", nil, nil); code != http.StatusNotFound {
		t.Fatalf("mở phiên chat không có: HTTP %d", code)
	}
}

// sameDir so hai đường dẫn theo thư mục thật trên đĩa: project lưu đường dẫn đã chuẩn hóa.
func sameDir(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}
