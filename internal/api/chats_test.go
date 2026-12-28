package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/xlsx"
)

// chatRunner đóng vai agent của phiên chat: ghi lại mọi yêu cầu nhận được và trả lời theo kịch bản của bài thử.
type chatRunner struct {
	mu    sync.Mutex
	reqs  []runner.Request
	reply func(n int, ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error)
}

func (c *chatRunner) Run(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	n := len(c.reqs)
	c.mu.Unlock()
	return c.reply(n, ctx, req, sink)
}

func (c *chatRunner) last() runner.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reqs[len(c.reqs)-1]
}

// say trả lời một câu, như runner thật: lời của agent đi qua sink, kèm mức dùng và id phiên để nối lại.
func say(text string) func(int, context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(_ int, _ context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		sink.Event(runner.EventSystem, "Bắt đầu")
		sink.Event(runner.EventTool, "Read {}")
		sink.Event(runner.EventToolResult, "nội dung file")
		sink.Event(runner.EventText, text)
		u := runner.Usage{Input: 100, Cached: 40, Output: 20, Cost: 0.01, Turns: 1}
		sink.Usage(u)
		return runner.Result{Text: text, SessionID: "phien-chat", Usage: u}, nil
	}
}

type chatView struct {
	Chat     store.Chat `json:"chat"`
	Messages []struct {
		store.ChatMessage
		Proposal *struct {
			Rows []struct {
				Line     int      `json:"line"`
				Title    string   `json:"title"`
				Assignee string   `json:"assignee"`
				Errors   []string `json:"errors"`
				Backlog  []int64  `json:"backlog"`
			} `json:"rows"`
			Valid   int    `json:"valid"`
			Invalid int    `json:"invalid"`
			Error   string `json:"error"`
		} `json:"proposal"`
		Created *chatCreated `json:"created"`
	} `json:"messages"`
}

