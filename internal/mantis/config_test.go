package mantis

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testEnv dựng môi trường giả: biến môi trường lấy từ vars, thư mục cá nhân là home.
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
	home := t.TempDir()
	def := DefaultConfigPath(home)
	other := filepath.Join(t.TempDir(), "khac.json")
	get := func(args []string, vars map[string]string) options {
		t.Helper()
		env, _, _ := testEnv(home, vars)
		o, err := resolve("mantis-mcp", args, env)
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
	if msg := problem(o); !strings.Contains(msg, "MANTIS_URL") || !strings.Contains(msg, def) || !strings.Contains(msg, "-init") || o.path != "" {
		t.Errorf("chưa có gì: %q, path %q", msg, o.path)
	}
	// Chỉ dùng biến môi trường, không cần file.
	o = get(nil, map[string]string{"MANTIS_URL": "https://bien.example.com", "MANTIS_TOKEN": "tk-bien-123", "MANTIS_WRITE": "Yes"})
	if o.cfg.Problem != nil || o.cfg.URL != "https://bien.example.com" || o.cfg.Token != "tk-bien-123" || !o.cfg.Write || o.path != "" {
		t.Errorf("chỉ biến môi trường: %+v", o)
	}
	if msg := problem(get(nil, map[string]string{"MANTIS_URL": "https://bien.example.com"})); !strings.Contains(msg, "MANTIS_TOKEN") || !strings.Contains(msg, "API Tokens") {
		t.Errorf("thiếu token: %q", msg)
	}

	// File ở chỗ mặc định, lưu kiểu Notepad (có BOM). Quyền ghi không lấy từ file.
	writeFile(t, def, "\xef\xbb\xbf{\n  \"url\": \"https://file.example.com\",\n  \"token\": \"tk-file-456\"\n}\n")
	o = get(nil, nil)
	if o.cfg.Problem != nil || o.cfg.URL != "https://file.example.com" || o.cfg.Token != "tk-file-456" || o.cfg.Write || o.path != def {
		t.Errorf("file mặc định: %+v (%v)", o, o.cfg.Problem)
	}
	if o = get([]string{"-write"}, nil); !o.cfg.Write || o.cfg.Token != "tk-file-456" {
		t.Errorf("-write: %+v", o)
	}
	// Biến môi trường thắng file; tham số -url thắng cả hai.
	o = get([]string{"-url", "https://thamso.example.com"}, map[string]string{"MANTIS_URL": "https://bien.example.com", "MANTIS_TOKEN": "tk-bien-123"})
	if o.cfg.URL != "https://thamso.example.com" || o.cfg.Token != "tk-bien-123" {
		t.Errorf("thứ tự ưu tiên: %+v", o)
	}
	if o = get(nil, map[string]string{"MANTIS_URL": "https://bien.example.com"}); o.cfg.URL != "https://bien.example.com" || o.cfg.Token != "tk-file-456" {
		t.Errorf("biến thắng file: %+v", o)
	}

	// File khác, chỉ bằng -config hoặc biến MANTIS_CONFIG; token nằm ở một biến môi trường do file chỉ tên.
	writeFile(t, other, `{"url": "https://khac.example.com", "token_env": "TOKEN_RIENG"}`)
	o = get([]string{"-config", other}, map[string]string{"TOKEN_RIENG": "tk-rieng-789"})
	if o.cfg.Problem != nil || o.cfg.URL != "https://khac.example.com" || o.cfg.Token != "tk-rieng-789" || o.path != other {
		t.Errorf("token_env: %+v (%v)", o, o.cfg.Problem)
	}
	if o = get(nil, map[string]string{"MANTIS_CONFIG": other, "TOKEN_RIENG": "tk-rieng-789"}); o.cfg.URL != "https://khac.example.com" || o.path != other {
		t.Errorf("MANTIS_CONFIG: %+v", o)
	}
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, "TOKEN_RIENG") || !strings.Contains(msg, "đang trống") {
		t.Errorf("token_env trống: %q", msg)
	}

	// File chỉ định mà không có, file hỏng, file có trường lạ: báo rõ, không lặng lẽ bỏ qua.
	if msg := problem(get([]string{"-config", filepath.Join(home, "khong-co.json")}, nil)); !strings.Contains(msg, "không thấy file cấu hình") {
		t.Errorf("file không có: %q", msg)
	}
	writeFile(t, other, `{"url": "https://khac.example.com", "token": "tk-lo-000", "write": true}`)
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, `"write"`) || !strings.Contains(msg, "-write") || strings.Contains(msg, "tk-lo-000") {
		t.Errorf("trường lạ: %q", msg)
	}
	writeFile(t, other, `{"url": "https://khac.example.com", "token": "tk-lo-000"`)
	if msg := problem(get([]string{"-config", other}, nil)); !strings.Contains(msg, "không phải JSON") || strings.Contains(msg, "tk-lo-000") {
		t.Errorf("file hỏng: %q", msg)
	}

	// Tham số lạ là lỗi dòng lệnh. Token không có tham số dòng lệnh.
	env, _, _ := testEnv(home, nil)
	for _, args := range [][]string{{"thua"}, {"-token", "x"}} {
		if _, err := resolve("mantis-mcp", args, env); err == nil {
			t.Errorf("tham số %v phải bị từ chối", args)
		}
	}
}

