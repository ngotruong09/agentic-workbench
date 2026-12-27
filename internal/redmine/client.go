// Package redmine là một MCP server (stdio) cho Redmine: agent xem project, issue và, khi được cho phép, tạo issue và
// thêm ghi chú. Nó gọi REST API của Redmine bằng API key của người dùng; địa chỉ trang và key đến từ file cấu hình
// hoặc biến môi trường, không nằm trong mã.
package redmine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxBody  = 64 << 20 // cỡ tối đa của một phản hồi từ Redmine
	apiPage  = 100      // Redmine trả tối đa 100 dòng mỗi lần
	maxPages = 30       // số lần đọc tối đa khi gom một danh sách dài (project, bộ lọc, thành viên)
	cacheFor = time.Minute
)

// Client gọi REST API của một trang Redmine.
type Client struct {
	site string // gốc của trang, cũng là gốc của REST API
	key  string
	http *http.Client

	mu    sync.Mutex
	cache map[string]cached // các danh sách ít đổi (project, trạng thái, tracker…), giữ lại một phút
}

type cached struct {
	items []map[string]any
	err   error
	at    time.Time
}

// Các đoạn đường dẫn của giao diện Redmine: dán địa chỉ một trang bất kỳ thì cắt từ đó trở đi để còn lại gốc của trang.
var pageSegments = []string{"/login", "/my", "/projects", "/issues", "/search", "/users", "/admin", "/activity"}

