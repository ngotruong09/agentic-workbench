package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type recSink struct {
	mu     sync.Mutex
	events []string
	usage  Usage
}

func (s *recSink) Event(kind, content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, kind+": "+content)
}

func (s *recSink) Usage(u Usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = u
}

// fakeLLM trả lần lượt các phản hồi đã soạn sẵn và ghi lại request nhận được.
type fakeLLM struct {
	t         *testing.T
	mu        sync.Mutex
	responses []string
	requests  []chatRequest
	auth      []string
}

func (f *fakeLLM) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != "/v1/chat/completions" {
		f.t.Errorf("đường dẫn lạ: %s", r.URL.Path)
	}
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		f.t.Errorf("request không phải JSON: %v", err)
	}
	f.requests = append(f.requests, req)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if len(f.responses) == 0 {
		http.Error(w, `{"error":"hết phản hồi"}`, http.StatusBadRequest)
		return
	}
	resp := f.responses[0]
	f.responses = f.responses[1:]
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(resp))
}

func toolCallResp(name, args string) string {
	call := map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": name, "arguments": args}}
	raw, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{call}}}},
		"usage":   map[string]any{"prompt_tokens": 1000, "completion_tokens": 50, "prompt_tokens_details": map[string]any{"cached_tokens": 400}},
	})
	return string(raw)
}

func textResp(text string) string {
	raw, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}}},
		"usage":   map[string]any{"prompt_tokens": 2000, "completion_tokens": 100},
	})
	return string(raw)
}

func TestOpenAIRunsToolLoopAndResumes(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{
		toolCallResp("write_file", `{"path":"out/hello.txt","content":"xin chào"}`),
		textResp("Đã tạo file."),
		textResp("Đã xem lại."),
	}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	dir := t.TempDir()
	sink := &recSink{}
	req := Request{Workdir: dir, Prompt: "tạo file hello", Model: "m1", MaxTurns: 10, BaseURL: srv.URL + "/v1/", APIKey: "sk-test", PriceIn: 2, PriceOut: 10}

	res, err := OpenAI{}.Run(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Text != "Đã tạo file." {
		t.Fatalf("Text = %q", res.Text)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "out", "hello.txt")); string(got) != "xin chào" {
		t.Fatalf("file tool ghi: %q", got)
	}
	// Lượt 1: 1000 vào (400 từ cache) + 50 ra; lượt 2: 2000 vào + 100 ra.
	// Giá tính trên toàn bộ token vào (kể cả phần cache): 3000 × 2 + 150 × 10, chia 1 triệu.
	wantCost := 0.0075
	got := res.Usage
	if got.Input != 2600 || got.Cached != 400 || got.Output != 150 || got.Turns != 2 || got.Cost < wantCost-1e-9 || got.Cost > wantCost+1e-9 {
		t.Fatalf("usage = %+v", got)
	}
	if sink.usage != got {
		t.Fatalf("sink nhận usage %+v, muốn %+v", sink.usage, got)
	}
	if llm.auth[0] != "Bearer sk-test" || llm.requests[0].Model != "m1" {
		t.Fatalf("request sai: auth=%q model=%q", llm.auth[0], llm.requests[0].Model)
	}
	names := []string{}
	for _, d := range llm.requests[0].Tools {
		names = append(names, d.Function.Name)
	}
	if strings.Join(names, ",") != "list_files,read_file,write_file,edit_file,search" {
		t.Fatalf("khi chưa cho chạy lệnh, bộ tool phải không có run_command: %v", names)
	}
	// Request thứ hai phải mang theo tool call và kết quả tool.
	second := llm.requests[1].Messages
	if len(second) != 4 || second[2].Role != "assistant" || len(second[2].ToolCalls) != 1 || second[3].Role != "tool" || second[3].ToolCallID != "c1" || !strings.HasPrefix(second[3].Content, "wrote out/hello.txt") {
		t.Fatalf("lịch sử gửi lần hai sai: %+v", second)
	}

	// Nối tiếp: lịch sử cũ được gửi lại, cộng thêm lời nhắn mới.
	req.SessionData, req.Prompt = res.SessionData, "xem lại giúp"
	res2, err := OpenAI{}.Run(context.Background(), req, &recSink{})
	if err != nil || res2.Text != "Đã xem lại." {
		t.Fatalf("Run nối tiếp: %q %v", res2.Text, err)
	}
	third := llm.requests[2].Messages
	if len(third) != 6 || third[0].Role != "system" || third[1].Content != "tạo file hello" || third[5].Content != "xem lại giúp" {
		t.Fatalf("lịch sử nối tiếp sai: %+v", third)
	}
}

