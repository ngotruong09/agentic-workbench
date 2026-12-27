package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	usage := func(in, create, read, out int) string {
		return fmt.Sprintf(`{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}`, in, create, read, out)
	}
	assistant := func(id, content, u string) {
		fmt.Printf(`{"type":"assistant","message":{"id":%q,"content":[%s],"usage":%s}}`+"\n", id, content, u)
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
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"num_turns":2,"total_cost_usd":0.0123,"session_id":"phien-moi","result":"args=[%s] prompt=[%s]","usage":%s}`+"\n",
			args, strings.ReplaceAll(strings.TrimSpace(string(prompt)), "\n", `\n`), usage(15, 1000, 11000, 240))
	case "error":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"hết hạn mức","session_id":"phien-moi","usage":` + usage(1, 0, 0, 0) + `}`)
	case "silent":
		fmt.Fprintln(os.Stderr, "chưa đăng nhập")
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
	want := Usage{Input: 1015, Cached: 11000, Output: 240, Cost: 0.0123, Turns: 2}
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

func TestClaudeResumeFlag(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "tiếp", SessionID: "phien-cu"}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "--resume phien-cu") || strings.Contains(res.Text, "--model") {
		t.Fatalf("dòng lệnh: %s", res.Text)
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
