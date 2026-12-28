// Package telegram nối workbench với một bot Telegram: báo khi task cần bạn (duyệt plan, trả lời agent, duyệt kết
// quả, lỗi) và nhận lệnh từ đúng một người đã ghép đôi. Workbench tự gọi ra Telegram (long polling) nên không phải
// mở cổng nào ra ngoài.
package telegram

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/store"
)

// Error là lỗi do thao tác hoặc dữ liệu không hợp lệ; thông điệp hiển thị thẳng cho người dùng.
type Error string

func (e Error) Error() string { return string(e) }

// CreateFunc tạo một task với các trường người dùng nhập; run là đưa vào hàng chờ ngay.
type CreateFunc func(ctx context.Context, f store.TaskFields, run bool) (store.Task, error)

type Options struct {
	APIBase     string        // địa chỉ Bot API; rỗng = https://api.telegram.org
	PollTimeout time.Duration // thời gian mỗi lần chờ tin mới; 0 = 50 giây
	Templates   Templates     // cách dùng mẫu task và chuỗi; nil thì lệnh /mau không dùng được
	Reports     Reports       // cách đọc báo cáo theo kỳ; nil thì lệnh /report không dùng được
}

// Trạng thái kết nối tới Telegram.
const (
	StateOff        = "off"        // chưa bật hoặc chưa có token
	StateConnecting = "connecting" // đang nối
	StateOK         = "ok"
	StateError      = "error"
)

const (
	pairTTL         = 10 * time.Minute
	maxPairAttempts = 5
	// Lệnh gửi từ lâu (ví dụ lúc máy mất mạng) không được thực hiện: tình hình có thể đã khác lúc bạn gõ.
	staleAfter = 10 * time.Minute
	// Thông báo không gửi được thì thử lại trong khoảng này rồi bỏ.
	notifyPatience = 15 * time.Minute
)

type pairing struct {
	code     string
	expires  time.Time
	attempts int
}

type Bot struct {
	st     *store.Store
	eng    *engine.Engine
	create CreateFunc
	// templates: cách dùng mẫu task và chuỗi; nil thì lệnh /mau không dùng được.
	templates Templates
	reports   Reports
	base      string
	poll      time.Duration
	http      *http.Client

	events chan engine.Event // sự kiện của engine chờ gửi thành thông báo
	reload chan struct{}     // token hoặc công tắc bật/tắt vừa đổi
	wg     sync.WaitGroup

	mu      sync.Mutex
	cfg     store.Telegram
	state   string
	errText string
	pairing *pairing
	draft   *draft
	menu    *menu
	pending *pendingInput
}

// New tạo bot. create là cách tạo task mới (cùng quy tắc với API); nil thì lệnh /new không dùng được.
func New(st *store.Store, eng *engine.Engine, create CreateFunc, opt Options) *Bot {
	if opt.APIBase == "" {
		opt.APIBase = defaultAPI
	}
	if opt.PollTimeout <= 0 {
		opt.PollTimeout = 50 * time.Second
	}
	return &Bot{
		st: st, eng: eng, create: create, templates: opt.Templates, reports: opt.Reports,
		base: strings.TrimRight(opt.APIBase, "/"), poll: opt.PollTimeout,
		// Không đặt Timeout chung: mỗi lần gọi tự đặt hạn qua context, vì chờ tin mới cần lâu hơn các lệnh khác.
		http:   &http.Client{},
		events: make(chan engine.Event, 256),
		reload: make(chan struct{}, 1),
		state:  StateOff,
	}
}

func (b *Bot) client(token string) *client {
	applog.Secret(token) // token nằm trong URL gọi Telegram, và URL đó xuất hiện trong lỗi mạng
	return &client{base: b.base, token: token, http: b.http}
}

func (b *Bot) config() store.Telegram {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *Bot) setState(state, errText string) {
	b.mu.Lock()
	b.state, b.errText = state, errText
	b.mu.Unlock()
}

func (b *Bot) note(ctx context.Context, kind string, taskID *int64, msg string) {
	if err := b.st.AddActivity(context.WithoutCancel(ctx), kind, taskID, msg); err != nil {
		log.Printf("telegram: ghi nhật ký: %v", err)
	}
}

