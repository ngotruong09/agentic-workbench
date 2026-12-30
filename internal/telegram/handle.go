package telegram

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/store"
)

const helpText = `Workbench báo ở đây khi một task cần bạn, và nhận các lệnh sau:

/status — tình hình chung, các task đang chờ bạn
/tasks — danh sách task còn mở
/backlog — các ý tưởng trong backlog chưa thành task
/canlam — task ở cột Cần làm
/danglam — task ở cột Đang làm
/choduyet — task ở cột Chờ duyệt
/xong — task ở cột Xong
/task 12 — xem task 12 kèm các nút thao tác
/new tiêu đề — tạo task mới (xuống dòng để viết thêm nội dung)
/note nội dung — ghi một ý tưởng vào backlog (chưa phải task)
/mau — tạo task từ mẫu hoặc chuỗi đã soạn sẵn
/lich — xem các lịch định kỳ, cho một lịch chạy ngay
/homnay — tóm tắt hôm nay: việc xong, việc chờ bạn, mức dùng
/report — báo cáo tuần này (thêm thang hoặc nam để đổi kỳ)
/run 12 — cho agent chạy hoặc chạy tiếp
/stop 12 — dừng agent, hoặc rút khỏi hàng chờ
/approve 12 — duyệt plan
/accept 12 — nhận kết quả (có hỏi lại)
/discard 12 — bỏ task (có hỏi lại)
/diff 12 — xem thay đổi của task
/c 12 nội dung — gửi bình luận cho task
/cancel — hủy việc đang nhập dở

Muốn trả lời agent hoặc yêu cầu sửa: reply thẳng vào tin nhắn của task đó.`

// newTaskPrompt mở đầu tin nhắn hỏi nội dung task mới; reply vào tin đó là tạo task.
const newTaskPrompt = "Task mới."

// pendingInput là việc bot đang chờ bạn gõ tiếp: nội dung của một bình luận, của một task mới, hoặc của một ghi chú.
type pendingInput struct {
	kind    string // "comment", "new" hoặc "note"
	taskID  int64
	expires time.Time
}

func (b *Bot) setPending(p *pendingInput) {
	b.mu.Lock()
	b.pending = p
	b.mu.Unlock()
}

// takePending lấy việc đang chờ (nếu còn hạn) và xóa nó.
func (b *Bot) takePending() *pendingInput {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pending
	b.pending = nil
	if p == nil || time.Now().After(p.expires) {
		return nil
	}
	return p
}

func (s *session) handle(ctx context.Context, u tgUpdate) {
	switch {
	case u.Message != nil:
		// Log chỉ ghi tên lệnh: nội dung tin nhắn (kể cả mã ghép đôi) không đi vào file log.
		what := fmt.Sprintf("tin nhắn %d ký tự", len([]rune(u.Message.Text)))
		if word := strings.Fields(u.Message.Text); len(word) > 0 && strings.HasPrefix(word[0], "/") {
			what = "lệnh " + applog.Clip(word[0], 40)
		}
		applog.Debugf("telegram", "nhận %s", what)
		s.onMessage(ctx, u.Message)
	case u.Callback != nil:
		applog.Debugf("telegram", "nhận bấm nút %s", applog.Clip(u.Callback.Data, 60))
		s.onCallback(ctx, u.Callback)
	}
}

func (s *session) onMessage(ctx context.Context, m *tgMessage) {
	// Chỉ nhận chat riêng với một người; nhóm và kênh bị bỏ qua hoàn toàn.
	if m.From == nil || m.From.IsBot || m.Chat.Type != "private" {
		return
	}
	text := strings.TrimSpace(m.Text)
	if handled, reply := s.b.tryPair(ctx, m, text); handled {
		if reply != "" {
			_, err := s.sendParts(ctx, m.Chat.ID, split(reply, partLimit), nil, "")
			s.logSend(ctx, err)
		}
		return
	}
	// Người lạ không nhận được phản hồi nào, kể cả câu từ chối.
	cfg := s.b.config()
	if cfg.UserID == 0 || m.From.ID != cfg.UserID || m.Chat.ID != cfg.ChatID {
		return
	}
	if sent := time.Unix(m.Date, 0); m.Date > 0 && time.Since(sent) > staleAfter {
		s.say(ctx, fmt.Sprintf("Bỏ qua tin bạn gửi lúc %s vì tới giờ workbench mới nhận được. Hãy gửi lại nếu vẫn cần.", sent.Format("15:04 02/01")))
		return
	}
	if text == "" {
		s.say(ctx, "Workbench chỉ đọc tin nhắn văn bản.")
		return
	}
	if strings.HasPrefix(text, "/") {
		s.onCommand(ctx, text)
		return
	}
	s.onText(ctx, m, text)
}