func TestInitCheckAndServe(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	home := t.TempDir()
	def := DefaultConfigPath(home)
	exec := func(vars map[string]string, stdin string, args ...string) (int, string, string) {
		t.Helper()
		env, out, errOut := testEnv(home, vars)
		env.Stdin = strings.NewReader(stdin)
		code := run(context.Background(), "mantis-mcp", args, env)
		return code, out.String(), errOut.String()
	}

	// -check khi chưa có gì: chỉ cách làm.
	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "Chưa dùng được") || !strings.Contains(out, "-init") {
		t.Errorf("-check chưa cấu hình: %d %q", code, out)
	}
	// -init tạo file mẫu ở chỗ mặc định; chạy lần nữa thì giữ nguyên file đang có.
	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, def) {
		t.Fatalf("-init: %d %q", code, out)
	}
	if raw, err := os.ReadFile(def); err != nil || string(raw) != configTemplate {
		t.Fatalf("file mẫu: %q %v", raw, err)
	}
	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "MANTIS_TOKEN") {
		t.Errorf("-check với file mẫu chưa điền: %d %q", code, out)
	}
	writeFile(t, def, `{"url": "`+srv.URL+`/mantis", "token": "`+testToken+`"}`)
	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, "giữ nguyên") {
		t.Errorf("-init lần hai: %d %q", code, out)
	}
	if raw, _ := os.ReadFile(def); !strings.Contains(string(raw), testToken) {
		t.Fatalf("-init không được ghi đè file đang có: %q", raw)
	}

	// -check: in tài khoản, số project và quyền ghi; không in token.
	code, out, _ := exec(nil, "", "-check")
	for _, want := range []string{"Cấu hình: file " + def, "Trang Mantis: " + srv.URL + "/mantis", "Kết nối được. Tài khoản: truong, quyền: developer", "Số project xem được: 3", "Quyền ghi: tắt"} {
		if !strings.Contains(out, want) {
			t.Errorf("-check thiếu %q: %q", want, out)
		}
	}
	if code != 0 || strings.Contains(out, testToken) {
		t.Errorf("-check: mã %d, không được in token: %q", code, out)
	}
	if _, out, _ := exec(nil, "", "-check", "-write"); !strings.Contains(out, "Quyền ghi: BẬT") {
		t.Errorf("-check -write: %q", out)
	}
	if code, out, _ := exec(map[string]string{"MANTIS_TOKEN": "token-sai-xyz"}, "", "-check"); code != 1 || !strings.Contains(out, "Không kết nối được") ||
		!strings.Contains(out, "API token not found") || strings.Contains(out, "token-sai-xyz") {
		t.Errorf("-check token sai: %d %q", code, out)
	}

	// Không có tham số: chạy MCP server, đọc cấu hình từ file. Thêm -write thì có tool tạo ticket.
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" + call(2, "whoami", "") + "\n"
	code, out, errOut := exec(nil, list)
	if code != 0 || errOut != "" || strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"name\":\"truong\"`) ||
		!strings.Contains(out, `\"can_create_issues_and_notes\":false`) {
		t.Errorf("chạy server chỉ xem: %d %q %q", code, out, errOut)
	}
	if _, out, _ := exec(nil, list, "-write"); !strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"can_create_issues_and_notes\":true`) {
		t.Errorf("chạy server có -write: %q", out)
	}
	// Cấu hình hỏng: server vẫn chạy, lời gọi tool báo lý do.
	writeFile(t, def, `{"url": "`+srv.URL+`/mantis", "token": "`+testToken+`", "ghi": 1}`)
	if code, out, _ := exec(nil, call(1, "whoami", "")+"\n"); code != 0 || !strings.Contains(out, `"isError":true`) || !strings.Contains(out, "trường lạ") || strings.Contains(out, testToken) {
		t.Errorf("cấu hình hỏng: %d %q", code, out)
	}
	// Tham số sai: mã 2, có lời báo ở stderr, không ghi gì ra stdout (stdout chỉ dành cho tin MCP).
	if code, out, errOut := exec(nil, "", "-khong-co"); code != 2 || out != "" || errOut == "" {
		t.Errorf("tham số sai: %d %q %q", code, out, errOut)
	}
}