// Start đọc cấu hình đã lưu rồi giữ kết nối tới Telegram cho tới khi ctx bị hủy.
func (b *Bot) Start(ctx context.Context) error {
	cfg, err := b.st.GetTelegram(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.cfg = cfg
	b.mu.Unlock()
	b.wg.Add(1)
	go b.run(ctx)
	return nil
}

// Wait chờ bot dừng hẳn (sau khi ctx của Start bị hủy).
func (b *Bot) Wait() { b.wg.Wait() }

// Notify nhận một sự kiện của engine. Hàm trả về ngay; việc gửi diễn ra ở luồng của bot.
func (b *Bot) Notify(ev engine.Event) {
	if !notable[ev.Kind] {
		return
	}
	cfg := b.config()
	if !cfg.Enabled || cfg.Token == "" || cfg.UserID == 0 {
		return
	}
	if ev.Kind == "run.started" && !cfg.Starts {
		return
	}
	select {
	case b.events <- ev:
	default:
		log.Printf("telegram: quá nhiều thông báo đang chờ gửi, bỏ qua sự kiện %s", ev.Kind)
	}
}

func (b *Bot) run(ctx context.Context) {
	defer b.wg.Done()
	for {
		cfg := b.config()
		if !cfg.Enabled || cfg.Token == "" {
			b.setState(StateOff, "")
			select {
			case <-ctx.Done():
				return
			case <-b.reload:
				continue
			}
		}
		sessCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			(&session{b: b, c: b.client(cfg.Token)}).run(sessCtx)
		}()
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return
		case <-b.reload:
			cancel()
			<-done
		}
	}
}

func (b *Bot) signalReload() {
	select {
	case b.reload <- struct{}{}:
	default:
	}
}

// ---------- Cấu hình và ghép đôi (gọi từ API) ----------

// View là tình trạng của kết nối Telegram để hiển thị; không bao giờ chứa token.
type View struct {
	Enabled  bool         `json:"enabled"`
	HasToken bool         `json:"hasToken"`
	Details  bool         `json:"details"`
	Starts   bool         `json:"starts"`
	DigestAt string       `json:"digestAt"` // giờ gửi tóm tắt trong ngày (HH:MM); rỗng là không gửi
	BotName  string       `json:"botName"`
	Paired   bool         `json:"paired"`
	UserName string       `json:"userName"`
	State    string       `json:"state"`
	Error    string       `json:"error"`
	Pairing  *PairingView `json:"pairing"`
}

// PairingView là mã ghép đôi đang chờ bạn gửi cho bot.
type PairingView struct {
	Code      string    `json:"code"`
	Link      string    `json:"link"` // mở chat với bot và gửi sẵn mã; rỗng nếu chưa biết tên bot
	ExpiresAt time.Time `json:"expiresAt"`
}

func (b *Bot) View() View {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := View{
		Enabled: b.cfg.Enabled, HasToken: b.cfg.Token != "", Details: b.cfg.Details, Starts: b.cfg.Starts, DigestAt: b.cfg.DigestAt, BotName: b.cfg.BotName,
		Paired: b.cfg.UserID != 0, UserName: b.cfg.UserName, State: b.state, Error: b.errText,
	}
	if !v.Enabled || !v.HasToken {
		v.State, v.Error = StateOff, ""
	}
	if p := b.pairing; p != nil && time.Now().Before(p.expires) {
		v.Pairing = &PairingView{Code: p.code, ExpiresAt: p.expires}
		if b.cfg.BotName != "" {
			v.Pairing.Link = "https://t.me/" + b.cfg.BotName + "?start=" + p.code
		}
	}
	return v
}

// Input là thay đổi cấu hình; trường nil thì giữ nguyên. Token rỗng cũng là giữ token đang lưu.
type Input struct {
	Token   *string `json:"token"`
	Enabled *bool   `json:"enabled"`
	Details *bool   `json:"details"`
	Starts  *bool   `json:"starts"`
	// DigestAt là giờ gửi tóm tắt trong ngày, dạng HH:MM; chuỗi rỗng là tắt.
	DigestAt *string `json:"digestAt"`
}

var clockRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

var tokenRe = regexp.MustCompile(`^\d{5,}:[A-Za-z0-9_-]{30,}$`)

// update sửa cấu hình rồi lưu. Mọi thay đổi cấu hình đi qua đây (hoặc qua tryPair) dưới cùng một khóa, để hai thay
// đổi gần nhau không ghi đè lên nhau. fn trả lỗi thì không có gì thay đổi.
func (b *Bot) update(ctx context.Context, fn func(cfg *store.Telegram) error) (old, cur store.Telegram, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old, cur = b.cfg, b.cfg
	if err := fn(&cur); err != nil {
		return old, old, err
	}
	if cur == old {
		return old, cur, nil
	}
	if err := b.st.SaveTelegram(ctx, cur); err != nil {
		return old, old, err
	}
	b.cfg = cur
	return old, cur, nil
}

