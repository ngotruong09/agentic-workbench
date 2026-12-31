package api

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *a2aMessage     `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// rpc gửi body thô tới địa chỉ A2A của một cụm; token rỗng thì không gửi header Authorization.
func (e *env) rpc(crewID int64, token, body string) (int, rpcReply) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+A2APath+"/"+itoa(crewID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var reply rpcReply
	json.Unmarshal(raw, &reply)
	return resp.StatusCode, reply
}

func TestA2ACardAndRPCErrors(t *testing.T) {
	e := newEnv(t)
	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}
	body := crewBody("Dev-UAT", hub.ID)
	body["description"] = ""
	var crew store.Crew
	if code := e.call("POST", "/api/crews", body, &crew); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}

	// Thẻ của cụm: không có mô tả thì lấy chuỗi vai trò theo thứ tự các bước.
	var card struct {
		Name, Description, URL, PreferredTransport, ProtocolVersion string
		Capabilities                                                struct{ Streaming bool }
		Skills                                                      []struct{ ID, Name string }
	}
	for _, name := range []string{"agent-card.json", "agent.json"} {
		if code := e.call("GET", A2APath+"/"+itoa(crew.ID)+"/.well-known/"+name, nil, &card); code != 200 {
			t.Fatalf("thẻ %s: HTTP %d", name, code)
		}
	}
	if card.Name != "Dev-UAT" || card.Description != "Lập trình viên → Người review" || card.URL != e.srv.URL+A2APath+"/"+itoa(crew.ID) ||
		card.PreferredTransport != "JSONRPC" || card.ProtocolVersion == "" || card.Capabilities.Streaming || len(card.Skills) != 1 {
		t.Fatalf("thẻ của cụm: %+v", card)
	}
	if code := e.call("GET", A2APath+"/999/.well-known/agent-card.json", nil, nil); code != http.StatusNotFound {
		t.Fatalf("thẻ của cụm không tồn tại: HTTP %d", code)
	}
	var missing map[string]string
	if code := e.call("GET", "/a2a/khong-co", nil, &missing); code != http.StatusNotFound || missing["error"] == "" {
		t.Fatalf("đường dẫn A2A lạ phải trả 404 dạng JSON chứ không phải giao diện: %d %v", code, missing)
	}

	send := `{"jsonrpc":"2.0","id":"r1","method":"message/send","params":{"message":{"kind":"message","messageId":"m1","role":"user","parts":[{"kind":"text","text":"làm đi"}]}}}`
	if code, _ := e.rpc(crew.ID, "", send); code != http.StatusUnauthorized {
		t.Fatalf("không có token: HTTP %d", code)
	}
	// Chỉ cụm đang chạy một task mới có token; người ngoài không khởi động được cụm qua A2A.
	if code, _ := e.rpc(crew.ID, "token-tu-nghi", send); code != http.StatusUnauthorized {
		t.Fatalf("token lạ: HTTP %d", code)
	}
	for body, want := range map[string]int{
		`{không phải json`:                                               rpcParseError,
		`{"id":1,"method":"message/send"}`:                               rpcInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"message/stream","params":{}}`: a2aUnsupported,
		`{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{}}`:      rpcMethodNotFound,
		`{"jsonrpc":"2.0","id":1,"method":"message/send","params":[]}`:   rpcInvalidParams,
	} {
		code, reply := e.rpc(crew.ID, "token-tu-nghi", body)
		if code != 200 || reply.JSONRPC != "2.0" || reply.Error == nil || reply.Error.Code != want || reply.Result != nil {
			t.Fatalf("%s: HTTP %d %+v (cần mã %d)", body, code, reply, want)
		}
	}
}