var openCardRe = regexp.MustCompile(`^t(\d+)$`)

// onCommand xử lý một lệnh gõ tay. Lệnh làm đổi trạng thái task luôn cần số task sau một khoảng trắng: trên Telegram,
// chữ "/lệnh" trong một tin nhắn (kể cả trong trả lời của agent) bấm vào là gửi đi ngay, nên dạng bấm được chỉ có
// "/t12", là lệnh mở thẻ, không thay đổi gì.
func (s *session) onCommand(ctx context.Context, text string) {
	cmd, rest := splitCommand(text)
	if m := openCardRe.FindStringSubmatch(cmd); m != nil {
		cmd, rest = "task", m[1]
	}
	withID := func(act string) {
		id, ok := parseID(rest)
		if !ok {
			s.say(ctx, fmt.Sprintf("Thiếu số task. Ví dụ: /%s 12", cmd))
			return
		}
		s.taskAction(ctx, act, id, -1)
	}
	switch cmd {
	case "start", "help":
		s.say(ctx, helpText)
	case "status":
		s.status(ctx)
	case "tasks":
		s.tasks(ctx)
	case "backlog":
		s.backlog(ctx)
	case "canlam", "todo":
		s.column(ctx, boardTodo)
	case "danglam", "doing":
		s.column(ctx, boardDoing)
	case "choduyet", "review":
		s.column(ctx, boardReview)
	case "xong", "done":
		s.column(ctx, boardDone)
	case "task", "t":
		withID("show")
	case "run":
		withID("run")
	case "stop":
		withID("stop")
	case "approve":
		withID("ap")
	case "accept":
		withID("acc")
	case "discard":
		withID("dis")
	case "diff":
		withID("diff")
	case "c", "comment":
		arg, body, _ := strings.Cut(rest, " ")
		if nl := strings.IndexByte(arg, '\n'); nl >= 0 {
			arg, body = rest[:nl], rest[nl+1:]
		}
		id, ok := parseID(arg)
		if body = strings.TrimSpace(body); !ok || body == "" {
			s.say(ctx, "Cách dùng: /c 12 nội dung bình luận")
			return
		}
		s.comment(ctx, id, body)
	case "new":
		if rest == "" {
			s.b.setPending(&pendingInput{kind: "new", expires: time.Now().Add(staleAfter)})
			s.ask(ctx, newTaskPrompt+" Gửi tiêu đề ở dòng đầu, xuống dòng rồi viết nội dung giao việc (nếu có).", "Tiêu đề task")
			return
		}
		s.startDraft(ctx, rest)
	case "note", "ghichu":
		if rest == "" {
			s.b.setPending(&pendingInput{kind: "note", expires: time.Now().Add(staleAfter)})
			s.ask(ctx, notePrompt+" Gửi nội dung ý tưởng hoặc việc cần nhớ; workbench ghi vào backlog, chưa tạo task.", "Nội dung ghi chú")
			return
		}
		s.b.setPending(nil)
		s.addNote(ctx, rest)
	case "mau", "templates":
		s.openMenu(ctx, false)
	case "lich", "schedules":
		s.openMenu(ctx, true)
	case "homnay", "today":
		s.sendDigest(ctx)
	case "report", "baocao":
		s.sendReport(ctx, rest)
	case "cancel":
		waiting := s.b.takePending() != nil
		switch {
		case s.b.takeDraft() != nil:
			s.say(ctx, "Đã hủy việc tạo task đang dở.")
		case waiting:
			s.say(ctx, "Đã hủy việc đang nhập dở.")
		default:
			s.say(ctx, "Không có gì đang dở.")
		}
	default:
		s.say(ctx, "Không có lệnh /"+cmd+". Gõ /help để xem các lệnh.")
	}
}

