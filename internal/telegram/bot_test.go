package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	bot := New(st, eng, create, Options{APIBase: tg.srv.URL, PollTimeout: time.Second})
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
