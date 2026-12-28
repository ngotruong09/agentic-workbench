package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeEnv khác rỗng thì tiến trình test đóng vai một MCP server stdio thay vì chạy các bài thử.
const fakeEnv = "MCPCLIENT_FAKE_SERVER"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		fakeStdio(mode)
		return
	}
	os.Exit(m.Run())
}

// reply trả lời một lời gọi JSON-RPC như một MCP server có ba tool, chia làm hai trang. ok = false: không có gì để trả
// (thông báo, hoặc phương thức lạ).
func reply(raw []byte) (out []byte, ok bool) {
	var req struct {
		ID     *int   `json:"id"`
		Method string `json:"method"`
		Params struct {
			Cursor string `json:"cursor"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &req) != nil || req.ID == nil {
		return nil, false
	}
	var result any
	switch {
	case req.Method == "initialize":
		result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "giả", "version": "1"}}
	case req.Method == "tools/list" && req.Params.Cursor == "":
		result = map[string]any{"nextCursor": "trang-2", "tools": []map[string]any{
			{"name": "query", "description": "Chạy   một câu SELECT.\nChỉ đọc.", "inputSchema": map[string]any{"type": "object"}},
			{"name": "describe", "title": "Xem cấu trúc bảng"},
		}}
	case req.Method == "tools/list" && req.Params.Cursor == "trang-2":
		result = map[string]any{"tools": []map[string]any{
			{"name": "execute", "description": strings.Repeat("dài ", 200)},
			{"name": "query", "description": "trùng tên, bỏ qua"},
			{"name": ""},
		}}
	default:
		out, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "error": map[string]any{"code": -32601, "message": "không có phương thức này"}})
		return out, true
	}
	out, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": result})
	return out, true
}

func fakeStdio(mode string) {
	switch mode {
	case "die":
		fmt.Fprintln(os.Stderr, "thiếu biến TOKEN")
		os.Exit(3)
	case "hang":
		io.Copy(io.Discard, os.Stdin)
		return
	}
	fmt.Println("server khởi động xong") // dòng log lạc vào stdout: client phải bỏ qua
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 1<<20)
	for in.Scan() {
		if out, ok := reply(in.Bytes()); ok {
			// Server hỏi ngược lại client trước khi trả lời: client không được nhầm đó là phản hồi.
			fmt.Println(`{"jsonrpc":"2.0","id":1,"method":"roots/list"}`)
			fmt.Println(string(out))
		}
	}
	if os.Getenv("FAKE_LINGER") != "" {
		time.Sleep(time.Minute) // server lì: đóng stdin rồi vẫn không thoát
	}
}

func stdio(mode string, more ...string) Server {
	vars := map[string]string{fakeEnv: mode}
	for i := 0; i+1 < len(more); i += 2 {
		vars[more[i]] = more[i+1]
	}
	return Server{Kind: Stdio, Command: os.Args[0], Vars: vars}
}

func checkTools(t *testing.T, tools []Tool, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 3 || tools[0].Name != "describe" || tools[0].Description != "Xem cấu trúc bảng" ||
		tools[1].Name != "execute" || len([]rune(tools[1].Description)) != 200 || !strings.HasSuffix(tools[1].Description, "…") ||
		tools[2].Name != "query" || tools[2].Description != "Chạy một câu SELECT. Chỉ đọc." {
		t.Fatalf("danh sách tool: %+v", tools)
	}
}

func TestListToolsOverStdio(t *testing.T) {
	tools, err := ListTools(context.Background(), stdio("tools"))
	checkTools(t, tools, err)

	// Server chết ngay: lời báo kèm những gì nó in ra stderr.
	if _, err := ListTools(context.Background(), stdio("die")); err == nil || !strings.Contains(err.Error(), "thiếu biến TOKEN") {
		t.Fatalf("server thoát sớm: %v", err)
	}
	if _, err := ListTools(context.Background(), Server{Kind: Stdio, Command: "khong-co-lenh-nay-tren-may"}); err == nil || !strings.Contains(err.Error(), "không chạy được lệnh") {
		t.Fatalf("lệnh không tồn tại: %v", err)
	}
	if _, err := ListTools(context.Background(), Server{Kind: Stdio}); err == nil {
		t.Fatal("thiếu lệnh phải báo lỗi")
	}
	if _, err := ListTools(context.Background(), Server{Kind: "khác"}); err == nil {
		t.Fatal("loại lạ phải báo lỗi")
	}
}

func TestListToolsStopsSilentAndLingeringServers(t *testing.T) {
	old := Timeout
	Timeout = 2 * time.Second
	defer func() { Timeout = old }()

	// Server không trả lời: hết giờ thì báo, và tiến trình của nó bị dừng.
	start := time.Now()
	if _, err := ListTools(context.Background(), stdio("hang")); err == nil || !strings.Contains(err.Error(), "không trả lời sau 2 giây") {
		t.Fatalf("server im lặng: %v", err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("chờ server im lặng quá lâu: %v", took)
	}

	// Server trả lời đủ nhưng không tự thoát khi stdin đóng: vẫn lấy được danh sách và không bị treo theo nó.
	Timeout = 20 * time.Second
	start = time.Now()
	tools, err := ListTools(context.Background(), stdio("tools", "FAKE_LINGER", "1"))
	checkTools(t, tools, err)
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("chờ server lì quá lâu: %v", took)
	}
}

func TestListToolsOverHTTP(t *testing.T) {
	var sawSession, sawProtocol []string
	sse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer bi-mat" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") || !strings.Contains(r.Header.Get("Accept"), "application/json") {
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sawSession = append(sawSession, r.Header.Get("Mcp-Session-Id"))
		sawProtocol = append(sawProtocol, r.Header.Get("MCP-Protocol-Version"))
		out, ok := reply(body)
		if !ok {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Mcp-Session-Id", "phien-1")
		if sse && strings.Contains(string(body), "tools/list") {
			// Trả lời bằng luồng SSE, có một thông báo đi trước phản hồi.
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n")
			fmt.Fprintf(w, ": ghi chú\nevent: message\ndata: %s\n\n", out)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	defer srv.Close()
	server := Server{Kind: HTTP, URL: srv.URL + "/mcp", Vars: map[string]string{"Authorization": "Bearer bi-mat"}}

	tools, err := ListTools(context.Background(), server)
	checkTools(t, tools, err)
	// initialize chưa có phiên; các lời gọi sau mang id phiên và phiên bản giao thức server đã chọn.
	if len(sawSession) != 4 || sawSession[0] != "" || sawSession[1] != "phien-1" || sawSession[3] != "phien-1" ||
		sawProtocol[0] != "" || sawProtocol[2] != "2025-03-26" {
		t.Fatalf("header phiên: %v, giao thức: %v", sawSession, sawProtocol)
	}

	sse = true
	tools, err = ListTools(context.Background(), server)
	checkTools(t, tools, err)

	server.Vars = nil
	if _, err := ListTools(context.Background(), server); err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "header xác thực") {
		t.Fatalf("thiếu token: %v", err)
	}
	srv.Close()
	if _, err := ListTools(context.Background(), server); err == nil || !strings.Contains(err.Error(), "không nối được") || strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("server tắt: %v", err)
	}

	// Trang web thường, không nói giao thức MCP.
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>xin chào</html>") }))
	defer web.Close()
	if _, err := ListTools(context.Background(), Server{Kind: HTTP, URL: web.URL}); err == nil || !strings.Contains(err.Error(), "không trả lời đúng giao thức MCP") {
		t.Fatalf("không phải MCP: %v", err)
	}
}

func TestListToolsOverSSE(t *testing.T) {
	answers := make(chan []byte, 8)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sse", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "k" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: endpoint\ndata: /messages?session=7\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case out := <-answers:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", out)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("session") != "7" || r.Header.Get("X-Key") != "k" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if out, ok := reply(body); ok {
			answers <- out
		}
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tools, err := ListTools(context.Background(), Server{Kind: SSE, URL: srv.URL + "/sse", Vars: map[string]string{"X-Key": "k"}})
	checkTools(t, tools, err)

	if _, err := ListTools(context.Background(), Server{Kind: SSE, URL: srv.URL + "/sse"}); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("thiếu khóa: %v", err)
	}
	if _, err := ListTools(context.Background(), Server{Kind: SSE, URL: srv.URL + "/khong-co"}); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("sai đường dẫn: %v", err)
	}
}
