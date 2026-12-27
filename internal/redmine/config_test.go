package redmine

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workbench/internal/mcpkit"
)

// Chương trình redmine-mcp chạy trọn đường: file cấu hình ở thư mục cá nhân, -init, -check, rồi chạy MCP server.
func TestProgram(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	home := t.TempDir()
	def := App.ConfigPath(home)
	if def != filepath.Join(home, ".redmine-mcp", "config.json") {
		t.Fatalf("chỗ đặt file cấu hình: %q", def)
	}
	exec := func(vars map[string]string, stdin string, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		env := mcpkit.Environ{Getenv: func(k string) string { return vars[k] }, Home: home, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut}
		code := App.Exec(context.Background(), "redmine-mcp", args, env)
		return code, out.String(), errOut.String()
	}

	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, def) {
		t.Fatalf("-init: %d %q", code, out)
	}
	if raw, err := os.ReadFile(def); err != nil || string(raw) != "{\n  \"url\": \"https://dia-chi-trang-redmine\",\n  \"api_key\": \"\"\n}\n" {
		t.Fatalf("file mẫu: %q %v", raw, err)
	}
	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "REDMINE_API_KEY") || !strings.Contains(out, "API access key") {
		t.Errorf("-check với file mẫu chưa điền: %d %q", code, out)
	}
	if err := os.WriteFile(def, []byte(`{"url": "`+srv.URL+`/rm", "api_key": "`+testKey+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// -check: in tài khoản, số project và quyền ghi; không in API key.
	code, out, _ := exec(nil, "", "-check")
	for _, want := range []string{"Cấu hình: file " + def, "Trang Redmine: " + srv.URL + "/rm", "Kết nối được. Tài khoản: truong (Người Thử)", "Số project xem được: 3", "Quyền ghi: tắt (chỉ xem). Thêm -write ở nơi khai báo nếu muốn cho tạo issue."} {
		if !strings.Contains(out, want) {
			t.Errorf("-check thiếu %q: %q", want, out)
		}
	}
	if code != 0 || strings.Contains(out, testKey) || strings.Contains(out, "khong-duoc-lo") {
		t.Errorf("-check: mã %d, không được in key: %q", code, out)
	}
	if code, out, _ := exec(map[string]string{"REDMINE_API_KEY": "key-sai-xyz"}, "", "-check"); code != 1 || !strings.Contains(out, "Không kết nối được") ||
		!strings.Contains(out, "HTTP 401") || strings.Contains(out, "key-sai-xyz") {
		t.Errorf("-check key sai: %d %q", code, out)
	}
	// Key nằm ở một biến môi trường do file chỉ tên.
	other := filepath.Join(t.TempDir(), "khac.json")
	os.WriteFile(other, []byte(`{"url": "`+srv.URL+`/rm", "api_key_env": "KHOA_RIENG"}`), 0o600)
	if code, out, _ := exec(map[string]string{"REDMINE_CONFIG": other, "KHOA_RIENG": testKey}, "", "-check", "-write"); code != 0 || !strings.Contains(out, "Quyền ghi: BẬT") {
		t.Errorf("-check với api_key_env: %d %q", code, out)
	}

	// Không có tham số: chạy MCP server, đọc cấu hình từ file. Thêm -write (hoặc biến REDMINE_WRITE) thì có tool tạo issue.
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" + call(2, "whoami", "") + "\n"
	code, out, errOut := exec(nil, list)
	if code != 0 || errOut != "" || strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"login\":\"truong\"`) ||
		!strings.Contains(out, `\"can_create_issues_and_notes\":false`) {
		t.Errorf("chạy server chỉ xem: %d %q %q", code, out, errOut)
	}
	for _, try := range []struct {
		vars map[string]string
		args []string
	}{{nil, []string{"-write"}}, {map[string]string{"REDMINE_WRITE": "1"}, nil}} {
		if _, out, _ := exec(try.vars, list, try.args...); !strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"can_create_issues_and_notes\":true`) {
			t.Errorf("chạy server được ghi (%v %v): %q", try.vars, try.args, out)
		}
	}
	// Cấu hình hỏng: server vẫn chạy, lời gọi tool báo lý do và không lộ key.
	os.WriteFile(def, []byte(`{"url": "`+srv.URL+`/rm", "api_key": "`+testKey+`", "token": "x"}`), 0o600)
	if code, out, _ := exec(nil, call(1, "whoami", "")+"\n"); code != 0 || !strings.Contains(out, `"isError":true`) || !strings.Contains(out, "trường lạ") || strings.Contains(out, testKey) {
		t.Errorf("cấu hình hỏng: %d %q", code, out)
	}
}
