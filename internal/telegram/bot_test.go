package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

const testToken = "123456789:AAtestTOKENtestTOKENtestTOKENtest123"

// ---------- Telegram giả ----------

type sentMsg struct {
	Method    string
	ChatID    int64
	MessageID int64
	Text      string
	Buttons   keyboard
	Force     bool
	File      string // nội dung file của sendDocument
}

// button trả về dữ liệu của nút có chữ chứa label.
func (m sentMsg) button(t *testing.T, label string) string {
	t.Helper()
	for _, row := range m.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, label) {
				return b.Data
			}
		}
	}
	t.Fatalf("tin nhắn không có nút %q: %+v", label, m)
	return ""
}

type fakeTG struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	pending  []tgUpdate
	lastID   int64
	lastMsg  int64
	sent     []sentMsg
	cursor   int
	failSend int // số lần sendMessage kế tiếp trả lỗi 500
	wake     chan struct{}
}

func newFakeTG(t *testing.T) *fakeTG {
	f := &fakeTG{t: t, wake: make(chan struct{}, 1), lastMsg: 1000}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

func (f *fakeTG) reply(w http.ResponseWriter, result any) {
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeTG) serve(w http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + testToken + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	if method == "sendDocument" {
		r.ParseMultipartForm(8 << 20)
		chat, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
		file, _, err := r.FormFile("document")
		var content []byte
		if err == nil {
			content, _ = io.ReadAll(file)
		}
		f.mu.Lock()
		f.lastMsg++
		f.sent = append(f.sent, sentMsg{Method: method, ChatID: chat, MessageID: f.lastMsg, Text: r.FormValue("caption"), File: string(content)})
		f.mu.Unlock()
		f.reply(w, map[string]any{"message_id": f.lastMsg})
		return
	}
	var p struct {
		ChatID      int64  `json:"chat_id"`
		MessageID   int64  `json:"message_id"`
		Text        string `json:"text"`
		Offset      int64  `json:"offset"`
		Timeout     int    `json:"timeout"`
		ReplyMarkup struct {
			InlineKeyboard keyboard `json:"inline_keyboard"`
			ForceReply     bool     `json:"force_reply"`
		} `json:"reply_markup"`
	}
	json.NewDecoder(r.Body).Decode(&p)
	switch method {
	case "getMe":
		f.reply(w, map[string]any{"id": 999, "is_bot": true, "username": "wb_test_bot"})
	case "getUpdates":
		f.reply(w, f.updates(r.Context(), p.Offset, p.Timeout))
	case "sendMessage":
		f.mu.Lock()
		if f.failSend > 0 {
			f.failSend--
			f.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 500, "description": "Internal Server Error"})
			return
		}
		f.lastMsg++
		id := f.lastMsg
		f.sent = append(f.sent, sentMsg{Method: method, ChatID: p.ChatID, MessageID: id, Text: p.Text, Buttons: p.ReplyMarkup.InlineKeyboard, Force: p.ReplyMarkup.ForceReply})
		f.mu.Unlock()
		if utf16Len(p.Text) > 4096 || p.Text == "" {
			f.t.Errorf("tin nhắn dài %d đơn vị UTF-16, Telegram chỉ nhận 1 tới 4096", utf16Len(p.Text))
		}
		f.reply(w, map[string]any{"message_id": id, "chat": map[string]any{"id": p.ChatID, "type": "private"}, "text": p.Text})
	case "editMessageText", "editMessageReplyMarkup":
		f.mu.Lock()
		f.sent = append(f.sent, sentMsg{Method: method, ChatID: p.ChatID, MessageID: p.MessageID, Text: p.Text, Buttons: p.ReplyMarkup.InlineKeyboard})
		f.mu.Unlock()
		f.reply(w, true)
	default: // setMyCommands, answerCallbackQuery
		f.reply(w, true)
	}
}

func (f *fakeTG) updates(ctx context.Context, offset int64, timeout int) []tgUpdate {
	take := func() []tgUpdate {
		f.mu.Lock()
		defer f.mu.Unlock()
		if offset < 0 {
			if n := len(f.pending); n > 0 {
				return f.pending[n-1:]
			}
			return nil
		}
		keep := f.pending[:0]
		for _, u := range f.pending {
			if u.UpdateID >= offset {
				keep = append(keep, u)
			}
		}
		f.pending = keep
		return append([]tgUpdate(nil), keep...)
	}
	if got := take(); len(got) > 0 || timeout == 0 {
		return got
	}
	select {
	case <-ctx.Done():
	case <-f.wake:
	case <-time.After(time.Duration(timeout) * time.Second):
	}
	return take()
}