// waitChat chờ agent trả lời xong rồi trả về phiên và mọi tin nhắn.
func (e *env) waitChat(id int64) chatView {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var v chatView
		if code := e.call("GET", "/api/chats/"+itoa(id), nil, &v); code != http.StatusOK {
			e.t.Fatalf("đọc phiên chat #%d: HTTP %d", id, code)
		}
		if v.Chat.Status == store.ChatIdle {
			return v
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("phiên chat #%d vẫn đang trả lời", id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func b64(raw []byte) string { return base64.StdEncoding.EncodeToString(raw) }

var tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func TestChatSessionFilesAndTasks(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindCrew: fakeRunner{}})
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub)
	var crew store.Crew
	if code := e.call("POST", "/api/crews", crewBody("Dev-UAT", hub.ID), &crew); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}
	e.call("POST", "/api/skills", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil)

	// Tạo phiên: thiếu model thì lấy model đầu của provider; model lạ hoặc provider lạ bị từ chối.
	var bad struct{ Error string }
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "model": "khong-co"}, &bad); code != http.StatusBadRequest {
		t.Errorf("model lạ: HTTP %d", code)
	}
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": 999}, &bad); code != http.StatusBadRequest {
		t.Errorf("provider lạ: HTTP %d", code)
	}
	var chat store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "projectId": projectID}, &chat); code != http.StatusCreated ||
		chat.Model != "sonnet" || chat.ProjectName != "repo" || chat.Status != store.ChatIdle || chat.ProviderKind != store.KindClaudeCLI {
		t.Fatalf("tạo phiên: HTTP %d %+v", code, chat)
	}
	base := "/api/chats/" + itoa(chat.ID)

	// Tin nhắn đầu kèm file chữ, ảnh và Excel.
	var sheet bytes.Buffer
	if err := xlsx.Write(&sheet, "Số liệu", []xlsx.Column{{Title: "Hạng mục"}, {Title: "Số"}}, [][]xlsx.Cell{{xlsx.Text("Doanh thu"), xlsx.Int(42)}}); err != nil {
		t.Fatal(err)
	}
	if code := e.call("POST", base+"/messages", map[string]any{"text": "   "}, &bad); code != http.StatusBadRequest {
		t.Errorf("tin nhắn trống: HTTP %d", code)
	}
	var sent store.ChatMessage
	code := e.call("POST", base+"/messages", map[string]any{"text": "  Xin chào,\n xem giúp các file này  ", "files": []map[string]string{
		{"name": `C:\Tải về\ghi chú.txt`, "data": b64([]byte("việc cần làm: A, B"))},
		{"name": "../../ảnh: màn hình?.png", "data": b64(tinyPNG)},
		{"name": "số liệu.xlsx", "data": b64(sheet.Bytes())},
	}}, &sent)
	if code != http.StatusCreated || sent.Kind != store.ChatUser || !slices.Equal(sent.Files, []string{"ghi chú.txt", "ảnh_ màn hình_.png", "số liệu.xlsx"}) {
		t.Fatalf("gửi tin nhắn: HTTP %d %+v", code, sent)
	}
	v := e.waitChat(chat.ID)
	if v.Chat.Title != "Xin chào, xem giúp các file này" || v.Chat.Tokens != 120 || v.Chat.Cost != 0.01 || v.Chat.Error != "" {
		t.Errorf("phiên sau lượt đầu = %+v", v.Chat)
	}
	kinds := []string{}
	for _, m := range v.Messages {
		kinds = append(kinds, m.Kind)
	}
	if !slices.Equal(kinds, []string{"user", "system", "tool", "tool_result", "text"}) || v.Messages[4].Content != "Chào bạn." || v.Messages[4].Proposal != nil {
		t.Fatalf("tin nhắn của phiên: %v %+v", kinds, v.Messages)
	}

	// Agent chạy trong thư mục project, chỉ có tool đọc, được đọc thêm thư mục của phiên; lời dặn của phiên đi kèm.
	req := agent.last()
	chatDir := e.eng.ChatDir(chat.ID)
	project, err := e.st.GetProject(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if req.Workdir != project.RepoPath || !req.ReadOnly || req.SessionID != "" || req.Model != "sonnet" || !slices.Equal(req.AddDirs, []string{chatDir}) {
		t.Errorf("yêu cầu gửi agent: workdir %q readOnly %v session %q model %q addDirs %v", req.Workdir, req.ReadOnly, req.SessionID, req.Model, req.AddDirs)
	}
	// Phiên được nạp sẵn MCP server của workbench, tự khai là phiên chat nào để nhật ký ghi đúng.
	if len(req.MCPServers) != 1 || req.MCPServers[0].Name != "workbench" || req.MCPServers[0].Config["type"] != "http" ||
		req.MCPServers[0].Config["url"] != e.srv.URL+MCPPath+"?from=chat-"+itoa(chat.ID) || req.Extra != nil || !strings.Contains(req.System, "tool của Workbench") {
		t.Errorf("MCP server của phiên: %+v", req.MCPServers)
	}
	for _, tool := range []string{"Edit", "Write", "Bash", "PowerShell"} {
		if slices.Contains(req.Tools, tool) {
			t.Errorf("phiên chat không được có tool %s: %v", tool, req.Tools)
		}
	}
	if !slices.Contains(req.Tools, "Read") || !strings.Contains(req.System, "chỉ có quyền đọc") || !strings.Contains(req.System, `project "repo"`) {
		t.Errorf("tool %v, lời dặn %q", req.Tools, req.System)
	}
	textCopy := filepath.Join(e.eng.ChatTextDir(chat.ID), "số liệu.xlsx.txt")
	for _, want := range []string{
		"Xin chào,\n xem giúp các file này", filepath.Join(chatDir, "files", "ghi chú.txt"), filepath.Join(chatDir, "files", "ảnh_ màn hình_.png"), textCopy,
	} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("lời gửi agent thiếu %q:\n%s", want, req.Prompt)
		}
	}
	if strings.Contains(req.Prompt, filepath.Join(chatDir, "files", "số liệu.xlsx")) {
		t.Error("file Excel phải được đưa cho agent dưới dạng bản chữ")
	}
	if got, _ := os.ReadFile(textCopy); !strings.Contains(string(got), "2\tDoanh thu\t42") || !strings.Contains(string(got), `sheet "Số liệu"`) {
		t.Errorf("bản chữ của file Excel = %q", got)
	}

	// Tải file đính kèm: ảnh hiện thẳng, loại khác là file tải về; không ra được ngoài thư mục file của phiên.
	get := func(name string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(e.srv.URL + base + "/files/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}
	if resp, raw := get("ảnh_ màn hình_.png"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(raw, tinyPNG) || resp.Header.Get("Content-Disposition") != "" {
		t.Errorf("ảnh: HTTP %d %v", resp.StatusCode, resp.Header)
	}
	if resp, raw := get("ghi chú.txt"); resp.StatusCode != 200 || resp.Header.Get("Content-Disposition") != "attachment" || string(raw) != "việc cần làm: A, B" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("file chữ: HTTP %d %v", resp.StatusCode, resp.Header)
	}
	for _, name := range []string{"khong-co.txt", "..%2F..%2Fworkbench.db", "..%5Ctext%5Csố liệu.xlsx.txt"} {
		if resp, _ := get(name); resp.StatusCode != http.StatusNotFound {
			t.Errorf("file %q: HTTP %d, muốn 404", name, resp.StatusCode)
		}
	}

	// Tin nhắn sau nối tiếp phiên của agent, không lặp lại file cũ; file trùng tên được đánh số.
	e.call("POST", base+"/messages", map[string]any{"text": "tiếp", "files": []map[string]string{{"name": "ghi chú.txt", "data": b64([]byte("bản hai"))}}}, &sent)
	if !slices.Equal(sent.Files, []string{"ghi chú (2).txt"}) {
		t.Errorf("file trùng tên: %v", sent.Files)
	}
	e.waitChat(chat.ID)
	if req = agent.last(); req.SessionID != "phien-chat" || strings.Contains(req.Prompt, "ảnh_") || !strings.Contains(req.Prompt, "ghi chú (2).txt") {
		t.Errorf("lượt hai: phiên %q, lời gửi %q", req.SessionID, req.Prompt)
	}

	// Đổi tên và model của phiên.
	if code := e.call("PATCH", base, map[string]any{"title": " Kế hoạch tuần ", "model": "haiku"}, &chat); code != http.StatusOK || chat.Title != "Kế hoạch tuần" || chat.Model != "haiku" {
		t.Errorf("sửa phiên: HTTP %d %+v", code, chat)
	}
	if code := e.call("PATCH", base, map[string]any{"model": "khong-co"}, &bad); code != http.StatusBadRequest {
		t.Errorf("đổi sang model lạ: HTTP %d", code)
	}

	// Chốt danh sách task: workbench gửi kèm mẫu và các tên đang có; agent trả về một khối danh sách.
	// Hai mục backlog để agent ghi là nguồn của task; số 99 không phải mục nào nên bị bỏ qua, không chặn việc tạo.
	var idea1, idea2 store.BacklogItem
	e.call("POST", "/api/backlog", map[string]any{"content": "Khách cần đăng nhập"}, &idea1)
	e.call("POST", "/api/backlog", map[string]any{"content": "Hỏi lại khách về hạn"}, &idea2)
	start := time.Now().AddDate(0, 0, 2).Format("02/01/2006") + " 09:00"
	agent.reply = say("Mình chốt ba task:\n\n```workbench-tasks\n" + `[
 {"title": "Viết API đăng nhập", "prompt": "Viết endpoint POST /login, có test.", "assignee": "Cụm Dev-UAT", "project": "repo", "priority": "Cao", "startAt": "` + start + `", "dueDate": "05/06/2031", "skills": ["viet-api"], "backlog": [` + itoa(idea1.ID) + `, 99]},
 {"title": "Gọi khách hàng", "prompt": null, "assignee": "Tôi", "project": "", "priority": "", "startAt": "", "dueDate": "", "skills": [], "backlog": "` + itoa(idea2.ID) + `, #` + itoa(idea1.ID) + `"},
 {"title": "Việc ở project lạ", "assignee": "Cụm Dev-UAT", "project": "khong-co"}
]` + "\n```\n\nBạn xem lại nhé.")
	e.call("POST", base+"/messages", map[string]any{"finalize": true}, &sent)
	if sent.Content != "Chốt danh sách task" {
		t.Errorf("tin nhắn hiện trong phiên khi chốt = %q", sent.Content)
	}
	v = e.waitChat(chat.ID)
	req = agent.last()
	for _, want := range []string{"workbench-tasks", "Cụm Dev-UAT", "hub · m1", "repo", "viet-api", "dd/MM/yyyy HH:mm", `"backlog": []`, "list_backlog"} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("chỉ dẫn chốt task thiếu %q", want)
		}
	}
	if req.Model != "haiku" {
		t.Errorf("model sau khi đổi = %q", req.Model)
	}
	answer := v.Messages[len(v.Messages)-1]
	if answer.Kind != store.ChatText || answer.Content != "Mình chốt ba task:\n\n\n\nBạn xem lại nhé." || answer.Proposal == nil {
		t.Fatalf("câu trả lời có danh sách: %+v", answer)
	}
	p := answer.Proposal
	if p.Error != "" || p.Valid != 2 || p.Invalid != 1 || len(p.Rows) != 3 || p.Rows[0].Assignee != "Cụm Dev-UAT" || len(p.Rows[0].Errors) != 0 ||
		len(p.Rows[2].Errors) != 1 || !strings.Contains(p.Rows[2].Errors[0], `Không có project tên "khong-co"`) {
		t.Fatalf("danh sách đề xuất = %+v", p)
	}
	if !slices.Equal(p.Rows[0].Backlog, []int64{idea1.ID}) || !slices.Equal(p.Rows[1].Backlog, []int64{idea1.ID, idea2.ID}) || len(p.Rows[2].Backlog) != 0 {
		t.Fatalf("mục backlog của từng task đề xuất = %v, %v, %v", p.Rows[0].Backlog, p.Rows[1].Backlog, p.Rows[2].Backlog)
	}

	// Chỉ đọc phần mới: after là id tin nhắn cuối đã có.
	var newer chatView
	e.call("GET", base+"?after="+itoa(answer.ID-1), nil, &newer)
	if len(newer.Messages) != 1 || newer.Messages[0].ID != answer.ID {
		t.Errorf("after: nhận %d tin nhắn", len(newer.Messages))
	}

	// Tạo task: chọn phải task lỗi thì không tạo gì; chọn task đúng thì tạo ở Cần làm; không tạo trùng.
	pick := func(lines ...int) (int, *chatCreated, string) {
		t.Helper()
		var out struct {
			Created *chatCreated `json:"created"`
			Error   string       `json:"error"`
		}
		code := e.call("POST", base+"/tasks", map[string]any{"messageId": answer.ID, "lines": lines}, &out)
		return code, out.Created, out.Error
	}
	if code, _, msg := pick(1, 3); code != http.StatusBadRequest || !strings.Contains(msg, "Task số 3 còn lỗi") {
		t.Errorf("chọn task lỗi: HTTP %d %q", code, msg)
	}
	if code, _, _ := pick(); code != http.StatusBadRequest {
		t.Errorf("không chọn task nào: HTTP %d", code)
	}
	if code, _, _ := pick(9); code != http.StatusBadRequest {
		t.Errorf("task không có trong danh sách: HTTP %d", code)
	}
	if n := e.taskCount(); n != 0 {
		t.Fatalf("chưa xác nhận hợp lệ mà đã có %d task", n)
	}
	code, done, _ := pick(2, 1, 2)
	if code != http.StatusCreated || done == nil || len(done.Tasks) != 2 || done.MessageID != answer.ID {
		t.Fatalf("tạo task: HTTP %d %+v", code, done)
	}
	var list struct {
		Tasks []store.Task `json:"tasks"`
	}
	e.call("GET", "/api/tasks", nil, &list)
	byTitle := map[string]store.Task{}
	for _, task := range list.Tasks {
		byTitle[task.Title] = task
	}
	if task := byTitle["Viết API đăng nhập"]; len(list.Tasks) != 2 || task.Status != store.StatusTodo || task.Assignee != store.AssigneeCrew || task.CrewID == nil || *task.CrewID != crew.ID ||
		task.Priority != store.PriorityHigh || task.StartAt == nil || task.DueDate != "2031-06-05" || !slices.Equal(task.Skills, []string{"viet-api"}) || task.Prompt != "Viết endpoint POST /login, có test." {
		t.Errorf("task của cụm = %+v (%d task)", task, len(list.Tasks))
	}
	if task := byTitle["Gọi khách hàng"]; task.Assignee != store.AssigneeMe || task.Status != store.StatusTodo || task.Prompt != "" {
		t.Errorf("task của tôi = %+v", task)
	}
	// Task tạo từ danh sách được ghi là sinh từ các mục backlog agent nêu; mục vẫn nằm trong backlog.
	var ideas backlogList
	e.call("GET", "/api/backlog", nil, &ideas)
	if len(ideas.Items) != 2 || len(ideas.Items[0].Tasks) != 1 || ideas.Items[0].Tasks[0].Title != "Gọi khách hàng" || len(ideas.Items[1].Tasks) != 2 || ideas.Items[1].Done {
		t.Errorf("backlog sau khi tạo task từ chat = %+v", ideas.Items)
	}
	if code, _, msg := pick(1); code != http.StatusBadRequest || !strings.Contains(msg, "đã được tạo rồi") {
		t.Errorf("tạo lại task đã tạo: HTTP %d %q", code, msg)
	}
	v = e.waitChat(chat.ID)
	if last := v.Messages[len(v.Messages)-1]; last.Kind != store.ChatTasksCreated || last.Created == nil || last.Created.Tasks[0].Line != 1 || last.Content != "" {
		t.Errorf("tin nhắn báo đã tạo task = %+v", last)
	}

	// Token của chat tính vào mức dùng trong ngày và hiện ở trang Mức dùng như một dòng riêng.
	var status struct {
		TokensToday int64 `json:"tokensToday"`
	}
	e.call("GET", "/api/status", nil, &status)
	if status.TokensToday != 360 {
		t.Errorf("token hôm nay = %d, muốn 360 (ba lượt chat)", status.TokensToday)
	}
	var usage struct {
		ByTask []struct {
			TaskID, ChatID int64
			Title          string
			Runs           int
		} `json:"byTask"`
	}
	e.call("GET", "/api/usage", nil, &usage)
	if len(usage.ByTask) != 1 || usage.ByTask[0].ChatID != chat.ID || usage.ByTask[0].TaskID != 0 || usage.ByTask[0].Title != "Kế hoạch tuần" || usage.ByTask[0].Runs != 3 {
		t.Errorf("mức dùng theo task = %+v", usage.ByTask)
	}

	// Chạm trần ngày thì không gửi tiếp được.
	set, _ := e.st.GetSettings(context.Background())
	set.DailyTokenCap = 300
	if err := e.st.SaveSettings(context.Background(), set); err != nil {
		t.Fatal(err)
	}
	if code := e.call("POST", base+"/messages", map[string]any{"text": "nữa"}, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "chạm trần ngày") {
		t.Errorf("gửi khi chạm trần: HTTP %d %q", code, bad.Error)
	}

	var chats struct {
		Chats []store.Chat `json:"chats"`
	}
	e.call("GET", "/api/chats", nil, &chats)
	if len(chats.Chats) != 1 || chats.Chats[0].ID != chat.ID {
		t.Errorf("danh sách phiên = %+v", chats.Chats)
	}
}

