package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCrew đóng vai tiến trình run_crew.py: đọc đặc tả từ stdin rồi in các dòng sự kiện mẫu.
func fakeCrew(mode string) {
	raw, _ := io.ReadAll(os.Stdin)
	var in crewInput
	json.Unmarshal(raw, &in)
	line := func(v any) {
		out, _ := json.Marshal(v)
		fmt.Println(string(out))
	}
	event := func(kind, content string) { line(map[string]any{"type": "event", "kind": kind, "content": content}) }
	usage := func(in, cached, out int64, turns int) {
		line(map[string]any{"type": "usage", "input": in, "cached": cached, "output": out, "turns": turns})
	}
	fmt.Println("dòng này không phải JSON và phải bị bỏ qua")
	switch mode {
	case "ok":
		event("system", "Cụm "+in.Crew.Name+" bắt đầu")
		event("step", "Bước 1/1 · "+in.Crew.Agents[0].Role)
		event("tool", `write_file {"path":"a.txt"}`)
		event("tool_result", "wrote a.txt (1 bytes)")
		event("la", "loại sự kiện lạ phải bị bỏ qua")
		usage(1000, 200, 50, 1)
		usage(3000, 1000, 500, 2)
		event("text", "Xong.")
		line(map[string]any{"type": "result", "ok": true, "text": fmt.Sprintf("args=%s|workdir=%s|prompt=%s|url=%s|key=%s|model=%s|turns=%d|commands=%t|steps=%d",
			strings.Join(os.Args[1:], " "), in.Workdir, in.Prompt, in.BaseURL, in.APIKey, in.Model, in.MaxTurns, in.AllowCommands, len(in.Crew.Steps))})
	case "echo":
		// Trả lại nguyên đặc tả đã nhận, để bài thử soi từng trường.
		line(map[string]any{"type": "result", "ok": true, "text": string(raw)})
	case "unmet":
		// Cụm có bước chấm, hết số vòng sửa mà vẫn chưa đạt: lần chạy vẫn xong, kèm cờ unmet.
		line(map[string]any{"type": "result", "ok": true, "text": "Kết luận: CHƯA ĐẠT", "unmet": true})
	case "failed":
		usage(10, 0, 0, 1)
		line(map[string]any{"type": "result", "ok": false, "error": "APIConnectionError: không nối được endpoint"})
		os.Exit(1)
	case "silent":
		fmt.Fprintln(os.Stderr, "ModuleNotFoundError: No module named 'crewai'")
		os.Exit(1)
	case "hang":
		usage(700, 0, 300, 3)
		time.Sleep(time.Minute)
	}
}

func fakeCrewRunner(t *testing.T, mode string) Crew {
	t.Helper()
	t.Setenv("FAKE_CREW", mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "run_crew.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return Crew{Dir: dir, Python: self}
}

func crewRequest(t *testing.T) Request {
	return Request{
		Workdir: t.TempDir(), Prompt: "viết API", Model: "mo-hinh", MaxTurns: 7, AllowCommands: true,
		BaseURL: "http://127.0.0.1:1/v1", APIKey: "khoa", PriceIn: 2, PriceOut: 10,
		Crew: &CrewSpec{
			Name:   "dev-uat",
			Agents: []CrewAgentSpec{{Key: "a", Role: "Lập trình viên", Tools: []string{"read", "write"}}},
			Steps:  []CrewStepSpec{{Agent: "a", Description: "Làm {yeu_cau}"}},
		},
	}
}

func TestCrewParsesEventsUsageAndSendsSpec(t *testing.T) {
	sink := &recSink{}
	req := crewRequest(t)
	c := fakeCrewRunner(t, "ok")
	res, err := c.Run(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Giá tính trên mọi token vào (kể cả phần đọc từ cache) và token ra, theo giá mỗi 1 triệu token của provider.
	in, out := float64(4000), float64(500) // biến chứ không phải hằng, để phép tính làm tròn giống lúc chạy
	want := Usage{Input: 3000, Cached: 1000, Output: 500, Turns: 2, Cost: in*req.PriceIn/1e6 + out*req.PriceOut/1e6}
	if res.Usage != want || sink.usage != want {
		t.Fatalf("mức dùng: %+v (sink %+v), muốn %+v", res.Usage, sink.usage, want)
	}
	wantEvents := []string{
		"system: Cụm dev-uat bắt đầu", "step: Bước 1/1 · Lập trình viên", `tool: write_file {"path":"a.txt"}`,
		"tool_result: wrote a.txt (1 bytes)", "text: Xong.",
	}
	if !slices.Equal(sink.events, wantEvents) {
		t.Fatalf("log:\n%s", strings.Join(sink.events, "\n"))
	}
	for _, part := range []string{
		"args=-I -X utf8 " + filepath.Join(c.Dir, "run_crew.py"), "workdir=" + req.Workdir, "prompt=viết API",
		"url=http://127.0.0.1:1/v1", "key=khoa", "model=mo-hinh", "turns=7", "commands=true", "steps=1",
	} {
		if !strings.Contains(res.Text, part) {
			t.Errorf("đặc tả gửi cho tiến trình thiếu %q: %s", part, res.Text)
		}
	}
}

// Cụm dừng mà bước chấm chưa ghi ĐẠT: lần chạy vẫn thành công, kết quả mang cờ để workbench không tự nhận.
func TestCrewReportsAnUnmetCheck(t *testing.T) {
	res, err := fakeCrewRunner(t, "unmet").Run(context.Background(), crewRequest(t), &recSink{})
	if err != nil || !res.Unmet || res.Text != "Kết luận: CHƯA ĐẠT" {
		t.Fatalf("kết quả: %+v, lỗi %v", res, err)
	}
	if res, err = fakeCrewRunner(t, "ok").Run(context.Background(), crewRequest(t), &recSink{}); err != nil || res.Unmet {
		t.Fatalf("cụm không có bước chấm thì không có cờ: %+v, lỗi %v", res, err)
	}
}

func TestCrewReportsFailures(t *testing.T) {
	res, err := fakeCrewRunner(t, "failed").Run(context.Background(), crewRequest(t), &recSink{})
	if err == nil || !strings.Contains(err.Error(), "cụm agent báo lỗi: APIConnectionError") {
		t.Fatalf("lỗi: %v", err)
	}
	if res.Usage.Input != 10 || res.Text != "" {
		t.Fatalf("mức dùng trước khi lỗi phải được giữ: %+v", res)
	}

	_, err = fakeCrewRunner(t, "silent").Run(context.Background(), crewRequest(t), &recSink{})
	if err == nil || !strings.Contains(err.Error(), "không trả kết quả") || !strings.Contains(err.Error(), "No module named 'crewai'") {
		t.Fatalf("tiến trình chết im lặng phải báo kèm stderr: %v", err)
	}

	_, err = fakeCrewRunner(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir()}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), "không có định nghĩa cụm") {
		t.Fatalf("thiếu định nghĩa cụm: %v", err)
	}
}

