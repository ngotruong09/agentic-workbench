// Package mcpclient nối tới một MCP server chỉ để hỏi nó có những tool nào. Workbench dùng danh sách đó cho bạn tick
// chọn tool, và để giấu các tool không chọn khỏi phiên Claude Code. Gói này không gọi tool nào của server.
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cách nối tới server, viết như trong cấu hình MCP.
const (
	Stdio = "stdio"
	HTTP  = "http"
	SSE   = "sse"
)

// Timeout là thời gian tối đa cho một lần hỏi danh sách tool. Server chạy qua npx có thể phải tải gói ở lần đầu.
var Timeout = 60 * time.Second

const (
	protocol = "2025-06-18"
	maxLine  = 16 << 20
	maxPages = 50 // server trả danh sách tool theo trang; quá mức này là server có vấn đề
	maxTools = 2000
)

// Server là nơi cần nối tới. Vars là biến môi trường (stdio) hoặc header (http, sse).
type Server struct {
	Kind    string
	Command string
	Args    []string
	URL     string
	Vars    map[string]string
}

// Tool là một tool của server: tên và dòng đầu của phần mô tả.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ListTools nối tới server, bắt tay theo giao thức MCP và trả về các tool của nó, xếp theo tên. Lỗi viết cho người
// dùng đọc.
func ListTools(ctx context.Context, s Server) ([]Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var conn transport
	var err error
	switch s.Kind {
	case Stdio:
		conn, err = openStdio(ctx, s)
	case HTTP:
		conn = &httpConn{url: s.URL, headers: s.Vars}
	case SSE:
		conn, err = openSSE(ctx, s)
	default:
		return nil, errors.New("loại MCP server phải là stdio, http hoặc sse")
	}
	if err != nil {
		return nil, err
	}
	defer conn.close()
	tools, err := list(ctx, conn)
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("MCP server không trả lời sau %d giây", int(Timeout.Seconds()))
	}
	return tools, err
}