// Save lưu thay đổi cấu hình. Token mới được thử với Telegram trước khi lưu; đổi token thì phải ghép đôi lại.
func (b *Bot) Save(ctx context.Context, in Input) (View, error) {
	token, botName := "", ""
	if in.Token != nil {
		token = strings.TrimSpace(*in.Token)
	}
	if token == b.config().Token {
		token = ""
	}
	if token != "" {
		if !tokenRe.MatchString(token) {
			return View{}, Error("Token không đúng dạng. Token do BotFather cấp có dạng 123456789:AA… (dãy số, dấu hai chấm, rồi dãy chữ và số).")
		}
		switch me, err := b.client(token).getMe(ctx); {
		case err == nil:
			botName = me.Username
		case rejected(err):
			return View{}, Error("Telegram không nhận token này. Hãy chép lại token từ BotFather (lệnh /mybots, chọn bot, API Token).")
		}
		// Lỗi khác là chưa nối được Telegram: vẫn lưu, bot tự nối lại khi có mạng.
	}
	digestAt := ""
	if in.DigestAt != nil {
		if digestAt = strings.TrimSpace(*in.DigestAt); digestAt != "" && !clockRe.MatchString(digestAt) {
			return View{}, Error("Giờ gửi tóm tắt phải có dạng HH:MM, ví dụ 18:00.")
		}
	}
	old, cur, err := b.update(ctx, func(cfg *store.Telegram) error {
		if token != "" {
			// Bot khác thì phải ghép đôi lại.
			cfg.Token, cfg.BotName, cfg.UserID, cfg.ChatID, cfg.UserName = token, botName, 0, 0, ""
		}
		if in.Enabled != nil {
			cfg.Enabled = *in.Enabled
		}
		if in.Details != nil {
			cfg.Details = *in.Details
		}
		if in.Starts != nil {
			cfg.Starts = *in.Starts
		}
		if in.DigestAt != nil && digestAt != cfg.DigestAt {
			cfg.DigestAt, cfg.DigestDay = digestAt, ""
			// Giờ vừa đặt đã qua trong hôm nay thì bắt đầu từ ngày mai, để việc bấm Lưu không tự bắn ra một tin.
			if now := time.Now(); digestAt != "" && now.Format("15:04") >= digestAt {
				cfg.DigestDay = now.Format("2006-01-02")
			}
		}
		if cfg.Enabled && cfg.Token == "" {
			return Error("Cần dán token của bot trước khi bật.")
		}
		if token != "" {
			b.pairing, b.draft, b.menu, b.pending = nil, nil, nil, nil
		}
		if cfg.Token != b.cfg.Token || cfg.Enabled != b.cfg.Enabled {
			b.state, b.errText = StateConnecting, ""
		}
		return nil
	})
	if err != nil {
		return View{}, err
	}
	if cur.Token != old.Token || cur.Enabled != old.Enabled {
		b.signalReload()
	}
	if cur != old {
		b.note(ctx, "telegram.changed", nil, fmt.Sprintf("Đổi cài đặt Telegram: bật: %t, gửi kèm nội dung: %t, báo khi agent tự chạy: %t, tóm tắt cuối ngày: %s, bot: %s.", cur.Enabled, cur.Details, cur.Starts, cmp.Or(cur.DigestAt, "tắt"), botLabel(cur.BotName)))
	}
	return b.View(), nil
}

func botLabel(name string) string {
	if name == "" {
		return "chưa rõ tên"
	}
	return "@" + name
}

// Remove xóa token và ghép đôi; workbench ngừng nối tới Telegram.
func (b *Bot) Remove(ctx context.Context) (View, error) {
	old, _, err := b.update(ctx, func(cfg *store.Telegram) error {
		*cfg = store.Telegram{Details: true}
		b.pairing, b.draft, b.menu, b.pending = nil, nil, nil, nil
		return nil
	})
	if err != nil {
		return View{}, err
	}
	b.signalReload()
	if old.Token != "" {
		b.note(ctx, "telegram.changed", nil, "Xóa token Telegram khỏi workbench.")
	}
	return b.View(), nil
}

// Mã ghép đôi dùng bảng chữ không có ký tự dễ nhầm (0/O, 1/I/L).
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newCode() string {
	raw := make([]byte, 8)
	rand.Read(raw)
	for i, v := range raw {
		raw[i] = codeAlphabet[int(v)%len(codeAlphabet)]
	}
	return string(raw)
}

// BeginPairing tạo mã ghép đôi dùng một lần. Người đầu tiên gửi đúng mã cho bot trong 10 phút trở thành người duy
// nhất được ra lệnh, thay cho người đã ghép đôi trước đó (nếu có).
func (b *Bot) BeginPairing() (View, error) {
	b.mu.Lock()
	switch {
	case b.cfg.Token == "":
		b.mu.Unlock()
		return View{}, Error("Cần lưu token của bot trước khi ghép đôi.")
	case !b.cfg.Enabled:
		b.mu.Unlock()
		return View{}, Error("Cần bật Telegram trước khi ghép đôi, vì workbench phải đang nối với bot để nhận mã.")
	}
	b.pairing = &pairing{code: newCode(), expires: time.Now().Add(pairTTL)}
	b.mu.Unlock()
	return b.View(), nil
}

