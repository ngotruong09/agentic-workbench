package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// fakeMCP là một MCP server (streamable HTTP) có ba tool, đòi đúng header xác thực.
func fakeMCP(t *testing.T, secret string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		json.Unmarshal(body, &req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "giả"}}
		if req.Method == "tools/list" {
			result = map[string]any{"tools": []map[string]any{
				{"name": "pods_list", "description": "Liệt kê pod."},
				{"name": "pods_delete", "description": "Xóa pod."},
				{"name": "logs.get", "description": "Đọc log."},
				{"name": "tên có dấu cách", "description": "Tên này không ghi được vào danh sách tool."},
			}}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Lấy danh sách tool của một MCP server, rồi chọn riêng từng tool cho task, mẫu task và phiên chat.
func TestMCPToolSelection(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindCrew: fakeRunner{}})
	projectID, providerID, _ := e.seed()
	const secret = "khoa-bi-mat-456"
	mcp := fakeMCP(t, secret)
	var bad struct{ Error string }

	var k8s, jira store.MCPServer
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "k8s", "kind": "http", "url": mcp.URL, "vars": map[string]string{"Authorization": "Bearer " + secret}}, &k8s)
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "jira", "kind": "http", "url": mcp.URL, "vars": map[string]string{"Authorization": "Bearer sai"}}, &jira)
	if k8s.Tools == nil || len(k8s.Tools) != 0 || k8s.ToolsAt != nil {
		t.Fatalf("server mới chưa có danh sách tool: %+v", k8s)
	}

	// Lấy danh sách tool: workbench tự nối tới server; tên tool không ghi được thì bỏ; token không lộ ra.
	raw := e.raw("POST", "/api/mcp-servers/"+itoa(k8s.ID)+"/tools", nil, http.StatusOK, &k8s)
	names := []string{}
	for _, tool := range k8s.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"logs.get", "pods_delete", "pods_list"}) || k8s.Tools[2].Description != "Liệt kê pod." || k8s.ToolsAt == nil || strings.Contains(raw, secret) {
		t.Fatalf("danh sách tool: %s", raw)
	}
	if activity, _ := e.st.ListActivity(t.Context(), 1); len(activity) != 1 || !strings.Contains(activity[0].Message, `"k8s": 3 tool`) {
		t.Errorf("nhật ký: %+v", activity)
	}
	// Server từ chối: báo lý do, danh sách cũ (ở đây là chưa có) giữ nguyên.
	if code := e.call("POST", "/api/mcp-servers/"+itoa(jira.ID)+"/tools", nil, &bad); code != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Chưa lấy được danh sách tool của jira") || !strings.Contains(bad.Error, "HTTP 401") {
		t.Fatalf("server từ chối: HTTP %d %q", code, bad.Error)
	}
	if code := e.call("POST", "/api/mcp-servers/999/tools", nil, nil); code != http.StatusNotFound {
		t.Fatalf("server không tồn tại: HTTP %d", code)
	}
	// Sửa tên thì danh sách còn; đổi URL thì bỏ, phải lấy lại.
	e.call("PUT", "/api/mcp-servers/"+itoa(k8s.ID), map[string]any{"name": "k8s-uat", "kind": "http", "url": mcp.URL, "vars": map[string]string{"Authorization": ""}}, &k8s)
	if len(k8s.Tools) != 3 {
		t.Fatalf("đổi tên phải giữ danh sách tool: %+v", k8s.Tools)
	}
	e.call("PUT", "/api/mcp-servers/"+itoa(k8s.ID), map[string]any{"name": "k8s", "kind": "http", "url": mcp.URL + "/v2", "vars": map[string]string{"Authorization": ""}}, &k8s)
	if len(k8s.Tools) != 0 || k8s.ToolsAt != nil {
		t.Fatalf("đổi URL phải bỏ danh sách tool: %+v", k8s.Tools)
	}
	e.call("POST", "/api/mcp-servers/"+itoa(k8s.ID)+"/tools", nil, &k8s)
	if len(k8s.Tools) != 3 {
		t.Fatalf("lấy lại danh sách tool: %+v", k8s.Tools)
	}

	// Task: phần chọn tool được dọn gọn; phần của server không tick bị bỏ.
	base := map[string]any{"title": "Xem pod", "assignee": "agent", "projectId": projectID, "providerId": providerID, "model": "haiku"}
	with := func(more map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	key, other := itoa(k8s.ID), itoa(jira.ID)
	var task taskView
	if code := e.call("POST", "/api/tasks", with(map[string]any{"mcpIds": []int64{k8s.ID},
		"mcpTools": map[string][]string{key: {"pods_list", " logs.get ", "pods_list"}, other: {"x"}, "999": {"y"}}}), &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	if !slices.Equal(task.MCPIDs, []int64{k8s.ID}) || len(task.MCPTools) != 1 || !slices.Equal(task.MCPTools[k8s.ID], []string{"logs.get", "pods_list"}) {
		t.Fatalf("tool được chọn của task: %+v %+v", task.MCPIDs, task.MCPTools)
	}
	// Không gửi phần chọn tool: mọi tool. Tick server mà không chọn tool nào: server bị bỏ. Tên tool hỏng: từ chối.
	var all, none taskView
	e.call("POST", "/api/tasks", with(map[string]any{"mcpIds": []int64{k8s.ID}}), &all)
	if !slices.Equal(all.MCPIDs, []int64{k8s.ID}) || all.MCPTools == nil || len(all.MCPTools) != 0 {
		t.Fatalf("task dùng mọi tool: %+v %+v", all.MCPIDs, all.MCPTools)
	}
	e.call("POST", "/api/tasks", with(map[string]any{"mcpIds": []int64{k8s.ID, jira.ID}, "mcpTools": map[string][]string{key: {}, other: {"issue_get"}}}), &none)
	if !slices.Equal(none.MCPIDs, []int64{jira.ID}) || len(none.MCPTools) != 1 || !slices.Equal(none.MCPTools[jira.ID], []string{"issue_get"}) {
		t.Fatalf("server không còn tool nào phải bị bỏ: %+v %+v", none.MCPIDs, none.MCPTools)
	}
	if code := e.call("POST", "/api/tasks", with(map[string]any{"mcpIds": []int64{k8s.ID}, "mcpTools": map[string][]string{key: {"a,b"}}}), &bad); code != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Tên tool") {
		t.Fatalf("tên tool hỏng: HTTP %d %q", code, bad.Error)
	}
	if code := e.call("POST", "/api/tasks", with(map[string]any{"mcpTools": map[string][]string{"không-phải-số": {"a"}}}), nil); code != http.StatusBadRequest {
		t.Fatalf("id server hỏng: HTTP %d", code)
	}

	// Sửa: không gửi phần chọn tool thì giữ; bỏ tick server thì phần chọn của nó đi theo; gửi {} là về mọi tool.
	// json.Unmarshal giữ lại các khóa đang có của map, nên mỗi lần gọi đọc kết quả vào một biến mới tinh.
	var d detail
	path := "/api/tasks/" + itoa(task.ID)
	patch := func(body map[string]any, out *detail) int {
		*out = detail{}
		return e.call("PATCH", path, body, out)
	}
	if patch(map[string]any{"title": "Xem pod lỗi"}, &d); !slices.Equal(d.Task.MCPTools[k8s.ID], []string{"logs.get", "pods_list"}) {
		t.Fatalf("sửa tiêu đề phải giữ tool đã chọn: %+v", d.Task.MCPTools)
	}
	if patch(map[string]any{"mcpIds": []int64{k8s.ID, jira.ID}}, &d); len(d.Task.MCPIDs) != 2 || len(d.Task.MCPTools) != 1 {
		t.Fatalf("thêm server: %+v %+v", d.Task.MCPIDs, d.Task.MCPTools)
	}
	if patch(map[string]any{"mcpTools": map[string][]string{}}, &d); len(d.Task.MCPIDs) != 2 || len(d.Task.MCPTools) != 0 {
		t.Fatalf("về mọi tool: %+v %+v", d.Task.MCPIDs, d.Task.MCPTools)
	}
	patch(map[string]any{"mcpTools": map[string][]string{key: {"pods_list"}, other: {"issue_get"}}}, &d)
	if patch(map[string]any{"mcpIds": []int64{jira.ID}}, &d); !slices.Equal(d.Task.MCPIDs, []int64{jira.ID}) || len(d.Task.MCPTools) != 1 || d.Task.MCPTools[jira.ID] == nil {
		t.Fatalf("bỏ tick k8s: %+v %+v", d.Task.MCPIDs, d.Task.MCPTools)
	}
	// Việc bạn tự làm không có MCP server nên cũng không có tool nào để chọn.
	if patch(map[string]any{"assignee": "me"}, &d); len(d.Task.MCPIDs) != 0 || len(d.Task.MCPTools) != 0 {
		t.Fatalf("việc tự làm: %+v %+v", d.Task.MCPIDs, d.Task.MCPTools)
	}

	// Mẫu task nhớ phần chọn tool, và task tạo từ mẫu mang theo.
	var tpl templateView
	if code := e.call("POST", "/api/task-templates", with(map[string]any{"name": "Xem pod hằng ngày", "mcpIds": []int64{k8s.ID},
		"mcpTools": map[string][]string{key: {"pods_list"}}}), &tpl); code != http.StatusCreated || !slices.Equal(tpl.MCPTools[k8s.ID], []string{"pods_list"}) {
		t.Fatalf("mẫu có chọn tool: HTTP %d %+v", code, tpl.MCPTools)
	}
	var made taskView
	if code := e.call("POST", "/api/task-templates/"+itoa(tpl.ID)+"/tasks", map[string]any{}, &made); code != http.StatusCreated ||
		!slices.Equal(made.MCPIDs, []int64{k8s.ID}) || !slices.Equal(made.MCPTools[k8s.ID], []string{"pods_list"}) {
		t.Fatalf("task tạo từ mẫu: HTTP %d %+v %+v", code, made.MCPIDs, made.MCPTools)
	}

	// Phiên chat: chọn tool lúc tạo, lượt trả lời chỉ cấp tool đã chọn và giấu các tool còn lại của server.
	var chat store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": providerID, "workbenchMcp": false, "mcpIds": []int64{k8s.ID, jira.ID},
		"mcpTools": map[string][]string{key: {"pods_list"}}}, &chat); code != http.StatusCreated || !slices.Equal(chat.MCPTools[k8s.ID], []string{"pods_list"}) || len(chat.MCPTools) != 1 {
		t.Fatalf("tạo phiên có chọn tool: HTTP %d %+v", code, chat)
	}
	chatPath := "/api/chats/" + itoa(chat.ID)
	patchChat := func(body map[string]any, out *store.Chat) int {
		*out = store.Chat{}
		return e.call("PATCH", chatPath, body, out)
	}
	send := func() runner.Request {
		t.Helper()
		if code := e.call("POST", chatPath+"/messages", map[string]any{"text": "có pod nào lỗi không"}, nil); code != http.StatusCreated {
			t.Fatalf("gửi tin nhắn: HTTP %d", code)
		}
		e.waitChat(chat.ID)
		return agent.last()
	}
	req := send()
	if len(req.MCPServers) != 2 || req.MCPServers[0].Name != "k8s" || !slices.Equal(req.MCPServers[0].Tools, []string{"pods_list"}) ||
		!slices.Equal(req.MCPServers[0].Hidden, []string{"logs.get", "pods_delete"}) {
		t.Fatalf("k8s của lượt chat: %+v", req.MCPServers)
	}
	if jiraReq := req.MCPServers[1]; jiraReq.Name != "jira" || jiraReq.Tools != nil || jiraReq.Hidden != nil {
		t.Fatalf("jira dùng mọi tool: %+v", jiraReq)
	}
	// Đổi phần chọn tool giữa chừng; đổi server mà không gửi phần chọn tool thì phần của server còn lại được giữ.
	if code := patchChat(map[string]any{"mcpTools": map[string][]string{key: {"pods_list", "logs.get"}, other: {"issue_get"}}}, &chat); code != http.StatusOK ||
		len(chat.MCPTools) != 2 || len(chat.MCPIDs) != 2 {
		t.Fatalf("đổi tool của phiên: HTTP %d %+v", code, chat)
	}
	if req = send(); !slices.Equal(req.MCPServers[0].Tools, []string{"logs.get", "pods_list"}) || !slices.Equal(req.MCPServers[0].Hidden, []string{"pods_delete"}) ||
		!slices.Equal(req.MCPServers[1].Tools, []string{"issue_get"}) || len(req.MCPServers[1].Hidden) != 0 {
		t.Fatalf("lượt sau khi đổi tool: %+v", req.MCPServers)
	}
	if code := patchChat(map[string]any{"mcpIds": []int64{k8s.ID}}, &chat); code != http.StatusOK || !slices.Equal(chat.MCPIDs, []int64{k8s.ID}) ||
		len(chat.MCPTools) != 1 || len(chat.MCPTools[k8s.ID]) != 2 {
		t.Fatalf("bỏ jira khỏi phiên: HTTP %d %+v", code, chat)
	}
	if code := patchChat(map[string]any{"title": "Xem cụm"}, &chat); code != http.StatusOK || len(chat.MCPTools) != 1 {
		t.Fatalf("đổi tên phiên phải giữ tool đã chọn: HTTP %d %+v", code, chat)
	}
	if code := patchChat(map[string]any{"mcpTools": map[string][]string{key: {}}}, &chat); code != http.StatusOK || len(chat.MCPIDs) != 0 || len(chat.MCPTools) != 0 {
		t.Fatalf("bỏ hết tool của server: HTTP %d %+v", code, chat)
	}
}
