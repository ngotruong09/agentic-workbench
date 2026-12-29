package telegram

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/store"
)

// session là một lần nối tới Telegram bằng một token: nhận tin, xử lý lệnh và gửi thông báo cho tới khi ctx bị hủy
// (workbench tắt, hoặc token hay công tắc bật/tắt vừa đổi).
type session struct {
	b *Bot
	c *client
	// patient: kiên nhẫn thử lại khi không gửi được (dùng cho thông báo). Trả lời một lệnh thì chỉ thử lại một lần,
	// vì bạn đang chờ và có thể gõ lại.
	patient bool
}

var commands = []map[string]string{
	{"command": "status", "description": "Tình hình chung và các task đang chờ bạn"},
	{"command": "tasks", "description": "Danh sách task còn mở"},
	{"command": "backlog", "description": "Các ý tưởng trong backlog chưa thành task"},
	{"command": "canlam", "description": "Task ở cột Cần làm"},
	{"command": "danglam", "description": "Task ở cột Đang làm"},
	{"command": "choduyet", "description": "Task ở cột Chờ duyệt"},
	{"command": "xong", "description": "Task ở cột Xong"},
	{"command": "new", "description": "Tạo task mới: /new tiêu đề, xuống dòng rồi nội dung"},
	{"command": "note", "description": "Ghi một ý tưởng vào backlog: /note nội dung"},
	{"command": "mau", "description": "Tạo task từ mẫu hoặc chuỗi đã soạn sẵn"},
	{"command": "lich", "description": "Xem các lịch định kỳ, cho một lịch chạy ngay"},
	{"command": "homnay", "description": "Tóm tắt hôm nay"},
	{"command": "report", "description": "Báo cáo tuần này; /report thang, /report nam"},
	{"command": "task", "description": "Xem một task: /task 12"},
	{"command": "run", "description": "Cho agent chạy hoặc chạy tiếp: /run 12"},
	{"command": "stop", "description": "Dừng agent hoặc rút khỏi hàng chờ: /stop 12"},
	{"command": "approve", "description": "Duyệt plan: /approve 12"},
	{"command": "accept", "description": "Nhận kết quả: /accept 12"},
	{"command": "discard", "description": "Bỏ task: /discard 12"},
	{"command": "diff", "description": "Xem thay đổi của task: /diff 12"},
	{"command": "cancel", "description": "Hủy việc đang nhập dở"},
	{"command": "help", "description": "Các lệnh"},
}

func (s *session) run(ctx context.Context) {
	b := s.b
	b.setState(StateConnecting, "")
	delay := 3 * time.Second
	for {
		me, err := s.c.getMe(ctx)
		if err == nil {
			b.setBotName(ctx, me.Username)
			break
		}
		if ctx.Err() != nil {
			return
		}
		b.setState(StateError, explain(err))
		wait := delay
		if rejected(err) {
			wait = 5 * time.Minute // chỉ token mới sửa được; đổi token sẽ mở một phiên khác
		} else if delay < time.Minute {
			delay *= 2
		}
		if !sleep(ctx, wait) {
			return
		}
	}
	if err := s.call(ctx, "setMyCommands", map[string]any{"commands": commands}, nil); err != nil && ctx.Err() == nil {
		log.Printf("telegram: không đặt được danh sách lệnh: %v", err)
	}
	offset, ok := s.skipBacklog(ctx)
	if !ok {
		return
	}
	// Chỉ báo "đã nối" sau khi bỏ xong tin tồn: từ đây mọi tin gửi tới đều được xử lý.
	b.setState(StateOK, "")

	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Add(1)
	go func() {
		defer wg.Done()
		sender := &session{b: b, c: s.c, patient: true}
		tick := time.NewTicker(digestEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-b.events:
				sender.safely(func() { sender.notify(ctx, ev) })
			case <-tick.C:
				sender.safely(func() { sender.digestDue(ctx) })
			}
		}
	}()

	delay = 3 * time.Second
	for ctx.Err() == nil {
		updates, err := s.c.getUpdates(ctx, offset, b.poll)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.setState(StateError, explain(err))
			if !sleep(ctx, delay) {
				return
			}
			if delay < time.Minute {
				delay *= 2
			}
			continue
		}
		delay = 3 * time.Second
		b.setState(StateOK, "")
		for _, u := range updates {
			offset = u.UpdateID + 1
			s.safely(func() { s.handle(ctx, u) })
		}
	}
}

