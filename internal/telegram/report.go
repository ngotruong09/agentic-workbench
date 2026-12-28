package telegram

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"workbench/internal/engine"
	"workbench/internal/store"
)

// Reports là cách đọc báo cáo theo kỳ, cùng số liệu với trang Báo cáo của workbench.
type Reports interface {
	// Brief trả về các số tổng của kỳ loại kind (week, month, year), lùi back kỳ so với kỳ đang diễn ra.
	Brief(ctx context.Context, kind string, back int) (ReportBrief, error)
	// File trả về file Excel của kỳ đó.
	File(ctx context.Context, kind string, back int) (name string, data []byte, err error)
}

// ReportNumbers là các số tổng của một kỳ.
type ReportNumbers struct {
	Created, Done, Discarded int
	Open, Overdue            int // còn mở ở cuối kỳ (hoặc lúc này), và trong số đó đã quá hạn
	Runs, RunsOK, RunsFailed int
	Tokens                   int64 // token mới: vào (không tính cache) cộng ra, gồm cả Chat
	Cost                     float64
	RunSeconds               int64
}

// ReportBrief là báo cáo rút gọn của một kỳ, đặt cạnh kỳ liền trước.
type ReportBrief struct {
	Label, PrevLabel string
	Current          bool // kỳ đang diễn ra: số liệu tính tới lúc này
	Now, Prev        ReportNumbers
	Problems         int // lần chạy lỗi, cảnh báo agent kẹt, lần chạm trần token trong kỳ
}

var reportKinds = []struct{ kind, label string }{{"week", "Tuần"}, {"month", "Tháng"}, {"year", "Năm"}}

// reportKind đọc loại kỳ bạn gõ sau /report; không gõ gì là tuần.
func reportKind(arg string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "", "tuan", "tuần", "week", "w":
		return "week", true
	case "thang", "tháng", "month", "m":
		return "month", true
	case "nam", "năm", "year", "y":
		return "year", true
	}
	return "", false
}

// dec viết một số thập phân theo kiểu Việt: dấu phẩy ngăn phần lẻ.
func dec(v float64, digits int) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', digits, 64), ".", ",", 1)
}

func reportData(act, kind string, back int) string { return fmt.Sprintf("r:%s:%s:%d", act, kind, back) }

// reportView dựng báo cáo rút gọn của một kỳ và các nút đổi kỳ.
func (s *session) reportView(ctx context.Context, kind string, back int) (string, keyboard, error) {
	b := s.b
	r, err := b.reports.Brief(ctx, kind, back)
	if err != nil {
		return "", nil, err
	}
	n := r.Now
	var sb strings.Builder
	sb.WriteString("Báo cáo " + r.Label)
	if r.Current {
		sb.WriteString("\nKỳ đang diễn ra, số liệu tính tới lúc này.")
	}
	fmt.Fprintf(&sb, "\n\nTask: tạo %d, xong %d, bỏ %d", n.Created, n.Done, n.Discarded)
	fmt.Fprintf(&sb, "\nCòn mở: %d", n.Open)
	if n.Overdue > 0 {
		fmt.Fprintf(&sb, " (quá hạn %d)", n.Overdue)
	}
	fmt.Fprintf(&sb, "\nAgent chạy: %d lần", n.Runs)
	if n.RunsFailed > 0 {
		fmt.Fprintf(&sb, ", lỗi %d", n.RunsFailed)
	}
	sb.WriteString("\nToken mới: " + engine.Num(n.Tokens))
	sb.WriteString("\nChi phí: " + dec(n.Cost, 2) + " USD")
	if n.RunSeconds > 0 {
		sb.WriteString("\nAgent làm việc: " + dec(float64(n.RunSeconds)/3600, 1) + " giờ")
	}
	if r.Problems > 0 {
		fmt.Fprintf(&sb, "\nSự cố (lỗi, agent kẹt, chạm trần token): %d", r.Problems)
	}
	p := r.Prev
	fmt.Fprintf(&sb, "\n\nKỳ trước, %s: xong %d task, agent chạy %d lần, %s token, %s USD.", r.PrevLabel, p.Done, p.Runs, engine.Num(p.Tokens), dec(p.Cost, 2))

	var kinds []button
	for _, k := range reportKinds {
		label := k.label
		if k.kind == kind {
			label = "• " + label
		}
		kinds = append(kinds, button{Text: label, Data: reportData("v", k.kind, 0)})
	}
	move := []button{{Text: "◀️ Kỳ trước", Data: reportData("v", kind, back+1)}}
	if back > 0 {
		move = append(move, button{Text: "Kỳ sau ▶️", Data: reportData("v", kind, back-1)})
	}
	kb := keyboard{kinds, move}
	if b.config().Details {
		kb = append(kb, []button{{Text: "📎 File Excel", Data: reportData("f", kind, back)}})
	} else {
		sb.WriteString("\n\nFile Excel không gửi qua Telegram vì đang tắt gửi kèm nội dung; tải ở trang Báo cáo của workbench.")
	}
	return sb.String(), kb, nil
}