// Unpair bỏ ghép đôi: bot không gửi thông báo và không nhận lệnh của ai cho tới khi ghép đôi lại.
func (b *Bot) Unpair(ctx context.Context) (View, error) {
	old, _, err := b.update(ctx, func(cfg *store.Telegram) error {
		cfg.UserID, cfg.ChatID, cfg.UserName = 0, 0, ""
		b.pairing, b.draft, b.menu, b.pending = nil, nil, nil, nil
		return nil
	})
	if err != nil {
		return View{}, err
	}
	if old.UserID != 0 {
		b.note(ctx, "telegram.unpaired", nil, "Bỏ ghép đôi Telegram với "+old.UserName+".")
	}
	return b.View(), nil
}

// Test gửi một tin nhắn thử tới người đã ghép đôi và báo lỗi nếu không gửi được.
func (b *Bot) Test(ctx context.Context) error {
	cfg := b.config()
	switch {
	case cfg.Token == "":
		return Error("Chưa có token của bot.")
	case cfg.UserID == 0:
		return Error("Chưa ghép đôi với tài khoản Telegram nào.")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := b.client(cfg.Token).call(ctx, "sendMessage", map[string]any{
		"chat_id": cfg.ChatID, "text": "Workbench gửi thử: kết nối Telegram đang hoạt động. Gõ /help để xem các lệnh.",
	}, nil)
	if err != nil {
		return Error("Không gửi được: " + explain(err))
	}
	return nil
}

// tryPair xét một tin nhắn như một lần gửi mã ghép đôi. handled là tin đã được xử lý ở đây; reply là câu trả lời
// (rỗng thì không trả lời).
func (b *Bot) tryPair(ctx context.Context, m *tgMessage, text string) (handled bool, reply string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pairing
	if p == nil {
		return false, ""
	}
	if time.Now().After(p.expires) {
		b.pairing = nil
		return false, ""
	}
	code := text
	if strings.HasPrefix(code, "/start") {
		code = strings.TrimPrefix(code, "/start") // link ghép đôi gửi "/start MÃ"
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) == 1 {
		cfg := b.cfg
		cfg.UserID, cfg.ChatID, cfg.UserName = m.From.ID, m.Chat.ID, m.From.display()
		if err := b.st.SaveTelegram(ctx, cfg); err != nil {
			log.Printf("telegram: lưu ghép đôi: %v", err)
			return true, "Workbench không lưu được ghép đôi. Hãy thử lại."
		}
		b.cfg, b.pairing, b.draft, b.menu, b.pending = cfg, nil, nil, nil, nil
		b.note(ctx, "telegram.paired", nil, "Ghép đôi Telegram với "+cfg.UserName+".")
		return true, "Đã ghép đôi. Từ giờ workbench báo cho bạn ở đây khi task cần bạn, và chỉ nhận lệnh từ tài khoản này.\n\n" + helpText
	}
	if m.From.ID == b.cfg.UserID {
		return false, "" // người đã ghép đôi đang dùng bot như thường
	}
	if code == "" {
		return true, "Hãy gửi mã ghép đôi đang hiện trong Cài đặt của workbench."
	}
	p.attempts++
	if p.attempts >= maxPairAttempts {
		b.pairing = nil
		return true, "Sai mã quá nhiều lần nên mã đã bị hủy. Hãy tạo mã mới trong Cài đặt của workbench."
	}
	return true, "Mã ghép đôi không đúng."
}

// explain đổi lỗi gọi Telegram thành câu cho người dùng.
func explain(err error) string {
	var api *apiError
	switch {
	case rejected(err):
		return "Telegram không nhận token (bot đã bị xóa hoặc token đã được đổi). Hãy dán token mới."
	case errors.As(err, &api) && api.Code == http.StatusConflict:
		return "Bot này đang được một chương trình khác nhận tin. Mỗi bot chỉ nối được với một nơi: hãy tắt nơi kia hoặc tạo bot riêng cho workbench."
	case errors.As(err, &api) && api.Code == http.StatusForbidden:
		return "Bot không nhắn được cho bạn. Hãy mở chat với bot trong Telegram và bấm Start."
	case errors.As(err, &api):
		return api.Error()
	}
	return "Không kết nối được tới Telegram (" + err.Error() + "). Workbench tự thử lại."
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