func (f *fakeTG) push(u tgUpdate) {
	f.mu.Lock()
	f.lastID++
	u.UpdateID = f.lastID
	f.pending = append(f.pending, u)
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func private(user int64) tgChat { return tgChat{ID: user, Type: "private"} }

// text giả một tin nhắn người dùng gõ cho bot.
func (f *fakeTG) text(user int64, text string) {
	f.push(tgUpdate{Message: &tgMessage{MessageID: 1, From: &tgUser{ID: user, FirstName: "Người", Username: "u" + strconv.FormatInt(user, 10)}, Chat: private(user), Date: time.Now().Unix(), Text: text}})
}

// answer giả việc người dùng reply vào một tin nhắn của bot.
func (f *fakeTG) answer(user int64, to sentMsg, text string) {
	f.push(tgUpdate{Message: &tgMessage{
		MessageID: 2, From: &tgUser{ID: user, FirstName: "Người"}, Chat: private(user), Date: time.Now().Unix(), Text: text,
		ReplyTo: &tgMessage{MessageID: to.MessageID, From: &tgUser{ID: 999, IsBot: true}, Chat: private(user), Text: to.Text},
	}})
}

// click giả việc người dùng bấm một nút dưới tin nhắn của bot.
func (f *fakeTG) click(user int64, on sentMsg, data string) {
	f.push(tgUpdate{Callback: &tgCallback{ID: "cb", From: tgUser{ID: user}, Data: data, Message: &tgMessage{MessageID: on.MessageID, Chat: tgChat{ID: on.ChatID, Type: "private"}}}})
}

// expect chờ tin kế tiếp bot gửi (hoặc sửa) có chứa contains; các tin trước đó bị bỏ qua.
func (f *fakeTG) expect(contains string) sentMsg {
	f.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		f.mu.Lock()
		for f.cursor < len(f.sent) {
			m := f.sent[f.cursor]
			f.cursor++
			if strings.Contains(m.Text, contains) {
				f.mu.Unlock()
				return m
			}
		}
		all := append([]sentMsg(nil), f.sent...)
		f.mu.Unlock()
		if time.Now().After(deadline) {
			f.t.Fatalf("không thấy tin nhắn chứa %q; bot đã gửi: %+v", contains, all)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *fakeTG) sentTo(chat int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.sent {
		if m.ChatID == chat {
			n++
		}
	}
	return n
}

// ---------- Runner giả ----------

// scriptRunner đóng vai agent: lập plan khi chỉ có tool đọc, hỏi lại khi đề bài bảo "hỏi lại", ngoài ra thì làm việc.
type scriptRunner struct{}

func (scriptRunner) Run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	u := runner.Usage{Input: 100, Output: 20, Turns: 1}
	sink.Usage(u)
	res := runner.Result{SessionID: "s1", Usage: u}
	switch {
	case req.Tools != nil:
		res.Text = "PLAN: sửa file a.txt. Ghi chú: " + req.Prompt[:min(len(req.Prompt), 20)]
	case strings.Contains(req.Prompt, "hỏi lại"):
		res.Text = "Cần biết thêm.\nCẦN HỎI: Dùng màu gì?"
	default:
		if err := os.WriteFile(filepath.Join(req.Workdir, "out.txt"), []byte("kết quả\n"), 0o644); err != nil {
			return res, err
		}
		res.Text = "Xong việc."
	}
	return res, nil
}

// fakeTemplates đóng vai phần API dùng mẫu task và chuỗi: tạo task thẳng vào store, không kiểm tra gì ngoài việc
// project của mẫu còn hay không.
type fakeTemplates struct {
	st  *store.Store
	eng *engine.Engine
}

// check là quy tắc duy nhất của bản giả: việc giao cho agent hoặc cụm thì project phải còn đó.
func (f fakeTemplates) check(ctx context.Context, fields store.TaskFields) error {
	if fields.ProjectID == 0 && store.Automated(fields.Assignee) {
		return errFakeNoProject
	}
	if _, err := f.st.GetProject(ctx, fields.ProjectID); err != nil && store.Automated(fields.Assignee) {
		return Error("Project của mẫu không còn nữa.")
	}
	return nil
}

// errFakeNoProject là lỗi "mẫu để trống project" của bản giả: mẫu không hỏng, chọn project là tạo được.
var errFakeNoProject = Error("Bước giao cho agent mà chưa có project.")

func (fakeTemplates) NeedsProject(err error) bool { return err == errFakeNoProject }

func (f fakeTemplates) CheckTemplate(ctx context.Context, t store.TaskTemplate, pick store.TaskChoice) error {
	fields := t.Fields()
	pick.Over(&fields)
	return f.check(ctx, fields)
}

func (f fakeTemplates) CheckChain(ctx context.Context, c store.TaskChain, wide store.TaskChoice) error {
	for i, id := range c.Steps {
		t, err := f.st.GetTaskTemplate(ctx, id)
		if err != nil {
			return Error("Một bước trỏ tới mẫu đã bị xóa.")
		}
		if err := f.check(ctx, c.StepFields(i, t, wide)); err != nil {
			return err
		}
	}
	return nil
}

func (f fakeTemplates) make(ctx context.Context, fields store.TaskFields, run bool, deps []int64) (store.Task, error) {
	task, err := f.st.CreateTask(ctx, store.NewTask{TaskFields: fields, DependsOn: deps})
	if err != nil || !run || !store.Automated(task.Assignee) {
		return task, err
	}
	if err := f.eng.Enqueue(ctx, task.ID, "manual"); err != nil {
		return task, err
	}
	return f.st.GetTask(ctx, task.ID)
}

func (f fakeTemplates) FromTemplate(ctx context.Context, id int64, pick store.TaskChoice, run bool) (store.Task, error) {
	t, err := f.st.GetTaskTemplate(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	if err := f.CheckTemplate(ctx, t, pick); err != nil {
		return store.Task{}, err
	}
	fields := t.Fields()
	pick.Over(&fields)
	return f.make(ctx, fields, run, nil)
}

func (f fakeTemplates) FromChain(ctx context.Context, id int64, wide store.TaskChoice, run bool) ([]store.Task, error) {
	c, err := f.st.GetTaskChain(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := f.CheckChain(ctx, c, wide); err != nil {
		return nil, err
	}
	var tasks []store.Task
	for i, step := range c.Steps {
		t, err := f.st.GetTaskTemplate(ctx, step)
		if err != nil {
			return nil, err
		}
		var deps []int64
		if n := len(tasks); n > 0 {
			deps = []int64{tasks[n-1].ID}
		}
		task, err := f.make(ctx, c.StepFields(i, t, wide), run, deps)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

// fakeReports đóng vai phần API lập báo cáo: nhãn của kỳ nói rõ loại kỳ và lùi mấy kỳ, để bài thử nhận ra.
type fakeReports struct{}

func (fakeReports) Brief(_ context.Context, kind string, back int) (ReportBrief, error) {
	return ReportBrief{
		Label: fmt.Sprintf("%s lùi %d", kind, back), PrevLabel: fmt.Sprintf("%s lùi %d", kind, back+1), Current: back == 0,
		Now:      ReportNumbers{Created: 5, Done: 3, Discarded: 1, Open: 4, Overdue: 2, Runs: 7, RunsOK: 6, RunsFailed: 1, Tokens: 1234567, Cost: 3.456, RunSeconds: 5400},
		Prev:     ReportNumbers{Done: 2, Runs: 4, Tokens: 1000, Cost: 0.5},
		Problems: 2,
	}, nil
}

func (fakeReports) File(_ context.Context, kind string, back int) (string, []byte, error) {
	return fmt.Sprintf("bao-cao-%s-%d.xlsx", kind, back), []byte("nội dung file " + kind), nil
}

// ---------- Môi trường thử ----------

const me, stranger = int64(42), int64(666)

type env struct {
	t        *testing.T
	ctx      context.Context
	st       *store.Store
	eng      *engine.Engine
	bot      *Bot
	tg       *fakeTG
	repo     string
	project  store.Project
	provider store.Provider
}

// newEnv dựng store, engine với agent giả, Telegram giả và bot. start là có chạy bot ngay hay không.
func newEnv(t *testing.T, start bool) *env {
	t.Helper()
	retryDelay = 10 * time.Millisecond
	digestEvery = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "workbench.db"))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(st, dataDir, map[string]runner.Runner{store.KindClaudeCLI: scriptRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	tg := newFakeTG(t)
	create := func(ctx context.Context, f store.TaskFields, run bool) (store.Task, error) {
		task, err := st.CreateTask(ctx, store.NewTask{TaskFields: f})
		if err != nil || !run {
			return task, err
		}
		if err := eng.Enqueue(ctx, task.ID, "manual"); err != nil {
			return task, err
		}
		return st.GetTask(ctx, task.ID)
	}
	bot := New(st, eng, create, Options{APIBase: tg.srv.URL, PollTimeout: time.Second, Templates: fakeTemplates{st: st, eng: eng}, Reports: fakeReports{}})
	eng.SetNotify(bot.Notify)
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ctx: ctx, st: st, eng: eng, bot: bot, tg: tg, repo: testutil.NewRepo(t)}
	t.Cleanup(func() {
		cancel()
		bot.Wait()
		eng.Wait()
		tg.srv.Close()
		st.Close()
	})
	if e.project, err = st.CreateProject(ctx, "demo", e.repo); err != nil {
		t.Fatal(err)
	}
	providers, _ := st.ListProviders(ctx)
	e.provider = providers[0]
	if start {
		if err := bot.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// connect lưu token, bật bot và ghép đôi với người dùng me.
func (e *env) connect() {
	e.t.Helper()
	token, on := testToken, true
	if _, err := e.bot.Save(e.ctx, Input{Token: &token, Enabled: &on}); err != nil {
		e.t.Fatal(err)
	}
	e.waitState(StateOK)
	v, err := e.bot.BeginPairing()
	if err != nil || v.Pairing == nil {
		e.t.Fatalf("BeginPairing: %v %+v", err, v)
	}
	e.tg.text(me, v.Pairing.Code)
	e.tg.expect("Đã ghép đôi")
}

func (e *env) waitState(state string) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.bot.View().State != state {
		if time.Now().After(deadline) {
			e.t.Fatalf("chờ trạng thái %s nhưng vẫn là %+v", state, e.bot.View())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) task(f store.TaskFields) store.Task {
	e.t.Helper()
	f.Assignee, f.ProjectID, f.ProviderID, f.Model = store.AssigneeAgent, e.project.ID, e.provider.ID, "haiku"
	task, err := e.st.CreateTask(e.ctx, store.NewTask{TaskFields: f})
	if err != nil {
		e.t.Fatal(err)
	}
	return task
}

func (e *env) run(id int64) {
	e.t.Helper()
	if err := e.eng.Enqueue(e.ctx, id, "manual"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) waitStatus(id int64, status string) store.Task {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		task, err := e.st.GetTask(e.ctx, id)
		if err != nil {
			e.t.Fatal(err)
		}
		if task.Status == status {
			return task
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("task #%d: chờ %s nhưng vẫn là %s (%s)", id, status, task.Status, task.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ---------- Các bài thử ----------

func TestPairingOnlyAcceptsTheCode(t *testing.T) {
	e := newEnv(t, true)
	token, on := testToken, true
	v, err := e.bot.Save(e.ctx, Input{Token: &token, Enabled: &on})
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), testToken) || !v.HasToken || v.BotName != "wb_test_bot" {
		t.Fatalf("view phải có tên bot và không được chứa token: %s", raw)
	}
	e.waitState(StateOK)

	// Chưa mở ghép đôi: không ai nhận được phản hồi.
	e.tg.text(stranger, "/status")
	v, _ = e.bot.BeginPairing()
	if v.Pairing == nil || !strings.Contains(v.Pairing.Link, "wb_test_bot?start="+v.Pairing.Code) {
		t.Fatalf("thiếu mã hoặc link ghép đôi: %+v", v.Pairing)
	}
	e.tg.text(stranger, "SAIMA123")
	e.tg.expect("không đúng")
	// Link ghép đôi gửi "/start MÃ"; mã không phân biệt hoa thường.
	e.tg.text(me, "/start "+strings.ToLower(v.Pairing.Code))
	e.tg.expect("Đã ghép đôi")
	if v := e.bot.View(); !v.Paired || v.Pairing != nil || !strings.Contains(v.UserName, "@u42") {
		t.Fatalf("sau khi ghép đôi: %+v", v)
	}

	// Người lạ gửi lệnh, bấm nút: không có gì xảy ra và không có phản hồi.
	before := e.tg.sentTo(stranger)
	e.tg.text(stranger, "/status")
	e.tg.text(me, "/help")
	e.tg.expect("/approve 12")
	if got := e.tg.sentTo(stranger); got != before {
		t.Errorf("bot đã trả lời người lạ %d tin", got-before)
	}

	// Mã đã dùng không ghép đôi được lần nữa.
	e.tg.text(stranger, v.Pairing.Code)
	e.tg.text(me, "/status")
	e.tg.expect("Đang chạy: 0")
	if cfg, _ := e.st.GetTelegram(e.ctx); cfg.UserID != me {
		t.Errorf("người ghép đôi bị đổi thành %d", cfg.UserID)
	}
}

func TestPairingCodeDiesAfterWrongAttempts(t *testing.T) {
	e := newEnv(t, true)
	token, on := testToken, true
	e.bot.Save(e.ctx, Input{Token: &token, Enabled: &on})
	e.waitState(StateOK)
	v, _ := e.bot.BeginPairing()
	for i := 0; i < maxPairAttempts; i++ {
		e.tg.text(stranger, "WRONG"+strconv.Itoa(i))
	}
	e.tg.expect("quá nhiều lần")
	e.tg.text(me, v.Pairing.Code)
	e.tg.text(stranger, "x")
	time.Sleep(300 * time.Millisecond)
	if e.bot.View().Paired {
		t.Fatal("mã đã bị hủy mà vẫn ghép đôi được")
	}
}

func TestPlanApproveThenAccept(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	task := e.task(store.TaskFields{Title: "Thêm tính năng", Prompt: "đề bài", PlanFirst: true})
	e.run(task.ID)

	plan := e.tg.expect("PLAN: sửa file a.txt")
	if !strings.HasPrefix(plan.Text, "#1 Thêm tính năng\nChờ duyệt plan") {
		t.Errorf("thẻ plan: %q", plan.Text)
	}
	e.tg.click(me, plan, plan.button(t, "Duyệt plan"))
	e.tg.expect("Đã duyệt plan")

	review := e.tg.expect("Xong việc.")
	if !strings.Contains(review.Text, "1 file mới chưa được git theo dõi") || !strings.Contains(review.Text, "Workbench không commit") {
		t.Errorf("thẻ chờ duyệt thiếu tóm tắt thay đổi: %q", review.Text)
	}
	// Xem diff: tóm tắt trong tin nhắn, bản đầy đủ là file đính kèm.
	e.tg.click(me, review, review.button(t, "Xem diff"))
	if doc := e.tg.expect("#1 diff đầy đủ"); doc.Method != "sendDocument" || !strings.Contains(doc.File, "+kết quả") {
		t.Errorf("file diff: %+v", doc)
	}

	// Nhận kết quả phải qua một bước xác nhận.
	e.tg.click(me, review, review.button(t, "Nhận kết quả"))
	confirm := e.tg.expect("Nhận kết quả?")
	if !strings.Contains(confirm.Text, "workbench không commit") {
		t.Errorf("lời hỏi lại phải nói rõ thay đổi đã nằm trong thư mục dự án: %q", confirm.Text)
	}
	e.waitStatus(task.ID, store.StatusReview) // chưa xác nhận thì task chưa xong
	e.tg.click(me, confirm, confirm.button(t, "Xác nhận nhận kết quả"))
	e.tg.expect("Đã nhận kết quả")
	e.waitStatus(task.ID, store.StatusDone)
	if !testutil.Exists(filepath.Join(e.repo, "out.txt")) {
		t.Error("kết quả phải nằm trong thư mục dự án")
	}
}

func TestOldButtonsAreRefusedAfterNewRun(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	task := e.task(store.TaskFields{Title: "Việc cần plan", PlanFirst: true})
	e.run(task.ID)
	first := e.tg.expect("PLAN:")

	// Góp ý bằng cách reply: agent lập lại plan ở một lần chạy mới.
	e.tg.answer(me, first, "làm gọn hơn")
	e.tg.expect("Đã gửi cho agent")
	second := e.tg.expect("PLAN: sửa file a.txt. Ghi chú: làm gọn hơn")

	// Nút của plan cũ không được duyệt plan mới.
	e.tg.click(me, first, first.button(t, "Duyệt plan"))
	e.tg.expect("không còn dùng được")
	if got := e.waitStatus(task.ID, store.StatusWaiting); got.PlanApproved {
		t.Fatal("plan mới đã bị duyệt bằng nút của plan cũ")
	}
	e.tg.click(me, second, second.button(t, "Duyệt plan"))
	e.tg.expect("Đã duyệt plan")
	e.waitStatus(task.ID, store.StatusReview)
}

func TestReplyAnswersAgentQuestion(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	task := e.task(store.TaskFields{Title: "Việc phải hỏi lại"})
	e.run(task.ID)
	q := e.tg.expect("CẦN HỎI: Dùng màu gì?")
	if !strings.Contains(q.Text, "Agent đang hỏi") {
		t.Errorf("thẻ câu hỏi: %q", q.Text)
	}

	// Người lạ bấm nút hoặc reply thì không có gì xảy ra.
	e.tg.click(stranger, q, q.button(t, "Bỏ task"))
	e.tg.answer(stranger, q, "màu đỏ")

	e.tg.answer(me, q, "màu xanh")
	e.tg.expect("Đã gửi cho agent")
	e.tg.expect("Xong việc.")
	e.waitStatus(task.ID, store.StatusReview)
	comments, _ := e.st.ListComments(e.ctx, task.ID, 0, store.AuthorUser)
	if len(comments) != 1 || comments[0].Body != "màu xanh" {
		t.Errorf("bình luận của người dùng: %+v", comments)
	}
}

// Thư mục dự án không dùng git: thẻ chờ duyệt nói rõ không liệt kê được thay đổi và không mời xem diff; gõ /diff thì
// được giải thích thay vì nhận một tóm tắt trống.
func TestReviewCardForFolderWithoutGit(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	dir := filepath.Join(t.TempDir(), "tai-lieu")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain, err := e.st.CreateProject(e.ctx, "tài liệu", dir)
	if err != nil {
		t.Fatal(err)
	}
	e.project = plain
	task := e.task(store.TaskFields{Title: "Viết ghi chú", Prompt: "đề bài"})
	e.run(task.ID)

	review := e.tg.expect("Xong việc.")
	if !strings.Contains(review.Text, "không dùng git") || strings.Contains(review.Text, "không có file nào đổi") {
		t.Errorf("thẻ chờ duyệt phải nói rõ vì sao không có tóm tắt thay đổi: %q", review.Text)
	}
	for _, row := range review.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, "Xem diff") {
				t.Errorf("không có git thì không mời xem diff: %+v", review.Buttons)
			}
		}
	}
	review.button(t, "Nhận kết quả")
	e.tg.text(me, "/diff "+strconv.FormatInt(task.ID, 10))
	e.tg.expect("không dùng git nên workbench không liệt kê được thay đổi")
}

func TestDiscardNeedsConfirmation(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	task := e.task(store.TaskFields{Title: "Việc sẽ bỏ"})
	e.run(task.ID)
	review := e.tg.expect("Xong việc.")
	e.tg.click(me, review, review.button(t, "Bỏ kết quả"))
	confirm := e.tg.expect("Bỏ task này?")
	if got, _ := e.st.GetTask(e.ctx, task.ID); got.Status != store.StatusReview {
		t.Fatalf("chưa xác nhận mà task đã là %s", got.Status)
	}
	e.tg.click(me, confirm, confirm.button(t, "Thôi"))
	e.tg.click(me, review, review.button(t, "Bỏ kết quả"))
	confirm = e.tg.expect("Bỏ task này?")
	e.tg.click(me, confirm, confirm.button(t, "Xác nhận bỏ"))
	e.tg.expect("Đã bỏ task")
	e.waitStatus(task.ID, store.StatusDiscarded)
}

func TestNewTaskWizard(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.text(me, "/new Viết tài liệu\nMô tả cách cài đặt.")
	who := e.tg.expect("Ai làm task này?")
	e.tg.click(me, who, who.button(t, "Agent: "+e.provider.Name))
	// Chỉ có một project nên bot chọn luôn và hỏi model.
	model := e.tg.expect("Dùng model nào?")
	e.tg.click(me, model, model.button(t, "haiku"))
	confirm := e.tg.expect("Tạo task?")
	if !strings.Contains(confirm.Text, "haiku · demo") {
		t.Errorf("bước xác nhận: %q", confirm.Text)
	}
	e.tg.click(me, confirm, confirm.button(t, "Tạo và chạy ngay"))
	e.tg.expect("Đã tạo #1 Viết tài liệu")
	e.tg.expect("Xong việc.")
	task := e.waitStatus(1, store.StatusReview)
	if task.Prompt != "Mô tả cách cài đặt." || task.Model != "haiku" || task.ProjectID == nil || *task.ProjectID != e.project.ID {
		t.Errorf("task tạo qua Telegram: %+v", task)
	}

	// Lần sau có nút chọn lại như lần trước; nút của bản nháp cũ không dùng được nữa.
	e.tg.text(me, "/new Việc thứ hai")
	who2 := e.tg.expect("Ai làm task này?")
	e.tg.click(me, confirm, confirm.button(t, "Tạo, chưa chạy"))
	e.tg.click(me, who2, who2.button(t, "Như lần trước"))
	confirm2 := e.tg.expect("Tạo task?")
	e.tg.click(me, confirm2, confirm2.button(t, "Tạo, chưa chạy"))
	e.tg.expect("Đã tạo #2 Việc thứ hai")
	if tasks, _ := e.st.ListTasks(e.ctx); len(tasks) != 2 {
		t.Errorf("phải có đúng 2 task, đang có %d", len(tasks))
	}
	if got, _ := e.st.GetTask(e.ctx, 2); got.Status != store.StatusTodo {
		t.Errorf("task tạo chưa chạy phải ở Cần làm, đang là %s", got.Status)
	}

	// Lệnh gõ tay.
	e.tg.text(me, "/run 2")
	e.tg.expect("Đã đưa vào hàng chờ")
	e.tg.text(me, "/tasks")
	if list := e.tg.expect("/t1 Viết tài liệu"); !strings.Contains(list.Text, "Chờ duyệt:") {
		t.Errorf("danh sách task: %q", list.Text)
	}
	e.tg.text(me, "/approve")
	e.tg.expect("Thiếu số task")
}

func TestDetailsOffKeepsContentLocal(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	off := false
	if _, err := e.bot.Save(e.ctx, Input{Details: &off}); err != nil {
		t.Fatal(err)
	}
	task := e.task(store.TaskFields{Title: "Việc kín", PlanFirst: true})
	e.run(task.ID)
	card := e.tg.expect("#1 Việc kín")
	if strings.Contains(card.Text, "PLAN:") || !strings.Contains(card.Text, "không được gửi qua Telegram") {
		t.Errorf("thẻ khi tắt gửi nội dung: %q", card.Text)
	}
}

func TestBacklogAndStaleMessagesAreNotExecuted(t *testing.T) {
	e := newEnv(t, false)
	if err := e.st.SaveTelegram(e.ctx, store.Telegram{Token: testToken, Enabled: true, Details: true, UserID: me, ChatID: me, UserName: "Người"}); err != nil {
		t.Fatal(err)
	}
	task := e.task(store.TaskFields{Title: "Việc chưa chạy"})
	// Lệnh gửi lúc workbench chưa chạy.
	e.tg.text(me, "/run 1")
	if err := e.bot.Start(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.tg.expect("đã bị bỏ qua")

	// Lệnh gửi từ lâu, tới giờ mới tới nơi.
	e.tg.push(tgUpdate{Message: &tgMessage{From: &tgUser{ID: me}, Chat: private(me), Date: time.Now().Add(-time.Hour).Unix(), Text: "/run 1"}})
	e.tg.expect("Bỏ qua tin bạn gửi lúc")
	if got, _ := e.st.GetTask(e.ctx, task.ID); got.Status != store.StatusTodo {
		t.Fatalf("lệnh cũ đã được thực hiện: task đang là %s", got.Status)
	}
}

func TestNotificationRetriesAndLongTextIsSplit(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.mu.Lock()
	e.tg.failSend = 2
	e.tg.mu.Unlock()
	task := e.task(store.TaskFields{Title: "Việc phải hỏi lại"})
	e.run(task.ID)
	e.tg.expect("CẦN HỎI")

	// Trả lời dài của agent: nhiều tin, tin nào cũng mang số task, tin cuối có nút.
	long := strings.Repeat("Dòng nội dung khá dài của agent 🙂.\n", 400)
	e.st.AddComment(e.ctx, task.ID, store.AuthorAgent, long, nil)
	e.tg.text(me, "/t1")
	first := e.tg.expect("#1 Việc phải hỏi lại\nAgent đang hỏi")
	if len(first.Buttons) != 0 {
		t.Error("nút phải nằm ở tin cuối")
	}
	e.tg.expect("#1 (tiếp 2/")
	last := e.tg.expect("Reply tin nhắn này để trả lời")
	if !strings.HasPrefix(last.Text, "#1 (tiếp ") || len(last.Buttons) == 0 {
		t.Errorf("tin cuối: %.80q, nút: %v", last.Text, last.Buttons)
	}
}

func TestTextHelpers(t *testing.T) {
	text := strings.Repeat("😀", 30) + "\n" + strings.Repeat("a", 30)
	for _, part := range split(text, 40) {
		if utf16Len(part) > 40 || !strings.ContainsAny(part, "😀a") {
			t.Errorf("đoạn %q dài %d", part, utf16Len(part))
		}
	}
	if got := strings.Join(split(text, 40), ""); len([]rune(got)) != 60 {
		t.Errorf("cắt làm mất ký tự: còn %d", len([]rune(got)))
	}
	if id, ok := taskRef("#12 Tiêu đề có #99\ndòng hai #7"); !ok || id != 12 {
		t.Errorf("taskRef = %d %v", id, ok)
	}
	if _, ok := taskRef("Không có số task"); ok {
		t.Error("taskRef nhận nhầm")
	}
	if cmd, rest := splitCommand("/Run@wb_test_bot  12"); cmd != "run" || rest != "12" {
		t.Errorf("splitCommand = %q %q", cmd, rest)
	}
	if title, prompt := titleAndPrompt("Tiêu đề\n\nNội dung\ndòng hai"); title != "Tiêu đề" || prompt != "Nội dung\ndòng hai" {
		t.Errorf("titleAndPrompt = %q %q", title, prompt)
	}
	if title, prompt := titleAndPrompt(strings.Repeat("dài ", 60)); len([]rune(title)) != 120 || !strings.HasPrefix(prompt, "dài dài") {
		t.Errorf("tiêu đề quá dài: %d ký tự, đề bài %q", len([]rune(title)), prompt)
	}
}

func TestErrorsNeverContainToken(t *testing.T) {
	// Cổng 1 không có ai nghe: lỗi mạng của Go thường in cả địa chỉ, tức là cả token.
	c := &client{base: "http://127.0.0.1:1", token: testToken, http: &http.Client{}}
	_, err := c.getMe(context.Background())
	if err == nil || strings.Contains(err.Error(), testToken) || strings.Contains(explain(err), testToken) {
		t.Fatalf("lỗi lộ token hoặc không có lỗi: %v", err)
	}
	if !retryable(err) {
		t.Error("lỗi mạng phải được thử lại")
	}
}

func TestSaveRejectsBadTokens(t *testing.T) {
	e := newEnv(t, true)
	on := true
	for _, token := range []string{"abc", "123456789:BBwrongTOKENwrongTOKENwrongTOKENwrong1"} {
		if _, err := e.bot.Save(e.ctx, Input{Token: &token, Enabled: &on}); err == nil {
			t.Errorf("token %q phải bị từ chối", token)
		}
	}
	if _, err := e.bot.Save(e.ctx, Input{Enabled: &on}); err == nil {
		t.Error("không được bật khi chưa có token")
	}
	if v := e.bot.View(); v.HasToken || v.Enabled || v.State != StateOff {
		t.Errorf("cấu hình sai không được lưu: %+v", v)
	}
}

// Cảnh báo "có thể đang kẹt" chỉ gửi khi task còn đang chạy, kèm nút Dừng để bạn tự quyết định.
func TestStuckWarningIsSentWhileRunning(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	task := e.task(store.TaskFields{Title: "Việc chạy lâu"})
	if err := e.st.SetTaskStatus(e.ctx, task.ID, store.StatusRunning, ""); err != nil {
		t.Fatal(err)
	}
	before := e.tg.sentTo(me)
	warn := engine.Event{Kind: "run.stalled", TaskID: &task.ID, Message: "Lần chạy #1 không có động tĩnh nào trong 10 phút. Agent có thể đang kẹt."}
	e.bot.Notify(warn)
	msg := e.tg.expect("⚠️ Lần chạy #1 không có động tĩnh nào trong 10 phút")
	if !strings.Contains(msg.Text, "Việc chạy lâu") || msg.button(t, "Dừng agent") == "" {
		t.Errorf("tin cảnh báo: %+v", msg)
	}
	e.bot.Notify(engine.Event{Kind: "run.looping", TaskID: &task.ID, Message: "Lần chạy #1 có thể đang lặp: agent gọi y hệt một thao tác 5 lần liên tiếp."})
	e.tg.expect("⚠️ Lần chạy #1 có thể đang lặp")

	// Task đã dừng (bạn xử lý rồi, hoặc nó vừa xong): cảnh báo tới muộn không được gửi nữa. Các thông báo được gửi lần
	// lượt, nên khi tin mốc tới nơi thì cảnh báo trước nó đã được xét xong.
	if err := e.st.SetTaskStatus(e.ctx, task.ID, store.StatusCanceled, ""); err != nil {
		t.Fatal(err)
	}
	e.bot.Notify(warn)
	e.bot.Notify(engine.Event{Kind: "cap.daily", Message: "tin mốc"})
	e.tg.expect("tin mốc")
	if got := e.tg.sentTo(me) - before; got != 3 {
		t.Errorf("gửi %d tin, muốn 3 (hai cảnh báo và tin mốc)", got)
	}
}

// agentFields là các trường của một task giao cho agent giả, dùng để soạn mẫu.
func (e *env) agentFields(title, prompt string) store.TaskFields {
	return store.TaskFields{Title: title, Prompt: prompt, Assignee: store.AssigneeAgent, ProjectID: e.project.ID, ProviderID: e.provider.ID, Model: "haiku"}
}

func (e *env) taskCount() int {
	e.t.Helper()
	tasks, err := e.st.ListTasks(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return len(tasks)
}

func TestTemplateMenu(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.text(me, "/mau")
	e.tg.expect("Chưa có mẫu task nào")

	report, err := e.st.CreateTaskTemplate(e.ctx, "Báo cáo tuần", e.agentFields("Viết báo cáo", "Tổng hợp việc trong tuần."))
	if err != nil {
		t.Fatal(err)
	}
	review, err := e.st.CreateTaskTemplate(e.ctx, "Rà soát", e.agentFields("Rà soát báo cáo", "Đọc lại và sửa lỗi."))
	if err != nil {
		t.Fatal(err)
	}
	// Mẫu trỏ tới một project không còn: hiện trong danh sách kèm cảnh báo và không có nút tạo.
	broken := e.agentFields("Việc hỏng", "")
	broken.ProjectID = 999
	if _, err := e.st.CreateTaskTemplate(e.ctx, "Mẫu hỏng", broken); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTaskChain(e.ctx, store.TaskChain{Name: "Viết rồi rà soát", Steps: []int64{report.ID, review.ID}}); err != nil {
		t.Fatal(err)
	}

	// Một mẫu: xem trước rồi tạo, chưa chạy.
	e.tg.text(me, "/mau")
	list := e.tg.expect("Mẫu task và chuỗi tuần tự")
	e.tg.click(me, list, list.button(t, "⚠️ Mẫu: Mẫu hỏng"))
	bad := e.tg.expect("Mẫu chưa dùng được: Project của mẫu không còn nữa.")
	for _, row := range bad.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, "Tạo") {
				t.Errorf("mẫu hỏng không được có nút tạo: %+v", bad.Buttons)
			}
		}
	}
	e.tg.click(me, bad, bad.button(t, "Danh sách"))
	list = e.tg.expect("Mẫu task và chuỗi tuần tự")
	e.tg.click(me, list, list.button(t, "Mẫu: Báo cáo tuần"))
	view := e.tg.expect("Task sẽ tạo: Viết báo cáo")
	if !strings.Contains(view.Text, "haiku · demo") || !strings.Contains(view.Text, "Tổng hợp việc trong tuần.") {
		t.Errorf("phần xem trước của mẫu: %q", view.Text)
	}
	e.tg.click(me, view, view.button(t, "Tạo, chưa chạy"))
	made := e.tg.expect("Đã tạo #1 Viết báo cáo")
	if !strings.Contains(made.Text, "/run 1") {
		t.Errorf("tin báo đã tạo task: %q", made.Text)
	}
	// Bấm lại nút của tin cũ không tạo thêm task.
	e.tg.click(me, view, view.button(t, "Tạo và chạy ngay"))

	// Một chuỗi: mẫu bị sửa sau khi bạn xem thì bot cho xem lại thay vì tạo ngay.
	e.tg.text(me, "/mau")
	list = e.tg.expect("Mẫu task và chuỗi tuần tự")
	e.tg.click(me, list, list.button(t, "Chuỗi: Viết rồi rà soát (2 bước)"))
	chain := e.tg.expect("2. Rà soát báo cáo")
	if !strings.Contains(chain.Text, "1. Viết báo cáo") || !strings.Contains(chain.Text, "bạn nhận kết quả thì bước kế mới chạy") {
		t.Errorf("phần xem trước của chuỗi: %q", chain.Text)
	}
	if _, err := e.st.UpdateTaskTemplate(e.ctx, review.ID, "Rà soát", e.agentFields("Rà soát báo cáo", "Đọc lại thật kỹ.")); err != nil {
		t.Fatal(err)
	}
	e.tg.click(me, chain, chain.button(t, "Tạo 2 task và chạy"))
	again := e.tg.expect("vừa được sửa trên workbench")
	if n := e.taskCount(); n != 1 {
		t.Fatalf("chưa xem lại mà đã có %d task, muốn 1", n)
	}
	e.tg.click(me, again, again.button(t, "Tạo 2 task và chạy"))
	made = e.tg.expect("Đã tạo 2 task từ chuỗi")
	if !strings.Contains(made.Text, "/t2 Viết báo cáo") || !strings.Contains(made.Text, "/t3 Rà soát báo cáo") || !strings.Contains(made.Text, "(chờ #2)") {
		t.Errorf("tin báo đã tạo chuỗi: %q", made.Text)
	}
	if n := e.taskCount(); n != 3 {
		t.Errorf("có %d task, muốn 3 (một từ mẫu, hai từ chuỗi)", n)
	}

	// Bước đầu chạy xong: thẻ của nó nói task nào đang chờ nó, và thẻ của bước sau nói nó còn chờ ai.
	card := e.tg.expect("Task đang chờ task này xong: /t3")
	if !strings.Contains(card.Text, "#2 Viết báo cáo") {
		t.Errorf("thẻ của bước đầu: %q", card.Text)
	}
	e.waitStatus(2, store.StatusReview)
	e.tg.text(me, "/t3")
	e.tg.expect("Còn chờ task trước xong: /t2")
	e.tg.text(me, "/tasks")
	if open := e.tg.expect("/t3 Rà soát báo cáo"); !strings.Contains(open.Text, "Trong hàng chờ (chờ #2)") {
		t.Errorf("danh sách task: %q", open.Text)
	}
	// Cho chạy một task còn phải chờ task khác: câu trả lời nói rõ nó chờ ai.
	if _, err := e.st.CreateTask(e.ctx, store.NewTask{TaskFields: e.agentFields("Gửi đi", ""), DependsOn: []int64{3}}); err != nil {
		t.Fatal(err)
	}
	e.tg.text(me, "/run 4")
	e.tg.expect("Task sẽ chạy khi #3 xong.")
}

// Trước khi tạo task từ một mẫu hoặc một chuỗi, bạn chọn lại được project, người nhận và ưu tiên bằng nút. Với một
// mẫu, thứ chọn lại thay cho giá trị của mẫu; với một chuỗi, đó là lựa chọn chung, chỉ điền vào bước còn trống.
func TestTemplateMenuChoices(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	other, err := e.st.CreateProject(e.ctx, "khác", testutil.NewRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	report, err := e.st.CreateTaskTemplate(e.ctx, "Báo cáo tuần", e.agentFields("Viết báo cáo", "Tổng hợp việc trong tuần."))
	if err != nil {
		t.Fatal(err)
	}
	note, err := e.st.CreateTaskTemplate(e.ctx, "Ghi chú", store.TaskFields{Title: "Ghi chú lại", Priority: store.PriorityNormal})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTaskChain(e.ctx, store.TaskChain{Name: "Viết rồi ghi", Steps: []int64{report.ID, note.ID}, Choice: store.TaskChoice{ProjectID: other.ID}}); err != nil {
		t.Fatal(err)
	}
	get := func(id int64) store.Task {
		t.Helper()
		task, err := e.st.GetTask(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	projectOf := func(task store.Task) int64 {
		if task.ProjectID == nil {
			return 0
		}
		return *task.ProjectID
	}

	// Một mẫu: đổi project, ưu tiên rồi người nhận; phần xem trước đổi theo từng lần chọn.
	e.tg.text(me, "/mau")
	list := e.tg.expect("Mẫu task và chuỗi tuần tự")
	e.tg.click(me, list, list.button(t, "Mẫu: Báo cáo tuần"))
	view := e.tg.expect("Ưu tiên: Thường")
	e.tg.click(me, view, view.button(t, "Đổi project"))
	picker := e.tg.expect("Chọn project cho task này")
	e.tg.click(me, picker, picker.button(t, "khác"))
	view = e.tg.expect("Bạn đã chọn lại cho task này: project khác")
	if !strings.Contains(view.Text, "haiku · khác") {
		t.Errorf("phần xem trước sau khi đổi project: %q", view.Text)
	}
	e.tg.click(me, view, view.button(t, "Đổi ưu tiên"))
	picker = e.tg.expect("Chọn ưu tiên cho task này")
	e.tg.click(me, picker, picker.button(t, "Cao"))
	view = e.tg.expect("Ưu tiên: Cao")
	e.tg.click(me, view, view.button(t, "Đổi người nhận"))
	picker = e.tg.expect("Chọn người nhận cho task này")
	e.tg.click(me, picker, picker.button(t, "Tôi tự làm"))
	view = e.tg.expect("Người nhận: tôi · khác")
	for _, row := range view.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, "chạy") {
				t.Errorf("việc tự làm không được có nút chạy: %+v", view.Buttons)
			}
		}
	}
	e.tg.click(me, view, view.button(t, "Tạo task"))
	e.tg.expect("Đã tạo #1 Viết báo cáo")
	if task := get(1); projectOf(task) != other.ID || task.Assignee != store.AssigneeMe || task.Priority != store.PriorityHigh {
		t.Errorf("task tạo từ mẫu có chọn lại: %+v", task)
	}
	if tpl, _ := e.st.GetTaskTemplate(e.ctx, report.ID); tpl.ProjectID != e.project.ID || tpl.Assignee != store.AssigneeAgent {
		t.Errorf("mẫu bị đổi theo lựa chọn: %+v", tpl)
	}

	// Một chuỗi: mở ra với lựa chọn chung đã lưu (project khác); bước đã có project thì giữ, bước trống thì nhận.
	e.tg.text(me, "/mau")
	list = e.tg.expect("Mẫu task và chuỗi tuần tự")
	e.tg.click(me, list, list.button(t, "Chuỗi: Viết rồi ghi (2 bước)"))
	chain := e.tg.expect("Chọn chung cho cả chuỗi: project khác")
	if !strings.Contains(chain.Text, "haiku · demo") || !strings.Contains(chain.Text, "2. Ghi chú lại — Chưa gán người nhận · khác") {
		t.Errorf("phần xem trước của chuỗi: %q", chain.Text)
	}
	// Chọn người nhận chung là agent: provider có nhiều model nên bot hỏi model.
	e.tg.click(me, chain, chain.button(t, "Người nhận chung"))
	picker = e.tg.expect("Chọn người nhận chung cho cả chuỗi")
	e.tg.click(me, picker, picker.button(t, "Agent: "+e.provider.Name))
	picker = e.tg.expect("Dùng model nào?")
	e.tg.click(me, picker, picker.button(t, "haiku"))
	chain = e.tg.expect("2. Ghi chú lại — " + e.provider.Name + " · haiku · khác")
	e.tg.click(me, chain, chain.button(t, "Tạo 2 task, chưa chạy"))
	e.tg.expect("Đã tạo 2 task từ chuỗi")
	first, second := get(2), get(3)
	if projectOf(first) != e.project.ID || first.Assignee != store.AssigneeAgent {
		t.Errorf("bước 1 phải giữ project và người nhận của mẫu: %+v", first)
	}
	if projectOf(second) != other.ID || second.Assignee != store.AssigneeAgent || second.Model != "haiku" || len(second.DependsOn) != 1 {
		t.Errorf("bước 2 phải nhận project và người nhận chung: %+v", second)
	}
}

func TestStartNoticeIsOptIn(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	started := func(task store.Task, cause string) engine.Event {
		t.Helper()
		if _, err := e.st.StartRun(e.ctx, task.ID, e.provider.Name, "haiku", cause, 0); err != nil {
			t.Fatal(err)
		}
		return engine.Event{Kind: "run.started", TaskID: &task.ID, Message: "Bắt đầu lần chạy."}
	}
	mark := func(text string) {
		e.bot.Notify(engine.Event{Kind: "cap.daily", Message: text})
		e.tg.expect(text)
	}

	// Mặc định tắt: agent tự chạy thì bot im lặng cho tới khi có kết quả.
	timed := e.task(store.TaskFields{Title: "Việc hẹn giờ"})
	ev := started(timed, "start")
	before := e.tg.sentTo(me)
	e.bot.Notify(ev)
	mark("tin mốc một")
	if got := e.tg.sentTo(me) - before; got != 1 {
		t.Fatalf("đang tắt mà bot gửi %d tin, muốn 1 (tin mốc)", got)
	}

	on := true
	if v, err := e.bot.Save(e.ctx, Input{Starts: &on}); err != nil || !v.Starts {
		t.Fatalf("bật báo khi agent tự chạy: %v %+v", err, v)
	}
	e.bot.Notify(ev)
	msg := e.tg.expect("▶️ Tới giờ bắt đầu đã hẹn")
	if !strings.Contains(msg.Text, "Việc hẹn giờ") || msg.button(t, "Dừng agent") == "" {
		t.Errorf("tin báo agent tự chạy: %+v", msg)
	}

	// Task do lịch tạo: tin nhắn nêu tên lịch.
	sc, err := e.st.CreateSchedule(e.ctx, store.Schedule{Name: "Sáng thứ hai", Cron: "0 8 * * 1", ProjectID: e.project.ID, ProviderID: e.provider.ID, Model: "haiku", Prompt: "Dọn dẹp."})
	if err != nil {
		t.Fatal(err)
	}
	byCron, err := e.st.CreateTask(e.ctx, store.NewTask{TaskFields: e.agentFields("Dọn dẹp", ""), ScheduleID: &sc.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.bot.Notify(started(byCron, "schedule"))
	e.tg.expect("▶️ Lịch \"Sáng thứ hai\" vừa tạo task này")

	// Task tới lượt sau khi task trước xong.
	next, err := e.st.CreateTask(e.ctx, store.NewTask{TaskFields: e.agentFields("Bước sau", ""), DependsOn: []int64{timed.ID}})
	if err != nil {
		t.Fatal(err)
	}
	e.bot.Notify(started(next, "manual"))
	e.tg.expect("▶️ Task trước đã xong (#1)")

	// Bạn tự bấm chạy một task không chờ ai: không cần báo lại.
	byHand := e.task(store.TaskFields{Title: "Việc tự bấm"})
	before = e.tg.sentTo(me)
	e.bot.Notify(started(byHand, "manual"))
	mark("tin mốc hai")
	if got := e.tg.sentTo(me) - before; got != 1 {
		t.Errorf("task tự bấm chạy mà bot gửi %d tin, muốn 1 (tin mốc)", got)
	}
}

func TestReportCommand(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.text(me, "/report quy")
	e.tg.expect("Cách dùng: /report")

	e.tg.text(me, "/report")
	week := e.tg.expect("Báo cáo week lùi 0")
	for _, want := range []string{"Kỳ đang diễn ra", "Task: tạo 5, xong 3, bỏ 1", "Còn mở: 4 (quá hạn 2)", "Agent chạy: 7 lần, lỗi 1",
		"Token mới: 1.234.567", "Chi phí: 3,46 USD", "Agent làm việc: 1,5 giờ", "Sự cố (lỗi, agent kẹt, chạm trần token): 2", "Kỳ trước, week lùi 1: xong 2 task"} {
		if !strings.Contains(week.Text, want) {
			t.Errorf("báo cáo tuần thiếu %q: %q", want, week.Text)
		}
	}
	// Đổi loại kỳ và lùi kỳ: tin nhắn được sửa tại chỗ.
	e.tg.click(me, week, week.button(t, "Tháng"))
	month := e.tg.expect("Báo cáo month lùi 0")
	if month.Method != "editMessageText" || month.MessageID != week.MessageID {
		t.Errorf("đổi kỳ phải sửa tin cũ: %+v", month)
	}
	e.tg.click(me, month, month.button(t, "Kỳ trước"))
	prev := e.tg.expect("Báo cáo month lùi 1")
	if strings.Contains(prev.Text, "Kỳ đang diễn ra") || prev.button(t, "Kỳ sau") == "" {
		t.Errorf("báo cáo kỳ trước: %+v", prev)
	}
	e.tg.click(me, prev, prev.button(t, "File Excel"))
	if doc := e.tg.expect("Báo cáo đầy đủ"); doc.Method != "sendDocument" || doc.File != "nội dung file month" {
		t.Errorf("file báo cáo: %+v", doc)
	}
	e.tg.text(me, "/report nam")
	e.tg.expect("Báo cáo year lùi 0")

	// Tắt gửi kèm nội dung: không có nút gửi file.
	off := false
	if _, err := e.bot.Save(e.ctx, Input{Details: &off}); err != nil {
		t.Fatal(err)
	}
	e.tg.text(me, "/report")
	bare := e.tg.expect("File Excel không gửi qua Telegram")
	for _, row := range bare.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, "Excel") {
				t.Errorf("đang tắt gửi kèm nội dung mà vẫn có nút gửi file: %+v", bare.Buttons)
			}
		}
	}
}

func TestScheduleMenu(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.text(me, "/lich")
	e.tg.expect("Chưa có lịch định kỳ nào")

	next := time.Now().Add(48 * time.Hour)
	sc, err := e.st.CreateSchedule(e.ctx, store.Schedule{
		Name: "Dọn dẹp sáng thứ hai", Cron: "0 8 * * 1", ProjectID: e.project.ID, ProviderID: e.provider.ID, Model: "haiku",
		Prompt: "Dọn các file tạm.", Enabled: true, NextRunAt: &next,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.tg.text(me, "/lich")
	list := e.tg.expect("Lịch định kỳ, kèm giờ chạy kế tiếp")
	label := "Dọn dẹp sáng thứ hai · " + next.Format("02/01 15:04")
	e.tg.click(me, list, list.button(t, label))
	view := e.tg.expect("Lịch: Dọn dẹp sáng thứ hai")
	for _, want := range []string{"haiku · demo", "Giờ chạy (cron): 0 8 * * 1", "Lần chạy tới: " + next.Format("02/01 15:04"), "Dọn các file tạm."} {
		if !strings.Contains(view.Text, want) {
			t.Errorf("phần xem trước của lịch thiếu %q: %q", want, view.Text)
		}
	}
	e.tg.click(me, view, view.button(t, "Chạy ngay"))
	e.tg.expect("Đã cho lịch \"Dọn dẹp sáng thứ hai\" chạy ngay")
	// Bấm lần hai vào tin cũ không tạo thêm task.
	e.tg.click(me, view, view.button(t, "Chạy ngay"))
	e.tg.expect("Xong việc.")
	task := e.waitStatus(1, store.StatusReview)
	if task.ScheduleID == nil || *task.ScheduleID != sc.ID || task.Prompt != "Dọn các file tạm." {
		t.Errorf("task do lịch tạo: %+v", task)
	}
	if n := e.taskCount(); n != 1 {
		t.Errorf("có %d task, muốn 1", n)
	}
	// Chạy tay không đổi giờ chạy kế tiếp của lịch.
	if got, _ := e.st.GetSchedule(e.ctx, sc.ID); got.NextRunAt == nil || !got.NextRunAt.Equal(next.Truncate(time.Millisecond)) {
		t.Errorf("giờ chạy kế tiếp bị đổi: %v, muốn %v", got.NextRunAt, next)
	}
}

func TestDailyDigest(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	e.tg.text(me, "/homnay")
	e.tg.expect("Hôm nay chưa có gì")

	// Một task agent làm xong đang chờ duyệt, một task đã xong hôm nay.
	waiting := e.task(store.TaskFields{Title: "Việc chờ duyệt"})
	e.run(waiting.ID)
	e.waitStatus(waiting.ID, store.StatusReview)
	finished := e.task(store.TaskFields{Title: "Việc đã xong"})
	if err := e.st.SetTaskStatus(e.ctx, finished.ID, store.StatusDone, ""); err != nil {
		t.Fatal(err)
	}
	e.tg.text(me, "/homnay")
	day := e.tg.expect("Tóm tắt hôm nay")
	for _, want := range []string{"Xong 1 task · agent chạy 1 lần", "120 token", "Xong hôm nay:\n/t2 Việc đã xong", "Chờ bạn:\n/t1 Việc chờ duyệt"} {
		if !strings.Contains(day.Text, want) {
			t.Errorf("tóm tắt thiếu %q: %q", want, day.Text)
		}
	}

	// Giờ gửi phải đúng dạng. Giờ vừa đặt đã qua trong hôm nay thì bắt đầu từ ngày mai.
	bad := "25:00"
	if _, err := e.bot.Save(e.ctx, Input{DigestAt: &bad}); err == nil {
		t.Error("giờ 25:00 mà vẫn lưu được")
	}
	at := "00:00"
	if v, err := e.bot.Save(e.ctx, Input{DigestAt: &at}); err != nil || v.DigestAt != "00:00" {
		t.Fatalf("đặt giờ gửi tóm tắt: %v %+v", err, v)
	}
	before := e.tg.sentTo(me)
	time.Sleep(10 * digestEvery)
	if got := e.tg.sentTo(me) - before; got != 0 {
		t.Fatalf("vừa đặt giờ đã qua mà bot gửi ngay %d tin", got)
	}

	// Sang ngày mới (hôm nay chưa gửi): tới giờ thì bot tự gửi, và chỉ gửi một lần.
	if _, _, err := e.bot.update(e.ctx, func(cfg *store.Telegram) error { cfg.DigestDay = "2000-01-01"; return nil }); err != nil {
		t.Fatal(err)
	}
	e.tg.expect("Tóm tắt hôm nay")
	before = e.tg.sentTo(me)
	time.Sleep(10 * digestEvery)
	if got := e.tg.sentTo(me) - before; got != 0 {
		t.Errorf("tóm tắt bị gửi lại %d lần trong cùng ngày", got)
	}
	if cfg, _ := e.st.GetTelegram(e.ctx); cfg.DigestDay != time.Now().Format("2006-01-02") {
		t.Errorf("ngày đã gửi tóm tắt: %q", cfg.DigestDay)
	}
}

// /note ghi một mục vào backlog, không tạo task; nút dưới tin xác nhận gắn project hoặc xóa mục.
func TestNoteGoesToBacklog(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	backlog := func() []store.BacklogItem {
		t.Helper()
		items, err := e.st.ListBacklog(e.ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}

	e.tg.text(me, "/note Cho khách tự đổi mật khẩu\nqua email")
	saved := e.tg.expect("Đã ghi vào backlog (mục 1)")
	if !strings.Contains(saved.Text, "Cho khách tự đổi mật khẩu\nqua email") || !strings.Contains(saved.Text, "Chưa gắn project") {
		t.Errorf("tin xác nhận: %q", saved.Text)
	}
	if items := backlog(); len(items) != 1 || items[0].Content != "Cho khách tự đổi mật khẩu\nqua email" || items[0].ProjectID != nil {
		t.Fatalf("mục vừa ghi: %+v", items)
	}

	// Gắn project bằng nút, rồi bỏ.
	e.tg.click(me, saved, saved.button(t, "demo"))
	picked := e.tg.expect("Project: demo")
	if items := backlog(); items[0].ProjectID == nil || *items[0].ProjectID != e.project.ID {
		t.Fatalf("sau khi bấm project: %+v", items[0])
	}
	picked.button(t, "✓ demo")
	e.tg.click(me, picked, picked.button(t, "Bỏ project"))
	e.tg.expect("Chưa gắn project")
	if items := backlog(); items[0].ProjectID != nil {
		t.Fatalf("sau khi bỏ project: %+v", items[0])
	}

	// /note không kèm nội dung: bot hỏi, tin kế tiếp là ghi chú. Reply vào câu hỏi cũng vậy.
	e.tg.text(me, "/note")
	if ask := e.tg.expect(notePrompt); !ask.Force {
		t.Errorf("câu hỏi nội dung ghi chú phải mở sẵn ô reply: %+v", ask)
	}
	e.tg.text(me, "Báo cáo theo quý")
	e.tg.expect("Đã ghi vào backlog (mục 2)")
	e.tg.text(me, "/ghichu")
	ask := e.tg.expect(notePrompt)
	e.tg.text(me, "/cancel")
	e.tg.expect("Đã hủy việc đang nhập dở")
	e.tg.answer(me, ask, "Ý thứ ba")
	third := e.tg.expect("Đã ghi vào backlog (mục 3)")

	// Xóa bằng nút: mục biến mất, nút của mục đã xóa không làm gì nữa.
	e.tg.click(me, third, third.button(t, "Xóa ghi chú"))
	e.tg.expect("Đã xóa mục 3 khỏi backlog")
	e.tg.click(me, third, third.button(t, "demo"))
	e.tg.text(me, "/note   ")
	e.tg.expect(notePrompt)
	e.tg.text(me, "/cancel")
	e.tg.expect("Đã hủy việc đang nhập dở")
	e.tg.text(me, "/cancel")
	e.tg.expect("Không có gì đang dở")
	if items := backlog(); len(items) != 2 || items[0].Content != "Báo cáo theo quý" {
		t.Fatalf("backlog cuối cùng: %+v", items)
	}
	// Ghi chú không phải task.
	if n := e.taskCount(); n != 0 {
		t.Fatalf("/note không được tạo task, đang có %d", n)
	}
}

func TestBoardCommands(t *testing.T) {
	e := newEnv(t, true)
	e.connect()

	// Chưa có gì: mỗi lệnh nói rõ cột của nó đang trống.
	for cmd, want := range map[string]string{
		"/canlam": "Cột Cần làm đang trống", "/danglam": "Cột Đang làm đang trống", "/choduyet": "Cột Chờ duyệt đang trống",
		"/xong": "Cột Xong đang trống", "/backlog": "Backlog đang trống",
	} {
		e.tg.text(me, cmd)
		e.tg.expect(want)
	}

	// Mỗi trạng thái một task, đặt thẳng vào store để không có thông báo nào của agent chen vào. Trạng thái trong hàng
	// chờ và đang chạy thì engine sẽ tự đổi tiếp, nên hai trạng thái đó chỉ kiểm tra là thuộc cột Đang làm.
	for _, status := range []string{store.StatusQueued, store.StatusRunning} {
		if !boardDoing.has(store.Task{Status: status}) {
			t.Errorf("task %s phải thuộc cột Đang làm", status)
		}
	}
	titles := map[string]string{
		store.StatusTodo: "Việc mới", store.StatusFailed: "Việc lỗi", store.StatusCanceled: "Việc bị dừng",
		store.StatusDoing:  "Việc tự làm",
		store.StatusReview: "Việc chờ xem", store.StatusWaiting: "Việc đang hỏi",
		store.StatusDone: "Việc đã xong", store.StatusDiscarded: "Việc đã bỏ",
	}
	order := []string{
		store.StatusTodo, store.StatusFailed, store.StatusCanceled, store.StatusDoing,
		store.StatusReview, store.StatusWaiting, store.StatusDiscarded, store.StatusDone,
	}
	ids := map[string]int64{}
	for _, status := range order {
		ids[status] = e.task(store.TaskFields{Title: titles[status]}).ID
	}
	// Task tạo sau (done) đóng trước, task tạo trước (discarded) đóng sau: cột Xong phải xếp theo lúc đóng.
	for _, status := range []string{
		store.StatusFailed, store.StatusCanceled, store.StatusDoing,
		store.StatusReview, store.StatusWaiting, store.StatusDone, store.StatusDiscarded,
	} {
		if err := e.st.SetTaskStatus(e.ctx, ids[status], status, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}

	columns := []struct {
		cmd, head string
		statuses  []string
	}{
		{"/canlam", "Cần làm (3 task):", []string{store.StatusTodo, store.StatusFailed, store.StatusCanceled}},
		{"/danglam", "Đang làm (1 task):", []string{store.StatusDoing}},
		{"/choduyet", "Chờ duyệt (2 task):", []string{store.StatusReview, store.StatusWaiting}},
		{"/xong", "Xong (2 task):", []string{store.StatusDone, store.StatusDiscarded}},
	}
	for _, c := range columns {
		e.tg.text(me, c.cmd)
		list := e.tg.expect(c.head)
		for status, id := range ids {
			line := fmt.Sprintf("/t%d %s", id, titles[status])
			if got, want := strings.Contains(list.Text, line), slices.Contains(c.statuses, status); got != want {
				t.Errorf("%s: dòng %q có mặt: %t, phải là %t\n%s", c.cmd, line, got, want, list.Text)
			}
		}
		if c.cmd == "/xong" && strings.Index(list.Text, "Việc đã bỏ") > strings.Index(list.Text, "Việc đã xong") {
			t.Errorf("cột Xong phải xếp task vừa đóng lên trước:\n%s", list.Text)
		}
	}
	// Tên tiếng Anh của cột cũng dùng được; bấm số task trong danh sách là mở thẻ của task đó.
	e.tg.text(me, "/review")
	e.tg.expect("Chờ duyệt (2 task):")
	e.tg.text(me, fmt.Sprintf("/t%d", ids[store.StatusTodo]))
	e.tg.expect(fmt.Sprintf("#%d Việc mới", ids[store.StatusTodo]))

	// Cột dài: chỉ liệt kê columnLines task, phần còn lại ghi thành một dòng.
	for i := range columnLines {
		e.task(store.TaskFields{Title: fmt.Sprintf("Việc thêm %d", i)})
	}
	e.tg.text(me, "/canlam")
	long := e.tg.expect(fmt.Sprintf("Cần làm (%d task):", columnLines+3))
	if n := strings.Count(long.Text, "\n/t"); n != columnLines || !strings.Contains(long.Text, "… và 3 task khác") {
		t.Errorf("cột dài: %d dòng task\n%s", n, long.Text)
	}

	// Backlog: chỉ mục chưa xong, dòng đầu của nội dung, kèm project và task đã tạo từ mục.
	first, err := e.st.CreateBacklogItem(e.ctx, "Cho khách tự đổi mật khẩu\nqua email", e.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.LinkBacklog(e.ctx, ids[store.StatusTodo], []int64{first.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateBacklogItem(e.ctx, "Báo cáo theo quý", 0); err != nil {
		t.Fatal(err)
	}
	old, err := e.st.CreateBacklogItem(e.ctx, "Ý đã làm xong", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateBacklogItem(e.ctx, old.ID, old.Content, 0, true); err != nil {
		t.Fatal(err)
	}
	e.tg.text(me, "/backlog")
	notes := e.tg.expect("Backlog (2 mục):")
	for _, want := range []string{
		fmt.Sprintf("Mục %d — Cho khách tự đổi mật khẩu … · demo · đã tạo /t%d", first.ID, ids[store.StatusTodo]),
		"— Báo cáo theo quý",
	} {
		if !strings.Contains(notes.Text, want) {
			t.Errorf("danh sách backlog thiếu %q:\n%s", want, notes.Text)
		}
	}
	if strings.Contains(notes.Text, "qua email") || strings.Contains(notes.Text, "Ý đã làm xong") {
		t.Errorf("danh sách backlog chỉ ghi dòng đầu của mục chưa xong:\n%s", notes.Text)
	}
}

// has cho biết tin nhắn có nút nào mang chữ chứa label không.
func (m sentMsg) has(label string) bool {
	for _, row := range m.Buttons {
		for _, b := range row {
			if strings.Contains(b.Text, label) {
				return true
			}
		}
	}
	return false
}

func TestNewTaskPicksSkillsAndMCP(t *testing.T) {
	e := newEnv(t, true)
	e.connect()
	// toConfirm gõ /new rồi chọn người nhận, tới bước xác nhận.
	toConfirm := func(title, who string, pickModel bool) sentMsg {
		t.Helper()
		e.tg.text(me, "/new "+title)
		ask := e.tg.expect("Ai làm task này?")
		e.tg.click(me, ask, ask.button(t, who))
		if pickModel {
			model := e.tg.expect("Dùng model nào?")
			e.tg.click(me, model, model.button(t, "haiku"))
		}
		return e.tg.expect("Tạo task?")
	}

	// Thư viện skill trống và chưa khai báo MCP server: không có nút chọn nào.
	confirm := toConfirm("Việc trơn", "Agent: "+e.provider.Name, true)
	if confirm.has("Skill") || confirm.has("MCP server") {
		t.Errorf("chưa có gì để chọn thì không hiện nút: %+v", confirm.Buttons)
	}
	e.tg.click(me, confirm, confirm.button(t, "Hủy"))
	e.tg.expect("Đã hủy tạo task")

	for _, name := range []string{"viet-bao-cao", "soat-ma"} {
		if _, err := e.eng.Skills().Save(name, "Skill thử "+name, "Làm theo các bước.", true); err != nil {
			t.Fatal(err)
		}
	}
	mantis, err := e.st.CreateMCPServer(e.ctx, store.MCPServer{Name: "mantis", Kind: store.MCPStdio, Command: "mantis-mcp"})
	if err != nil {
		t.Fatal(err)
	}
	redmine, err := e.st.CreateMCPServer(e.ctx, store.MCPServer{Name: "redmine", Kind: store.MCPStdio, Command: "redmine-mcp"})
	if err != nil {
		t.Fatal(err)
	}

	confirm = toConfirm("Việc có đồ nghề", "Agent: "+e.provider.Name, true)
	confirm.button(t, "Skill: chưa chọn")
	e.tg.click(me, confirm, confirm.button(t, "MCP server: chưa chọn"))
	servers := e.tg.expect("Agent được dùng MCP server nào?")
	e.tg.click(me, servers, servers.button(t, "☐ mantis"))
	servers = e.tg.expect("Agent được dùng MCP server nào?")
	e.tg.click(me, servers, servers.button(t, "☐ redmine"))
	servers = e.tg.expect("Agent được dùng MCP server nào?")
	// Bấm lại là bỏ tick.
	e.tg.click(me, servers, servers.button(t, "☑ redmine"))
	servers = e.tg.expect("Agent được dùng MCP server nào?")
	servers.button(t, "☑ mantis")
	servers.button(t, "☐ redmine")
	e.tg.click(me, servers, servers.button(t, "Chọn xong"))
	confirm = e.tg.expect("Tạo task?")
	if !strings.Contains(confirm.Text, "MCP server: mantis") || strings.Contains(confirm.Text, "redmine") {
		t.Errorf("bước xác nhận sau khi chọn MCP server: %q", confirm.Text)
	}

	e.tg.click(me, confirm, confirm.button(t, "Skill: chưa chọn"))
	skills := e.tg.expect("Agent được dùng skill nào?")
	e.tg.click(me, skills, skills.button(t, "☐ viet-bao-cao"))
	skills = e.tg.expect("Agent được dùng skill nào?")
	e.tg.click(me, skills, skills.button(t, "☐ soat-ma"))
	skills = e.tg.expect("Agent được dùng skill nào?")
	e.tg.click(me, skills, skills.button(t, "Chọn xong"))
	confirm = e.tg.expect("Tạo task?")
	if !strings.Contains(confirm.Text, "Skill: soat-ma, viet-bao-cao") {
		t.Errorf("bước xác nhận sau khi chọn skill: %q", confirm.Text)
	}
	confirm.button(t, "Skill: đã chọn 2")
	confirm.button(t, "MCP server: đã chọn 1")
	// Nút của bước chọn đã đóng không còn tick được nữa.
	e.tg.click(me, skills, skills.button(t, "viet-bao-cao"))

	e.tg.click(me, confirm, confirm.button(t, "Tạo, chưa chạy"))
	done := e.tg.expect("Đã tạo #1 Việc có đồ nghề")
	if !strings.Contains(done.Text, "Skill: soat-ma, viet-bao-cao") || !strings.Contains(done.Text, "MCP server: mantis") {
		t.Errorf("tin báo đã tạo: %q", done.Text)
	}
	task, err := e.st.GetTask(e.ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(task.Skills, []string{"soat-ma", "viet-bao-cao"}) || !slices.Equal(task.MCPIDs, []int64{mantis.ID}) || len(task.MCPTools) != 0 {
		t.Errorf("task tạo qua Telegram: skill %v, MCP %v, tool %v (không được có %d)", task.Skills, task.MCPIDs, task.MCPTools, redmine.ID)
	}

	// Task kế tiếp bắt đầu lại từ chưa chọn gì, kể cả khi bấm "Như lần trước".
	e.tg.text(me, "/new Việc sau")
	ask := e.tg.expect("Ai làm task này?")
	e.tg.click(me, ask, ask.button(t, "Như lần trước"))
	confirm = e.tg.expect("Tạo task?")
	confirm.button(t, "Skill: chưa chọn")
	confirm.button(t, "MCP server: chưa chọn")
	e.tg.click(me, confirm, confirm.button(t, "Hủy"))
	e.tg.expect("Đã hủy tạo task")

	// Agent không chạy bằng Claude Code: chọn được skill, không có MCP server.
	other, err := e.st.CreateProvider(e.ctx, store.Provider{Name: "may-khac", Kind: store.KindOpenAI, BaseURL: "http://127.0.0.1:1", Models: []string{"m1"}})
	if err != nil {
		t.Fatal(err)
	}
	confirm = toConfirm("Việc cho máy khác", "Agent: "+other.Name, false)
	if !confirm.has("Skill: chưa chọn") || confirm.has("MCP server") {
		t.Errorf("agent không phải Claude Code: %+v", confirm.Buttons)
	}
}