func TestChatStopErrorsAndDelete(t *testing.T) {
	started := make(chan struct{}, 4)
	agent := &chatRunner{}
	agent.reply = func(n int, ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		switch n {
		case 1: // treo cho tới khi bị dừng
			sink.Event(runner.EventText, "Đang nghĩ…")
			started <- struct{}{}
			<-ctx.Done()
			return runner.Result{SessionID: "phien-chat", Usage: runner.Usage{Input: 5, Output: 1, Turns: 1}}, context.Cause(ctx)
		case 2: // nối phiên cũ thất bại ngay từ đầu
			return runner.Result{}, errors.New("claude báo lỗi: không thấy phiên")
		}
		return say("Chào lại.")(n, ctx, runner.Request{}, sink)
	}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindCrew: fakeRunner{}})
	_, claudeID, _ := e.seed()
	var chat store.Chat
	e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "title": "Thử dừng"}, &chat)
	base := "/api/chats/" + itoa(chat.ID)
	var bad struct{ Error string }

	e.call("POST", base+"/messages", map[string]any{"text": "câu hỏi dài"}, nil)
	<-started
	var v chatView
	e.call("GET", base, nil, &v)
	if v.Chat.Status != store.ChatRunning {
		t.Fatalf("phiên phải đang trả lời: %+v", v.Chat)
	}
	// Phiên không gắn project thì agent làm việc trong thư mục riêng của phiên.
	if req := agent.last(); req.Workdir != e.eng.ChatDir(chat.ID) || len(req.AddDirs) != 0 || !strings.Contains(req.System, "không gắn với project") {
		t.Errorf("phiên không project: workdir %q addDirs %v", req.Workdir, req.AddDirs)
	}
	if code := e.call("POST", base+"/messages", map[string]any{"text": "chen ngang"}, &bad); code != http.StatusConflict {
		t.Errorf("gửi khi agent đang trả lời: HTTP %d", code)
	}
	if code := e.call("DELETE", base, nil, &bad); code != http.StatusConflict {
		t.Errorf("xóa khi agent đang trả lời: HTTP %d", code)
	}
	var stopped struct{ Stopped bool }
	if code := e.call("POST", base+"/stop", nil, &stopped); code != http.StatusOK || !stopped.Stopped {
		t.Errorf("dừng: HTTP %d %+v", code, stopped)
	}
	v = e.waitChat(chat.ID)
	if last := v.Messages[len(v.Messages)-1]; last.Kind != store.ChatError || last.Content != "Bạn đã dừng lượt trả lời." || v.Chat.Error != last.Content || v.Chat.Tokens != 6 {
		t.Errorf("sau khi dừng: %+v, phiên %+v", last, v.Chat)
	}
	e.call("POST", base+"/stop", nil, &stopped)
	if stopped.Stopped {
		t.Error("không còn gì để dừng")
	}

	// Lượt sau nối phiên cũ nhưng hỏng ngay: phiên của agent bị bỏ, lượt kế tiếp bắt đầu phiên mới.
	e.call("POST", base+"/messages", map[string]any{"text": "tiếp"}, nil)
	v = e.waitChat(chat.ID)
	if agent.last().SessionID != "phien-chat" || v.Chat.Error == "" {
		t.Errorf("lượt hai: phiên %q, lỗi %q", agent.last().SessionID, v.Chat.Error)
	}
	texts := []string{}
	for _, m := range v.Messages {
		texts = append(texts, m.Kind+": "+m.Content)
	}
	if joined := strings.Join(texts, "\n"); !strings.Contains(joined, "system: Không nối lại được phiên làm việc cũ") || !strings.Contains(joined, "error: claude báo lỗi: không thấy phiên") {
		t.Errorf("tin nhắn sau lượt lỗi:\n%s", joined)
	}
	e.call("POST", base+"/messages", map[string]any{"text": "lại"}, nil)
	if v = e.waitChat(chat.ID); agent.last().SessionID != "" || v.Chat.Error != "" {
		t.Errorf("lượt ba phải mở phiên mới: phiên %q, lỗi %q", agent.last().SessionID, v.Chat.Error)
	}

	// Xóa phiên: tin nhắn và thư mục của phiên đi theo.
	dir := e.eng.ChatDir(chat.ID)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("thư mục của phiên: %v", err)
	}
	if code := e.call("DELETE", base, nil, nil); code != http.StatusOK {
		t.Fatalf("xóa phiên: HTTP %d", code)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("thư mục của phiên vẫn còn: %v", err)
	}
	if code := e.call("GET", base, nil, &bad); code != http.StatusNotFound {
		t.Errorf("đọc phiên đã xóa: HTTP %d", code)
	}
}