// onText xử lý tin nhắn thường: trả lời cho một task (khi reply vào tin của task), hoặc nội dung bot đang chờ.
func (s *session) onText(ctx context.Context, m *tgMessage, text string) {
	if r := m.ReplyTo; r != nil && r.From != nil && r.From.IsBot {
		src := r.Text
		if src == "" {
			src = r.Caption
		}
		if strings.HasPrefix(src, newTaskPrompt) {
			s.b.setPending(nil)
			s.startDraft(ctx, text)
			return
		}
		if strings.HasPrefix(src, notePrompt) {
			s.b.setPending(nil)
			s.addNote(ctx, text)
			return
		}
		if id, ok := taskRef(src); ok {
			s.b.setPending(nil)
			s.comment(ctx, id, text)
			return
		}
	}
	if p := s.b.takePending(); p != nil {
		switch p.kind {
		case "new":
			s.startDraft(ctx, text)
		case "note":
			s.addNote(ctx, text)
		default:
			s.comment(ctx, p.taskID, text)
		}
		return
	}
	s.say(ctx, "Chưa rõ tin này dành cho task nào. Reply vào tin nhắn của task để trả lời agent, gửi /new để tạo task mới, /note để ghi vào backlog, hoặc /help để xem các lệnh.")
}

// comment ghi bình luận của bạn vào task; task đang chờ bạn (hoặc lỗi, bị hủy) thì cho agent chạy tiếp luôn.
func (s *session) comment(ctx context.Context, id int64, body string) {
	b := s.b
	t, err := b.st.GetTask(ctx, id)
	if err != nil {
		s.say(ctx, fmt.Sprintf("Không tìm thấy task #%d.", id))
		return
	}
	if t.Status == store.StatusDone || t.Status == store.StatusDiscarded {
		s.say(ctx, head(t)+"\nTask đã đóng nên không nhận thêm bình luận.")
		return
	}
	if _, err := b.st.AddComment(ctx, id, store.AuthorUser, body, nil); err != nil {
		s.say(ctx, head(t)+"\nKhông lưu được bình luận: "+err.Error())
		return
	}
	b.note(ctx, "telegram.action", &id, "Qua Telegram: gửi bình luận.")
	if !store.Automated(t.Assignee) {
		s.say(ctx, head(t)+"\nĐã lưu ghi chú.")
		return
	}
	switch t.Status {
	case store.StatusWaiting, store.StatusReview, store.StatusFailed, store.StatusCanceled:
		if err := b.eng.Enqueue(ctx, id, "comment"); err != nil {
			s.say(ctx, head(t)+"\nĐã lưu bình luận nhưng chưa chạy tiếp được: "+err.Error())
			return
		}
		s.say(ctx, head(t)+"\nĐã gửi cho agent và đưa task vào hàng chờ. Workbench sẽ báo khi agent xong.")
	case store.StatusQueued, store.StatusRunning:
		s.say(ctx, head(t)+"\nĐã lưu. Agent sẽ đọc bình luận này ở lần chạy sau.")
	default:
		s.say(ctx, fmt.Sprintf("%s\nĐã lưu. Task chưa chạy: gửi /run %d khi muốn agent bắt đầu.", head(t), id))
	}
}

func (s *session) onCallback(ctx context.Context, cb *tgCallback) {
	cfg := s.b.config()
	if cfg.UserID == 0 || cb.From.ID != cfg.UserID || cb.Message == nil || cb.Message.Chat.ID != cfg.ChatID {
		return
	}
	parts := strings.Split(cb.Data, ":")
	res := result{toast: "Nút này không còn dùng được."}
	switch {
	case len(parts) >= 3 && parts[0] == "t":
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			break
		}
		bind := int64(-1)
		if len(parts) >= 4 {
			if bind, err = strconv.ParseInt(parts[3], 10, 64); err != nil {
				break
			}
		}
		res = s.taskAction(ctx, parts[1], id, bind)
	case len(parts) >= 3 && parts[0] == "n":
		res = s.draftAction(ctx, cb.Message.MessageID, parts[1], parts[2:])
	case len(parts) >= 3 && parts[0] == "m":
		res = s.menuAction(ctx, cb.Message.MessageID, parts[1], parts[2:])
	case len(parts) >= 4 && parts[0] == "r":
		res = s.reportAction(ctx, cb.Message.MessageID, parts[1:])
	case len(parts) >= 4 && parts[0] == "b":
		res = s.noteAction(ctx, cb.Message.MessageID, parts[1], parts[2:])
	}
	s.answer(ctx, cb.ID, res.toast)
	if res.strip {
		s.stripKB(ctx, cb.Message.MessageID)
	}
}

