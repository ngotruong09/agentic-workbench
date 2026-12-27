// Package mantis là một MCP server (stdio) cho MantisBT: agent xem project, ticket và, khi được cho phép, tạo ticket và
// thêm ghi chú. Nó gọi REST API của Mantis bằng API token của người dùng; địa chỉ trang và token đến từ biến môi trường,
// không nằm trong mã.
package mantis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// maxBody là cỡ tối đa của một phản hồi từ Mantis. Một trang 50 ticket kèm ghi chú và lịch sử có thể nặng vài MB.
const maxBody = 64 << 20

// Client gọi REST API của một trang MantisBT.
type Client struct {
	site  string // gốc của trang, để dựng link tới ticket
	base  string // gốc của REST API
	token string
	http  *http.Client

	mu        sync.Mutex
	projects  []map[string]any // danh sách project đọc gần nhất, để đổi tên project thành id mà không gọi lại mỗi lần
	projectAt time.Time
}

// NewClient nhận địa chỉ trang Mantis (ví dụ https://mantis.example.com, hoặc dán nguyên địa chỉ một trang bất kỳ của
// nó) và API token. REST API được gọi qua .../api/rest/index.php: dạng này chạy được cả khi máy chủ web chưa cấu hình
// địa chỉ gọn .../api/rest/issues.
func NewClient(rawURL, token string) (*Client, error) {
	rawURL, token = strings.TrimSpace(rawURL), strings.TrimSpace(token)
	if rawURL == "" {
		return nil, errors.New("chưa có địa chỉ trang Mantis: hãy điền url vào file cấu hình hoặc đặt biến MANTIS_URL, ví dụ https://mantis.example.com")
	}
	if token == "" {
		return nil, errors.New("chưa có API token của Mantis: hãy điền token vào file cấu hình hoặc đặt biến MANTIS_TOKEN (tạo token ở My Account → API Tokens trên Mantis)")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("địa chỉ trang Mantis (url trong file cấu hình hoặc biến MANTIS_URL) phải có dạng http(s)://máy-chủ[/đường-dẫn]")
	}
	path := strings.TrimRight(u.Path, "/")
	site, base := "", ""
	if i := strings.Index(path, "/api/rest"); i >= 0 {
		site, base = path[:i], path
	} else {
		// Dán địa chỉ một trang như .../login_page.php thì bỏ tên file đi.
		if i := strings.LastIndex(path, "/"); i >= 0 && strings.HasSuffix(path, ".php") {
			path = path[:i]
		}
		site, base = path, path+"/api/rest/index.php"
	}
	origin := u.Scheme + "://" + u.Host
	return &Client{
		site: origin + site, base: origin + base, token: token,
		http: &http.Client{
			Timeout: 90 * time.Second,
			// Không đi theo chuyển hướng: REST API không chuyển hướng, còn bị đẩy sang trang đăng nhập nghĩa là địa chỉ sai.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// IssueURL là địa chỉ xem một ticket trên giao diện Mantis.
func (c *Client) IssueURL(id string) string { return c.site + "/view.php?id=" + url.QueryEscape(id) }

// APIError là lời từ chối của Mantis. Mantis đặt lời báo vào dòng trạng thái HTTP, đôi khi kèm một JSON có message.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	hint := ""
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = " Kiểm tra API token (trong file cấu hình hoặc biến MANTIS_TOKEN) và quyền của tài khoản đó trên Mantis."
	case http.StatusServiceUnavailable:
		hint = " REST API của trang Mantis này có thể đang bị tắt."
	}
	return fmt.Sprintf("Mantis từ chối (HTTP %d): %s.%s", e.Status, e.Message, hint)
}

// call gọi một đường dẫn của REST API và trả về JSON đã đọc. body khác nil thì gửi kèm dưới dạng JSON.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, body any) (any, error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.token) // Mantis nhận token trần, không có chữ "Bearer"
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // bỏ địa chỉ đầy đủ khỏi lời báo, chỉ giữ nguyên nhân
		}
		return nil, fmt.Errorf("không gọi được Mantis: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("đọc phản hồi của Mantis: %v", err)
	}
	if len(raw) > maxBody {
		return nil, errors.New("phản hồi của Mantis quá lớn; hãy đọc ít ticket hơn mỗi lần")
	}
	var data any
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber() // giữ nguyên số (id) thay vì đổi sang số thực
		if err := dec.Decode(&data); err != nil {
			data = nil
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return nil, errors.New("Mantis chuyển hướng sang trang khác thay vì trả dữ liệu; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến MANTIS_URL)")
		}
		msg := strings.TrimSpace(strings.TrimPrefix(resp.Status, fmt.Sprint(resp.StatusCode)))
		if m, ok := data.(map[string]any); ok {
			if s := text(m["message"]); s != "" && s != msg {
				msg = strings.TrimSpace(msg + ": " + s)
			}
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	if data == nil && len(bytes.TrimSpace(raw)) > 0 {
		return nil, errors.New("Mantis trả về thứ không phải JSON; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến MANTIS_URL)")
	}
	return data, nil
}