// Provider chuẩn OpenAI không với tới thư mục file của phiên: file chữ được chép vào tin nhắn, ảnh bị từ chối.
func TestChatWithOpenAIProviderInlinesTextFiles(t *testing.T) {
	agent := &chatRunner{reply: say("Đã đọc.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: fakeRunner{}, store.KindOpenAI: agent, store.KindCrew: fakeRunner{}})
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub)
	var chat store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": hub.ID, "model": "m2"}, &chat); code != http.StatusCreated || chat.ProviderKind != store.KindOpenAI {
		t.Fatalf("tạo phiên: HTTP %d %+v", code, chat)
	}
	base := "/api/chats/" + itoa(chat.ID)
	var bad struct{ Error string }
	if code := e.call("POST", base+"/messages", map[string]any{"text": "xem ảnh", "files": []map[string]string{{"name": "a.png", "data": b64(tinyPNG)}}}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "chỉ nhận file chữ") {
		t.Errorf("gửi ảnh: HTTP %d %q", code, bad.Error)
	}
	big := bytes.Repeat([]byte("a"), 201<<10)
	if code := e.call("POST", base+"/messages", map[string]any{"text": "dài", "files": []map[string]string{{"name": "to.log", "data": b64(big)}}}, &bad); code != http.StatusBadRequest {
		t.Errorf("file chữ quá dài: HTTP %d", code)
	}
	if entries, _ := os.ReadDir(e.eng.ChatFilesDir(chat.ID)); len(entries) != 0 {
		t.Errorf("tin nhắn bị từ chối mà vẫn để lại %d file", len(entries))
	}
	if code := e.call("POST", base+"/messages", map[string]any{"text": "đọc giúp", "files": []map[string]string{{"name": "ghi chú.md", "data": b64([]byte("# Việc\n- A"))}}}, nil); code != http.StatusCreated {
		t.Fatalf("gửi file chữ: HTTP %d", code)
	}
	v := e.waitChat(chat.ID)
	req := agent.last()
	if req.Workdir != e.eng.ChatDir(chat.ID) || !req.ReadOnly || req.Tools != nil || req.Model != "m2" || req.BaseURL != "https://hub/v1" || req.APIKey != "k" ||
		!strings.Contains(req.System, "chỉ có quyền đọc") || strings.Contains(req.System, "tra cứu web") {
		t.Errorf("yêu cầu gửi provider: %+v", req)
	}
	if !strings.Contains(req.Prompt, "--- bắt đầu file ghi chú.md ---\n# Việc\n- A\n--- hết file ghi chú.md ---") {
		t.Errorf("nội dung file phải nằm trong tin nhắn:\n%s", req.Prompt)
	}
	if v.Chat.Title != "đọc giúp" || v.Messages[len(v.Messages)-1].Content != "Đã đọc." {
		t.Errorf("phiên = %+v", v.Chat)
	}

	// Provider chuẩn OpenAI không tự nối MCP: phiên nhận thẳng các tool của workbench và workbench chạy chúng.
	if len(req.Extra) != len(mcpToolsOn(store.DefaultSettings())) || req.MCPServers != nil || !strings.Contains(req.System, "tool của Workbench") {
		t.Fatalf("tool workbench của phiên: %d tool, MCP %v", len(req.Extra), req.MCPServers)
	}
	tool := func(name, args string) string {
		for _, x := range req.Extra {
			if x.Name == name {
				return x.Call(context.Background(), args)
			}
		}
		t.Fatalf("phiên không có tool %s", name)
		return ""
	}
	if out := tool("overview", ""); !strings.Contains(out, `"assignees":["Tôi",`) || !strings.Contains(out, `"hub · m1"`) {
		t.Errorf("overview: %s", out)
	}
	if out := tool("create_task", `{"title": "Việc từ chat", "assignee": "không ai cả"}`); !strings.HasPrefix(out, "error: ") {
		t.Errorf("tạo task sai người nhận phải báo lỗi: %s", out)
	}
	if out := tool("create_task", `{"title": "Việc từ chat"}`); !strings.Contains(out, `"title":"Việc từ chat"`) || !strings.Contains(out, `"status":"todo"`) {
		t.Errorf("create_task: %s", out)
	}
	activity, _ := e.st.ListActivity(context.Background(), 5)
	if len(activity) == 0 || !strings.HasPrefix(activity[0].Message, "Agent của phiên chat #"+itoa(chat.ID)+" tạo task #") {
		t.Errorf("nhật ký: %+v", activity)
	}
}