// TestCrewsTalkOverA2AEndToEnd chạy thật: cụm nhận task (CrewAI trong crew/.venv, LLM giả) dùng client của a2a-sdk
// gọi vào server Go để giao việc cho cụm thứ hai. Bỏ qua khi máy chưa cài môi trường chạy cụm.
func TestCrewsTalkOverA2AEndToEnd(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "crew"))
	if err != nil {
		t.Fatal(err)
	}
	crewRunner := runner.Crew{Dir: dir}
	if err := crewRunner.Check(); err != nil {
		t.Skip("chưa cài môi trường chạy cụm agent: " + err.Error())
	}
	python := filepath.Join(dir, ".venv", "bin", "python")
	if runtime.GOOS == "windows" {
		python = filepath.Join(dir, ".venv", "Scripts", "python.exe")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	llmAddr := ln.Addr().String()
	ln.Close()
	_, port, _ := net.SplitHostPort(llmAddr)
	llm := exec.Command(python, "-X", "utf8", filepath.Join(dir, "tests", "fake_llm.py"), port)
	if err := llm.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		llm.Process.Kill()
		llm.Wait()
	})
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if conn, err := net.Dial("tcp", llmAddr); err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("LLM giả không khởi động")
		}
	}

	e := newEnvWith(t, crewRunner)
	projectID, _, repo := e.seed()
	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "llm giả", "baseUrl": "http://" + llmAddr + "/v1", "apiKey": "khoa-gia", "models": []string{"fake"}}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}
	var tester, dev store.Crew
	if code := e.call("POST", "/api/crews", map[string]any{
		"name": "Kiểm thử", "description": "Kiểm thử code vừa viết", "providerId": hub.ID,
		"agents": []map[string]any{{"key": "qa", "role": "Người kiểm thử", "tools": []string{"read", "write"}}},
		"steps":  []map[string]any{{"agent": "qa", "description": `Việc được giao: {yeu_cau} [[TOOL write_file {"path": "TEST.md", "content": "đạt\n"}]] [[SAY Test đạt, kết quả ở TEST.md]]`}},
	}, &tester); code != http.StatusCreated {
		t.Fatalf("tạo cụm Kiểm thử: HTTP %d", code)
	}
	if code := e.call("POST", "/api/crews", map[string]any{
		"name": "Dev-UAT", "providerId": hub.ID, "calls": []int64{tester.ID},
		"agents": []map[string]any{{"key": "coder", "role": "Lập trình viên", "tools": []string{"read", "write"}}},
		"steps": []map[string]any{{"agent": "coder", "description": `Làm: {yeu_cau} [[TOOL write_file {"path": "api.py", "content": "print(1)\n"}]] ` +
			`[[TOOL call_crew {"crew": "Kiểm thử", "message": "Hãy kiểm thử api.py"}]] [[SAY Đã viết api.py và nhờ kiểm thử]]`}},
	}, &dev); code != http.StatusCreated {
		t.Fatalf("tạo cụm Dev-UAT: HTTP %d", code)
	}

	var task store.Task
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Phát triển API chào hỏi", "projectId": projectID, "crewId": dev.ID, "run": true}, &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	var d detail
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		e.call("GET", "/api/tasks/"+itoa(task.ID), nil, &d)
		if d.Task.Status == store.StatusReview || d.Task.Status == store.StatusFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task vẫn ở trạng thái %s", d.Task.Status)
		}
	}
	var log struct {
		Events []store.RunEvent `json:"events"`
	}
	e.call("GET", "/api/runs/"+itoa(d.Runs[0].ID)+"/events", nil, &log)
	var lines []string
	for _, ev := range log.Events {
		lines = append(lines, ev.Kind+": "+strings.SplitN(ev.Content, "\n", 2)[0])
	}
	joined := strings.Join(lines, "\n")
	if d.Task.Status != store.StatusReview {
		t.Fatalf("task lỗi: %s\n%s", d.Task.Error, joined)
	}
	for _, want := range []string{
		"system: Cụm Dev-UAT bắt đầu · 1 agent (Lập trình viên) · 1 bước · được giao việc sang: Kiểm thử",
		"tool: call_crew ",
		"system: Cụm Dev-UAT giao việc cho cụm Kiểm thử (A2A):",
		"system: Cụm Kiểm thử bắt đầu · 1 agent (Người kiểm thử) · 1 bước",
		"step: Cụm Kiểm thử · Bước 1/1 · Người kiểm thử",
		"tool_result: wrote TEST.md",
		"system: Cụm Kiểm thử đã trả kết quả cho cụm Dev-UAT",
		"tool_result: Test đạt, kết quả ở TEST.md",
		"text: Đã viết api.py và nhờ kiểm thử",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log thiếu dòng %q:\n%s", want, joined)
		}
	}
	if order := []int{strings.Index(joined, "tool: call_crew "), strings.Index(joined, "step: Cụm Kiểm thử"), strings.Index(joined, "tool_result: Test đạt")}; order[0] > order[1] || order[1] > order[2] {
		t.Fatalf("log của cụm được giao phải nằm giữa lời gọi và kết quả:\n%s", joined)
	}
	// Mức dùng gồm cả cụm được giao: Dev-UAT gọi model 3 lượt, Kiểm thử 2 lượt.
	if run := d.Runs[0]; run.Turns != 5 || run.Status != store.RunSucceeded || run.ProviderName != "cụm Dev-UAT" {
		t.Fatalf("lần chạy: %+v", run)
	}
	if len(d.Comments) != 1 || d.Comments[0].Body != "Đã viết api.py và nhờ kiểm thử" {
		t.Fatalf("kết quả: %+v", d.Comments)
	}
	for name, want := range map[string]string{"api.py": "print(1)\n", "TEST.md": "đạt\n"} {
		if got := testutil.Read(t, filepath.Join(repo, name)); got != want {
			t.Fatalf("%s trong thư mục dự án: %q", name, got)
		}
	}
}

