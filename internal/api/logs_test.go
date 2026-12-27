package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
)

type logsOut struct {
	Dir     string   `json:"dir"`
	Day     string   `json:"day"`
	Lines   []string `json:"lines"`
	Matched int      `json:"matched"`
	Days    []string `json:"days"`
	Note    string   `json:"note"`
}

func (l logsOut) text() string { return strings.Join(l.Lines, "\n") }

// Log chi tiết ghi lại lần chạy, lời gọi MCP và request API; agent đọc được qua tool get_logs, giao diện qua /api/logs.
func TestLogsAreWrittenAndReadable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := applog.Open(dir, 14); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(applog.Close)
	e := newEnv(t)
	projectID, claudeID, _ := e.seed()
	var first, second detail
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc một", "prompt": "tạo out.txt", "projectId": projectID, "providerId": claudeID, "run": true}, &first.Task)
	e.waitStatus(first.Task.ID, store.StatusReview)
	e.call("POST", "/api/tasks/"+itoa(first.Task.ID)+"/accept", nil, nil)
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc hai", "prompt": "x", "projectId": projectID, "providerId": claudeID, "run": true}, &second.Task)
	e.waitStatus(second.Task.ID, store.StatusReview)
	e.call("POST", "/api/tasks", map[string]any{"prompt": "thiếu tiêu đề"}, nil)

	c := e.mcp(MCPPath, "codex-test")
	c.tool("create_task", map[string]any{"prompt": "thiếu tiêu đề"}, nil)
	one := "task #" + itoa(first.Task.ID)

	// Mặc định từ mức info: có lần chạy bắt đầu, kết thúc; không có từng sự kiện của agent.
	var logs logsOut
	text, failed := c.tool("get_logs", nil, &logs)
	if failed || logs.Day == "" || len(logs.Days) != 1 || logs.Matched != len(logs.Lines) {
		t.Fatalf("get_logs: failed=%v %s", failed, text)
	}
	for _, want := range []string{
		"INFO  [nhật ký] run.started " + one + ": Bắt đầu lần chạy",
		"INFO  [lần chạy] " + one + " lần chạy #1 kết thúc: succeeded sau ",
		"INFO  [nhật ký] task.accepted " + one,
		"WARN  [api] POST /api/tasks → 400",
		"WARN  [mcp] Agent ngoài (codex-test) gọi create_task: lỗi sau ",
	} {
		if !strings.Contains(logs.text(), want) {
			t.Errorf("log thiếu %q:\n%s", want, logs.text())
		}
	}
	if strings.Contains(logs.text(), "DEBUG") {
		t.Errorf("mức mặc định không gồm debug:\n%s", logs.text())
	}

	// Mức debug có từng sự kiện của agent và request API thành công; lọc theo task chỉ còn dòng của task đó.
	if text, failed = c.tool("get_logs", map[string]any{"level": "debug", "task": first.Task.ID}, &logs); failed || len(logs.Lines) == 0 ||
		!strings.Contains(logs.text(), "DEBUG [lần chạy] "+one+" lần chạy #1 text: đang làm: Việc một ⏎  ⏎ tạo out.txt") {
		t.Fatalf("get_logs debug theo task: failed=%v %s", failed, text)
	}
	for _, line := range logs.Lines {
		if !strings.Contains(line, one) {
			t.Errorf("lọc theo task #%d mà có dòng khác: %s", first.Task.ID, line)
		}
	}
	if text, failed = c.tool("get_logs", map[string]any{"level": "DEBUG", "q": "api post accept"}, &logs); failed || len(logs.Lines) != 1 ||
		!strings.Contains(logs.Lines[0], "DEBUG [api] POST /api/tasks/"+itoa(first.Task.ID)+"/accept → 200") {
		t.Errorf("get_logs theo từ khóa: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_logs", map[string]any{"level": "error"}, &logs); failed || len(logs.Lines) != 0 {
		t.Errorf("không có lỗi nào mà mức error vẫn có dòng: %s", text)
	}
	if text, failed = c.tool("get_logs", map[string]any{"level": "debug", "limit": 3}, &logs); failed || len(logs.Lines) != 3 || logs.Matched <= 3 ||
		!strings.Contains(logs.Note, "chỉ trả 3 dòng mới nhất") {
		t.Errorf("get_logs có giới hạn: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_logs", map[string]any{"date": "2001-01-01"}, &logs); failed || len(logs.Lines) != 0 || len(logs.Days) != 1 {
		t.Errorf("ngày không có log: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_logs", map[string]any{"level": "chi-tiet"}, nil); !failed || !strings.Contains(text, "level phải là") {
		t.Errorf("mức sai: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_logs", map[string]any{"date": "hôm qua"}, nil); !failed || !strings.Contains(text, "YYYY-MM-DD") {
		t.Errorf("ngày sai dạng: failed=%v %s", failed, text)
	}
	// Chính lời gọi get_logs cũng được ghi lại.
	if c.tool("get_logs", map[string]any{"q": "gọi get_logs"}, &logs); len(logs.Lines) == 0 || !strings.Contains(logs.text(), "INFO  [mcp] Agent ngoài (codex-test) gọi get_logs: được") {
		t.Errorf("lời gọi MCP phải được ghi log:\n%s", logs.text())
	}

	// Giao diện đọc cùng dữ liệu và mở được thư mục log.
	if code := e.call("GET", "/api/logs?level=warn&q=mcp", nil, &logs); code != http.StatusOK || logs.Dir != dir || len(logs.Lines) == 0 {
		t.Errorf("GET /api/logs: HTTP %d %+v", code, logs)
	}
	if code := e.call("GET", "/api/logs?level=sai", nil, nil); code != http.StatusBadRequest {
		t.Errorf("GET /api/logs mức sai: HTTP %d", code)
	}
	opened := ""
	e.eng.SetOpener(func(path string) error {
		opened = path
		return nil
	})
	var out struct{ Path string }
	if code := e.call("POST", "/api/logs/open", nil, &out); code != http.StatusOK || out.Path != dir || opened != dir {
		t.Errorf("mở thư mục log: HTTP %d %q, đã mở %q", code, out.Path, opened)
	}
}

// Bản không ghi log ra file (ví dụ khi không tạo được thư mục log): tool vẫn trả lời, nói rõ là không có log.
func TestLogsWithoutLogFile(t *testing.T) {
	e := newEnv(t)
	c := e.mcp(MCPPath, "codex-test")
	var logs logsOut
	if text, failed := c.tool("get_logs", nil, &logs); failed || len(logs.Lines) != 0 || !strings.Contains(logs.Note, "không ghi log ra file") {
		t.Errorf("get_logs khi không có file log: failed=%v %s", failed, text)
	}
	if code := e.call("POST", "/api/logs/open", nil, nil); code != http.StatusBadRequest {
		t.Errorf("mở thư mục log khi không có: HTTP %d", code)
	}
}

// Task đang chạy trả kèm tiến độ cho giao diện và cho agent hỏi qua MCP; chạy xong thì không còn.
func TestRunningTaskReportsProgress(t *testing.T) {
	started, proceed := make(chan struct{}), make(chan struct{})
	slow := &chatRunner{reply: func(_ int, ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		sink.Event(runner.EventStep, "Bước 1/2 · Lập trình viên\nViết code")
		sink.Event(runner.EventTool, `Read {"file":"a.go"}`)
		u := runner.Usage{Input: 200, Output: 40, Turns: 3}
		sink.Usage(u)
		close(started)
		select {
		case <-proceed:
		case <-ctx.Done():
			return runner.Result{Usage: u}, context.Cause(ctx)
		}
		return runner.Result{Text: "Xong.", Usage: u}, nil
	}}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: slow, store.KindCrew: fakeRunner{}})
	projectID, claudeID, _ := e.seed()
	var made detail
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc dài", "prompt": "x", "projectId": projectID, "providerId": claudeID, "run": true}, &made.Task)
	<-started

	var view struct {
		Task struct {
			Status   string           `json:"status"`
			Progress *engine.Progress `json:"progress"`
		} `json:"task"`
	}
	e.call("GET", "/api/tasks/"+itoa(made.Task.ID), nil, &view)
	p := view.Task.Progress
	if view.Task.Status != store.StatusRunning || p == nil || p.Step != 1 || p.Steps != 2 || p.Role != "Lập trình viên" || p.Doing != `gọi Read {"file":"a.go"}` ||
		p.Turns != 3 || p.Tokens != 240 || p.Stalled || p.Looping || p.StallMinutes != 10 || p.StartedAt.IsZero() || p.LastEventAt.IsZero() {
		t.Fatalf("tiến độ của task đang chạy: %+v", p)
	}
	var list struct {
		Tasks []struct {
			ID       int64            `json:"id"`
			Progress *engine.Progress `json:"progress"`
		} `json:"tasks"`
	}
	e.call("GET", "/api/tasks", nil, &list)
	if len(list.Tasks) != 1 || list.Tasks[0].Progress == nil || list.Tasks[0].Progress.Step != 1 {
		t.Errorf("bảng task phải có tiến độ: %+v", list.Tasks)
	}
	c := e.mcp(MCPPath, "codex-test")
	var got struct {
		Progress map[string]json.RawMessage `json:"progress"`
	}
	if text, failed := c.tool("get_task", map[string]any{"id": made.Task.ID}, &got); failed || string(got.Progress["step"]) != "1" || string(got.Progress["stalled"]) != "false" ||
		got.Progress["secondsSinceLastActivity"] == nil || string(got.Progress["doing"]) != `"gọi Read {\"file\":\"a.go\"}"` {
		t.Errorf("get_task của task đang chạy: failed=%v %s", failed, text)
	}

	close(proceed)
	e.waitStatus(made.Task.ID, store.StatusReview)
	e.call("GET", "/api/tasks/"+itoa(made.Task.ID), nil, &view)
	if view.Task.Progress != nil {
		t.Errorf("task chạy xong mà vẫn có tiến độ: %+v", view.Task.Progress)
	}
	if text, _ := c.tool("get_task", map[string]any{"id": made.Task.ID}, nil); strings.Contains(text, `"progress"`) {
		t.Errorf("get_task của task đã xong không có tiến độ: %s", text)
	}
}

func TestStuckWarningSettings(t *testing.T) {
	e := newEnv(t)
	var set store.Settings
	if code := e.call("GET", "/api/settings", nil, &set); code != http.StatusOK || set.StallMinutes != 10 || set.LoopRepeats != 5 {
		t.Fatalf("mặc định: HTTP %d %+v", code, set)
	}
	for _, bad := range []map[string]any{{"stallMinutes": -1}, {"stallMinutes": 1441}, {"loopRepeats": 1}, {"loopRepeats": -2}, {"loopRepeats": 101}} {
		if code := e.call("PUT", "/api/settings", bad, nil); code != http.StatusBadRequest {
			t.Errorf("cài đặt sai %v: HTTP %d", bad, code)
		}
	}
	if code := e.call("PUT", "/api/settings", map[string]any{"stallMinutes": 0, "loopRepeats": 8}, &set); code != http.StatusOK || set.StallMinutes != 0 || set.LoopRepeats != 8 || set.MaxTurns != 50 {
		t.Errorf("lưu cài đặt: HTTP %d %+v", code, set)
	}
	activity, _ := e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || !strings.Contains(activity[0].Message, "cảnh báo khi im lặng 0 phút, cảnh báo khi lặp 8 lần") {
		t.Errorf("nhật ký: %+v", activity)
	}
}