func TestCrewStopsWhenCanceled(t *testing.T) {
	stopped := errors.New("chạm trần")
	ctx, cancel := context.WithCancelCause(context.Background())
	sink := &recSink{}
	done := make(chan struct{})
	var res Result
	var err error
	c := fakeCrewRunner(t, "hang")
	req := crewRequest(t)
	go func() {
		defer close(done)
		res, err = c.Run(ctx, req, sink)
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		sink.mu.Lock()
		got := sink.usage.Turns
		sink.mu.Unlock()
		if got == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("không nhận được mức dùng từ tiến trình")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel(stopped)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Run không dừng sau khi bị hủy")
	}
	if !errors.Is(err, stopped) || res.Usage.Input != 700 || res.Usage.Output != 300 {
		t.Fatalf("muốn lỗi là lý do dừng và giữ mức dùng: %v, %+v", err, res.Usage)
	}
}

func TestCrewNeedsItsRuntime(t *testing.T) {
	c := Crew{Dir: t.TempDir()}
	if err := c.Check(); err == nil || !strings.Contains(err.Error(), "uv sync") {
		t.Fatalf("Check: %v", err)
	}
	_, err := c.Run(context.Background(), crewRequest(t), &recSink{})
	if err == nil || !strings.Contains(err.Error(), "Chưa cài môi trường chạy cụm agent") {
		t.Fatalf("Run: %v", err)
	}
}