// sendReport trả lời lệnh /report.
func (s *session) sendReport(ctx context.Context, arg string) {
	if s.b.reports == nil {
		s.say(ctx, "Bản workbench này chưa bật xem báo cáo qua Telegram.")
		return
	}
	kind, ok := reportKind(arg)
	if !ok {
		s.say(ctx, "Cách dùng: /report (tuần này), /report thang, /report nam.")
		return
	}
	text, kb, err := s.reportView(ctx, kind, 0)
	if err != nil {
		s.say(ctx, "Không lập được báo cáo: "+err.Error())
		return
	}
	s.sayKB(ctx, text, kb)
}

// reportAction xử lý một nút của tin báo cáo: đổi kỳ (sửa tin tại chỗ) hoặc gửi file Excel. Các nút này chỉ đọc số
// liệu nên không cần hết hạn.
func (s *session) reportAction(ctx context.Context, msgID int64, args []string) result {
	b := s.b
	stale := result{toast: "Nút này không còn dùng được."}
	if b.reports == nil || len(args) < 3 {
		return stale
	}
	kind, ok := reportKind(args[1])
	back, err := strconv.Atoi(args[2])
	if !ok || err != nil || back < 0 {
		return stale
	}
	switch args[0] {
	case "v":
		text, kb, err := s.reportView(ctx, kind, back)
		if err != nil {
			return result{toast: "Không lập được báo cáo của kỳ này."}
		}
		s.edit(ctx, msgID, text, kb)
		return result{}
	case "f":
		cfg := b.config()
		if !cfg.Details {
			return result{toast: "Đang tắt gửi kèm nội dung, file chỉ tải được trên workbench."}
		}
		name, data, err := b.reports.File(ctx, kind, back)
		if err != nil {
			s.say(ctx, "Không tạo được file báo cáo: "+err.Error())
			return result{toast: "Không tạo được file"}
		}
		if err := s.c.sendDocument(ctx, cfg.ChatID, name, "Báo cáo đầy đủ, mỗi phần một sheet.", data); err != nil {
			s.logSend(ctx, err)
			s.say(ctx, "Chưa gửi được file báo cáo. Hãy thử lại, hoặc tải ở trang Báo cáo của workbench.")
			return result{toast: "Chưa gửi được file"}
		}
		b.note(ctx, "telegram.action", nil, "Qua Telegram: gửi file báo cáo "+name+".")
		return result{toast: "Đã gửi file"}
	}
	return stale
}

// ---------- Tóm tắt trong ngày ----------

// digestEvery là nhịp bot xét xem đã tới giờ gửi tóm tắt chưa.
var digestEvery = 30 * time.Second