// safely chạy fn và chặn panic: một tin nhắn lạ không được làm sập workbench đang chạy agent.
func (s *session) safely(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("telegram: lỗi khi xử lý: %v", r)
		}
	}()
	fn()
}

// skipBacklog bỏ qua mọi tin Telegram còn giữ từ lúc workbench chưa nối: một lệnh gõ từ trước không nên tự chạy khi
// workbench mở lại. Trả về id của update đầu tiên sẽ nhận.
func (s *session) skipBacklog(ctx context.Context) (offset int64, ok bool) {
	delay := 3 * time.Second
	for {
		// offset -1: Telegram chỉ trả về update mới nhất.
		updates, err := s.c.getUpdates(ctx, -1, 0)
		if err == nil {
			if len(updates) == 0 {
				return 0, true
			}
			last := updates[len(updates)-1]
			var from int64
			switch {
			case last.Message != nil && last.Message.From != nil:
				from = last.Message.From.ID
			case last.Callback != nil:
				from = last.Callback.From.ID
			}
			if cfg := s.b.config(); cfg.UserID != 0 && from == cfg.UserID {
				s.say(ctx, "Workbench vừa nối lại với Telegram. Những gì bạn gửi trong lúc workbench chưa chạy đã bị bỏ qua; hãy gửi lại nếu vẫn cần.")
			}
			return last.UpdateID + 1, true
		}
		if ctx.Err() != nil {
			return 0, false
		}
		s.b.setState(StateError, explain(err))
		if !sleep(ctx, delay) {
			return 0, false
		}
		if delay < time.Minute {
			delay *= 2
		}
	}
}

func (b *Bot) setBotName(ctx context.Context, name string) {
	if _, _, err := b.update(ctx, func(cfg *store.Telegram) error { cfg.BotName = name; return nil }); err != nil {
		log.Printf("telegram: lưu tên bot: %v", err)
	}
}

// ---------- Gửi ----------

// retryDelay là khoảng chờ đầu tiên trước khi gọi lại Telegram; mỗi lần sau chờ gấp đôi, tối đa một phút.
var retryDelay = 3 * time.Second

// call gọi Bot API và thử lại khi lỗi có thể tự hết (mất mạng, bị giới hạn tốc độ).
func (s *session) call(ctx context.Context, method string, params, out any) error {
	deadline := time.Now().Add(notifyPatience)
	delay := retryDelay
	for attempt := 0; ; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := s.c.call(callCtx, method, params, out)
		cancel()
		if err == nil || !retryable(err) || ctx.Err() != nil {
			return err
		}
		wait := delay
		var api *apiError
		if errors.As(err, &api) && api.RetryAfter > 0 {
			wait = time.Duration(api.RetryAfter) * time.Second
		}
		if s.patient {
			if time.Now().Add(wait).After(deadline) {
				return err
			}
		} else if attempt >= 1 || wait > 10*time.Second {
			return err
		}
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
		if delay < time.Minute {
			delay *= 2
		}
	}
}