// NewClient nhận địa chỉ trang Redmine (ví dụ https://redmine.example.com, hoặc dán nguyên địa chỉ một trang bất kỳ
// của nó) và API key của người dùng.
func NewClient(rawURL, key string) (*Client, error) {
	rawURL, key = strings.TrimSpace(rawURL), strings.TrimSpace(key)
	if rawURL == "" {
		return nil, errors.New("chưa có địa chỉ trang Redmine: hãy điền url vào file cấu hình hoặc đặt biến REDMINE_URL, ví dụ https://redmine.example.com")
	}
	if key == "" {
		return nil, errors.New("chưa có API key của Redmine: hãy điền api_key vào file cấu hình hoặc đặt biến REDMINE_API_KEY (lấy key ở My account → API access key trên Redmine)")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("địa chỉ trang Redmine (url trong file cấu hình hoặc biến REDMINE_URL) phải có dạng http(s)://máy-chủ[/đường-dẫn]")
	}
	path := strings.TrimRight(u.Path, "/")
	cut := len(path)
	for _, seg := range pageSegments {
		for from := 0; ; {
			i := strings.Index(path[from:], seg)
			if i < 0 {
				break
			}
			i += from
			if end := i + len(seg); end == len(path) || path[end] == '/' || path[end] == '.' {
				cut = min(cut, i)
				break
			}
			from = i + len(seg)
		}
	}
	return &Client{
		site: u.Scheme + "://" + u.Host + path[:cut], key: key, cache: map[string]cached{},
		http: &http.Client{
			Timeout: 90 * time.Second,
			// Không đi theo chuyển hướng: REST API không chuyển hướng, còn bị đẩy sang trang khác nghĩa là địa chỉ sai.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// IssueURL là địa chỉ xem một issue trên giao diện Redmine.
func (c *Client) IssueURL(id string) string { return c.site + "/issues/" + url.PathEscape(id) }

// APIError là lời từ chối của Redmine. Redmine thường trả thân trống; riêng lỗi dữ liệu (422) có danh sách lý do.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	hint := ""
	switch e.Status {
	case http.StatusUnauthorized:
		hint = " Redmine không nhận API key này: kiểm tra api_key trong file cấu hình hoặc biến REDMINE_API_KEY (lấy ở My account → API access key)."
	case http.StatusForbidden:
		hint = " Tài khoản không có quyền làm việc này, hoặc trang Redmine chưa bật REST API (quản trị bật ở Administration → Settings → API)."
	case http.StatusNotFound:
		hint = " Thứ cần tìm không có, hoặc tài khoản không được xem."
	}
	return fmt.Sprintf("Redmine từ chối (HTTP %d): %s.%s", e.Status, e.Message, hint)
}

// notFound cho biết lỗi có phải là "không thấy" (HTTP 404) hay không.
func notFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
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
	target := c.site + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Redmine-API-Key", c.key)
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
		return nil, fmt.Errorf("không gọi được Redmine: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("đọc phản hồi của Redmine: %v", err)
	}
	if len(raw) > maxBody {
		return nil, errors.New("phản hồi của Redmine quá lớn; hãy đọc ít issue hơn mỗi lần")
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
			to := ""
			if loc, err := url.Parse(resp.Header.Get("Location")); err == nil && loc.Host != "" {
				to = " (" + loc.Scheme + "://" + loc.Host + ")"
			}
			return nil, fmt.Errorf("Redmine chuyển hướng sang trang khác%s thay vì trả dữ liệu; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến REDMINE_URL), kể cả http hay https", to)
		}
		msg := http.StatusText(resp.StatusCode)
		if m, ok := data.(map[string]any); ok {
			var reasons []string
			if list, ok := m["errors"].([]any); ok {
				for _, it := range list {
					if s := text(it); s != "" {
						reasons = append(reasons, s)
					}
				}
			}
			if len(reasons) > 0 {
				msg = clip(strings.Join(reasons, "; "), 1500)
			}
		}
		if msg == "" {
			msg = "không rõ lý do"
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	if data == nil && len(bytes.TrimSpace(raw)) > 0 {
		return nil, errors.New("Redmine trả về thứ không phải JSON; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến REDMINE_URL)")
	}
	return data, nil
}

// object gọi một đường dẫn trả về {"<key>": {...}} và trả về object đó.
func (c *Client) object(ctx context.Context, path, key string, query url.Values) (map[string]any, error) {
	data, err := c.call(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	o, _ := m[key].(map[string]any)
	if o == nil {
		return nil, errors.New("Redmine trả về dữ liệu không đúng dạng; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến REDMINE_URL)")
	}
	return o, nil
}

// page gọi một đường dẫn trả về {"<key>": [...], "total_count": n} và trả về các dòng cùng tổng số. Thiếu total_count
// (danh sách không chia trang) thì tổng là số dòng nhận được.
func (c *Client) page(ctx context.Context, path, key string, query url.Values) ([]map[string]any, int, error) {
	data, err := c.call(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return nil, 0, err
	}
	m, _ := data.(map[string]any)
	if _, ok := m[key].([]any); !ok {
		return nil, 0, errors.New("Redmine trả về dữ liệu không đúng dạng; kiểm tra lại địa chỉ trang (url trong file cấu hình hoặc biến REDMINE_URL)")
	}
	rows := objects(m[key])
	total, err := strconv.Atoi(text(m["total_count"]))
	if err != nil {
		total = len(rows)
	}
	return rows, total, nil
}

// all gom mọi dòng của một danh sách, đọc lần lượt từng trang 100 dòng.
func (c *Client) all(ctx context.Context, path, key string, query url.Values) ([]map[string]any, error) {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", strconv.Itoa(apiPage))
	var out []map[string]any
	for n := 0; n < maxPages; n++ {
		q.Set("offset", strconv.Itoa(len(out)))
		rows, total, err := c.page(ctx, path, key, q)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) == 0 || len(out) >= total {
			break
		}
	}
	return out, nil
}

// list là all có giữ lại kết quả một phút, cho các danh sách ít đổi mà nhiều tool cùng cần.
func (c *Client) list(ctx context.Context, path, key string) ([]map[string]any, error) {
	c.mu.Lock()
	if hit, ok := c.cache[path]; ok && time.Since(hit.at) < cacheFor {
		c.mu.Unlock()
		return hit.items, hit.err
	}
	c.mu.Unlock()
	items, err := c.all(ctx, path, key, nil)
	if err != nil && ctx.Err() != nil {
		return nil, err // bị hủy giữa chừng thì không nhớ lỗi
	}
	c.mu.Lock()
	c.cache[path] = cached{items: items, err: err, at: time.Now()}
	c.mu.Unlock()
	return items, err
}

// Projects trả về mọi project tài khoản xem được.
func (c *Client) Projects(ctx context.Context) ([]map[string]any, error) {
	return c.list(ctx, "/projects.json", "projects")
}

// Project tìm một project theo id, mã (identifier) hoặc tên; không phân biệt hoa thường và dấu.
func (c *Client) Project(ctx context.Context, ref string) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("thiếu project: tên, mã hoặc id của project")
	}
	all, err := c.Projects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if text(p["id"]) == ref || strings.EqualFold(text(p["identifier"]), ref) {
			return p, nil
		}
	}
	var known []string
	for _, p := range all {
		if fold(text(p["name"])) == fold(ref) {
			return p, nil
		}
		known = append(known, text(p["name"]))
	}
	return nil, fmt.Errorf("không thấy project %q. Các project tài khoản này xem được: %s", ref, clip(strings.Join(known, ", "), 1500))
}

// pick đổi một tên (hoặc id) thành id, tra trong một danh sách {id, name}. what là tên gọi của thứ đang tra, để báo lỗi.
func pick(items []map[string]any, ref, what string) (string, error) {
	ref = strings.TrimSpace(ref)
	if _, err := strconv.ParseUint(ref, 10, 63); err == nil {
		return ref, nil
	}
	var partial, known []string
	partialID := ""
	for _, it := range items {
		n := name(it)
		if fold(n) == fold(ref) {
			return text(it["id"]), nil
		}
		if strings.Contains(fold(n), fold(ref)) {
			partial, partialID = append(partial, n), text(it["id"])
		}
		known = append(known, n)
	}
	switch len(partial) {
	case 1:
		return partialID, nil
	case 0:
		return "", fmt.Errorf("không thấy %s %q. Đang có: %s", what, ref, clip(strings.Join(known, ", "), 1500))
	}
	return "", fmt.Errorf("%q khớp nhiều %s: %s. Hãy ghi rõ hơn hoặc dùng id", ref, what, clip(strings.Join(partial, ", "), 1500))
}