// transport gửi một tin JSON-RPC và trả về phản hồi của nó; tin không có id (thông báo) thì không chờ phản hồi.
type transport interface {
	call(ctx context.Context, id int, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string) error
	close()
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// answer đọc một dòng JSON-RPC và cho biết nó có phải phản hồi của lời gọi id không.
func answer(raw []byte, id int) (json.RawMessage, bool, error) {
	var msg rpcMessage
	if json.Unmarshal(raw, &msg) != nil || msg.Method != "" || string(bytes.TrimSpace(msg.ID)) != strconv.Itoa(id) {
		return nil, false, nil // dòng log, thông báo, hoặc lời server hỏi ngược lại: bỏ qua
	}
	if msg.Error != nil {
		return nil, true, fmt.Errorf("MCP server báo lỗi: %s", msg.Error.Message)
	}
	return msg.Result, true, nil
}

func request(id int, method string, params any) []byte {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if id > 0 {
		msg["id"] = id
	}
	if params != nil {
		msg["params"] = params
	}
	raw, _ := json.Marshal(msg)
	return raw
}

// list bắt tay rồi hỏi hết các trang của tools/list.
func list(ctx context.Context, conn transport) ([]Tool, error) {
	if _, err := conn.call(ctx, 1, "initialize", map[string]any{
		"protocolVersion": protocol,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "workbench", "version": "1"},
	}); err != nil {
		return nil, err
	}
	if err := conn.notify(ctx, "notifications/initialized"); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []Tool{}
	cursor := ""
	for page := 0; page < maxPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := conn.call(ctx, page+2, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var res struct {
			Tools []struct {
				Name        string `json:"name"`
				Title       string `json:"title"`
				Description string `json:"description"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, errors.New("MCP server trả danh sách tool không đúng dạng")
		}
		for _, t := range res.Tools {
			if t.Name == "" || seen[t.Name] {
				continue
			}
			seen[t.Name] = true
			desc := t.Description
			if desc == "" {
				desc = t.Title
			}
			out = append(out, Tool{Name: t.Name, Description: brief(desc)})
		}
		if cursor = res.NextCursor; cursor == "" || len(out) >= maxTools {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// brief giữ lại câu mở đầu của phần mô tả, đủ để bạn nhận ra tool trong danh sách chọn.
func brief(desc string) string {
	desc = strings.Join(strings.Fields(desc), " ")
	const limit = 200
	if r := []rune(desc); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return desc
}

// ---------- stdio ----------

type stdioConn struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	lines  chan []byte
	stderr *tail
	done   chan struct{}
}

// tail giữ lại phần cuối những gì server in ra stderr, để kèm vào lời báo lỗi khi server chết sớm.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buf = append(t.buf, p...); len(t.buf) > 2000 {
		t.buf = t.buf[len(t.buf)-2000:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(bytes.ToValidUTF8(t.buf, []byte("?"))))
}

func openStdio(ctx context.Context, s Server) (transport, error) {
	if strings.TrimSpace(s.Command) == "" {
		return nil, errors.New("MCP server chưa có lệnh chạy")
	}
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Env = os.Environ()
	for k, v := range s.Vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &stdioConn{cmd: cmd, in: in, lines: make(chan []byte, 16), stderr: &tail{}, done: make(chan struct{})}
	cmd.Stderr = c.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("không chạy được lệnh %q: %v", s.Command, err)
	}
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), maxLine)
		for sc.Scan() {
			line := append([]byte(nil), bytes.TrimSpace(sc.Bytes())...)
			if len(line) == 0 {
				continue
			}
			select {
			case c.lines <- line:
			case <-c.done:
				return
			}
		}
	}()
	return c, nil
}

func (c *stdioConn) send(raw []byte) error {
	if _, err := c.in.Write(append(raw, '\n')); err != nil {
		return c.dead()
	}
	return nil
}

// dead là lời báo khi server thoát giữa chừng, kèm những gì nó in ra stderr.
func (c *stdioConn) dead() error {
	if text := c.stderr.String(); text != "" {
		return fmt.Errorf("MCP server thoát trước khi trả lời. Nó báo: %s", text)
	}
	return errors.New("MCP server thoát trước khi trả lời")
}

func (c *stdioConn) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	if err := c.send(request(id, method, params)); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				return nil, c.dead()
			}
			if res, mine, err := answer(line, id); mine {
				return res, err
			}
		}
	}
}

func (c *stdioConn) notify(_ context.Context, method string) error {
	return c.send(request(0, method, nil))
}

// close đóng stdin để server tự thoát; không thoát kịp thì dừng cả cây tiến trình của nó.
func (c *stdioConn) close() {
	close(c.done)
	c.in.Close()
	exited := make(chan struct{})
	go func() {
		c.cmd.Wait()
		close(exited)
	}()
	select {
	case <-exited:
		return
	case <-time.After(2 * time.Second):
	}
	if runtime.GOOS == "windows" {
		// Process.Kill trên Windows chỉ dừng tiến trình cha; server chạy qua cmd hay npx còn tiến trình con.
		exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.cmd.Process.Pid)).Run()
	}
	c.cmd.Process.Kill()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
	}
}

// ---------- streamable HTTP ----------

type httpConn struct {
	url      string
	headers  map[string]string
	session  string
	protocol string
}

func (c *httpConn) post(ctx context.Context, raw []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("URL của MCP server không hợp lệ")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	if c.protocol != "" {
		req.Header.Set("MCP-Protocol-Version", c.protocol)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("không nối được tới MCP server: %v", plain(err))
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, statusError(resp.StatusCode)
	}
	return resp, nil
}

// plain bỏ phần đầu "Post "url":" của lỗi net/http, vì URL có thể dài và người dùng đã biết nó.
func plain(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func statusError(code int) error {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("MCP server từ chối (HTTP %d): hãy xem lại header xác thực của server", code)
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return fmt.Errorf("MCP server trả HTTP %d: hãy xem lại URL và loại kết nối (http hay sse)", code)
	}
	return fmt.Errorf("MCP server trả HTTP %d", code)
}

func (c *httpConn) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	resp, err := c.post(ctx, request(id, method, params))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.session = s
	}
	var result json.RawMessage
	found := false
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		err = readEvents(resp.Body, func(_ string, data []byte) (bool, error) {
			res, mine, err := answer(data, id)
			result, found = res, mine
			return mine, err
		})
	} else {
		var body []byte
		if body, err = io.ReadAll(io.LimitReader(resp.Body, maxLine)); err == nil {
			result, found, err = answer(body, id)
		}
	}
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, err
	case !found:
		return nil, errors.New("MCP server không trả lời đúng giao thức MCP")
	}
	if method == "initialize" {
		var init struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(result, &init)
		c.protocol = init.ProtocolVersion
	}
	return result, nil
}

func (c *httpConn) notify(ctx context.Context, method string) error {
	resp, err := c.post(ctx, request(0, method, nil))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *httpConn) close() {}

// readEvents đọc một luồng SSE và gọi each cho từng sự kiện có dữ liệu; each trả true thì dừng.
func readEvents(body io.Reader, each func(event string, data []byte) (bool, error)) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	event, data := "", []byte(nil)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if data != nil {
				if stop, err := each(event, data); stop || err != nil {
					return err
				}
			}
			event, data = "", nil
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, strings.TrimPrefix(line[len("data:"):], " ")...)
		}
	}
	if data != nil {
		if _, err := each(event, data); err != nil {
			return err
		}
	}
	return sc.Err()
}

// ---------- SSE (giao thức cũ) ----------

// sseConn giữ một luồng SSE mở để nhận phản hồi, còn lời gọi thì gửi bằng POST tới địa chỉ server báo ở sự kiện đầu.
type sseConn struct {
	headers map[string]string
	post    string
	stream  io.Closer
	events  chan []byte
	fail    chan error
}

func openSSE(ctx context.Context, s Server) (transport, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, errors.New("URL của MCP server không hợp lệ")
	}
	for k, v := range s.Vars {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("không nối được tới MCP server: %v", plain(err))
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, statusError(resp.StatusCode)
	}
	c := &sseConn{headers: s.Vars, stream: resp.Body, events: make(chan []byte, 16), fail: make(chan error, 1)}
	endpoint := make(chan string, 1)
	go func() {
		err := readEvents(resp.Body, func(event string, data []byte) (bool, error) {
			if event == "endpoint" {
				select {
				case endpoint <- string(data):
				default:
				}
				return false, nil
			}
			select {
			case c.events <- append([]byte(nil), data...):
			case <-ctx.Done():
				return true, nil
			}
			return false, nil
		})
		if err == nil {
			err = errors.New("MCP server đóng kết nối trước khi trả lời")
		}
		c.fail <- err
	}()
	select {
	case <-ctx.Done():
		c.close()
		return nil, ctx.Err()
	case err := <-c.fail:
		c.close()
		return nil, err
	case ref := <-endpoint:
		base, _ := url.Parse(s.URL)
		target, err := base.Parse(strings.TrimSpace(ref))
		if err != nil {
			c.close()
			return nil, errors.New("MCP server báo địa chỉ nhận lệnh không hợp lệ")
		}
		c.post = target.String()
	}
	return c, nil
}

func (c *sseConn) send(ctx context.Context, raw []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.post, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("không gửi được lệnh tới MCP server: %v", plain(err))
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return statusError(resp.StatusCode)
	}
	return nil
}

func (c *sseConn) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	if err := c.send(ctx, request(id, method, params)); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-c.fail:
			return nil, err
		case data := <-c.events:
			if res, mine, err := answer(data, id); mine {
				return res, err
			}
		}
	}
}

func (c *sseConn) notify(ctx context.Context, method string) error {
	return c.send(ctx, request(0, method, nil))
}

func (c *sseConn) close() { c.stream.Close() }
