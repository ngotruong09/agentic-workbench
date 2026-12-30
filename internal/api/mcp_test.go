package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// mcpClient là một agent ngoài nối vào MCP server của workbench qua HTTP.
type mcpClient struct {
	e       *env
	path    string
	session string
	nextID  int
}

type mcpReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// post gửi một tin JSON-RPC thô và trả về mã HTTP, header và body.
func (c *mcpClient) post(body string) (int, http.Header, []byte) {
	c.e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, c.e.srv.URL+c.path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (c *mcpClient) request(method string, params any) mcpReply {
	c.e.t.Helper()
	c.nextID++
	code, header, raw := c.post(string(mustJSON(map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method, "params": params})))
	if code != http.StatusOK {
		c.e.t.Fatalf("%s: HTTP %d %s", method, code, raw)
	}
	if sid := header.Get("Mcp-Session-Id"); sid != "" {
		c.session = sid
	}
	var reply mcpReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		c.e.t.Fatalf("%s: phản hồi không phải JSON: %s", method, raw)
	}
	return reply
}

// connect bắt tay như một client MCP thật: initialize rồi báo initialized.
func (e *env) mcp(path, client string) *mcpClient {
	e.t.Helper()
	c := &mcpClient{e: e, path: path}
	init := c.request("initialize", map[string]any{
		"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": client, "version": "1"},
	})
	var info struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools *struct{} `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	json.Unmarshal(init.Result, &info)
	if info.ProtocolVersion != "2025-03-26" || info.Capabilities.Tools == nil || info.ServerInfo.Name != "workbench" || info.Instructions == "" || c.session == "" {
		e.t.Fatalf("initialize: %s (session %q)", init.Result, c.session)
	}
	if code, _, raw := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted || len(raw) != 0 {
		e.t.Fatalf("thông báo initialized: HTTP %d %q", code, raw)
	}
	return c
}

// tool gọi một tool; trả về chữ của kết quả và cờ lỗi. out khác nil thì kết quả được giải mã vào đó.
func (c *mcpClient) tool(name string, args map[string]any, out any) (string, bool) {
	c.e.t.Helper()
	reply := c.request("tools/call", map[string]any{"name": name, "arguments": args})
	if reply.Error != nil {
		c.e.t.Fatalf("%s: lỗi giao thức %d %s", name, reply.Error.Code, reply.Error.Message)
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(reply.Result, &res); err != nil || len(res.Content) != 1 || res.Content[0].Type != "text" {
		c.e.t.Fatalf("%s: kết quả sai dạng: %s", name, reply.Result)
	}
	if out != nil && !res.IsError {
		if err := json.Unmarshal([]byte(res.Content[0].Text), out); err != nil {
			c.e.t.Fatalf("%s: kết quả không phải JSON: %s", name, res.Content[0].Text)
		}
	}
	return res.Content[0].Text, res.IsError
}

type mcpTaskOut struct {
	Task struct {
		ID       int64    `json:"id"`
		Title    string   `json:"title"`
		Status   string   `json:"status"`
		Assignee string   `json:"assignee"`
		Project  string   `json:"project"`
		Priority string   `json:"priority"`
		DueDate  string   `json:"dueDate"`
		StartAt  string   `json:"startAt"`
		Skills   []string `json:"skills"`
	} `json:"task"`
	Prompt   string `json:"prompt"`
	Comments []struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	} `json:"comments"`
	Runs []struct {
		Status string `json:"status"`
	} `json:"runs"`
}

func TestMCPProtocol(t *testing.T) {
	e := newEnv(t)
	c := e.mcp(MCPPath, "codex-test")

	if reply := c.request("ping", nil); reply.Error != nil || string(reply.Result) != "{}" {
		t.Errorf("ping: %+v", reply)
	}
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			InputSchema struct {
				Type       string         `json:"type"`
				Properties map[string]any `json:"properties"`
				Required   []string       `json:"required"`
			} `json:"inputSchema"`
			Annotations struct {
				ReadOnly bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	json.Unmarshal(c.request("tools/list", nil).Result, &list)
	writes := map[string]bool{"create_task": true, "update_task": true, "run_task": true, "stop_task": true, "create_task_from_template": true, "create_tasks_from_chain": true, "create_template": true, "update_template": true,
		"create_crew": true, "update_crew": true, "create_skill": true, "update_skill": true, "create_schedule": true, "create_project": true}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
		if tool.Description == "" || tool.InputSchema.Type != "object" || tool.InputSchema.Properties == nil || tool.InputSchema.Required == nil {
			t.Errorf("tool %s thiếu mô tả hoặc schema: %+v", tool.Name, tool)
		}
		if tool.Annotations.ReadOnly == writes[tool.Name] {
			t.Errorf("tool %s: readOnlyHint = %v", tool.Name, tool.Annotations.ReadOnly)
		}
	}
	for _, want := range []string{"overview", "list_projects", "list_assignees", "list_skills", "list_schedules", "list_tasks", "get_task",
		"get_usage", "list_activity", "get_logs", "create_task", "update_task", "run_task", "stop_task", "list_templates", "create_task_from_template"} {
		if !names[want] {
			t.Errorf("thiếu tool %s", want)
		}
	}
	// 16 tool xem và quản lý task (kể cả get_logs và hai tool của mẫu task), cộng tool của các nhóm bật sẵn khác (xem
	// TestMCPGroupsHideAndBlockTools).
	if len(list.Tools) != 30 {
		t.Errorf("có %d tool, muốn 26", len(list.Tools))
	}

	if reply := c.request("resources/list", nil); reply.Error == nil || reply.Error.Code != rpcMethodNotFound {
		t.Errorf("method lạ: %+v", reply)
	}
	if reply := c.request("tools/call", map[string]any{"name": "xoa_het"}); reply.Error == nil || reply.Error.Code != rpcInvalidParams {
		t.Errorf("tool lạ: %+v", reply)
	}
	var reply mcpReply
	_, _, raw := c.post(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	if json.Unmarshal(raw, &reply); reply.Error == nil || reply.Error.Code != rpcInvalidRequest {
		t.Errorf("gửi theo lô: %s", raw)
	}
	_, _, raw = c.post(`{không phải json`)
	if json.Unmarshal(raw, &reply); reply.Error == nil || reply.Error.Code != rpcParseError {
		t.Errorf("JSON hỏng: %s", raw)
	}

	// Không có luồng SSE: GET bị từ chối rõ ràng chứ không rơi xuống trang giao diện.
	resp, err := http.Get(e.srv.URL + MCPPath)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != http.MethodPost {
		t.Errorf("GET /mcp: HTTP %d, Allow %q", resp.StatusCode, resp.Header.Get("Allow"))
	}
	// Request từ một trang web khác bị chặn như mọi API khác.
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+MCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("origin lạ: HTTP %d", resp.StatusCode)
	}

	var info struct {
		URL     string   `json:"url"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Tools   []string `json:"tools"`
	}
	if code := e.call("GET", "/api/mcp-info", nil, &info); code != http.StatusOK || info.URL != e.srv.URL+MCPPath || info.Command == "" ||
		len(info.Args) != 3 || info.Args[0] != "mcp" || info.Args[1] != "-addr" || len(info.Tools) != 30 {
		t.Errorf("mcp-info: HTTP %d %+v", code, info)
	}
}