// Tóm gọn ngữ cảnh: phiên hiện mức đầy ngữ cảnh do runner báo, nút Tóm gọn chạy một lượt riêng không kèm tin nhắn mới,
// và lời báo tóm gọn nằm trong phiên dưới dạng một tin nhắn loại compact.
func TestChatCompactAndContextMeter(t *testing.T) {
	agent := &chatRunner{}
	agent.reply = func(_ int, _ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if req.Compact {
			sink.Event(runner.EventCompact, "Đã tóm gọn phần cũ của phiên (khoảng 9.000 → 1.200 token).\n\nBẢN TÓM TẮT")
			u := runner.Usage{Input: 500, Output: 80, Context: 1200, ContextLimit: 16000}
			sink.Usage(u)
			return runner.Result{SessionData: `{"messages":[{"role":"system","content":"s"},{"role":"user","content":"tóm tắt"}]}`, Usage: u}, nil
		}
		sink.Event(runner.EventText, "Chào bạn.")
		u := runner.Usage{Input: 100, Output: 20, Turns: 1, Context: 9000, ContextLimit: 16000}
		sink.Usage(u)
		return runner.Result{Text: "Chào bạn.", SessionData: `{"messages":[{"role":"system","content":"s"},{"role":"user","content":"chào"}]}`, Usage: u}, nil
	}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: fakeRunner{}, store.KindOpenAI: agent, store.KindCrew: fakeRunner{}})

	var bad struct{ Error string }
	body := map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}, "contextLimit": 500}
	if code := e.call("POST", "/api/providers", body, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "8.000") {
		t.Fatalf("giới hạn ngữ cảnh quá nhỏ: HTTP %d %q", code, bad.Error)
	}
	var hub store.Provider
	body["contextLimit"] = 16000
	if code := e.call("POST", "/api/providers", body, &hub); code != http.StatusCreated || hub.ContextLimit != 16000 {
		t.Fatalf("tạo provider: HTTP %d %+v", code, hub)
	}
	var chat store.Chat
	e.call("POST", "/api/chats", map[string]any{"providerId": hub.ID, "model": "m1"}, &chat)
	base := "/api/chats/" + itoa(chat.ID)

	// Phiên chưa có gì thì không có gì để tóm gọn.
	if code := e.call("POST", base+"/compact", nil, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "chưa có gì để tóm gọn") {
		t.Fatalf("tóm gọn phiên trống: HTTP %d %q", code, bad.Error)
	}
	if chat.HasSession || chat.ContextTokens != 0 {
		t.Fatalf("phiên mới: %+v", chat)
	}

	if code := e.call("POST", base+"/messages", map[string]any{"text": "chào"}, nil); code != http.StatusCreated {
		t.Fatalf("gửi tin: HTTP %d", code)
	}
	v := e.waitChat(chat.ID)
	if req := agent.last(); req.Compact || req.ContextLimit != 16000 || req.Prompt != "chào" {
		t.Fatalf("lượt trả lời: %+v", req)
	}
	if !v.Chat.HasSession || v.Chat.ContextTokens != 9000 || v.Chat.ContextLimit != 16000 || v.Chat.Tokens != 120 {
		t.Fatalf("mức đầy ngữ cảnh sau lượt trả lời: %+v", v.Chat)
	}
	count := len(v.Messages)

	var running store.Chat
	if code := e.call("POST", base+"/compact", nil, &running); code != http.StatusOK || running.Status != store.ChatRunning {
		t.Fatalf("bấm tóm gọn: HTTP %d %+v", code, running)
	}
	v = e.waitChat(chat.ID)
	req := agent.last()
	if !req.Compact || req.Prompt != "" || !strings.Contains(req.SessionData, `"content":"chào"`) || req.ContextLimit != 16000 {
		t.Fatalf("lượt tóm gọn phải mang phiên đang có và không kèm tin nhắn mới: %+v", req)
	}
	// Chỉ thêm đúng một tin nhắn: lời báo tóm gọn. Tin nhắn cũ còn nguyên trên trang.
	if len(v.Messages) != count+1 {
		t.Fatalf("muốn %d tin nhắn, có %d", count+1, len(v.Messages))
	}
	last := v.Messages[len(v.Messages)-1]
	if last.Kind != store.ChatCompact || !strings.HasPrefix(last.Content, "Đã tóm gọn phần cũ của phiên") || !strings.HasSuffix(last.Content, "\n\nBẢN TÓM TẮT") {
		t.Fatalf("tin báo tóm gọn: %+v", last.ChatMessage)
	}
	if v.Messages[0].Kind != store.ChatUser || v.Messages[0].Content != "chào" {
		t.Fatalf("tin nhắn cũ phải còn: %+v", v.Messages[0].ChatMessage)
	}
	// Lần gọi model để tóm tắt cũng tính token của phiên.
	if v.Chat.ContextTokens != 1200 || v.Chat.Tokens != 700 || v.Chat.Error != "" {
		t.Fatalf("phiên sau khi tóm gọn: %+v", v.Chat)
	}
	_, data, _ := e.st.ChatSession(context.Background(), chat.ID)
	if !strings.Contains(data, "tóm tắt") {
		t.Fatalf("phiên của agent phải là bản đã gọn: %s", data)
	}
}

