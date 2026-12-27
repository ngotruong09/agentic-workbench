package mcpkit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// talk chạy server với các tin cho trước và trả về các phản hồi theo thứ tự.
func talk(t *testing.T, s Server, msgs ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(msgs, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var replies []map[string]any
	lines := bufio.NewScanner(&out)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var m map[string]any
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatalf("phản hồi không phải JSON trên một dòng: %q", lines.Text())
		}
		replies = append(replies, m)
	}
	return replies
}

func toolCall(id int, name, arguments string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, arguments)
}

func toolResult(t *testing.T, reply map[string]any) (string, bool) {
	t.Helper()
	r, ok := reply["result"].(map[string]any)
	if !ok {
		t.Fatalf("không có result: %v", reply)
	}
	return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
}

func testServer(write bool) Server {
	return Server{Name: "thu", Title: "Thử", Instructions: "lời dặn", Write: write, Tools: []Tool{
		{Name: "doc", Title: "Đọc", Desc: "Đọc thử", Props: map[string]any{"id": Prop("integer", "Số")}, Required: []string{"id"},
			Run: func(_ context.Context, a Args) (any, error) {
				id, err := a.ID("id")
				if err != nil {
					return nil, err
				}
				return map[string]any{"id": id, "n": a.Num("n", 7), "co": a.Flag("co"), "ten": a.Str("ten"), "ds": a.Strs("ds")}, nil
			}},
		{Name: "ghi", Title: "Ghi", Desc: "Ghi thử", Write: true, Run: func(context.Context, Args) (any, error) { return "đã ghi", nil }},
	}}
}