// digest dựng tóm tắt của ngày chứa now: việc xong hôm nay, việc đang chờ bạn, việc lỗi, và mức dùng. empty là true
// khi hôm nay không có gì đáng kể.
func (s *session) digest(ctx context.Context, now time.Time) (text string, empty bool, err error) {
	b := s.b
	y, m, d := now.Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	tasks, err := b.st.ListTasks(ctx)
	if err != nil {
		return "", false, err
	}
	runs, err := b.st.RunsBetween(ctx, from, now.Add(time.Second))
	if err != nil {
		return "", false, err
	}
	turns, err := b.st.ChatTurnsBetween(ctx, from, now.Add(time.Second))
	if err != nil {
		return "", false, err
	}
	var tokens int64
	var cost float64
	failed := 0
	for _, r := range runs {
		tokens += r.InputTokens + r.OutputTokens
		cost += r.Cost
		if r.Status == store.RunFailed {
			failed++
		}
	}
	for _, t := range turns {
		tokens += t.InputTokens + t.OutputTokens
		cost += t.Cost
	}
	today := func(t store.Task) bool { return !t.StatusAt.Before(from) }
	isDone := func(t store.Task) bool { return t.Status == store.StatusDone && today(t) }
	needsYou := func(t store.Task) bool {
		return store.Automated(t.Assignee) && (t.Status == store.StatusWaiting || t.Status == store.StatusReview)
	}
	broke := func(t store.Task) bool {
		return (t.Status == store.StatusFailed || t.Status == store.StatusCanceled) && today(t)
	}
	done, running, queued, listed := 0, 0, 0, 0
	for _, t := range tasks {
		switch {
		case isDone(t):
			done++
			listed++
		case needsYou(t), broke(t):
			listed++
		case t.Status == store.StatusRunning:
			running++
		case t.Status == store.StatusQueued:
			queued++
		}
	}

	var sb strings.Builder
	sb.WriteString("Tóm tắt hôm nay (" + now.Format("02/01") + ")")
	fmt.Fprintf(&sb, "\nXong %d task · agent chạy %d lần", done, len(runs))
	if failed > 0 {
		fmt.Fprintf(&sb, " (lỗi %d)", failed)
	}
	sb.WriteString(" · " + engine.Num(tokens) + " token · " + dec(cost, 2) + " USD")
	s.section(ctx, &sb, "Xong hôm nay", tasks, isDone)
	s.section(ctx, &sb, "Chờ bạn", tasks, needsYou)
	s.section(ctx, &sb, "Lỗi hoặc bị dừng hôm nay", tasks, broke)
	if running+queued > 0 {
		fmt.Fprintf(&sb, "\n\nĐang chạy: %d · Trong hàng chờ: %d", running, queued)
	}
	empty = listed == 0 && len(runs) == 0 && len(turns) == 0 && running+queued == 0
	if empty {
		sb.WriteString("\n\nHôm nay chưa có gì: không task nào xong, agent chưa chạy, không có gì chờ bạn.")
	}
	return sb.String(), empty, nil
}

// sendDigest trả lời lệnh /homnay.
func (s *session) sendDigest(ctx context.Context) {
	text, _, err := s.digest(ctx, time.Now())
	if err != nil {
		s.say(ctx, "Không lập được tóm tắt: "+err.Error())
		return
	}
	s.say(ctx, text)
}

// digestDue gửi tóm tắt của hôm nay nếu đã tới giờ bạn đặt và hôm nay chưa gửi. Ngày không có gì thì bỏ qua, không
// gửi một tin trống. Workbench mở lại sau giờ đã đặt thì gửi bù trong cùng ngày.
func (s *session) digestDue(ctx context.Context) {
	b := s.b
	cfg := b.config()
	if !cfg.Enabled || cfg.UserID == 0 || cfg.DigestAt == "" {
		return
	}
	now := time.Now()
	day := now.Format("2006-01-02")
	if cfg.DigestDay == day || now.Format("15:04") < cfg.DigestAt {
		return
	}
	text, empty, err := s.digest(ctx, now)
	if err != nil {
		return // vòng sau thử lại
	}
	if !empty {
		s.say(ctx, text)
	}
	if _, _, err := b.update(ctx, func(cfg *store.Telegram) error { cfg.DigestDay = day; return nil }); err != nil && ctx.Err() == nil {
		log.Printf("telegram: lưu ngày đã gửi tóm tắt: %v", err)
	}
}