func TestChatUsesChosenMCPServers(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	other := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindOpenAI: other, store.KindCrew: fakeRunner{}})
	_, claudeID, _ := e.seed()
	var k8s, jira store.MCPServer
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "k8s", "kind": "stdio", "command": "npx", "args": []string{"-y", "k8s-mcp"},
		"vars": map[string]string{"KUBECONFIG": "C:/kube/chi-doc"}}, &k8s)
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "jira", "kind": "http", "url": "https://jira/mcp",
		"vars": map[string]string{"Authorization": "Bearer bi-mat"}}, &jira)
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)

	// Chọn MCP server lúc tạo phiên: id trùng và id không tồn tại bị bỏ; provider chuẩn OpenAI thì không chọn được.
	var bad struct{ Error string }
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": hub.ID, "model": "m1", "mcpIds": []int64{k8s.ID}}, &bad); code != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Claude Code") {
		t.Fatalf("MCP server cho phiên chuẩn OpenAI: HTTP %d %q", code, bad.Error)
	}
	var chat store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "mcpIds": []int64{k8s.ID, 999, k8s.ID}}, &chat); code != http.StatusCreated ||
		!slices.Equal(chat.MCPIDs, []int64{k8s.ID}) {
		t.Fatalf("tạo phiên có MCP server: HTTP %d %+v", code, chat)
	}
	base := "/api/chats/" + itoa(chat.ID)
	names := func(req runner.Request) []string {
		out := []string{}
		for _, m := range req.MCPServers {
			out = append(out, m.Name)
		}
		return out
	}
	send := func() runner.Request {
		t.Helper()
		if code := e.call("POST", base+"/messages", map[string]any{"text": "có pod nào lỗi không"}, nil); code != http.StatusCreated {
			t.Fatalf("gửi tin nhắn: HTTP %d", code)
		}
		e.waitChat(chat.ID)
		return agent.last()
	}

	// Server được nối bên cạnh tool của workbench, kèm lời dặn; tin nhắn hiện trong phiên vẫn là lời bạn gõ.
	req := send()
	if !slices.Equal(names(req), []string{MCPName, "k8s"}) {
		t.Fatalf("MCP server của lượt đầu: %v", names(req))
	}
	if cfg := req.MCPServers[1].Config; cfg["command"] != "npx" || cfg["env"].(map[string]string)["KUBECONFIG"] != "C:/kube/chi-doc" {
		t.Errorf("cấu hình k8s: %v", cfg)
	}
	if !strings.HasPrefix(req.Prompt, "có pod nào lỗi không") || !strings.Contains(req.Prompt, "MCP server k8s.") ||
		!strings.Contains(req.Prompt, "khi người dùng yêu cầu rõ") {
		t.Errorf("lời gửi agent: %q", req.Prompt)
	}
	v := e.waitChat(chat.ID)
	if v.Messages[0].Kind != store.ChatUser || v.Messages[0].Content != "có pod nào lỗi không" {
		t.Errorf("tin nhắn của bạn: %+v", v.Messages[0].ChatMessage)
	}

	// Đổi giữa chừng: lượt sau dùng danh sách mới. Sửa tên hay model không đụng tới danh sách.
	if code := e.call("PATCH", base, map[string]any{"mcpIds": []int64{jira.ID, k8s.ID}}, &chat); code != http.StatusOK ||
		!slices.Equal(chat.MCPIDs, []int64{k8s.ID, jira.ID}) {
		t.Fatalf("đổi MCP server: HTTP %d %+v", code, chat.MCPIDs)
	}
	if code := e.call("PATCH", base, map[string]any{"title": "Xem cụm"}, &chat); code != http.StatusOK || len(chat.MCPIDs) != 2 {
		t.Fatalf("đổi tên: HTTP %d %+v", code, chat)
	}
	if req = send(); !slices.Equal(names(req), []string{MCPName, "k8s", "jira"}) || !strings.Contains(req.Prompt, "MCP server k8s, jira.") {
		t.Errorf("sau khi thêm jira: %v %q", names(req), req.Prompt)
	}
	if cfg := req.MCPServers[2].Config; cfg["type"] != "http" || cfg["headers"].(map[string]string)["Authorization"] != "Bearer bi-mat" {
		t.Errorf("cấu hình jira: %v", cfg)
	}

	// Tắt hết nhóm tool của workbench thì MCP server bạn chọn vẫn được nối.
	e.allowGroups()
	if req = send(); !slices.Equal(names(req), []string{"k8s", "jira"}) {
		t.Errorf("tắt hết nhóm tool của workbench: %v", names(req))
	}
	e.allowGroups("view")

	// Server bị xóa ở Cài đặt thì lượt sau bỏ qua nó. Lượt tóm gọn không nối server nào của bạn.
	if code := e.call("DELETE", "/api/mcp-servers/"+itoa(k8s.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa MCP server: HTTP %d", code)
	}
	if req = send(); !slices.Equal(names(req), []string{MCPName, "jira"}) || strings.Contains(req.Prompt, "k8s") {
		t.Errorf("sau khi xóa k8s: %v %q", names(req), req.Prompt)
	}
	if code := e.call("POST", base+"/compact", nil, nil); code != http.StatusOK {
		t.Fatalf("tóm gọn: HTTP %d", code)
	}
	e.waitChat(chat.ID)
	if req = agent.last(); !req.Compact || !slices.Equal(names(req), []string{MCPName}) {
		t.Errorf("lượt tóm gọn: compact=%v %v", req.Compact, names(req))
	}

	// Bỏ hết: phiên trở lại như cũ, không còn lời dặn.
	if code := e.call("PATCH", base, map[string]any{"mcpIds": []int64{}}, &chat); code != http.StatusOK || chat.MCPIDs == nil || len(chat.MCPIDs) != 0 {
		t.Fatalf("bỏ hết MCP server: HTTP %d %+v", code, chat.MCPIDs)
	}
	if req = send(); !slices.Equal(names(req), []string{MCPName}) || req.Prompt != "có pod nào lỗi không" {
		t.Errorf("sau khi bỏ hết: %v %q", names(req), req.Prompt)
	}
	if len(other.reqs) != 0 {
		t.Errorf("runner chuẩn OpenAI không được gọi: %d lần", len(other.reqs))
	}
}

