package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultAPI = "https://api.telegram.org"

// client gọi Bot API của Telegram. Token nằm trong đường dẫn của mọi request, nên lỗi mạng luôn được viết lại để
// token không lọt vào log hay giao diện.
type client struct {
	base  string
	token string
	http  *http.Client
}

// apiError là lỗi do Telegram trả về (request đã tới nơi).
type apiError struct {
	Code       int
	Desc       string
	RetryAfter int // giây phải chờ trước khi gọi lại, khi bị giới hạn tốc độ
}

func (e *apiError) Error() string { return fmt.Sprintf("Telegram trả lỗi %d: %s", e.Code, e.Desc) }

// netError là lỗi không tới được Telegram: mất mạng, bị chặn, hết thời gian chờ.
type netError struct{ msg string }

func (e *netError) Error() string { return e.msg }

// retryable cho biết gọi lại sau một lúc có thể thành công.
func retryable(err error) bool {
	var api *apiError
	if errors.As(err, &api) {
		return api.Code == http.StatusTooManyRequests || api.Code >= 500
	}
	var netErr *netError
	return errors.As(err, &netErr)
}

// rejected cho biết Telegram không nhận token: bot đã bị xóa hoặc token đã bị đổi.
func rejected(err error) bool {
	var api *apiError
	return errors.As(err, &api) && (api.Code == http.StatusUnauthorized || api.Code == http.StatusNotFound)
}

func (c *client) scrub(s string) string {
	if c.token == "" {
		return s
	}
	s = strings.ReplaceAll(s, c.token, "<token>")
	return strings.ReplaceAll(s, url.PathEscape(c.token), "<token>")
}

func (c *client) url(method string) string { return c.base + "/bot" + c.token + "/" + method }

// call gọi một phương thức của Bot API với tham số JSON và giải mã kết quả vào out (nếu khác nil).
func (c *client) call(ctx context.Context, method string, params, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url(method), bytes.NewReader(body))
	if err != nil {
		return &netError{c.scrub(err.Error())}
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *client) do(req *http.Request, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil && !errors.Is(ctxErr, context.DeadlineExceeded) {
			return ctxErr
		}
		// url.Error in cả địa chỉ, tức là cả token: chỉ giữ nguyên nhân bên trong.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return &netError{c.scrub(err.Error())}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return &netError{c.scrub(err.Error())}
	}
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		// Không phải JSON của Telegram: thường là trang chặn của proxy hoặc tường lửa.
		return &netError{fmt.Sprintf("phản hồi không phải của Telegram (HTTP %d)", res.StatusCode)}
	}
	if !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = res.StatusCode
		}
		return &apiError{Code: code, Desc: c.scrub(env.Description), RetryAfter: env.Parameters.RetryAfter}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(env.Result, out)
}

// ---------- Kiểu dữ liệu của Bot API (chỉ các trường workbench dùng) ----------

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func (u tgUser) display() string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	switch {
	case name != "" && u.Username != "":
		return name + " (@" + u.Username + ")"
	case name != "":
		return name
	case u.Username != "":
		return "@" + u.Username
	}
	return "người dùng " + strconv.FormatInt(u.ID, 10)
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type tgMessage struct {
	MessageID int64      `json:"message_id"`
	From      *tgUser    `json:"from"`
	Chat      tgChat     `json:"chat"`
	Date      int64      `json:"date"`
	Text      string     `json:"text"`
	Caption   string     `json:"caption"`
	ReplyTo   *tgMessage `json:"reply_to_message"`
}

type tgCallback struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgUpdate struct {
	UpdateID int64       `json:"update_id"`
	Message  *tgMessage  `json:"message"`
	Callback *tgCallback `json:"callback_query"`
}

// button là một nút dưới tin nhắn; Data quay lại workbench khi nút được bấm (tối đa 64 byte).
type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type keyboard [][]button

func (c *client) getMe(ctx context.Context) (tgUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var u tgUser
	return u, c.call(ctx, "getMe", nil, &u)
}

// getUpdates chờ tin mới tối đa wait (long polling). offset là id của update đầu tiên muốn nhận: các update trước đó
// được coi là đã xử lý xong.
func (c *client) getUpdates(ctx context.Context, offset int64, wait time.Duration) ([]tgUpdate, error) {
	ctx, cancel := context.WithTimeout(ctx, wait+20*time.Second)
	defer cancel()
	var updates []tgUpdate
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": int(wait / time.Second), "allowed_updates": []string{"message", "callback_query"},
	}, &updates)
	return updates, err
}

// sendDocument gửi một file văn bản kèm chú thích.
func (c *client) sendDocument(ctx context.Context, chat int64, name, caption string, content []byte) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	if caption != "" {
		w.WriteField("caption", caption)
	}
	part, err := w.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	part.Write(content)
	if err := w.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("sendDocument"), &body)
	if err != nil {
		return &netError{c.scrub(err.Error())}
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.do(req, nil)
}