func TestServerProtocol(t *testing.T) {
	replies := talk(t, testServer(false),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`không phải json`,
		`{"jsonrpc":"1.0","id":4,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/list"}`,
		toolCall(7, "doc", `{"id":"#12","n":"3","co":"true","ten":"  Lan ","ds":"a, b,,c"}`),
		toolCall(8, "doc", `{"id":12,"co":true,"ds":["x"," y "]}`),
		toolCall(9, "doc", `{"id":"12/../3"}`),
		toolCall(10, "doc", `null`),
		toolCall(11, "doc", `[1]`),
		toolCall(12, "ghi", `{}`),
		toolCall(13, "khong_co", `{}`),
	)
	if len(replies) != 14 {
		t.Fatalf("số phản hồi: %d", len(replies))
	}
	init := replies[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || init["instructions"] != "lời dặn" || init["serverInfo"].(map[string]any)["name"] != "thu" {
		t.Errorf("initialize: %v", init)
	}
	if v := replies[1]["result"].(map[string]any)["protocolVersion"]; v != Protocols[0] {
		t.Errorf("phiên bản lạ phải nhận bản mới nhất: %v", v)
	}
	code := func(r map[string]any) float64 { return r["error"].(map[string]any)["code"].(float64) }
	if replies[2]["result"] == nil || code(replies[3]) != ParseError || code(replies[4]) != InvalidRequest || code(replies[5]) != MethodNotFound {
		t.Errorf("ping, tin hỏng, sai phiên bản JSON-RPC, method lạ: %v", replies[2:6])
	}
	list := replies[6]["result"].(map[string]any)["tools"].([]any)
	if first := list[0].(map[string]any); len(list) != 1 || first["name"] != "doc" || first["annotations"].(map[string]any)["readOnlyHint"] != true ||
		first["inputSchema"].(map[string]any)["required"].([]any)[0] != "id" {
		t.Errorf("tools/list khi chỉ xem: %v", list)
	}
	if got, failed := toolResult(t, replies[7]); failed || got != `{"co":true,"ds":["a","b","c"],"id":"12","n":3,"ten":"Lan"}` {
		t.Errorf("tham số dạng chuỗi: %s", got)
	}
	if got, failed := toolResult(t, replies[8]); failed || got != `{"co":true,"ds":["x","y"],"id":"12","n":7,"ten":""}` {
		t.Errorf("tham số dạng số: %s", got)
	}
	for _, i := range []int{9, 10} {
		if got, failed := toolResult(t, replies[i]); !failed || !strings.Contains(got, "thiếu id") {
			t.Errorf("id hỏng hoặc thiếu (%d): %s", i, got)
		}
	}
	if code(replies[11]) != InvalidParams || code(replies[12]) != InvalidParams || code(replies[13]) != InvalidParams {
		t.Errorf("arguments không phải object, tool ghi đang tắt, tool lạ: %v", replies[11:])
	}

	// Bật quyền ghi thì tool ghi hiện ra và gọi được. Cấu hình hỏng thì mọi lời gọi báo lý do.
	s := testServer(true)
	replies = talk(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, toolCall(2, "ghi", `{}`))
	if list := replies[0]["result"].(map[string]any)["tools"].([]any); len(list) != 2 || list[1].(map[string]any)["annotations"].(map[string]any)["readOnlyHint"] != false {
		t.Errorf("tools/list khi được ghi: %v", list)
	}
	if got, failed := toolResult(t, replies[1]); failed || got != `"đã ghi"` {
		t.Errorf("tool ghi: %s", got)
	}
	s.Problem = errors.New("thiếu cấu hình")
	if got, failed := toolResult(t, talk(t, s, toolCall(1, "doc", `{"id":1}`))[0]); !failed || got != "thiếu cấu hình" {
		t.Errorf("cấu hình hỏng: %s", got)
	}
}

func TestValues(t *testing.T) {
	if got := Fold("  Lỗi   ĐĂNG nhập\tỞ Trang Chủ "); got != "loi dang nhap o trang chu" {
		t.Errorf("Fold: %q", got)
	}
	if got := Clip("một hai ba", 7); got != "một hai… (đã cắt, còn 3 ký tự)" || Clip("ngắn", 10) != "ngắn" {
		t.Errorf("Clip: %q", got)
	}
	if Text(json.Number("42")) != "42" || Text(float64(7)) != "7" || Text(true) != "true" || Text(nil) != "" || Text([]any{1}) != "" {
		t.Error("Text")
	}
	m := Compact(map[string]any{"a": "", "b": nil, "c": 0, "d": "x", "e": false})
	if raw, _ := json.Marshal(m); string(raw) != `{"c":0,"d":"x","e":false}` {
		t.Errorf("Compact: %s", raw)
	}
	var data any
	json.Unmarshal([]byte(`{"s": {"id": 1, "name": "new"}, "l": [{"name": "a"}, "b", {"id": 3}, 4]}`), &data)
	d := data.(map[string]any)
	if Name(d["s"]) != "new" || Name("thẳng") != "thẳng" || strings.Join(Names(d["l"]), ",") != "a,b,4" || len(Objects(d["l"])) != 2 || Names(nil) == nil {
		t.Errorf("Name, Names, Objects: %q %v %d", Name(d["s"]), Names(d["l"]), len(Objects(d["l"])))
	}
	if !Truthy(" Yes ") || !Truthy("1") || Truthy("0") || Truthy("") || FirstNonEmpty("", "  ", "b", "c") != "b" {
		t.Error("Truthy, FirstNonEmpty")
	}
}

// testApp là một chương trình giả: Serve và Check chỉ ghi lại cấu hình nhận được.
func testApp(got *Config) App {
	return App{
		Program: "thu-mcp", Product: "Thử", Item: "phiếu", EnvPrefix: "THU", SecretField: "api_key", SecretEnv: "THU_API_KEY", SecretName: "API key của Thử (lấy ở My account)",
		Serve: func(_ context.Context, cfg Config, in io.Reader, out io.Writer) error {
			*got = cfg
			raw, _ := io.ReadAll(in)
			fmt.Fprintf(out, "đã chạy với %d byte", len(raw))
			return nil
		},
		Check: func(_ context.Context, cfg Config, out io.Writer) error {
			*got = cfg
			if cfg.Secret == "key-sai" {
				return errors.New("bị từ chối")
			}
			fmt.Fprintln(out, "Kết nối được.")
			return nil
		},
	}
}

func testEnv(home string, vars map[string]string) (Environ, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return Environ{Getenv: func(k string) string { return vars[k] }, Home: home, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}, &out, &errOut
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveConfig(t *testing.T) {
	var seen Config
	app := testApp(&seen)
	home := t.TempDir()
	def := app.ConfigPath(home)
	other := filepath.Join(t.TempDir(), "khac.json")
	if def != filepath.Join(home, ".thu-mcp", "config.json") || app.ConfigPath("") != "" {
		t.Fatalf("chỗ đặt file mặc định: %q", def)
	}
	get := func(args []string, vars map[string]string) options {
		t.Helper()
		env, _, _ := testEnv(home, vars)
		o, err := app.resolve("thu-mcp", args, env)
		if err != nil {
			t.Fatalf("resolve %v: %v", args, err)
		}
		return o
	}
	problem := func(o options) string {
		if o.cfg.Problem == nil {
			return ""
		}
		return o.cfg.Problem.Error()
	}

	// Chưa có file, chưa có biến: báo thiếu gì và chỉ chỗ điền.
	o := get(nil, nil)
	if msg := problem(o); !strings.Contains(msg, "THU_URL") || !strings.Contains(msg, def) || !strings.Contains(msg, "-init") || o.path != "" {
		t.Errorf("chưa có gì: %q, path %q", msg, o.path)
	}
	// Chỉ dùng biến môi trường, không cần file.
	o = get(nil, map[string]string{"THU_URL": "https://bien.example.com", "THU_API_KEY": "key-bien-123", "THU_WRITE": "Yes"})
	if o.cfg.Problem != nil || o.cfg.URL != "https://bien.example.com" || o.cfg.Secret != "key-bien-123" || !o.cfg.Write || o.path != "" {
		t.Errorf("chỉ biến môi trường: %+v", o)
	}
	if msg := problem(get(nil, map[string]string{"THU_URL": "https://bien.example.com"})); !strings.Contains(msg, "THU_API_KEY") || !strings.Contains(msg, "My account") {
		t.Errorf("thiếu khóa: %q", msg)
	}

	// File ở chỗ mặc định, lưu kiểu Notepad (có BOM). Quyền ghi không lấy từ file.
	writeFile(t, def, "\xef\xbb\xbf{\n  \"url\": \"https://file.example.com\",\n  \"api_key\": \"key-file-456\"\n}\n")
	o = get(nil, nil)
	if o.cfg.Problem != nil || o.cfg.URL != "https://file.example.com" || o.cfg.Secret != "key-file-456" || o.cfg.Write || o.path != def {
		t.Errorf("file mặc định: %+v (%v)", o, o.cfg.Problem)
	}
	if o = get([]string{"-write"}, nil); !o.cfg.Write || o.cfg.Secret != "key-file-456" {
		t.Errorf("-write: %+v", o)
	}
	// Biến môi trường thắng file; tham số -url thắng cả hai.
	o = get([]string{"-url", "https://thamso.example.com"}, map[string]string{"THU_URL": "https://bien.example.com", "THU_API_KEY": "key-bien-123"})
	if o.cfg.URL != "https://thamso.example.com" || o.cfg.Secret != "key-bien-123" {
		t.Errorf("thứ tự ưu tiên: %+v", o)
	}
	if o = get(nil, map[string]string{"THU_URL": "https://bien.example.com"}); o.cfg.URL != "https://bien.example.com" || o.cfg.Secret != "key-file-456" {
		t.Errorf("biến thắng file: %+v", o)
	}

	// File khác, chỉ bằng -config hoặc biến THU_CONFIG; khóa nằm ở một biến môi trường do file chỉ tên.
	writeFile(t, other, `{"url": "https://khac.example.com", "api_key_env": "KHOA_RIENG"}`)
	o = get([]string{"-config", other}, map[string]string{"KHOA_RIENG": "key-rieng-789"})
	if o.cfg.Problem != nil || o.cfg.URL != "https://khac.example.com" || o.cfg.Secret != "key-rieng-789" || o.path != other {
		t.Errorf("api_key_env: %+v (%v)", o, o.cfg.Problem)
	}
	if o = get(nil, map[string]string{"THU_CONFIG": other, "KHOA_RIENG": "key-rieng-789"}); o.cfg.URL != "https://khac.example.com" || o.path != other {
		t.Errorf("THU_CONFIG: %+v", o)
	}
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, "KHOA_RIENG") || !strings.Contains(msg, "api_key_env") || !strings.Contains(msg, "đang trống") {
		t.Errorf("api_key_env trống: %q", msg)
	}

	// File chỉ định mà không có, file hỏng, file có trường lạ hay sai kiểu: báo rõ, không lặng lẽ bỏ qua, không lộ khóa.
	if msg := problem(get([]string{"-config", filepath.Join(home, "khong-co.json")}, nil)); !strings.Contains(msg, "không thấy file cấu hình") {
		t.Errorf("file không có: %q", msg)
	}
	writeFile(t, other, `{"url": "https://khac.example.com", "api_key": "key-lo-000", "write": true}`)
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, `"write"`) || !strings.Contains(msg, "-write") ||
		!strings.Contains(msg, "url, api_key và api_key_env") || strings.Contains(msg, "key-lo-000") {
		t.Errorf("trường lạ: %q", msg)
	}
	writeFile(t, other, `{"url": 123, "api_key": "key-lo-000"}`)
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, `"url"`) || !strings.Contains(msg, "chuỗi") || strings.Contains(msg, "key-lo-000") {
		t.Errorf("sai kiểu: %q", msg)
	}
	writeFile(t, other, `{"url": "https://khac.example.com", "api_key": "key-lo-000"`)
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, "không phải JSON") || strings.Contains(msg, "key-lo-000") {
		t.Errorf("file hỏng: %q", msg)
	}

	// Tham số lạ là lỗi dòng lệnh. Khóa truy cập không có tham số dòng lệnh.
	env, _, _ := testEnv(home, nil)
	for _, args := range [][]string{{"thua"}, {"-api_key", "x"}, {"-token", "x"}} {
		if _, err := app.resolve("thu-mcp", args, env); err == nil {
			t.Errorf("tham số %v phải bị từ chối", args)
		}
	}
}

