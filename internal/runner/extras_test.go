package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSplitTools(t *testing.T) {
	for in, want := range map[string][]string{
		"":                                    {},
		" WebSearch ,, Bash(git log *) ":      {"WebSearch", "Bash(git log *)"},
		"Bash(git log, git diff), Read\nEdit": {"Bash(git log, git diff)", "Read", "Edit"},
		"Bash(a, b":                           {"Bash(a, b"},
	} {
		if got := SplitTools(in); !slices.Equal(got, want) {
			t.Errorf("SplitTools(%q) = %q, muốn %q", in, got, want)
		}
	}
}

func TestPlanToolsAreReadOnly(t *testing.T) {
	if got := PlanTools(false, false); !slices.Equal(got, []string{"Read", "Glob", "Grep"}) {
		t.Fatalf("tối thiểu: %v", got)
	}
	got := PlanTools(true, true)
	for _, banned := range []string{"Edit", "Write", "NotebookEdit", "Bash", "PowerShell", "Task", "Agent"} {
		if slices.Contains(got, banned) {
			t.Errorf("bước lập plan không được có %s: %v", banned, got)
		}
	}
	if !slices.Contains(got, "WebSearch") || !slices.Contains(got, "Skill") {
		t.Fatalf("thiếu web hoặc Skill: %v", got)
	}
}

// MCP server của task: runner ghi file cấu hình tạm, cấp sẵn mọi tool của server, rồi xóa file khi phiên kết thúc.
func TestClaudeLoadsTaskMCPServersAndToolLists(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "p", AllTools: true,
		ExtraTools: []string{"Bash(git log *)"}, DeniedTools: []string{"WebSearch", "Bash(rm *)"},
		MCPConfig: "co-san.json", MCPTools: []string{CallCrewTool},
		MCPServers: []MCPServer{
			{Name: "oracle", Config: map[string]any{"command": "npx", "args": []string{"-y", "pkg"}, "env": map[string]string{"TOKEN": "bí mật"}}},
			{Name: "web", Config: map[string]any{"type": "http", "url": "https://x/mcp"}},
		},
	}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`--mcp-config co-san\.json (\S+workbench-mcp-\S+\.json) `).FindStringSubmatch(res.Text)
	if m == nil {
		t.Fatalf("thiếu hai file cấu hình MCP: %s", res.Text)
	}
	if _, err := os.Stat(m[1]); !os.IsNotExist(err) {
		t.Fatalf("file cấu hình tạm phải bị xóa sau phiên: %v", err)
	}
	if strings.Contains(res.Text, "bí mật") {
		t.Fatal("giá trị biến môi trường không được nằm trên dòng lệnh")
	}
	want := "--allowedTools " + strings.Join(claudeTools, ",") + ",Bash(git log *)," + CallCrewTool + ",mcp__oracle,mcp__web --disallowedTools WebSearch,Bash(rm *)"
	if !strings.Contains(res.Text, want) {
		t.Fatalf("dòng lệnh thiếu %q:\n%s", want, res.Text)
	}

	if strings.Contains(res.Text, "--settings") {
		t.Fatalf("không server nào chọn riêng tool thì không cần file cài đặt: %s", res.Text)
	}

	// Không có gì thêm thì dòng lệnh không đổi.
	plain, _ := fake(t, "ok").Run(context.Background(), Request{Workdir: t.TempDir(), Prompt: "p"}, &recSink{})
	if strings.Contains(plain.Text, "--mcp-config") || strings.Contains(plain.Text, "--disallowedTools") || strings.Contains(plain.Text, "--allowedTools") {
		t.Fatalf("mặc định: %s", plain.Text)
	}
}

