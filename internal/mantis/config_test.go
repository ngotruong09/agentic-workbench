package mantis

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

// Chương trình mantis-mcp chạy trọn đường: file cấu hình ở thư mục cá nhân, -init, -check, rồi chạy MCP server.
func TestProgram(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	home := t.TempDir()
	def := App.ConfigPath(home)
	if def != filepath.Join(home, ".mantis-mcp", "config.json") {
		t.Fatalf("chỗ đặt file cấu hình: %q", def)
	}
	exec := func(vars map[string]string, stdin string, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		env := mcpkit.Environ{Getenv: func(k string) string { return vars[k] }, Home: home, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut}
		code := App.Exec(context.Background(), "mantis-mcp", args, env)
		return code, out.String(), errOut.String()
	}

	if code, out, _ := exec(nil, "", "-init"); code != 0 || !strings.Contains(out, def) {
		t.Fatalf("-init: %d %q", code, out)
	}
	if raw, err := os.ReadFile(def); err != nil || string(raw) != "{\n  \"url\": \"https://dia-chi-trang-mantis\",\n  \"token\": \"\"\n}\n" {
		t.Fatalf("file mẫu: %q %v", raw, err)
	}
	if code, out, _ := exec(nil, "", "-check"); code != 1 || !strings.Contains(out, "MANTIS_TOKEN") || !strings.Contains(out, "API Tokens") {
		t.Errorf("-check với file mẫu chưa điền: %d %q", code, out)
	}
	if err := os.WriteFile(def, []byte(`{"url": "`+srv.URL+`/mantis", "token": "`+testToken+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// -check: in tài khoản, số project và quyền ghi; không in token.
	code, out, _ := exec(nil, "", "-check")
	for _, want := range []string{"Cấu hình: file " + def, "Trang Mantis: " + srv.URL + "/mantis", "Kết nối được. Tài khoản: truong, quyền: developer", "Số project xem được: 3", "Quyền ghi: tắt (chỉ xem). Thêm -write ở nơi khai báo nếu muốn cho tạo ticket."} {
		if !strings.Contains(out, want) {
			t.Errorf("-check thiếu %q: %q", want, out)
		}
	}
	if code != 0 || strings.Contains(out, testToken) {
		t.Errorf("-check: mã %d, không được in token: %q", code, out)
	}
	if code, out, _ := exec(map[string]string{"MANTIS_TOKEN": "token-sai-xyz"}, "", "-check"); code != 1 || !strings.Contains(out, "Không kết nối được") ||
		!strings.Contains(out, "API token not found") || strings.Contains(out, "token-sai-xyz") {
		t.Errorf("-check token sai: %d %q", code, out)
	}

	// Không có tham số: chạy MCP server, đọc cấu hình từ file. Thêm -write (hoặc biến MANTIS_WRITE) thì có tool tạo ticket.
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" + call(2, "whoami", "") + "\n"
	code, out, errOut := exec(nil, list)
	if code != 0 || errOut != "" || strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"name\":\"truong\"`) ||
		!strings.Contains(out, `\"can_create_issues_and_notes\":false`) {
		t.Errorf("chạy server chỉ xem: %d %q %q", code, out, errOut)
	}
	for _, try := range []struct {
		vars map[string]string
		args []string
	}{{nil, []string{"-write"}}, {map[string]string{"MANTIS_WRITE": "1"}, nil}} {
		if _, out, _ := exec(try.vars, list, try.args...); !strings.Contains(out, `"name":"create_issue"`) || !strings.Contains(out, `\"can_create_issues_and_notes\":true`) {
			t.Errorf("chạy server được ghi (%v %v): %q", try.vars, try.args, out)
		}
	}
	// Cấu hình hỏng: server vẫn chạy, lời gọi tool báo lý do và không lộ token.
	os.WriteFile(def, []byte(`{"url": "`+srv.URL+`/mantis", "token": "`+testToken+`", "ghi": "1"}`), 0o600)
	if code, out, _ := exec(nil, call(1, "whoami", "")+"\n"); code != 0 || !strings.Contains(out, `"isError":true`) || !strings.Contains(out, "trường lạ") || strings.Contains(out, testToken) {
		t.Errorf("cấu hình hỏng: %d %q", code, out)
	}
}