// Phiên chat thay lời dặn hệ thống mặc định ("agent làm việc một mình, không hỏi được") bằng lời dặn của phiên.
func TestOpenAIUsesSessionSystemPrompt(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{textResp("Chào bạn.")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	req := Request{Workdir: t.TempDir(), Prompt: "xin chào", Model: "m1", BaseURL: srv.URL + "/v1", System: "Bạn đang trò chuyện.", ReadOnly: true}
	res, err := OpenAI{}.Run(context.Background(), req, &recSink{})
	if err != nil || res.Text != "Chào bạn." {
		t.Fatalf("Run: %q, %v", res.Text, err)
	}
	first := llm.requests[0].Messages
	if len(first) != 2 || first[0].Role != "system" || first[0].Content != "Bạn đang trò chuyện." || first[1].Content != "xin chào" {
		t.Fatalf("tin nhắn gửi đi: %+v", first)
	}
}

// Tool workbench cấp thêm (Extra) được chào cho model và do workbench chạy, kể cả ở phiên chỉ đọc.
// Lượt hỏi đáp một lần (viết lại nội dung): không gửi kèm tool nào, lời dặn riêng thay lời dặn mặc định.
func TestOpenAIOneShotSendsNoTools(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{textResp("bản viết lại")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	req := Request{Workdir: t.TempDir(), Prompt: "viết lại đoạn này", System: "Chỉ viết lại.", Model: "m", MaxTurns: 1, OneShot: true, BaseURL: srv.URL + "/v1"}
	res, err := (OpenAI{}).Run(context.Background(), req, &recSink{})
	if err != nil || res.Text != "bản viết lại" {
		t.Fatalf("Run: %q, %v", res.Text, err)
	}
	got := llm.requests[0]
	if len(got.Tools) != 0 || len(got.Messages) != 2 || got.Messages[0].Content != "Chỉ viết lại." || got.Messages[1].Content != "viết lại đoạn này" {
		t.Fatalf("request: %+v", got)
	}
}

func TestOpenAIRunsExtraTools(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{toolCallResp("list_projects", `{"q":"demo"}`), textResp("Có project demo.")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	var got string
	extra := []ExtraTool{{
		Name: "list_projects", Description: "Các project của workbench.", Parameters: schema(nil, map[string]any{"q": str("Từ khóa.")}),
		Call: func(_ context.Context, args string) string {
			got = args
			return `{"projects":["demo"]}`
		},
	}}
	req := Request{Workdir: t.TempDir(), Prompt: "có project demo không", Model: "m1", BaseURL: srv.URL + "/v1", ReadOnly: true, Extra: extra}
	res, err := OpenAI{}.Run(context.Background(), req, &recSink{})
	if err != nil || res.Text != "Có project demo." || got != `{"q":"demo"}` {
		t.Fatalf("Run: %q, %v, tham số tool %q", res.Text, err, got)
	}
	offered := false
	for _, d := range llm.requests[0].Tools {
		offered = offered || d.Function.Name == "list_projects"
		if d.Function.Name == "write_file" {
			t.Error("phiên chỉ đọc không được có write_file")
		}
	}
	second := llm.requests[1].Messages
	if !offered || second[len(second)-1].Role != "tool" || second[len(second)-1].Content != `{"projects":["demo"]}` {
		t.Fatalf("tool workbench: offered=%v, tin cuối %+v", offered, second[len(second)-1])
	}
}

func TestOpenAIStopsAtMaxTurnsAndKeepsSession(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{
		toolCallResp("list_files", `{}`), toolCallResp("list_files", `{}`), toolCallResp("list_files", `{}`),
	}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()

	res, err := OpenAI{}.Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p", Model: "m", MaxTurns: 2, BaseURL: srv.URL + "/v1"}, &recSink{})
	if !errors.Is(err, ErrMaxTurns) {
		t.Fatalf("muốn ErrMaxTurns, nhận %v", err)
	}
	if res.Usage.Turns != 2 || len(llm.requests) != 2 {
		t.Fatalf("phải dừng sau 2 lượt: turns=%d requests=%d", res.Usage.Turns, len(llm.requests))
	}
	saved := loadSession(res.SessionData).Messages
	if len(saved) == 0 || saved[len(saved)-1].Role != "tool" {
		t.Fatalf("phiên phải được giữ và kết thúc bằng kết quả tool: %s", res.SessionData)
	}
}

func TestOpenAIReportsEndpointErrorsAndRetries(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "quá tải", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, `{"error":{"message":"model không tồn tại"}}`, http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := OpenAI{Retry: time.Millisecond}.Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p", Model: "m", BaseURL: srv.URL}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), "model không tồn tại") {
		t.Fatalf("lỗi phải nêu mã HTTP và nội dung: %v", err)
	}
	if calls != 2 {
		t.Fatalf("503 phải được thử lại, 404 thì không: %d lần gọi", calls)
	}
}

func TestProbe(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{toolCallResp("ping", `{"value":"ok"}`), textResp("pong")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()

	if got := (OpenAI{}).Probe(context.Background(), srv.URL+"/v1", "", "m"); !got.OK || !got.ToolCalling {
		t.Fatalf("model gọi tool: %+v", got)
	}
	if got := (OpenAI{}).Probe(context.Background(), srv.URL+"/v1", "", "m"); !got.OK || got.ToolCalling {
		t.Fatalf("model chỉ trả lời chữ: %+v", got)
	}
	if got := (OpenAI{Retry: time.Millisecond}).Probe(context.Background(), "http://127.0.0.1:1/v1", "", "m"); got.OK {
		t.Fatalf("endpoint không tồn tại: %+v", got)
	}
}

func TestToolsStayInsideWorkspace(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("bí mật"), 0o644)
	os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[core]"), 0o644)
	os.WriteFile(filepath.Join(root, "src", "a.go"), []byte("package a\r\n\r\nfunc A() {}\r\n"), 0o644)
	tools, err := newToolbox(root, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	call := func(name string, args map[string]any) string {
		raw, _ := json.Marshal(args)
		return tools.call(ctx, name, string(raw))
	}

	for name, args := range map[string]map[string]any{
		"đọc ra ngoài bằng ..":   {"path": "../secret.txt"},
		"đọc ra ngoài tuyệt đối": {"path": filepath.Join(parent, "secret.txt")},
		"đọc .git":               {"path": ".git/config"},
		"đọc .GIT":               {"path": "src/../.GIT/config"},
	} {
		if out := call("read_file", args); !strings.HasPrefix(out, "error:") || strings.Contains(out, "bí mật") {
			t.Errorf("%s: phải bị chặn, nhận %q", name, out)
		}
	}
	if out := call("write_file", map[string]any{"path": "../evil.txt", "content": "x"}); !strings.HasPrefix(out, "error:") {
		t.Errorf("ghi ra ngoài phải bị chặn: %q", out)
	}
	if _, err := os.Stat(filepath.Join(parent, "evil.txt")); err == nil {
		t.Error("file đã bị ghi ra ngoài workspace")
	}
	if out := call("run_command", map[string]any{"command": "echo hi"}); !strings.Contains(out, "disabled") {
		t.Errorf("run_command phải tắt: %q", out)
	}

	if out := call("list_files", nil); !strings.Contains(out, "src/a.go") || strings.Contains(out, ".git") {
		t.Errorf("list_files: %q", out)
	}
	if out := call("read_file", map[string]any{"path": "src/a.go"}); !strings.Contains(out, "1\tpackage a\n") {
		t.Errorf("read_file: %q", out)
	}
	if out := call("search", map[string]any{"pattern": `func \w+`}); !strings.Contains(out, "src/a.go:3: func A() {}") {
		t.Errorf("search: %q", out)
	}
	// Model gửi LF còn file dùng CRLF: vẫn sửa được và giữ CRLF.
	if out := call("edit_file", map[string]any{"path": "src/a.go", "old_text": "package a\n\nfunc A() {}", "new_text": "package a\n\nfunc B() {}"}); out != "edited src/a.go" {
		t.Errorf("edit_file: %q", out)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "src", "a.go")); string(got) != "package a\r\n\r\nfunc B() {}\r\n" {
		t.Errorf("sau edit_file: %q", got)
	}
	if out := call("edit_file", map[string]any{"path": "src/a.go", "old_text": "không có", "new_text": "x"}); !strings.Contains(out, "exactly once") {
		t.Errorf("edit_file không khớp phải báo lỗi: %q", out)
	}
}

func TestRunCommandWhenAllowed(t *testing.T) {
	tools, err := newToolbox(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	out := tools.call(context.Background(), "run_command", `{"command":"echo xin-chao"}`)
	if !strings.Contains(out, "xin-chao") || !strings.Contains(out, "exit code 0") {
		t.Fatalf("run_command: %q", out)
	}
	names := []string{}
	for _, d := range tools.defs() {
		names = append(names, d.Function.Name)
	}
	if names[len(names)-1] != "run_command" {
		t.Fatalf("bộ tool phải có run_command khi được phép: %v", names)
	}
}