// TestCrewEndToEnd chạy run_crew.py thật (CrewAI trong crew/.venv) với LLM giả. Bỏ qua khi máy chưa cài môi trường.
func TestCrewEndToEnd(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "crew"))
	if err != nil {
		t.Fatal(err)
	}
	c := Crew{Dir: dir}
	if err := c.Check(); err != nil {
		t.Skip("chưa cài môi trường chạy cụm agent: " + err.Error())
	}
	python, _, _ := c.paths()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	llm := exec.Command(python, "-X", "utf8", filepath.Join(dir, "tests", "fake_llm.py"), fmt.Sprint(port))
	if err := llm.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		llm.Process.Kill()
		llm.Wait()
	})
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if conn, err := net.Dial("tcp", addr); err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("LLM giả không khởi động")
		}
	}

	work := t.TempDir()
	sink := &recSink{}
	res, err := c.Run(context.Background(), Request{
		Workdir: work, Prompt: "Viết API chào hỏi", Model: "mo-hinh", MaxTurns: 10,
		BaseURL: "http://" + addr + "/v1", APIKey: "khoa-gia", PriceIn: 1, PriceOut: 1,
		Crew: &CrewSpec{
			Name: "dev-uat",
			Agents: []CrewAgentSpec{
				{Key: "coder", Role: "Lập trình viên", Goal: "Viết code", Tools: []string{"read", "write"}},
				{Key: "rev", Role: "Người review", Goal: "Soát code", Tools: []string{"read"}},
			},
			Steps: []CrewStepSpec{
				{Agent: "coder", Description: `Làm: {yeu_cau}. [[TOOL write_file {"path": "api.py", "content": "print(1)\n"}]] [[SAY Đã viết api.py]]`},
				{Agent: "rev", Description: `Review. [[TOOL read_file {"path": "api.py"}]] [[SAY Code ổn.]]`},
			},
		},
	}, sink)
	if err != nil {
		t.Fatalf("Run: %v\nlog:\n%s", err, strings.Join(sink.events, "\n"))
	}
	if got, _ := os.ReadFile(filepath.Join(work, "api.py")); string(got) != "print(1)\n" {
		t.Fatalf("api.py: %q", got)
	}
	if want := "— Bước 1 · Lập trình viên —\nĐã viết api.py\n\n— Bước 2 · Người review —\nCode ổn."; res.Text != want {
		t.Fatalf("kết quả: %q", res.Text)
	}
	if res.Usage.Turns != 4 || res.Usage.Input == 0 || res.Usage.Output == 0 || res.Usage.Cost <= 0 {
		t.Fatalf("mức dùng: %+v", res.Usage)
	}
	var kinds []string
	for _, e := range sink.events {
		kinds = append(kinds, strings.SplitN(e, ": ", 2)[0])
	}
	if want := "system step tool tool_result text system step tool tool_result text system"; strings.Join(kinds, " ") != want {
		t.Fatalf("thứ tự log: %v", kinds)
	}
	if runtime.GOOS == "windows" && !strings.HasPrefix(sink.events[1], "step: Bước 1/2 · Lập trình viên") {
		t.Fatalf("dòng bước đầu: %q", sink.events[1])
	}
}

func TestCrewRunByClaudeCodeGetsCallbackAndToken(t *testing.T) {
	req := crewRequest(t)
	req.BaseURL, req.APIKey = "", ""
	req.CrewClaudeURL = "http://127.0.0.1:7900/api/crew-runs/claude"

	// Không có token của lần chạy thì không chạy: tiến trình của cụm sẽ không gọi về được.
	if _, err := fakeCrewRunner(t, "echo").Run(context.Background(), req, &recSink{}); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("thiếu token: %v", err)
	}

	spec := func(a2a *A2ASpec) map[string]any {
		t.Helper()
		req.A2A = a2a
		res, err := fakeCrewRunner(t, "echo").Run(context.Background(), req, &recSink{})
		if err != nil {
			t.Fatal(err)
		}
		var in map[string]any
		if err := json.Unmarshal([]byte(res.Text), &in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	alone := spec(&A2ASpec{URL: "http://127.0.0.1:7900/a2a/crews", Token: "bi-mat"})
	if got := alone["claude"].(map[string]any); got["url"] != req.CrewClaudeURL || got["token"] != "bi-mat" {
		t.Fatalf("claude: %v", got)
	}
	if _, ok := alone["a2a"]; ok {
		t.Fatalf("cụm không được giao việc cho ai thì không có phần a2a: %v", alone["a2a"])
	}
	withPeers := spec(&A2ASpec{URL: "http://127.0.0.1:7900/a2a/crews", Token: "bi-mat", Peers: []A2APeer{{ID: 2, Name: "Kiểm thử"}}})
	if got := withPeers["a2a"].(map[string]any); got["token"] != "bi-mat" || len(got["peers"].([]any)) != 1 {
		t.Fatalf("a2a: %v", got)
	}
}

func TestCrewMCPConfigPointsClaudeCodeAtCallCrew(t *testing.T) {
	c := fakeCrewRunner(t, "ok")
	path, remove, err := c.MCPConfig(A2ASpec{URL: "http://127.0.0.1:7900/a2a/crews", Token: "bi-mat", Peers: []A2APeer{{ID: 2, Name: "Kiểm thử", Description: "Chạy test"}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		}
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	server, ok := config.MCPServers[MCPServerName]
	if !ok || server.Command != c.Python || !slices.Equal(server.Args, []string{"-I", "-X", "utf8", filepath.Join(c.Dir, "call_crew_mcp.py")}) {
		t.Fatalf("cấu hình MCP: %s", raw)
	}
	var a2a A2ASpec
	if err := json.Unmarshal([]byte(server.Env["WORKBENCH_A2A"]), &a2a); err != nil || a2a.Token != "bi-mat" || a2a.Peers[0].Name != "Kiểm thử" {
		t.Fatalf("biến môi trường của server MCP: %v %+v", err, a2a)
	}
	if CallCrewTool != "mcp__workbench__call_crew" {
		t.Fatalf("tên tool: %s", CallCrewTool)
	}
	// File chứa token của lần chạy nên phải biến mất khi phiên kết thúc.
	remove()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file cấu hình MCP chưa bị xóa: %v", err)
	}
}