// result là kết quả của một thao tác bấm nút.
type result struct {
	toast string // câu ngắn hiện ngay trên nút vừa bấm
	strip bool   // gỡ các nút của tin nhắn vừa bấm, vì chúng không còn đúng
}

// taskAction thực hiện một thao tác trên task, từ nút bấm hoặc từ lệnh gõ tay. bind là id lần chạy mà nút đang mô tả
// (-1 nếu không ràng buộc): khác lần chạy gần nhất thì thao tác bị từ chối.
func (s *session) taskAction(ctx context.Context, act string, id, bind int64) result {
	b := s.b
	t, err := b.st.GetTask(ctx, id)
	if err != nil {
		s.say(ctx, fmt.Sprintf("Không tìm thấy task #%d.", id))
		return result{toast: "Không tìm thấy task", strip: true}
	}
	fail := func(err error) result {
		s.say(ctx, head(t)+"\n"+err.Error())
		return result{toast: "Chưa làm được, xem tin nhắn mới"}
	}
	done := func(toast, activity, reply string) result {
		b.note(ctx, "telegram.action", &id, "Qua Telegram: "+activity+".")
		s.say(ctx, head(t)+"\n"+reply)
		return result{toast: toast, strip: true}
	}
	if act == "ap" || act == "acc" || act == "accok" {
		if bind >= 0 && s.latestRun(ctx, id) != bind {
			s.say(ctx, head(t)+"\nTask đã chạy thêm sau tin nhắn bạn vừa bấm, nên nút đó không còn dùng được. Tình trạng hiện tại:")
			s.sendCard(ctx, t, "")
			return result{toast: "Tin nhắn này đã cũ", strip: true}
		}
	}

	switch act {
	case "show":
		s.sendCard(ctx, t, "")
		return result{}

	case "ap":
		if err := b.eng.ApprovePlan(ctx, id); err != nil {
			return fail(err)
		}
		return done("Đã duyệt plan", "duyệt plan", "Đã duyệt plan. Agent vào hàng chờ để bắt đầu làm; workbench sẽ báo khi xong.")

	case "run":
		if err := b.eng.Enqueue(ctx, id, "manual"); err != nil {
			return fail(err)
		}
		reply := "Đã đưa vào hàng chờ. Workbench sẽ báo khi agent xong."
		// Task vừa vào hàng chờ; hỏi lại engine xem nó còn phải chờ task nào xong trước.
		if queued, err := b.st.GetTask(ctx, id); err == nil {
			if wait := s.waiting(ctx, queued); len(wait) > 0 {
				reply = "Đã đưa vào hàng chờ. Task sẽ chạy khi " + refs(wait, "#") + " xong."
			}
		}
		return done("Đã đưa vào hàng chờ", "cho agent chạy", reply)

	case "stop":
		if err := b.eng.Cancel(ctx, id); err != nil {
			return fail(err)
		}
		if t.Status == store.StatusRunning {
			return done("Đang dừng agent", "dừng agent", "Đã yêu cầu dừng agent. Phần đã làm được giữ lại, task về Chờ duyệt. Reply tin nhắn của task để nói tiếp với agent.")
		}
		return done("Đã rút khỏi hàng chờ", "hủy task trước khi chạy", "Đã rút task khỏi hàng chờ.")

	case "acc":
		if !store.Automated(t.Assignee) || t.Status != store.StatusReview {
			return fail(engine.Error("Chỉ nhận được kết quả khi task của agent đang chờ duyệt."))
		}
		text := head(t) + "\nNhận kết quả?"
		confirm := "Xác nhận nhận kết quả"
		if d, err := b.eng.Diff(ctx, id); err == nil && d.HasWorktree {
			text += fmt.Sprintf("\nNhánh của task sẽ được merge vào nhánh %s của repo %s.", d.TargetBranch, t.ProjectName)
			if stat := strings.TrimSpace(d.Stat); stat != "" && b.config().Details {
				text += "\n\n" + clip(stat, partLimit/2)
			} else if line := statLine(d.Stat); line != "" {
				text += "\nThay đổi: " + line + "."
			}
			confirm = "⚠️ Xác nhận merge vào " + d.TargetBranch
		} else {
			text += "\nAgent làm ngay trong thư mục dự án nên thay đổi đã nằm sẵn ở đó, workbench không commit. Nhận kết quả chỉ đánh dấu task đã xong."
			if err == nil && d.Direct {
				if stat := strings.TrimSpace(d.Stat); stat != "" && b.config().Details {
					text += "\n\n" + clip(stat, partLimit/2)
				} else if line := statLine(d.Stat); line != "" {
					text += "\nThay đổi: " + line + "."
				}
			}
		}
		s.sayTask(ctx, id, text, keyboard{
			{{Text: confirm, Data: boundData("accok", id, s.latestRun(ctx, id))}},
			{{Text: "Thôi", Data: taskData("x", id)}},
		})
		return result{toast: "Xác nhận ở tin nhắn mới"}

	case "accok":
		if err := b.eng.Accept(ctx, id); err != nil {
			return fail(err)
		}
		return done("Đã nhận kết quả", "nhận kết quả", "Đã nhận kết quả. Task xong.")

	case "dis":
		if !store.Automated(t.Assignee) {
			return fail(engine.Error("Chỉ bỏ được task giao cho agent hoặc cụm agent."))
		}
		ask := "\nBỏ task này? Workbench không hoàn tác gì: phần agent đã sửa (nếu có) vẫn nằm trong thư mục dự án."
		if t.Worktree != "" {
			ask = "\nBỏ task này? Worktree và nhánh của task bị xóa, phần agent đã làm sẽ mất. Repo gốc không thay đổi."
		}
		s.sayTask(ctx, id, head(t)+ask, keyboard{
			{{Text: "⚠️ Xác nhận bỏ", Data: taskData("disok", id)}},
			{{Text: "Thôi", Data: taskData("x", id)}},
		})
		return result{toast: "Xác nhận ở tin nhắn mới"}

	case "disok":
		if err := b.eng.Discard(ctx, id); err != nil {
			return fail(err)
		}
		return done("Đã bỏ task", "bỏ task", "Đã bỏ task.")

	case "x":
		return result{toast: "Đã thôi", strip: true}

	case "diff":
		return s.sendDiff(ctx, t)

	case "cm":
		if t.Status == store.StatusDone || t.Status == store.StatusDiscarded {
			return fail(engine.Error("Task đã đóng nên không nhận thêm bình luận."))
		}
		b.setPending(&pendingInput{kind: "comment", taskID: id, expires: time.Now().Add(staleAfter)})
		s.ask(ctx, head(t)+"\nViết nội dung gửi cho agent rồi gửi đi.", "Nội dung gửi cho agent")
		return result{toast: "Viết nội dung rồi gửi"}

	case "start", "done", "todo":
		status := map[string]string{"start": store.StatusDoing, "done": store.StatusDone, "todo": store.StatusTodo}[act]
		if err := b.eng.Move(ctx, id, status); err != nil {
			return fail(err)
		}
		reply := map[string]string{"start": "Đã chuyển sang Đang làm.", "done": "Đã đánh dấu xong.", "todo": "Đã chuyển về Cần làm."}[act]
		return done(reply, "chuyển task sang "+status, reply)
	}
	return result{toast: "Nút này không còn dùng được.", strip: true}
}