func TestMCPToolsReadAndManageTasks(t *testing.T) {
	e := newEnv(t)
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "bi-mat", "models": []string{"m1"}}, &hub)
	e.call("POST", "/api/crews", crewBody("Dev-UAT", hub.ID), nil)
	e.call("POST", "/api/skills", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil)
	e.call("POST", "/api/schedules", map[string]any{"name": "Dọn log", "cron": "0 3 * * *", "prompt": "dọn log", "projectId": projectID, "providerId": claudeID, "enabled": true}, nil)
	var old detail
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc cũ của tôi", "assignee": "me"}, &old.Task)

	c := e.mcp(MCPPath, "codex-test")

	// Câu hỏi của người dùng: “workbench có project X không” trả lời được từ list_projects.
	var projects struct {
		Projects []struct {
			Name     string `json:"name"`
			RepoPath string `json:"repoPath"`
		} `json:"projects"`
	}
	if _, failed := c.tool("list_projects", nil, &projects); failed || len(projects.Projects) != 1 || projects.Projects[0].Name != "repo" || projects.Projects[0].RepoPath == "" {
		t.Fatalf("list_projects: %+v", projects)
	}
	var over struct {
		Tasks struct {
			Total    int            `json:"total"`
			ByStatus map[string]int `json:"byStatus"`
		} `json:"tasks"`
		Projects  []string `json:"projects"`
		Assignees []string `json:"assignees"`
		Skills    []string `json:"skills"`
		Schedules int      `json:"schedules"`
		Now       string   `json:"now"`
	}
	text, failed := c.tool("overview", nil, &over)
	if failed || over.Tasks.Total != 1 || over.Tasks.ByStatus["todo"] != 1 || len(over.Projects) != 1 || over.Schedules != 1 || over.Now == "" ||
		strings.Join(over.Skills, ",") != "viet-api" || strings.Join(over.Assignees, "|") != "Tôi|Claude Code (CLI) · sonnet|Claude Code (CLI) · haiku|Claude Code (CLI) · opus|Claude Code (CLI) · fable|hub · m1|Cụm Dev-UAT" {
		t.Errorf("overview: %s", text)
	}
	if text, failed = c.tool("list_assignees", nil, nil); failed || !strings.Contains(text, `"assignee":"Cụm Dev-UAT"`) || !strings.Contains(text, `"assignee":"hub · m1"`) || strings.Contains(text, "bi-mat") {
		t.Errorf("list_assignees: %s", text)
	}
	if text, failed = c.tool("list_skills", nil, nil); failed || !strings.Contains(text, "Cách viết API") {
		t.Errorf("list_skills: %s", text)
	}
	if text, failed = c.tool("list_schedules", nil, nil); failed || !strings.Contains(text, `"name":"Dọn log"`) || !strings.Contains(text, `"assignee":"Claude Code (CLI) · sonnet"`) {
		t.Errorf("list_schedules: %s", text)
	}

	// Tạo task bằng tên: sai tên thì báo lỗi bằng chữ và không tạo gì.
	if text, failed = c.tool("create_task", map[string]any{"title": "Viết API", "assignee": "hub · m9", "project": "khong-co"}, nil); !failed ||
		!strings.Contains(text, `không có model "m9"`) || !strings.Contains(text, `Không có project tên "khong-co"`) {
		t.Errorf("tạo task sai tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_task", map[string]any{"title": "Viết API", "assignee": "Tôi", "run": true}, nil); !failed || !strings.Contains(text, "run chỉ dùng") {
		t.Errorf("run với task của người: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_task", map[string]any{"prompt": "thiếu tiêu đề"}, nil); !failed || !strings.Contains(text, "Thiếu tiêu đề") {
		t.Errorf("thiếu tiêu đề: failed=%v %s", failed, text)
	}
	if n := e.taskCount(); n != 1 {
		t.Fatalf("lời gọi lỗi mà vẫn tạo task: có %d task", n)
	}
	var made mcpTaskOut
	text, failed = c.tool("create_task", map[string]any{
		"title": "Viết API đăng nhập", "prompt": "Thêm POST /login.", "assignee": "claude code (cli) · HAIKU", "project": "REPO",
		"priority": "high", "dueDate": "2031-03-05", "startAt": "2031-03-01T08:30:00+07:00", "skills": []string{"viet-api"},
	}, &made)
	if failed || made.Task.Status != store.StatusTodo || made.Task.Assignee != "Claude Code (CLI) · haiku" || made.Task.Project != "repo" ||
		made.Task.Priority != "high" || made.Task.DueDate != "2031-03-05" || made.Task.StartAt == "" || made.Prompt != "Thêm POST /login." ||
		strings.Join(made.Task.Skills, ",") != "viet-api" {
		t.Fatalf("create_task: failed=%v %s", failed, text)
	}
	id := made.Task.ID

	// Sửa: chỉ trường gửi lên thay đổi; chuỗi rỗng là bỏ giá trị.
	var edited mcpTaskOut
	text, failed = c.tool("update_task", map[string]any{"id": id, "priority": "low", "dueDate": "2031-04-01 17:00", "startAt": ""}, &edited)
	if failed || edited.Task.Priority != "low" || edited.Task.DueDate != "2031-04-01 17:00" || edited.Task.StartAt != "" ||
		edited.Task.Title != "Viết API đăng nhập" || edited.Task.Assignee != "Claude Code (CLI) · haiku" || edited.Prompt != "Thêm POST /login." {
		t.Fatalf("update_task: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_task", map[string]any{"id": id, "assignee": "Cụm Không Có", "startAt": "2001-01-01 08:00"}, nil); !failed ||
		!strings.Contains(text, "Không có cụm agent") || !strings.Contains(text, "đã qua") {
		t.Errorf("sửa sai: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_task", map[string]any{"id": 9999, "title": "x"}, nil); !failed || !strings.Contains(text, "Không tìm thấy") {
		t.Errorf("sửa task không có: failed=%v %s", failed, text)
	}

	// Tìm task theo bộ lọc.
	var found struct {
		Tasks []struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"tasks"`
		Total int `json:"total"`
	}
	if _, failed = c.tool("list_tasks", map[string]any{"status": []string{"todo", "done"}, "project": "repo", "assignedTo": "agent"}, &found); failed || found.Total != 1 || found.Tasks[0].ID != id {
		t.Errorf("list_tasks theo project và người nhận: %+v", found)
	}
	if _, failed = c.tool("list_tasks", map[string]any{"q": "việc cũ"}, &found); failed || found.Total != 1 || found.Tasks[0].ID != old.Task.ID {
		t.Errorf("list_tasks theo từ khóa: %+v", found)
	}
	if text, failed = c.tool("list_tasks", map[string]any{"project": "khong-co"}, nil); !failed || !strings.Contains(text, "list_projects") {
		t.Errorf("list_tasks project lạ: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("list_tasks", map[string]any{"status": "bay"}, nil); !failed {
		t.Errorf("list_tasks trạng thái lạ: %s", text)
	}

	// Dừng một task không chạy: báo lỗi, không hủy task.
	if text, failed = c.tool("stop_task", map[string]any{"id": id}, nil); !failed || !strings.Contains(text, "không có gì để dừng") {
		t.Errorf("stop_task task chưa chạy: failed=%v %s", failed, text)
	}
	// Cho chạy: agent (giả) làm xong, task sang chờ duyệt; get_task thấy lần chạy và câu trả lời.
	var ran mcpTaskOut
	if text, failed = c.tool("run_task", map[string]any{"id": id}, &ran); failed || (ran.Task.Status != store.StatusQueued && ran.Task.Status != store.StatusRunning && ran.Task.Status != store.StatusReview) {
		t.Fatalf("run_task: failed=%v %s", failed, text)
	}
	e.waitStatus(id, store.StatusReview)
	var got mcpTaskOut
	if text, failed = c.tool("get_task", map[string]any{"id": "#" + itoa(id)}, &got); failed || got.Task.Status != store.StatusReview || len(got.Runs) != 1 ||
		len(got.Comments) == 0 || got.Comments[len(got.Comments)-1].Body != "Xong." {
		t.Errorf("get_task: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("run_task", map[string]any{"id": old.Task.ID}, nil); !failed || !strings.Contains(text, "chưa được giao cho agent") {
		t.Errorf("run_task task của người: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_usage", map[string]any{"days": 7}, nil); failed || !strings.Contains(text, `"days":7`) || !strings.Contains(text, `"byTask"`) {
		t.Errorf("get_usage: %s", text)
	}

	// Phiên chat của workbench tự khai qua ?from=chat-<id>; tạo và chạy luôn.
	chat := e.mcp(MCPPath+"?from=chat-5", "claude-code")
	var fromChat mcpTaskOut
	if text, failed = chat.tool("create_task", map[string]any{"title": "Việc từ chat", "assignee": "Claude Code (CLI)", "project": "repo", "run": true}, &fromChat); failed {
		t.Fatalf("create_task từ chat: %s", text)
	}
	e.waitStatus(fromChat.Task.ID, store.StatusReview)

	// Nhật ký ghi ai đã làm gì.
	var log struct {
		Activity []struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
			TaskID  int64  `json:"taskId"`
		} `json:"activity"`
	}
	if _, failed = c.tool("list_activity", map[string]any{"limit": 100}, &log); failed {
		t.Fatal("list_activity lỗi")
	}
	seen := map[string]bool{}
	for _, a := range log.Activity {
		seen[a.Kind+"|"+a.Message] = true
	}
	for _, want := range []string{
		"mcp.create_task|Agent ngoài (codex-test) tạo task #" + itoa(id) + ".",
		"mcp.update_task|Agent ngoài (codex-test) sửa task #" + itoa(id) + ".",
		"mcp.run_task|Agent ngoài (codex-test) cho chạy task #" + itoa(id) + ".",
		"mcp.create_task|Agent của phiên chat #5 tạo task #" + itoa(fromChat.Task.ID) + ".",
	} {
		if !seen[want] {
			t.Errorf("nhật ký thiếu dòng %q", want)
		}
	}
	for line := range seen {
		if strings.HasPrefix(line, "mcp.stop_task") {
			t.Errorf("lời gọi stop_task lỗi mà vẫn ghi nhật ký: %s", line)
		}
	}
}

// Dừng một task đang chạy qua MCP.
func TestMCPStopsRunningTask(t *testing.T) {
	started := make(chan struct{}, 1)
	slow := &chatRunner{reply: func(_ int, ctx context.Context, _ runner.Request, _ runner.Sink) (runner.Result, error) {
		started <- struct{}{}
		<-ctx.Done()
		return runner.Result{}, context.Cause(ctx)
	}}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: slow, store.KindCrew: fakeRunner{}})
	e.seed()
	c := e.mcp(MCPPath, "codex-test")
	var made mcpTaskOut
	if text, failed := c.tool("create_task", map[string]any{"title": "Việc dài", "assignee": "Claude Code (CLI)", "project": "repo", "run": true}, &made); failed {
		t.Fatalf("create_task: %s", text)
	}
	<-started
	e.waitStatus(made.Task.ID, store.StatusRunning)
	if text, failed := c.tool("update_task", map[string]any{"id": made.Task.ID, "title": "đổi tên"}, nil); !failed || !strings.Contains(text, "đang chạy") {
		t.Errorf("sửa task đang chạy: failed=%v %s", failed, text)
	}
	if text, failed := c.tool("stop_task", map[string]any{"id": made.Task.ID}, nil); failed {
		t.Fatalf("stop_task: %s", text)
	}
	// Dừng agent đưa task về chờ duyệt, không phải đã hủy.
	e.waitStatus(made.Task.ID, store.StatusReview)
}

// Cầu nối stdio chuyển từng dòng JSON-RPC tới MCP server và giữ id phiên giữa các lần gọi.
func TestMCPBridge(t *testing.T) {
	e := newEnv(t)
	e.seed()
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"stdio-test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		``,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_task","arguments":{"title":"Qua cầu nối"}}}`,
		`{"jsonrpc":"2.0","id":"ba","method":"tools/call","params":{"name":"list_projects","arguments":{}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := MCPBridge(context.Background(), strings.NewReader(in), &out, e.srv.URL+MCPPath); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("muốn 3 phản hồi (thông báo không có phản hồi), nhận %d:\n%s", len(lines), out.String())
	}
	var replies [3]mcpReply
	for i, line := range lines {
		if err := json.Unmarshal([]byte(line), &replies[i]); err != nil || replies[i].Error != nil {
			t.Fatalf("dòng %d: %s", i+1, line)
		}
	}
	if string(replies[0].ID) != "1" || !strings.Contains(string(replies[0].Result), `"protocolVersion":"2024-11-05"`) ||
		string(replies[1].ID) != "2" || string(replies[2].ID) != `"ba"` || !strings.Contains(string(replies[2].Result), `\"name\":\"repo\"`) {
		t.Errorf("phản hồi qua cầu nối:\n%s", out.String())
	}
	// Id phiên của initialize được gửi kèm lời gọi sau, nên nhật ký biết tên client.
	activity, _ := e.st.ListActivity(context.Background(), 10)
	found := false
	for _, a := range activity {
		found = found || strings.HasPrefix(a.Message, "Agent ngoài (stdio-test) tạo task #")
	}
	if !found {
		t.Errorf("nhật ký không ghi tên client của cầu nối: %+v", activity)
	}

	// Workbench không chạy: request nhận lỗi JSON-RPC, thông báo bị bỏ qua, cầu nối không chết.
	out.Reset()
	dead := "http://127.0.0.1:1" + MCPPath
	if err := MCPBridge(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"+`{"jsonrpc":"2.0","id":7,"method":"ping"}`+"\n"), &out, dead); err != nil {
		t.Fatal(err)
	}
	var down mcpReply
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &down); err != nil || string(down.ID) != "7" || down.Error == nil || !strings.Contains(down.Error.Message, "workbench đang chạy") {
		t.Errorf("workbench không chạy: %s", out.String())
	}
}
