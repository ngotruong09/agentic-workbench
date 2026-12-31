package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain cho phép chính file test này đóng vai lệnh `claude`: khi biến FAKE_CLAUDE được đặt, tiến trình
// in ra các sự kiện stream-json mẫu (đúng dạng Claude Code 2.1 phát ra) thay vì chạy test.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_CLAUDE"); mode != "" {
		fakeClaude(mode)
		return
	}
	if mode := os.Getenv("FAKE_CREW"); mode != "" {
		fakeCrew(mode)
		return
	}
	if mode := os.Getenv("FAKE_UV"); mode != "" {
		fakeUV(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeClaude(mode string) {
	prompt, _ := io.ReadAll(os.Stdin)
	// Dấu gạch chéo ngược trong đường dẫn Windows sẽ làm hỏng chuỗi JSON in ra bên dưới.
	args := strings.ReplaceAll(strings.Join(os.Args[1:], " "), `\`, "/")
	// Lời dặn nạp qua file (--system-prompt-file) được đọc ra và in kèm, để test thấy được nội dung file.
	for i, a := range os.Args {
		if a == "--system-prompt-file" && i+1 < len(os.Args) {
			if raw, err := os.ReadFile(os.Args[i+1]); err == nil {
				args += " system=<" + string(raw) + ">"
			}
		}
	}
	usage := func(in, create, read, out int) string {
		return fmt.Sprintf(`{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}`, in, create, read, out)
	}
	assistant := func(id, content, u string) {
		fmt.Printf(`{"type":"assistant","message":{"id":%q,"content":[%s],"usage":%s}}`+"\n", id, content, u)
	}
	switch mode {
	case "gone":
		// Đúng những gì Claude Code 2.1.358 phát ra khi --resume một phiên không còn: không có init, chỉ một result lỗi
		// mang lại chính id được yêu cầu, câu báo ở errors và ở stderr, rồi thoát với mã 1.
		fmt.Println(`{"type":"result","subtype":"error_during_execution","duration_ms":0,"is_error":true,"num_turns":0,"stop_reason":null,"session_id":"phien-cu","total_cost_usd":0,"usage":` + usage(0, 0, 0, 0) + `,"modelUsage":{},"errors":["No conversation found with session ID: phien-cu"],"startup_failure_reason":"resume_target_not_found"}`)
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: phien-cu")
		os.Exit(1)
	case "gone-stderr":
		// Bản Claude Code không phát result cho lỗi này: chỉ có câu báo ở stderr.
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: phien-cu")
		os.Exit(1)
	case "errors":
		// Lỗi lúc khởi động khác: result để trống, lời báo nằm ở errors.
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":0,"session_id":"phien-cu","usage":` + usage(0, 0, 0, 0) + `,"errors":["không đọc được cấu hình"]}`)
		os.Exit(1)
	}
	fmt.Println(`{"type":"system","subtype":"init","session_id":"phien-moi","model":"claude-haiku-5-5","tools":[],"mcp_servers":[]}`)
	fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{}}`)
	fmt.Println(`dòng này không phải JSON và phải bị bỏ qua`)
	switch mode {
	case "ok":
		// Một tin nhắn phát thành hai sự kiện (text rồi tool_use) với cùng id: usage chỉ được tính một lần.
		assistant("m1", `{"type":"text","text":"Để mình xem."}`, usage(10, 1000, 5000, 3))
		assistant("m1", `{"type":"tool_use","name":"Write","input":{"file_path":"a.txt"}}`, usage(10, 1000, 5000, 3))
		fmt.Println(`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"đã ghi a.txt"}]}]}}`)
		assistant("m2", `{"type":"text","text":"Xong."}`, usage(5, 0, 6000, 2))
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"num_turns":2,"total_cost_usd":0.0123,"session_id":"phien-moi","result":"args=[%s] prompt=[%s]","usage":%s,"modelUsage":{"claude-haiku-5-5":{"contextWindow":200000},"model-phu":{"contextWindow":900000}}}`+"\n",
			args, strings.ReplaceAll(strings.TrimSpace(string(prompt)), "\n", `\n`), usage(15, 1000, 11000, 240))
	case "compact":
		// Đúng thứ tự sự kiện Claude Code 2.1.333 phát ra khi nhận lệnh /compact trên một phiên nối lại.
		fmt.Println(`{"type":"system","subtype":"status","status":"compacting"}`)
		fmt.Println(`{"type":"system","subtype":"init","session_id":"phien-moi","model":"claude-haiku-5-5"}`)
		fmt.Println(`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":7146,"post_tokens":1082}}`)
		fmt.Println(`{"type":"user","isSynthetic":true,"parent_tool_use_id":null,"message":{"role":"user","content":"Summary:\n1. Người dùng chốt 3 task."}}`)
		fmt.Println(`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":"<local-command-stdout>Compacted </local-command-stdout>"}}`)
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"num_turns":0,"total_cost_usd":0.002,"session_id":"phien-moi","result":"","usage":%s,"modelUsage":{"claude-haiku-5-5":{"inputTokens":2000,"outputTokens":1135,"cacheReadInputTokens":8809,"cacheCreationInputTokens":5474,"costUSD":0.002,"contextWindow":200000}},"model_usage_since_last_result":{"claude-haiku-5-5":{"inputTokens":1998,"outputTokens":1131,"cacheReadInputTokens":7139,"cacheCreationInputTokens":4,"costUSD":0.0008,"contextWindow":200000}}}`+"\n", usage(0, 0, 0, 0))
		os.WriteFile("fake-claude-input.txt", []byte(args+"\n"+string(prompt)), 0o644)
	case "autocompact":
		assistant("m1", `{"type":"text","text":"Đang làm."}`, usage(10, 1000, 150000, 3))
		fmt.Println(`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":151013,"post_tokens":9000}}`)
		fmt.Println(`{"type":"user","isSynthetic":true,"message":{"role":"user","content":"Summary: việc đang làm dở."}}`)
		fmt.Println(`{"type":"assistant","parent_tool_use_id":"toolu_con","message":{"id":"con","content":[{"type":"text","text":"agent con"}],"usage":` + usage(1, 0, 500, 1) + `}}`)
		assistant("m2", `{"type":"text","text":"Xong."}`, usage(5, 0, 12000, 20))
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"num_turns":2,"total_cost_usd":0.05,"session_id":"phien-moi","result":"Xong.","usage":` + usage(16, 1000, 162500, 60) + `,"modelUsage":{"claude-haiku-5-5":{"contextWindow":200000}}}`)
	case "nocompact":
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"num_turns":0,"session_id":"phien-moi","result":"Not enough messages to compact.","usage":` + usage(0, 0, 0, 0) + `}`)
	case "error":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"hết hạn mức","session_id":"phien-moi","usage":` + usage(1, 0, 0, 0) + `}`)
	case "silent":
		fmt.Fprintln(os.Stderr, "chưa đăng nhập")
		os.Exit(1)
	case "noeffort":
		fmt.Fprintln(os.Stderr, "error: unknown option '--effort'")
		os.Exit(1)
	case "hang":
		// 400 byte nội dung nhưng usage chỉ báo 1 token ra, như khi tin nhắn còn đang được sinh.
		assistant("m1", `{"type":"text","text":"`+strings.Repeat("a", 400)+`"}`, usage(10, 1000, 0, 1))
		assistant("m2", `{"type":"text","text":"hai"}`, usage(10, 0, 1000, 1))
		assistant("m3", `{"type":"text","text":"ba"}`, usage(10, 0, 1000, 1))
		time.Sleep(time.Minute)
	}
}

func fake(t *testing.T, mode string) Claude {
	t.Helper()
	t.Setenv("FAKE_CLAUDE", mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Claude{Bin: self}
}

func TestClaudeParsesStreamAndBuildsCommandLine(t *testing.T) {
	sink := &recSink{}
	res, err := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "làm việc này", Model: "haiku", MaxTurns: 10}, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Số liệu chính thức lấy từ sự kiện result: vào = 15 + 1000 (tạo cache), cache đọc 11000, ra 240.
	// Ngữ cảnh = token vào và ra của lần gọi model cuối (5 + 6000 + 2); sức chứa lấy theo model chính của phiên.
	want := Usage{Input: 1015, Cached: 11000, Output: 240, Cost: 0.0123, Turns: 2, Context: 6007, ContextLimit: 200000}
	if res.Usage != want || sink.usage != want || res.SessionID != "phien-moi" {
		t.Fatalf("kết quả: %+v (sink %+v)", res, sink.usage)
	}
	for _, flag := range []string{"-p", "--output-format stream-json", "--verbose", "--strict-mcp-config", "--permission-mode acceptEdits", "--model haiku"} {
		if !strings.Contains(res.Text, flag) {
			t.Errorf("dòng lệnh thiếu %q: %s", flag, res.Text)
		}
	}
	if strings.Contains(res.Text, "--resume") || !strings.Contains(res.Text, "prompt=[làm việc này]") {
		t.Errorf("lần chạy đầu không được có --resume và prompt phải đi qua stdin: %s", res.Text)
	}
	got := strings.Join(sink.events, "\n")
	for _, line := range []string{"system: Claude Code bắt đầu · model claude-haiku-5-5", "text: Để mình xem.", `tool: Write {"file_path":"a.txt"}`, "tool_result: đã ghi a.txt", "text: Xong."} {
		if !strings.Contains(got, line) {
			t.Errorf("log thiếu %q:\n%s", line, got)
		}
	}
}

// Nút Tóm gọn: gửi lệnh /compact vào phiên đang có, báo bằng một sự kiện compact kèm bản tóm tắt, và tính token của
// lần gọi model từ modelUsage vì usage của lượt này toàn số 0.
func TestClaudeManualCompact(t *testing.T) {
	dir := t.TempDir()
	sink := &recSink{}
	req := Request{Workdir: dir, Model: "haiku", SessionID: "phien-cu", Compact: true, System: "lời dặn của phiên"}
	res, err := fake(t, "compact").Run(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Phiên nối lại: total_cost_usd (0.002) và modelUsage là số cộng dồn của cả phiên; lượt này chỉ tính phần của riêng
	// nó ở model_usage_since_last_result.
	want := Usage{Input: 2002, Cached: 7139, Output: 1131, Cost: 0.0008, Context: 1082, ContextLimit: 200000}
	if res.Usage != want || sink.usage != want || res.SessionID != "phien-moi" {
		t.Fatalf("kết quả: %+v (sink %+v)", res, sink.usage)
	}
	if len(sink.events) != 1 || sink.events[0] != "compact: Đã tóm gọn phần cũ của phiên (khoảng 7.146 → 1.082 token).\n\nSummary:\n1. Người dùng chốt 3 task." {
		t.Fatalf("sự kiện: %q", sink.events)
	}
	input, _ := os.ReadFile(filepath.Join(dir, "fake-claude-input.txt"))
	if !strings.Contains(string(input), "--resume phien-cu") || !strings.HasSuffix(string(input), "\n/compact "+compactFocus) {
		t.Fatalf("lượt tóm gọn phải gửi đúng lệnh /compact vào phiên cũ, không kèm lời dặn: %s", input)
	}

	// Task tóm gọn bản sao phiên của task trước: chép sang phiên mới rồi tóm gọn, với lời dặn của riêng nó.
	fork := Request{Workdir: dir, SessionID: "phien-goc", ForkSession: true, Compact: true, CompactFocus: "giữ lại tên file"}
	if res, err = fake(t, "compact").Run(context.Background(), fork, &recSink{}); err != nil || res.SessionID != "phien-moi" {
		t.Fatalf("tóm gọn bản sao: phiên %q, lỗi %v", res.SessionID, err)
	}
	input, _ = os.ReadFile(filepath.Join(dir, "fake-claude-input.txt"))
	if !strings.Contains(string(input), "--resume phien-goc --fork-session") || !strings.HasSuffix(string(input), "\n/compact giữ lại tên file") {
		t.Fatalf("lượt tóm gọn bản sao: %s", input)
	}

	req.SessionID = ""
	if _, err := fake(t, "compact").Run(context.Background(), req, &recSink{}); err == nil {
		t.Fatal("phiên chưa có gì thì phải báo lỗi")
	}
	req.SessionID = "phien-cu"
	if _, err := fake(t, "nocompact").Run(context.Background(), req, &recSink{}); err == nil || !strings.Contains(err.Error(), "Not enough messages") {
		t.Fatalf("Claude Code không tóm gọn thì phải báo lỗi: %v", err)
	}
}

// Claude Code tự tóm gọn giữa lượt: workbench báo lại và mức đầy ngữ cảnh lấy theo lần gọi model sau đó của agent
// chính, không lấy theo agent con.
func TestClaudeReportsAutoCompaction(t *testing.T) {
	sink := &recSink{}
	res, err := fake(t, "autocompact").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "làm tiếp"}, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Usage.Context != 12025 || res.Usage.ContextLimit != 200000 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	got := strings.Join(sink.events, "\n")
	want := "text: Đang làm.\ncompact: Ngữ cảnh gần đầy nên Claude Code đã tự tóm gọn phần cũ của phiên (khoảng 151.013 → 9.000 token).\n\nSummary: việc đang làm dở.\ntext: agent con\ntext: Xong."
	if !strings.HasSuffix(got, want) || strings.Count(got, "Claude Code bắt đầu") != 1 {
		t.Fatalf("log:\n%s", got)
	}
}

func TestClaudeResumeFlag(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "tiếp", SessionID: "phien-cu"}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--resume phien-cu") || strings.Contains(res.Text, "--model") || strings.Contains(res.Text, "--effort") || strings.Contains(res.Text, "--fork-session") {
		t.Fatalf("dòng lệnh: %s", res.Text)
	}
}

// Chép phiên của task khác: nối lại phiên gốc kèm --fork-session, và id phiên trả về là của phiên mới.
func TestClaudeForkSession(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "việc mới", SessionID: "phien-goc", ForkSession: true}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--resume phien-goc --fork-session") || res.SessionID != "phien-moi" {
		t.Fatalf("dòng lệnh: %s, phiên trả về %q", res.Text, res.SessionID)
	}
	// Claude Code không chạy được (không báo phiên mới nào): không được trả lại id của phiên gốc.
	broken := Claude{Bin: filepath.Join(t.TempDir(), "khong-co-claude")}
	if res, err = broken.Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "việc mới", SessionID: "phien-goc", ForkSession: true}, &recSink{}); err == nil || res.SessionID != "" {
		t.Fatalf("lỗi trước khi có phiên mới: %v, phiên trả về %q", err, res.SessionID)
	}
}

// Mức effort đã chọn đi thành tùy chọn --effort; không chọn thì không gửi gì. Bản Claude Code không nhận tùy chọn đó
// thì lỗi nói rõ phải làm gì.
func TestClaudeEffortFlag(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "làm", Model: "opus", Effort: "xhigh"}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--model opus --effort xhigh") {
		t.Fatalf("dòng lệnh: %s", res.Text)
	}
	_, err = fake(t, "noeffort").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "làm", Effort: "xhigh"}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), `không nhận mức effort "xhigh"`) || !strings.Contains(err.Error(), "cập nhật Claude Code") {
		t.Fatalf("lỗi khi Claude Code không có --effort: %v", err)
	}
	if _, err = fake(t, "noeffort").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "làm"}, &recSink{}); err == nil || strings.Contains(err.Error(), "mức effort") {
		t.Fatalf("không chọn effort thì giữ lỗi gốc: %v", err)
	}
}

// Phiên chat: lời dặn đi trước tin nhắn đầu của phiên mới (phiên nối lại thì không lặp lại), thư mục file đính kèm được
// mở thêm bằng --add-dir.
func TestClaudeSystemPrefaceAndAddDirs(t *testing.T) {
	req := Request{Workdir: t.TempDir(), Prompt: "xin chào", System: "Bạn đang trò chuyện.", AddDirs: []string{"thu-muc-a", "thu-muc-b"}}
	res, err := fake(t, "ok").Run(context.Background(), req, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--add-dir thu-muc-a --add-dir thu-muc-b") || !strings.Contains(res.Text, "prompt=[Bạn đang trò chuyện.\n\n---\n\nxin chào]") {
		t.Fatalf("phiên mới: %s", res.Text)
	}
	req.SessionID = "phien-cu"
	if res, err = fake(t, "ok").Run(context.Background(), req, &recSink{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "prompt=[xin chào]") {
		t.Fatalf("phiên nối lại không được lặp lời dặn: %s", res.Text)
	}
}

// Lượt hỏi đáp một lần (viết lại nội dung): không tool, không skill và lệnh, không lưu phiên; lời dặn đi qua file và
// thay hẳn lời dặn mặc định chứ không ghép vào tin nhắn. File tạm được xóa sau khi chạy.
func TestClaudeOneShot(t *testing.T) {
	req := Request{Workdir: t.TempDir(), Prompt: "viết lại đoạn này", System: "Chỉ viết lại.", Model: "haiku", OneShot: true, Tools: []string{}}
	res, err := fake(t, "ok").Run(context.Background(), req, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--tools  ", "--disable-slash-commands", "--no-session-persistence", "--system-prompt-file ", "system=<Chỉ viết lại.>", "prompt=[viết lại đoạn này]"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("dòng lệnh thiếu %q: %s", want, res.Text)
		}
	}
	if strings.Contains(res.Text, "--allowedTools") || strings.Contains(res.Text, "--resume") {
		t.Errorf("lượt một lần không cấp tool và không nối phiên: %s", res.Text)
	}
	_, after, _ := strings.Cut(res.Text, "--system-prompt-file ")
	path, _, _ := strings.Cut(after, " ")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("file lời dặn tạm %s phải được xóa sau khi chạy (err=%v)", path, err)
	}
}

// AllTools cấp sẵn mọi tool trong một cờ --allowedTools; tắt thì không cấp gì thêm, kể cả khi AllowCommands bật
// (cờ đó chỉ dành cho provider chuẩn OpenAI).
func TestClaudeAllToolsFlag(t *testing.T) {
	run := func(req Request) string {
		req.Workdir, req.Prompt = t.TempDir(), "p"
		res, err := fake(t, "ok").Run(context.Background(), req, &recSink{})
		if err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	on := run(Request{AllTools: true})
	if !strings.Contains(on, "--permission-mode acceptEdits --allowedTools "+strings.Join(claudeTools, ",")) {
		t.Fatalf("bật mọi tool: %s", on)
	}
	for _, tool := range []string{"Bash", "PowerShell", "WebSearch", "WebFetch", "Task", "Read", "Edit", "Write"} {
		if !slices.Contains(claudeTools, tool) {
			t.Errorf("danh sách tool thiếu %s", tool)
		}
	}
	for _, off := range []string{run(Request{}), run(Request{AllowCommands: true})} {
		if strings.Contains(off, "--allowedTools") || !strings.Contains(off, "--permission-mode acceptEdits") {
			t.Fatalf("tắt mọi tool thì chỉ còn acceptEdits: %s", off)
		}
	}
}

// Chrome bật --chrome và cấp sẵn tool trình duyệt; vẫn giữ --strict-mcp-config để không nạp MCP server cá nhân.
func TestClaudeChromeFlag(t *testing.T) {
	run := func(req Request) string {
		req.Workdir, req.Prompt = t.TempDir(), "p"
		res, err := fake(t, "ok").Run(context.Background(), req, &recSink{})
		if err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	if off := run(Request{AllTools: true}); strings.Contains(off, "--chrome") || strings.Contains(off, chromeTools) {
		t.Fatalf("mặc định không bật Chrome: %s", off)
	}
	both := run(Request{AllTools: true, Chrome: true})
	if !strings.Contains(both, "--strict-mcp-config") || !strings.Contains(both, "--chrome --allowedTools "+strings.Join(claudeTools, ",")+","+chromeTools) {
		t.Fatalf("bật Chrome cùng mọi tool: %s", both)
	}
	if only := run(Request{Chrome: true}); !strings.Contains(only, "--chrome --allowedTools "+chromeTools) || strings.Contains(only, "Bash") {
		t.Fatalf("chỉ bật Chrome: %s", only)
	}
}

// Phiên cần nối lại đã bị dọn: báo bằng ErrSessionGone và không trả lại id phiên cũ, để task hay phiên chat không nối
// lại mãi một phiên không còn. Lỗi khác trên phiên đang nối thì vẫn giữ id phiên.
func TestClaudeSessionGone(t *testing.T) {
	resume := Request{Workdir: t.TempDir(), Prompt: "làm tiếp", SessionID: "phien-cu"}
	for _, mode := range []string{"gone", "gone-stderr"} {
		res, err := fake(t, mode).Run(context.Background(), resume, &recSink{})
		if !errors.Is(err, ErrSessionGone) || res.SessionID != "" || res.Usage.Turns != 0 || !strings.Contains(err.Error(), "phien-cu") {
			t.Fatalf("%s: phiên trả về %q, %d lượt, lỗi %v", mode, res.SessionID, res.Usage.Turns, err)
		}
	}
	fork := resume
	fork.ForkSession = true
	if res, err := fake(t, "gone").Run(context.Background(), fork, &recSink{}); !errors.Is(err, ErrSessionGone) || res.SessionID != "" {
		t.Fatalf("chép một phiên không còn: phiên trả về %q, lỗi %v", res.SessionID, err)
	}
	// Lỗi khác (hết hạn mức, chưa đăng nhập, lỗi cấu hình) không phải mất phiên: giữ id để lần sau nối lại.
	res, err := fake(t, "errors").Run(context.Background(), resume, &recSink{})
	if err == nil || errors.Is(err, ErrSessionGone) || res.SessionID != "phien-cu" || !strings.Contains(err.Error(), "không đọc được cấu hình") {
		t.Fatalf("lỗi khởi động khác: phiên trả về %q, lỗi %v", res.SessionID, err)
	}
	res, err = fake(t, "silent").Run(context.Background(), resume, &recSink{})
	if err == nil || errors.Is(err, ErrSessionGone) || res.SessionID == "" {
		t.Fatalf("chưa đăng nhập: phiên trả về %q, lỗi %v", res.SessionID, err)
	}
	// Không nối phiên nào thì câu báo đó (nếu có) không được coi là mất phiên.
	if _, err = fake(t, "gone-stderr").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{}); err == nil || errors.Is(err, ErrSessionGone) {
		t.Fatalf("không nối phiên nào: %v", err)
	}
}

func TestClaudeReportsErrors(t *testing.T) {
	res, err := fake(t, "error").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), "hết hạn mức") || res.SessionID != "phien-moi" {
		t.Fatalf("result lỗi: %+v %v", res, err)
	}
	_, err = fake(t, "silent").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), "chưa đăng nhập") {
		t.Fatalf("tiến trình thoát mà không có result phải báo stderr: %v", err)
	}
	_, err = Claude{Bin: "lenh-khong-ton-tai-xyz"}.Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{})
	if err == nil || !strings.Contains(err.Error(), "không chạy được") {
		t.Fatalf("không có lệnh claude: %v", err)
	}
}

func TestClaudeIsKilledAtMaxTurnsAndOnCancel(t *testing.T) {
	start := time.Now()
	sink := &recSink{}
	res, err := fake(t, "hang").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p", MaxTurns: 2}, sink)
	if !errors.Is(err, ErrMaxTurns) {
		t.Fatalf("muốn ErrMaxTurns, nhận %v", err)
	}
	// Token ra của m1 được ước lượng từ 400 byte nội dung (100 token) thay vì con số 1 do sự kiện báo.
	if res.Usage.Turns != 3 || res.Usage.Input != 1030 || res.Usage.Cached != 2000 || res.Usage.Output != 102 || res.SessionID != "phien-moi" {
		t.Fatalf("mức dùng tạm tính khi bị dừng: %+v", res)
	}

	errStop := errors.New("người dùng dừng")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(500*time.Millisecond, func() { cancel(errStop) })
	_, err = fake(t, "hang").Run(ctx, Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{})
	if !errors.Is(err, errStop) {
		t.Fatalf("muốn lỗi là lý do hủy, nhận %v", err)
	}
	if elapsed := time.Since(start); elapsed > 40*time.Second {
		t.Fatalf("tiến trình treo không bị dừng kịp: %v", elapsed)
	}
}

func TestClaudeCrewStepLimitsToolsAndLoadsMCP(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "review", Model: "haiku", AllTools: true,
		Tools: []string{"Read", "Glob", "Grep"}, MCPConfig: "mcp.json", MCPTools: []string{CallCrewTool},
	}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--tools Read,Glob,Grep", "--allowedTools Read,Glob,Grep,mcp__workbench__call_crew", "--mcp-config mcp.json", "--strict-mcp-config"} {
		if !strings.Contains(res.Text, flag) {
			t.Errorf("dòng lệnh thiếu %q: %s", flag, res.Text)
		}
	}
	if strings.Contains(res.Text, "Bash") || strings.Contains(res.Text, "Write") {
		t.Errorf("danh sách tool của agent thay cho cài đặt dùng mọi tool: %s", res.Text)
	}

	// Agent không có quyền nào: phiên không có tool dựng sẵn nào.
	res, err = fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "tóm tắt", Tools: []string{}}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--tools ]") || strings.Contains(res.Text, "--allowedTools") {
		t.Errorf("dòng lệnh: %s", res.Text)
	}
}

func TestCrewToolsFollowAgentPermissions(t *testing.T) {
	for _, tc := range []struct {
		groups   []string
		allTools bool
		want     string
	}{
		{nil, false, ""},
		{[]string{"read"}, false, "Read,Glob,Grep"},
		{[]string{"read", "write", "commands"}, false, "Read,Glob,Grep,Edit,Write,NotebookEdit"},
		{[]string{"read"}, true, "Read,Glob,Grep,WebSearch,WebFetch"},
		{[]string{"write", "commands"}, true, "Edit,Write,NotebookEdit,Bash,PowerShell,Monitor,WebSearch,WebFetch"},
		{[]string{"read", "write", "commands"}, true, strings.Join(claudeTools, ",")},
	} {
		got := CrewTools(tc.groups, tc.allTools)
		if got == nil || strings.Join(got, ",") != tc.want {
			t.Errorf("CrewTools(%v, %t) = %v, cần %s", tc.groups, tc.allTools, got, tc.want)
		}
	}
}