// sendParts gửi lần lượt các đoạn tới chat; bàn phím (hoặc yêu cầu reply) gắn vào đoạn cuối. Trả về id của tin cuối.
func (s *session) sendParts(ctx context.Context, chat int64, parts []string, kb keyboard, forceReply string) (int64, error) {
	var last int64
	for i, part := range parts {
		p := map[string]any{"chat_id": chat, "text": part, "link_preview_options": map[string]any{"is_disabled": true}}
		if i == len(parts)-1 {
			switch {
			case len(kb) > 0:
				p["reply_markup"] = map[string]any{"inline_keyboard": kb}
			case forceReply != "":
				p["reply_markup"] = map[string]any{"force_reply": true, "input_field_placeholder": forceReply}
			}
		}
		var m tgMessage
		if err := s.call(ctx, "sendMessage", p, &m); err != nil {
			return last, err
		}
		last = m.MessageID
	}
	return last, nil
}

func (s *session) logSend(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		log.Printf("telegram: không gửi được tin nhắn: %v", err)
	}
}

// say gửi một tin nhắn văn bản tới người đã ghép đôi.
func (s *session) say(ctx context.Context, text string) {
	_, err := s.sendParts(ctx, s.b.config().ChatID, split(text, partLimit), nil, "")
	s.logSend(ctx, err)
}

// sayKB gửi tin nhắn kèm các nút và trả về id của tin (0 nếu không gửi được).
func (s *session) sayKB(ctx context.Context, text string, kb keyboard) int64 {
	id, err := s.sendParts(ctx, s.b.config().ChatID, split(text, partLimit), kb, "")
	s.logSend(ctx, err)
	return id
}

// ask gửi một câu hỏi và mở sẵn ô reply trên Telegram.
func (s *session) ask(ctx context.Context, text, placeholder string) {
	_, err := s.sendParts(ctx, s.b.config().ChatID, split(text, partLimit), nil, placeholder)
	s.logSend(ctx, err)
}

// sayTask gửi một tin nhắn về task; tin dài được cắt và mỗi đoạn đều mang số task.
func (s *session) sayTask(ctx context.Context, id int64, text string, kb keyboard) {
	_, err := s.sendParts(ctx, s.b.config().ChatID, taskParts(id, text), kb, "")
	s.logSend(ctx, err)
}

// edit thay nội dung và các nút của một tin nhắn đã gửi.
func (s *session) edit(ctx context.Context, msgID int64, text string, kb keyboard) {
	if kb == nil {
		kb = keyboard{}
	}
	err := s.call(ctx, "editMessageText", map[string]any{
		"chat_id": s.b.config().ChatID, "message_id": msgID, "text": text,
		"link_preview_options": map[string]any{"is_disabled": true},
		"reply_markup":         map[string]any{"inline_keyboard": kb},
	}, nil)
	if err != nil && !unchanged(err) {
		s.logSend(ctx, err)
	}
}

// stripKB gỡ các nút khỏi một tin nhắn đã gửi, khi chúng không còn đúng với tình trạng của task.
func (s *session) stripKB(ctx context.Context, msgID int64) {
	err := s.call(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id": s.b.config().ChatID, "message_id": msgID, "reply_markup": map[string]any{"inline_keyboard": keyboard{}},
	}, nil)
	if err != nil && !unchanged(err) {
		s.logSend(ctx, err)
	}
}

func unchanged(err error) bool {
	var api *apiError
	return errors.As(err, &api) && strings.Contains(api.Desc, "not modified")
}

// answer đóng vòng chờ trên nút vừa bấm và hiện một câu ngắn.
func (s *session) answer(ctx context.Context, callbackID, toast string) {
	p := map[string]any{"callback_query_id": callbackID}
	if toast != "" {
		p["text"] = toast
	}
	// Nút bấm từ lâu thì Telegram không nhận trả lời nữa; không đáng ghi log.
	s.call(ctx, "answerCallbackQuery", p, nil)
}

// ---------- Thông báo ----------

// notable là các sự kiện của engine đáng báo qua Telegram.
var notable = map[string]bool{
	"run.plan": true, "run.question": true, "run.succeeded": true, "run.failed": true, "cap.task": true,
	"accept.failed": true, "task.accepted": true, "task.start": true,
	"cap.daily": true, "run.interrupted": true, "start.failed": true,
	"run.stalled": true, "run.looping": true,
	"run.started": true, // chỉ khi bật "báo khi agent tự bắt đầu chạy", xem startNote
}