func TestInitCheckAndRun(t *testing.T) {
	var seen Config
	app := testApp(&seen)
	home := t.TempDir()
	def := app.ConfigPath(home)
	exec := func(vars map[string]string, stdin string, args ...string) (int, string, string) {
		t.Helper()
		env, out, errOut := testEnv(home, vars)
		env.Stdin = strings.NewReader(stdin)
		code := app.Exec(context.Background(), "thu-mcp", args, env)
		return code, out.String(), errOut.String()
	}

	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "Chưa dùng được") || !strings.Contains(out, "-init") {
		t.Errorf("-check chưa cấu hình: %d %q", code, out)
	}
	// -init tạo file mẫu; chạy lần nữa thì giữ nguyên file đang có.
	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, def) || !strings.Contains(out, "api_key") {
		t.Fatalf("-init: %d %q", code, out)
	}
	want := "{\n  \"url\": \"https://dia-chi-trang-thử\",\n  \"api_key\": \"\"\n}\n"
	if raw, err := os.ReadFile(def); err != nil || string(raw) != want {
		t.Fatalf("file mẫu: %q %v", raw, err)
	}
	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "THU_API_KEY") || strings.Contains(out, "-init") {
		t.Errorf("-check với file mẫu chưa điền: %d %q", code, out)
	}
	writeFile(t, def, `{"url": "https://file.example.com", "api_key": "key-that-999"}`)
	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, "giữ nguyên") {
		t.Errorf("-init lần hai: %d %q", code, out)
	}
	if raw, _ := os.ReadFile(def); !strings.Contains(string(raw), "key-that-999") {
		t.Fatalf("-init không được ghi đè file đang có: %q", raw)
	}

	// -check: in nguồn cấu hình, kết quả và quyền ghi; không in khóa.
	code, out, _ := exec(nil, "", "-check")
	if code != 0 || !strings.Contains(out, "Cấu hình: file "+def) || !strings.Contains(out, "Kết nối được.") || !strings.Contains(out, "Quyền ghi: tắt") ||
		strings.Contains(out, "key-that-999") || seen.Secret != "key-that-999" {
		t.Errorf("-check: %d %q", code, out)
	}
	if _, out, _ := exec(nil, "", "-check", "-write"); !strings.Contains(out, "Quyền ghi: BẬT (agent tạo được phiếu") {
		t.Errorf("-check -write: %q", out)
	}
	if code, out, _ := exec(map[string]string{"THU_API_KEY": "key-sai"}, "", "-check"); code != 1 || !strings.Contains(out, "Không kết nối được: bị từ chối") || strings.Contains(out, "Quyền ghi") {
		t.Errorf("-check bị từ chối: %d %q", code, out)
	}
	if _, out, _ := exec(map[string]string{"THU_URL": "https://bien.example.com", "THU_API_KEY": "k", "THU_CONFIG": filepath.Join(home, "x.json")}, "", "-check"); !strings.Contains(out, "không thấy file cấu hình") {
		t.Errorf("-check với file chỉ định không có: %q", out)
	}

	// Không có tham số: chạy server với cấu hình đã gộp. Cấu hình hỏng vẫn chạy, kèm lời báo trong Problem.
	if code, out, errOut := exec(nil, "abc", "-write"); code != 0 || out != "đã chạy với 3 byte" || errOut != "" || !seen.Write || seen.URL != "https://file.example.com" || seen.Problem != nil {
		t.Errorf("chạy server: %d %q %q %+v", code, out, errOut, seen)
	}
	writeFile(t, def, `{"url": "https://file.example.com", "api_key": "key-that-999", "ghi": "1"}`)
	if code, _, _ := exec(nil, ""); code != 0 || seen.Problem == nil || !strings.Contains(seen.Problem.Error(), "trường lạ") {
		t.Errorf("cấu hình hỏng: %d %+v", code, seen)
	}
	// Tham số sai: mã 2, có lời báo ở stderr, không ghi gì ra stdout (stdout chỉ dành cho tin MCP).
	if code, out, errOut := exec(nil, "", "-khong-co"); code != 2 || out != "" || errOut == "" {
		t.Errorf("tham số sai: %d %q %q", code, out, errOut)
	}
}