// Server được chọn riêng từng tool: tên tool không lên dòng lệnh (một server có thể có vài trăm tool) mà nằm trong một
// file cài đặt tạm, tool được chọn ở phần cấp, tool còn lại ở phần cấm để Claude Code bỏ khỏi phiên.
func TestClaudeGrantsOnlyChosenMCPTools(t *testing.T) {
	res, err := fake(t, "ok").Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "p", DeniedTools: []string{"WebSearch"},
		MCPServers: []MCPServer{
			{Name: "k8s", Config: map[string]any{"command": "npx"}, Tools: []string{"pods_list", "logs.get"}, Hidden: []string{"pods_delete", "nodes/top"}},
			{Name: "web", Config: map[string]any{"type": "http", "url": "https://x/mcp"}},
			{Name: "jira", Config: map[string]any{"type": "http", "url": "https://j/mcp"}, Tools: []string{"issue_get"}},
		},
	}, &recSink{})
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`--settings (\S+workbench-tools-\S+\.json) --mcp-config`).FindStringSubmatch(res.Text)
	if m == nil {
		t.Fatalf("thiếu file cài đặt tool: %s", res.Text)
	}
	if _, err := os.Stat(m[1]); !os.IsNotExist(err) {
		t.Fatalf("file cài đặt tạm phải bị xóa sau phiên: %v", err)
	}
	// Server dùng mọi tool vẫn được cấp cả server; hai server kia không được cấp cả server.
	if !strings.Contains(res.Text, "--allowedTools mcp__web --disallowedTools WebSearch") || strings.Contains(res.Text, "pods_") || strings.Contains(res.Text, "issue_get") {
		t.Fatalf("dòng lệnh: %s", res.Text)
	}

	allow, deny := mcpToolRules([]MCPServer{
		{Name: "k8s", Tools: []string{"pods_list", "logs.get"}, Hidden: []string{"pods_delete", "nodes/top"}},
		{Name: "web", Hidden: []string{"bo-qua"}},
		{Name: "jira", Tools: []string{}},
	})
	if !slices.Equal(allow, []string{"mcp__k8s__pods_list", "mcp__k8s__logs_get"}) || !slices.Equal(deny, []string{"mcp__k8s__pods_delete", "mcp__k8s__nodes_top"}) {
		t.Fatalf("quy tắc: cấp %v, cấm %v", allow, deny)
	}
	path, remove, err := writeToolSettings(allow, deny)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var got struct {
		Permissions struct{ Allow, Deny []string }
	}
	if err := json.Unmarshal(raw, &got); err != nil || !slices.Equal(got.Permissions.Allow, allow) || !slices.Equal(got.Permissions.Deny, deny) {
		t.Fatalf("file cài đặt: %s", raw)
	}
	remove()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file cài đặt tạm chưa bị xóa")
	}
}

func TestWriteMCPConfig(t *testing.T) {
	path, remove, err := writeMCPConfig([]MCPServer{{Name: "oracle", Config: map[string]any{"command": "npx", "env": map[string]string{"A": "1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	raw, _ := os.ReadFile(path)
	var got struct {
		Servers map[string]struct {
			Command string            `json:"command"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Servers["oracle"].Command != "npx" || got.Servers["oracle"].Env["A"] != "1" {
		t.Fatalf("file cấu hình: %s (%v)", raw, err)
	}
	remove()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file phải bị xóa")
	}
}

// Bước lập plan trên provider chuẩn OpenAI: không có tool ghi, sửa hay chạy lệnh, kể cả khi model cố gọi.
func TestReadOnlyToolbox(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("xin chào\n"), 0o644)
	tools, err := newToolbox(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	tools.readOnly = true
	var names []string
	for _, d := range tools.defs() {
		names = append(names, d.Function.Name)
	}
	if !slices.Equal(names, []string{"list_files", "read_file", "search"}) {
		t.Fatalf("tool của bước lập plan: %v", names)
	}
	ctx := context.Background()
	for name, args := range map[string]string{
		"write_file":  `{"path":"b.txt","content":"x"}`,
		"edit_file":   `{"path":"a.txt","old_text":"xin","new_text":"X"}`,
		"run_command": `{"command":"echo 1"}`,
	} {
		if out := tools.call(ctx, name, args); !strings.Contains(out, "not available while planning") {
			t.Errorf("%s phải bị từ chối: %s", name, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("bước lập plan không được ghi file")
	}
	if out := tools.call(ctx, "read_file", `{"path":"a.txt"}`); !strings.Contains(out, "xin chào") {
		t.Fatalf("đọc file vẫn phải được: %s", out)
	}
}