// TestCrewRunsOnClaudeCodeEndToEnd chạy thật tiến trình của cụm (CrewAI trong crew/.venv) với provider Claude Code:
// mỗi bước, LLM của CrewAI gọi về server Go, nơi chạy Claude Code (ở đây là runner giả). Bỏ qua khi chưa cài môi trường.
func TestCrewRunsOnClaudeCodeEndToEnd(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "crew"))
	if err != nil {
		t.Fatal(err)
	}
	crewRunner := runner.Crew{Dir: dir}
	if err := crewRunner.Check(); err != nil {
		t.Skip("chưa cài môi trường chạy cụm agent: " + err.Error())
	}
	e := newEnvWith(t, crewRunner)
	projectID, claudeID, repo := e.seed()

	// Địa chỉ chạy một bước chỉ dành cho cụm đang chạy.
	for _, token := range []string{"", "token-tu-nghi"} {
		req, _ := http.NewRequest("POST", e.srv.URL+CrewClaudePath, strings.NewReader(`{"agent":"coder","prompt":"làm đi"}`))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: HTTP %d", token, resp.StatusCode)
		}
	}

	var dev store.Crew
	if code := e.call("POST", "/api/crews", crewBody("Dev-UAT", claudeID), &dev); code != http.StatusCreated || dev.Model != "sonnet" {
		t.Fatalf("tạo cụm chạy bằng Claude Code: HTTP %d %+v", code, dev)
	}
	var task store.Task
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Phát triển API chào hỏi", "projectId": projectID, "crewId": dev.ID, "run": true}, &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	var d detail
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		e.call("GET", "/api/tasks/"+itoa(task.ID), nil, &d)
		if d.Task.Status == store.StatusReview || d.Task.Status == store.StatusFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task vẫn ở trạng thái %s", d.Task.Status)
		}
	}
	var log struct {
		Events []store.RunEvent `json:"events"`
	}
	e.call("GET", "/api/runs/"+itoa(d.Runs[0].ID)+"/events", nil, &log)
	var lines []string
	for _, ev := range log.Events {
		lines = append(lines, ev.Kind+": "+strings.SplitN(ev.Content, "\n", 2)[0])
	}
	joined := strings.Join(lines, "\n")
	if d.Task.Status != store.StatusReview {
		t.Fatalf("task lỗi: %s\n%s", d.Task.Error, joined)
	}
	for _, want := range []string{
		"system: Cụm Dev-UAT bắt đầu · 2 agent (Lập trình viên, Người review) · 2 bước · chạy bằng Claude Code",
		"step: Bước 1/2 · Lập trình viên",
		"text: đang làm: You are Lập trình viên.",
		"system: Bước 1 xong · 150 token",
		"step: Bước 2/2 · Người review",
		// Bước hai nối tiếp phiên của bước một: lời giao mở đầu bằng lời báo nhận vai mới.
		"text: đang làm: (This session already contains the work done so far for this task by the members of your crew",
		"system: Bước 2 xong · 150 token",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log thiếu dòng %q:\n%s", want, joined)
		}
	}
	// Runner Claude Code giả báo 120 token vào, 30 token ra, 1 lượt cho mỗi phiên; cụm có hai bước.
	if run := d.Runs[0]; run.InputTokens != 240 || run.OutputTokens != 60 || run.Turns != 2 || run.Status != store.RunSucceeded || run.ProviderName != "cụm Dev-UAT" || run.Model != "sonnet" {
		t.Fatalf("lần chạy: %+v", run)
	}
	if len(d.Comments) != 1 || d.Comments[0].Body != "— Bước 1 · Lập trình viên —\nXong.\n\n— Bước 2 · Người review —\nXong." {
		t.Fatalf("kết quả: %+v", d.Comments)
	}
	if got := testutil.Read(t, filepath.Join(repo, "out.txt")); got != "kết quả\n" {
		t.Fatalf("file do Claude Code ghi trong thư mục dự án: %q", got)
	}
}