func (s *session) sendDiff(ctx context.Context, t store.Task) result {
	b := s.b
	cfg := b.config()
	if !cfg.Details {
		s.say(ctx, head(t)+"\nĐang tắt gửi nội dung qua Telegram (trong Cài đặt), nên diff chỉ xem được trên workbench.")
		return result{toast: "Diff chỉ xem được trên workbench"}
	}
	d, err := b.eng.Diff(ctx, t.ID)
	if err != nil {
		s.say(ctx, head(t)+"\n"+err.Error())
		return result{toast: "Không đọc được diff"}
	}
	if !d.HasWorktree && !d.Direct {
		s.say(ctx, head(t)+"\nTask chưa có thay đổi nào để xem: agent chưa chạy lần nào.")
		return result{toast: "Chưa có thay đổi"}
	}
	if d.NoGit {
		s.say(ctx, head(t)+"\nThư mục dự án của task không dùng git nên workbench không liệt kê được thay đổi. Hãy xem tóm tắt của agent và mở thư mục để kiểm tra.")
		return result{toast: "Không có diff"}
	}
	stat := strings.TrimSpace(d.Stat)
	if stat == "" {
		s.say(ctx, head(t)+"\nChưa có file nào thay đổi kể từ khi task bắt đầu.")
		return result{toast: "Không có thay đổi"}
	}
	if d.Direct {
		s.sayTask(ctx, t.ID, fmt.Sprintf("%s\nThay đổi trong thư mục dự án kể từ khi task bắt đầu (nhánh %s, chưa commit):\n\n%s", head(t), d.TargetBranch, stat), nil)
	} else {
		s.sayTask(ctx, t.ID, fmt.Sprintf("%s\nThay đổi so với lúc tách nhánh (sẽ merge vào %s):\n\n%s", head(t), d.TargetBranch, stat), nil)
	}
	if d.Patch != "" {
		caption := fmt.Sprintf("#%d diff đầy đủ", t.ID)
		if d.Truncated {
			caption += " (đã cắt bớt vì quá dài; xem trọn vẹn trên workbench)"
		}
		// Đuôi .txt để điện thoại mở được ngay.
		if err := s.c.sendDocument(ctx, cfg.ChatID, fmt.Sprintf("task-%d.diff.txt", t.ID), caption, []byte(d.Patch)); err != nil {
			s.logSend(ctx, err)
			s.say(ctx, head(t)+"\nKhông gửi được file diff: "+explain(err))
		}
	}
	return result{toast: "Đã gửi diff"}
}