// Tool của chính workbench là một lựa chọn của từng phiên chat: tick sẵn, bỏ tick thì phiên không còn thấy gì trong
// workbench, đổi được giữa chừng và agent được báo ở tin nhắn kế tiếp.
func TestChatWorkbenchOption(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	other := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindOpenAI: other, store.KindCrew: fakeRunner{}})
	_, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	var k8s store.MCPServer
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "k8s", "kind": "stdio", "command": "npx"}, &k8s)
	send := func(chatID int64, r *chatRunner) runner.Request {
		t.Helper()
		if code := e.call("POST", "/api/chats/"+itoa(chatID)+"/messages", map[string]any{"text": "chào"}, nil); code != http.StatusCreated {
			t.Fatalf("gửi tin nhắn: HTTP %d", code)
		}
		e.waitChat(chatID)
		return r.last()
	}
	names := func(req runner.Request) []string {
		out := []string{}
		for _, m := range req.MCPServers {
			out = append(out, m.Name)
		}
		return out
	}

	// Không nói gì lúc tạo thì phiên có tool của workbench, như trước giờ.
	var on store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID}, &on); code != http.StatusCreated || !on.WorkbenchMCP {
		t.Fatalf("phiên mặc định: HTTP %d %+v", code, on)
	}
	if req := send(on.ID, agent); !slices.Equal(names(req), []string{MCPName}) || !strings.Contains(req.System, "tool của Workbench") {
		t.Fatalf("phiên mặc định: %v\n%s", names(req), req.System)
	}

	// Bỏ tick lúc tạo: không nối workbench, lời dặn không nhắc tới tool của nó; MCP server bạn chọn vẫn được nối.
	var off store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "workbenchMcp": false, "mcpIds": []int64{k8s.ID}}, &off); code != http.StatusCreated ||
		off.WorkbenchMCP || !slices.Equal(off.MCPIDs, []int64{k8s.ID}) {
		t.Fatalf("tạo phiên bỏ tick workbench: HTTP %d %+v", code, off)
	}
	req := send(off.ID, agent)
	if !slices.Equal(names(req), []string{"k8s"}) || strings.Contains(req.System, "tool của Workbench") || !strings.Contains(req.System, "Chốt danh sách task") ||
		strings.Contains(req.Prompt, "[Workbench: từ tin nhắn này") {
		t.Fatalf("phiên bỏ tick workbench: %v\n%s\n%s", names(req), req.System, req.Prompt)
	}

	// Tick lại giữa chừng: tin nhắn kế tiếp có tool và mang lời báo kèm quy tắc; tin sau đó thì không nhắc lại. Sửa tên
	// không đụng tới lựa chọn này.
	base := "/api/chats/" + itoa(off.ID)
	if code := e.call("PATCH", base, map[string]any{"workbenchMcp": true}, &off); code != http.StatusOK || !off.WorkbenchMCP || len(off.MCPIDs) != 1 {
		t.Fatalf("tick lại workbench: HTTP %d %+v", code, off)
	}
	if code := e.call("PATCH", base, map[string]any{"title": "Xem cụm"}, &off); code != http.StatusOK || !off.WorkbenchMCP {
		t.Fatalf("đổi tên: HTTP %d %+v", code, off)
	}
	if req = send(off.ID, agent); !slices.Equal(names(req), []string{MCPName, "k8s"}) || !strings.Contains(req.Prompt, "bạn có các tool của Workbench") ||
		!strings.Contains(req.Prompt, "khi người dùng yêu cầu rõ") {
		t.Fatalf("sau khi tick lại: %v\n%s", names(req), req.Prompt)
	}
	if req = send(off.ID, agent); !slices.Equal(names(req), []string{MCPName, "k8s"}) || strings.Contains(req.Prompt, "[Workbench: từ tin nhắn này") {
		t.Errorf("lời báo chỉ đi một lần: %v\n%s", names(req), req.Prompt)
	}

	// Bỏ tick giữa chừng: tin nhắn kế tiếp không còn tool và agent được báo lý do.
	if code := e.call("PATCH", base, map[string]any{"workbenchMcp": false}, &off); code != http.StatusOK || off.WorkbenchMCP {
		t.Fatalf("bỏ tick workbench: HTTP %d %+v", code, off)
	}
	if req = send(off.ID, agent); !slices.Equal(names(req), []string{"k8s"}) || !strings.Contains(req.Prompt, "bỏ tick workbench cho phiên này") {
		t.Errorf("sau khi bỏ tick: %v\n%s", names(req), req.Prompt)
	}
	if req = send(off.ID, agent); strings.Contains(req.Prompt, "[Workbench: từ tin nhắn này") {
		t.Errorf("lời báo chỉ đi một lần:\n%s", req.Prompt)
	}

	// Cài đặt vẫn là trần: tick mà mọi nhóm tool đều tắt thì phiên không có tool, và agent được báo đúng lý do.
	e.allowGroups()
	if req = send(on.ID, agent); len(req.MCPServers) != 0 || !strings.Contains(req.Prompt, "mọi nhóm tool đang tắt") {
		t.Errorf("tắt hết nhóm tool: %v\n%s", names(req), req.Prompt)
	}
	e.allowGroups("view")

	// Phiên chạy bằng provider chuẩn OpenAI cũng có lựa chọn này: bỏ tick thì không nhận tool nào của workbench.
	var plain store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": hub.ID, "model": "m1", "workbenchMcp": false}, &plain); code != http.StatusCreated || plain.WorkbenchMCP {
		t.Fatalf("phiên chuẩn OpenAI bỏ tick: HTTP %d %+v", code, plain)
	}
	if req = send(plain.ID, other); len(req.Extra) != 0 || req.MCPServers != nil || strings.Contains(req.System, "tool của Workbench") {
		t.Fatalf("phiên chuẩn OpenAI bỏ tick: %d tool\n%s", len(req.Extra), req.System)
	}
	if code := e.call("PATCH", "/api/chats/"+itoa(plain.ID), map[string]any{"workbenchMcp": true}, &plain); code != http.StatusOK || !plain.WorkbenchMCP {
		t.Fatalf("phiên chuẩn OpenAI tick lại: HTTP %d %+v", code, plain)
	}
	if req = send(plain.ID, other); len(req.Extra) == 0 || !strings.Contains(req.Prompt, "bạn có các tool của Workbench") {
		t.Errorf("phiên chuẩn OpenAI sau khi tick lại: %d tool\n%s", len(req.Extra), req.Prompt)
	}
}