// list gọi một đường dẫn trả về {"<key>": [...]} và trả về các phần tử là object. Mantis có chỗ trả lỗi ngay trong
// trường đó với HTTP 200, nên thứ không phải danh sách được coi là lỗi.
func (c *Client) list(ctx context.Context, path, key string, query url.Values) ([]map[string]any, error) {
	data, err := c.call(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	items, ok := m[key].([]any)
	if !ok {
		if m[key] == nil {
			return nil, nil
		}
		raw, _ := json.Marshal(m[key])
		return nil, fmt.Errorf("Mantis báo lỗi: %s", clip(string(raw), 500))
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if o, ok := it.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// Projects trả về mọi project tài khoản xem được, kể cả project con (trải phẳng). Kết quả được giữ lại một phút.
func (c *Client) Projects(ctx context.Context) ([]map[string]any, error) {
	c.mu.Lock()
	if c.projects != nil && time.Since(c.projectAt) < time.Minute {
		defer c.mu.Unlock()
		return c.projects, nil
	}
	c.mu.Unlock()
	top, err := c.list(ctx, "/projects", "projects", nil)
	if err != nil {
		return nil, err
	}
	var flat []map[string]any
	seen := map[string]bool{}
	var walk func(items []map[string]any, parent string)
	walk = func(items []map[string]any, parent string) {
		for _, p := range items {
			id := text(p["id"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if parent != "" {
				p["parent"] = parent
			}
			flat = append(flat, p)
			var subs []map[string]any
			if list, ok := p["subProjects"].([]any); ok {
				for _, s := range list {
					if o, ok := s.(map[string]any); ok {
						subs = append(subs, o)
					}
				}
			}
			walk(subs, text(p["name"]))
		}
	}
	walk(top, "")
	c.mu.Lock()
	c.projects, c.projectAt = flat, time.Now()
	c.mu.Unlock()
	return flat, nil
}

// Project tìm một project theo id hoặc tên (không phân biệt hoa thường).
func (c *Client) Project(ctx context.Context, ref string) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	all, err := c.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range all {
		if text(p["id"]) == ref || strings.EqualFold(text(p["name"]), ref) {
			return p, nil
		}
		names = append(names, text(p["name"]))
	}
	return nil, fmt.Errorf("không thấy project %q. Các project tài khoản này xem được: %s", ref, clip(strings.Join(names, ", "), 1500))
}

// text đổi một giá trị JSON đơn (chuỗi, số, đúng/sai) thành chuỗi; thứ khác thành rỗng.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%.0f", x), ".0")
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return ""
}

// clip cắt chuỗi còn tối đa n ký tự, có dấu báo đã cắt.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("… (đã cắt, còn %d ký tự)", len(r)-n)
}