// expects là trạng thái task phải đang có thì sự kiện mới còn đáng báo: nếu bạn đã xử lý trên web thì thôi.
var expects = map[string]string{
	"run.plan": store.StatusWaiting, "run.question": store.StatusWaiting,
	"run.succeeded": store.StatusReview, "accept.failed": store.StatusReview,
	"run.failed": store.StatusFailed, "cap.task": store.StatusFailed,
	"run.stalled": store.StatusRunning, "run.looping": store.StatusRunning,
	"run.started": store.StatusRunning,
}

// startNote trả về lời báo cho một lần chạy vừa bắt đầu mà không phải do bạn vừa bấm: lịch định kỳ tạo task, tới giờ
// bắt đầu đã hẹn, hoặc tới lượt sau khi task trước xong. Rỗng nếu là lần chạy do bạn tự cho chạy.
func (s *session) startNote(ctx context.Context, t store.Task) string {
	runs, err := s.b.st.ListRuns(ctx, t.ID)
	if err != nil || len(runs) == 0 {
		return ""
	}
	switch cause := runs[len(runs)-1].Cause; {
	case cause == "schedule":
		if t.ScheduleID != nil {
			if sc, err := s.b.st.GetSchedule(ctx, *t.ScheduleID); err == nil {
				return fmt.Sprintf("Lịch %q vừa tạo task này và agent bắt đầu chạy.", sc.Name)
			}
		}
		return "Một lịch định kỳ vừa tạo task này và agent bắt đầu chạy."
	case cause == "start":
		return "Tới giờ bắt đầu đã hẹn, agent bắt đầu chạy."
	case len(runs) == 1 && len(t.DependsOn) > 0 && cause != "comment":
		return "Task trước đã xong (" + refs(t.DependsOn, "#") + "), agent bắt đầu chạy task này."
	}
	return ""
}

func (s *session) notify(ctx context.Context, ev engine.Event) {
	cfg := s.b.config()
	if !cfg.Enabled || cfg.UserID == 0 {
		return
	}
	if ev.TaskID == nil {
		s.say(ctx, "Workbench: "+ev.Message)
		return
	}
	t, err := s.b.st.GetTask(ctx, *ev.TaskID)
	if err != nil {
		return
	}
	if want, ok := expects[ev.Kind]; ok && t.Status != want {
		return
	}
	applog.Infof("telegram", "gửi thông báo %s của task #%d", ev.Kind, t.ID)
	switch ev.Kind {
	case "run.started":
		if note := s.startNote(ctx, t); cfg.Starts && note != "" {
			s.sendCard(ctx, t, "▶️ "+note)
		}
		return
	case "run.stalled", "run.looping":
		// Thẻ của task đang chạy có nút Dừng; lời cảnh báo nói rõ đây chỉ là nghi ngờ.
		s.sendCard(ctx, t, "⚠️ "+ev.Message)
		return
	case "run.succeeded":
		if t.AutoAccept {
			return // sẽ có sự kiện nhận kết quả (hoặc không nhận được) ngay sau
		}
	case "task.accepted":
		// Bạn tự nhận kết quả thì không cần báo lại; chỉ báo khi task tự nhận.
		if t.AutoAccept {
			s.sayTask(ctx, t.ID, head(t)+"\nChạy xong và đã tự nhận kết quả. "+ev.Message, nil)
		}
		return
	case "task.start":
		if store.Automated(t.Assignee) {
			return // agent tự chạy; sẽ báo khi có kết quả
		}
		s.sendCard(ctx, t, "Tới giờ bắt đầu task này.")
		return
	case "start.failed":
		s.sayTask(ctx, t.ID, head(t)+"\n"+ev.Message, nil)
		return
	}
	s.sendCard(ctx, t, "")
}