// ---------- Tổng quan ----------

func (s *session) status(ctx context.Context) {
	b := s.b
	st, err := b.eng.Status(ctx)
	if err != nil {
		s.say(ctx, "Không đọc được tình hình: "+err.Error())
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Đang chạy: %d · Hàng chờ: %d · Chờ bạn: %d\n", st.Running, st.Queued, st.Review)
	if st.DailyTokenCap > 0 {
		fmt.Fprintf(&sb, "Token hôm nay: %s / %s", engine.Num(st.TokensToday), engine.Num(st.DailyTokenCap))
	} else {
		fmt.Fprintf(&sb, "Token hôm nay: %s (không đặt trần)", engine.Num(st.TokensToday))
	}
	if st.Paused != "" {
		sb.WriteString("\n" + st.Paused)
	}
	tasks, err := b.st.ListTasks(ctx)
	if err == nil {
		s.section(ctx, &sb, "Chờ bạn", tasks, func(t store.Task) bool {
			return store.Automated(t.Assignee) && (t.Status == store.StatusWaiting || t.Status == store.StatusReview)
		})
		s.section(ctx, &sb, "Đang chạy", tasks, func(t store.Task) bool { return t.Status == store.StatusRunning })
		s.section(ctx, &sb, "Lỗi hoặc bị dừng", tasks, func(t store.Task) bool { return t.Status == store.StatusFailed || t.Status == store.StatusCanceled })
	}
	s.say(ctx, sb.String())
}

func (s *session) tasks(ctx context.Context) {
	tasks, err := s.b.st.ListTasks(ctx)
	if err != nil {
		s.say(ctx, "Không đọc được danh sách task: "+err.Error())
		return
	}
	var sb strings.Builder
	for _, c := range []board{boardReview, boardDoing, boardTodo} {
		s.section(ctx, &sb, c.title, tasks, c.has)
	}
	if sb.Len() == 0 {
		s.say(ctx, "Không còn task nào đang mở. Gửi /new để tạo task.")
		return
	}
	s.say(ctx, strings.TrimSpace(sb.String()))
}

// board là một cột task của bảng trên web: tên cột và các trạng thái nằm trong cột đó. Phải khớp với COLUMNS ở
// web/src/pages/Tasks.tsx, để lệnh của cột nào trả đúng những task bạn thấy ở cột đó.
type board struct {
	title    string
	statuses []string
}

var (
	boardTodo   = board{"Cần làm", []string{store.StatusTodo, store.StatusFailed, store.StatusCanceled}}
	boardDoing  = board{"Đang làm", []string{store.StatusDoing, store.StatusQueued, store.StatusRunning}}
	boardReview = board{"Chờ duyệt", []string{store.StatusReview, store.StatusWaiting}}
	boardDone   = board{"Xong", []string{store.StatusDone, store.StatusDiscarded}}
)

func (c board) has(t store.Task) bool { return slices.Contains(c.statuses, t.Status) }

// columnLines là số dòng nhiều nhất trong danh sách của một cột; còn lại thì xem trên workbench.
const columnLines = 30

// column trả lời lệnh của một cột: các task đang nằm ở cột đó. Cột Xong xếp task vừa đóng lên trước, các cột khác
// xếp task mới tạo lên trước như /tasks.
func (s *session) column(ctx context.Context, c board) {
	all, err := s.b.st.ListTasks(ctx)
	if err != nil {
		s.say(ctx, "Không đọc được danh sách task: "+err.Error())
		return
	}
	var tasks []store.Task
	for _, t := range all {
		if c.has(t) {
			tasks = append(tasks, t)
		}
	}
	if len(tasks) == 0 {
		s.say(ctx, fmt.Sprintf("Cột %s đang trống.", c.title))
		return
	}
	if c.title == boardDone.title {
		slices.SortStableFunc(tasks, func(a, b store.Task) int { return b.StatusAt.Compare(a.StatusAt) })
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s (%d task):", c.title, len(tasks))
	for i, t := range tasks {
		if i == columnLines {
			fmt.Fprintf(&sb, "\n… và %d task khác, xem đầy đủ trên workbench", len(tasks)-columnLines)
			break
		}
		sb.WriteString("\n" + s.listLine(ctx, t))
	}
	s.say(ctx, sb.String())
}

// backlog trả lời lệnh /backlog: các ý tưởng chưa đánh dấu xong, mới ghi trước. Mục backlog không phải task nên
// không có thẻ để mở; task đã tạo từ mục thì ghi kèm dạng bấm được.
func (s *session) backlog(ctx context.Context) {
	items, err := s.b.st.ListBacklog(ctx, false)
	if err != nil {
		s.say(ctx, "Không đọc được backlog: "+err.Error())
		return
	}
	if len(items) == 0 {
		s.say(ctx, "Backlog đang trống. Gửi /note để ghi một ý tưởng.")
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Backlog (%d mục):", len(items))
	for i, item := range items {
		if i == columnLines {
			fmt.Fprintf(&sb, "\n… và %d mục khác, xem đầy đủ trên workbench", len(items)-columnLines)
			break
		}
		sb.WriteString("\n" + backlogLine(item))
	}
	s.say(ctx, sb.String())
}

// backlogLine là dòng của một mục backlog trong danh sách: số mục, dòng đầu của nội dung, project và các task đã tạo từ mục.
func backlogLine(item store.BacklogItem) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(item.Content), "\n")
	text := []rune(strings.TrimSpace(first))
	switch {
	case len(text) > 60:
		text = append(text[:59], '…')
	case strings.TrimSpace(rest) != "":
		text = append(text, ' ', '…')
	}
	line := fmt.Sprintf("Mục %d — %s", item.ID, string(text))
	if item.ProjectName != "" {
		line += " · " + item.ProjectName
	}
	if len(item.Tasks) > 0 {
		ids := make([]int64, len(item.Tasks))
		for i, t := range item.Tasks {
			ids[i] = t.ID
		}
		line += " · đã tạo " + refs(ids, "/t")
	}
	return line
}

// section viết một nhóm task vào sb: tiêu đề nhóm rồi mỗi task một dòng; nhóm trống thì không viết gì.
func (s *session) section(ctx context.Context, sb *strings.Builder, title string, tasks []store.Task, keep func(store.Task) bool) {
	const maxLines = 15
	n := 0
	for _, t := range tasks {
		if !keep(t) {
			continue
		}
		if n == 0 {
			sb.WriteString("\n\n" + title + ":")
		}
		if n++; n <= maxLines {
			sb.WriteString("\n" + s.listLine(ctx, t))
		}
	}
	if n > maxLines {
		fmt.Fprintf(sb, "\n… và %d task khác", n-maxLines)
	}
}
