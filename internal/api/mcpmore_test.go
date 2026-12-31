package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// toolNames trả về tên các tool mà agent đang thấy qua tools/list.
func (c *mcpClient) toolNames() []string {
	c.e.t.Helper()
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations struct {
				Destructive bool `json:"destructiveHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	json.Unmarshal(c.request("tools/list", nil).Result, &list)
	names := []string{}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		if destructive := tool.Name == "delete_task" || tool.Name == "discard_task" || tool.Name == "delete_template" || tool.Name == "delete_crew"; tool.Annotations.Destructive != destructive {
			c.e.t.Errorf("tool %s: destructiveHint = %v", tool.Name, tool.Annotations.Destructive)
		}
	}
	return names
}

// allowGroups đặt các nhóm tool đang bật, như người dùng tick ở trang Cài đặt.
func (e *env) allowGroups(groups ...string) mcpInfoOut {
	e.t.Helper()
	var info mcpInfoOut
	if code := e.call("PUT", "/api/mcp-groups", map[string]any{"groups": groups}, &info); code != http.StatusOK {
		e.t.Fatalf("đặt nhóm tool: HTTP %d", code)
	}
	return info
}

type mcpInfoOut struct {
	Tools  []string `json:"tools"`
	Groups []struct {
		Key     string   `json:"key"`
		Label   string   `json:"label"`
		Risky   bool     `json:"risky"`
		Enabled bool     `json:"enabled"`
		Tools   []string `json:"tools"`
	} `json:"groups"`
}

func TestMCPGroupsHideAndBlockTools(t *testing.T) {
	e := newEnv(t)
	c := e.mcp(MCPPath, "codex-test")

	// Mặc định: nhóm xem, task, cụm, skill, lịch, project bật; bốn nhóm còn lại tắt.
	names := c.toolNames()
	for _, hidden := range []string{"delete_template", "delete_crew", "delete_task", "accept_task", "discard_task", "approve_plan", "create_provider", "list_mcp_servers", "create_mcp_server", "update_permissions"} {
		if slices.Contains(names, hidden) {
			t.Errorf("tool %s thuộc nhóm tắt sẵn mà vẫn hiện", hidden)
		}
	}
	for _, shown := range []string{"create_template", "update_template", "overview", "get_crew", "get_skill", "get_permissions", "create_task", "create_crew", "update_crew", "create_skill", "update_skill", "create_schedule", "create_project"} {
		if !slices.Contains(names, shown) {
			t.Errorf("thiếu tool %s", shown)
		}
	}
	var info mcpInfoOut
	e.call("GET", "/api/mcp-info", nil, &info)
	if len(info.Groups) != len(store.MCPGroups) || len(info.Tools) != len(names) {
		t.Fatalf("mcp-info: %+v", info)
	}
	total := 0
	for _, g := range info.Groups {
		total += len(g.Tools)
		wantOn := !slices.Contains([]string{"decide", "provider", "mcp", "permission"}, g.Key)
		if g.Enabled != wantOn || g.Risky == wantOn || g.Label == "" || len(g.Tools) == 0 {
			t.Errorf("nhóm %+v", g)
		}
	}
	if total != len(mcpTools) {
		t.Errorf("các nhóm gồm %d tool, có %d tool: có tool chưa thuộc nhóm nào", total, len(mcpTools))
	}

	// Tool của nhóm tắt: gọi thẳng tên cũng bị từ chối, không làm gì.
	var mine store.Task
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc của tôi", "assignee": "me"}, &mine)
	text, failed := c.tool("delete_task", map[string]any{"id": mine.ID}, nil)
	if !failed || !strings.Contains(text, "đang tắt") || !strings.Contains(text, "Duyệt và xóa task") || e.taskCount() != 1 {
		t.Errorf("gọi tool của nhóm tắt: failed=%v %s", failed, text)
	}

	// Chỉ để nhóm xem: mọi tool thay đổi dữ liệu biến mất, kể cả tool task có từ trước.
	info = e.allowGroups("view", "nhom-la")
	names = c.toolNames()
	if len(names) != 16 || slices.Contains(names, "create_task") || !slices.Contains(names, "list_tasks") || !slices.Contains(names, "list_backlog") || len(info.Tools) != 16 {
		t.Errorf("chỉ nhóm xem: %v", names)
	}
	if text, failed = c.tool("create_task", map[string]any{"title": "Không được tạo"}, nil); !failed || !strings.Contains(text, "đang tắt") || e.taskCount() != 1 {
		t.Errorf("create_task khi nhóm task tắt: failed=%v %s", failed, text)
	}
	if _, failed = c.tool("overview", nil, nil); failed {
		t.Error("nhóm xem đang bật mà overview bị từ chối")
	}
	// Agent trong trang Chat (provider chuẩn OpenAI) nhận đúng các tool đó.
	srv := &server{store: e.st, engine: e.eng}
	if tools := srv.chatTools(1); len(tools) != 16 {
		t.Errorf("phiên chat có %d tool, muốn 16", len(tools))
	}

	// Form cài đặt chung không đổi được lựa chọn nhóm, và không tool nào đổi được nó.
	var set store.Settings
	if code := e.call("PUT", "/api/settings", map[string]any{"mcpGroups": "view,task,permission", "maxTurns": 40}, &set); code != http.StatusOK || set.MCPGroups != "view" || set.MaxTurns != 40 {
		t.Errorf("lưu cài đặt chung: HTTP %d %+v", code, set)
	}
	for _, tool := range mcpTools {
		if _, ok := tool.props["mcpGroups"]; ok || strings.Contains(tool.name, "group") {
			t.Errorf("tool %s không được phép đổi nhóm tool", tool.name)
		}
	}

	// Tắt hết: không còn tool nào.
	e.allowGroups()
	if names = c.toolNames(); len(names) != 0 {
		t.Errorf("tắt hết nhóm mà vẫn còn tool: %v", names)
	}
	if _, failed = c.tool("overview", nil, nil); !failed {
		t.Error("tắt hết nhóm mà overview vẫn chạy")
	}
	if tools := srv.chatTools(1); len(tools) != 0 {
		t.Errorf("tắt hết nhóm mà phiên chat vẫn có %d tool", len(tools))
	}

	// Bật hết: đủ mọi tool, và việc bật tắt được ghi nhật ký.
	e.allowGroups(store.MCPGroups...)
	if names = c.toolNames(); len(names) != len(mcpTools) || len(names) != 40 {
		t.Errorf("bật hết nhóm: %d tool, muốn %d", len(names), len(mcpTools))
	}
	activity, _ := e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || activity[0].Kind != "settings.changed" || !strings.Contains(activity[0].Message, "Đang tắt: không có.") {
		t.Errorf("nhật ký: %+v", activity)
	}
}

func TestMCPManageCrewSkillScheduleProject(t *testing.T) {
	e := newEnv(t)
	e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "bi-mat", "models": []string{"m1", "m2"}}, &hub)
	c := e.mcp(MCPPath, "codex-test")
	lastNote := func() string {
		activity, _ := e.st.ListActivity(context.Background(), 1)
		if len(activity) == 0 {
			return ""
		}
		return activity[0].Kind + ": " + activity[0].Message
	}

	// ----- Cụm agent -----
	crew := map[string]any{
		"name": "Dev-UAT", "description": "Code rồi review", "provider": "HUB",
		"agents": []map[string]any{
			{"key": "coder", "role": "Lập trình viên", "goal": "Viết code", "tools": []string{"write", "read"}},
			{"key": "rev", "role": "Người review", "model": "m2", "tools": []string{"read"}},
		},
		"steps": []map[string]any{
			{"agent": "coder", "description": "Làm {yeu_cau}", "expectedOutput": "Tóm tắt"},
			{"agent": "rev", "description": "Review"},
		},
	}
	var got struct {
		Name     string            `json:"name"`
		Assignee string            `json:"assignee"`
		Provider string            `json:"provider"`
		Model    string            `json:"model"`
		Agents   []store.CrewAgent `json:"agents"`
		Steps    []store.CrewStep  `json:"steps"`
		Calls    []string          `json:"calls"`
		Project  string            `json:"project"`
	}
	text, failed := c.tool("create_crew", crew, &got)
	if failed || got.Assignee != "Cụm Dev-UAT" || got.Provider != "hub" || got.Model != "m1" || len(got.Agents) != 2 || len(got.Steps) != 2 ||
		strings.Join(got.Agents[0].Tools, ",") != "read,write" {
		t.Fatalf("create_crew: failed=%v %s", failed, text)
	}
	if note := lastNote(); note != `mcp.create_crew: Agent ngoài (codex-test) tạo cụm agent "Dev-UAT" (2 agent, 2 bước).` {
		t.Errorf("nhật ký tạo cụm: %s", note)
	}
	if text, failed = c.tool("create_crew", crew, nil); !failed || !strings.Contains(text, "Đã có cụm tên") {
		t.Errorf("tạo cụm trùng tên: failed=%v %s", failed, text)
	}
	bad := map[string]any{"name": "Hỏng", "provider": "khong-co", "agents": crew["agents"], "steps": crew["steps"]}
	if text, failed = c.tool("create_crew", bad, nil); !failed || !strings.Contains(text, `Không có provider tên "khong-co"`) {
		t.Errorf("tạo cụm sai provider: failed=%v %s", failed, text)
	}
	bad["provider"], bad["agents"] = "hub", "không phải danh sách"
	if text, failed = c.tool("create_crew", bad, nil); !failed || !strings.Contains(text, "agents phải là một mảng") {
		t.Errorf("tạo cụm sai agents: failed=%v %s", failed, text)
	}

	// Cụm thứ hai gọi sang cụm đầu; agents gửi dưới dạng chuỗi JSON vẫn đọc được.
	second := map[string]any{
		"name": "Điều phối", "provider": "hub", "calls": []string{"Dev-UAT"},
		"agents": `[{"key": "lead", "role": "Trưởng nhóm"}]`,
		"steps":  []map[string]any{{"agent": "lead", "description": "Chia việc"}},
	}
	if text, failed = c.tool("create_crew", second, &got); failed || strings.Join(got.Calls, ",") != "Dev-UAT" || len(got.Agents) != 1 {
		t.Fatalf("tạo cụm gọi cụm khác: failed=%v %s", failed, text)
	}

	// Sửa: chỉ đổi những trường gửi lên; steps gửi lên thì thay cả danh sách.
	text, failed = c.tool("update_crew", map[string]any{
		"name": "Cụm dev-uat", "newName": "Dev-PROD", "model": "m2",
		"steps": []map[string]any{{"agent": "rev", "description": "Chỉ review {yeu_cau}"}},
	}, &got)
	if failed || got.Name != "Dev-PROD" || got.Model != "m2" || len(got.Agents) != 2 || len(got.Steps) != 1 || got.Steps[0].Agent != "rev" {
		t.Fatalf("update_crew: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Dev-PROD", "steps": []map[string]any{{"agent": "ai-do", "description": "x"}}}, nil); !failed || !strings.Contains(text, "chưa chọn agent") {
		t.Errorf("sửa cụm với bước trỏ sai agent: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_crew", map[string]any{"name": "dev-prod"}, &got); failed || got.Name != "Dev-PROD" || len(got.Steps) != 1 {
		t.Errorf("get_crew: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_crew", map[string]any{"name": "Dev-UAT"}, nil); !failed || !strings.Contains(text, "Không có cụm agent") {
		t.Errorf("get_crew tên cũ: failed=%v %s", failed, text)
	}
	// Project chung của cụm: chọn theo tên, sửa trường khác thì giữ nguyên, chuỗi rỗng là bỏ chọn.
	if got.Project != "" {
		t.Errorf("cụm chưa chọn project: %q", got.Project)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Dev-PROD", "project": "khong-co"}, nil); !failed || !strings.Contains(text, `Không có project tên "khong-co"`) {
		t.Errorf("project lạ: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Dev-PROD", "project": "REPO"}, &got); failed || got.Project != "repo" {
		t.Errorf("chọn project cho cụm: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Dev-PROD", "description": "mới"}, &got); failed || got.Project != "repo" {
		t.Errorf("sửa trường khác phải giữ project: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Dev-PROD", "project": ""}, &got); failed || got.Project != "" {
		t.Errorf("bỏ chọn project: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_crew", map[string]any{"name": "Điều phối"}, &got); failed || strings.Join(got.Calls, ",") != "Dev-PROD" {
		t.Errorf("cụm gọi sang phải theo tên mới: failed=%v %s", failed, text)
	}

	// ----- Skill -----
	if text, failed = c.tool("create_skill", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil); failed || !strings.Contains(text, `"saved":true`) {
		t.Fatalf("create_skill: failed=%v %s", failed, text)
	}
	if note := lastNote(); note != `mcp.create_skill: Agent ngoài (codex-test) thêm skill "viet-api".` {
		t.Errorf("nhật ký tạo skill: %s", note)
	}
	if text, failed = c.tool("create_skill", map[string]any{"name": "viet-api", "description": "x", "body": "y"}, nil); !failed || !strings.Contains(text, "Đã có skill cùng tên") {
		t.Errorf("tạo skill trùng tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_skill", map[string]any{"name": "Tên Sai", "description": "x", "body": "y"}, nil); !failed || !strings.Contains(text, "Tên skill chỉ gồm") {
		t.Errorf("tạo skill sai tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_skill", map[string]any{"name": "viet-api", "body": "Bước 1.\nBước 2.\n"}, nil); failed {
		t.Fatalf("update_skill: %s", text)
	}
	var skill struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Body        string `json:"body"`
	}
	if text, failed = c.tool("get_skill", map[string]any{"name": "viet-api"}, &skill); failed || skill.Description != "Cách viết API" || !strings.Contains(skill.Body, "Bước 2.") {
		t.Errorf("get_skill sau khi sửa: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_skill", map[string]any{"name": "viet-api"}, nil); !failed || !strings.Contains(text, "Chưa gửi gì để sửa") {
		t.Errorf("update_skill không gửi gì: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_skill", map[string]any{"name": "khong-co", "body": "x"}, nil); !failed || !strings.Contains(text, `Không có skill "khong-co"`) {
		t.Errorf("update_skill sai tên: failed=%v %s", failed, text)
	}

	// ----- Lịch định kỳ -----
	schedule := map[string]any{
		"name": "Review mỗi sáng", "cron": "5 14 * * 1-5", "project": "REPO", "assignee": "Cụm Dev-PROD",
		"prompt": "Review các thay đổi hôm qua.", "skills": []string{"viet-api"},
	}
	var sched struct {
		Name      string   `json:"name"`
		Enabled   bool     `json:"enabled"`
		Assignee  string   `json:"assignee"`
		Project   string   `json:"project"`
		Skills    []string `json:"skills"`
		NextRunAt string   `json:"nextRunAt"`
	}
	if text, failed = c.tool("create_schedule", schedule, &sched); failed || !sched.Enabled || sched.Assignee != "Cụm Dev-PROD" || sched.Project != "repo" ||
		strings.Join(sched.Skills, ",") != "viet-api" || sched.NextRunAt == "" {
		t.Fatalf("create_schedule: failed=%v %s", failed, text)
	}
	if note := lastNote(); note != `mcp.create_schedule: Agent ngoài (codex-test) tạo lịch "Review mỗi sáng" (5 14 * * 1-5).` {
		t.Errorf("nhật ký tạo lịch: %s", note)
	}
	for field, want := range map[string]string{"cron": "cron không hợp lệ", "assignee": "Lịch phải giao cho", "project": "Không có project", "skills": "Không có skill"} {
		wrong := map[string]any{}
		for k, v := range schedule {
			wrong[k] = v
		}
		wrong[field] = map[string]any{"cron": "mỗi sáng", "assignee": "Tôi", "project": "khong-co", "skills": []string{"khong-co"}}[field]
		if text, failed = c.tool("create_schedule", wrong, nil); !failed || !strings.Contains(text, want) {
			t.Errorf("lịch sai %s: failed=%v %s", field, failed, text)
		}
	}
	off := map[string]any{"name": "Chưa bật", "cron": "@daily", "project": "repo", "assignee": "hub · m2", "prompt": "x", "enabled": false}
	if text, failed = c.tool("create_schedule", off, &sched); failed || sched.Enabled || sched.Assignee != "hub · m2" || sched.NextRunAt != "" {
		t.Errorf("lịch chưa bật: failed=%v %s", failed, text)
	}
	if schedules, _ := e.st.ListSchedules(context.Background()); len(schedules) != 2 {
		t.Errorf("có %d lịch, muốn 2", len(schedules))
	}

	// ----- Project -----
	repo2 := testutil.NewRepo(t)
	var project struct {
		Name     string `json:"name"`
		RepoPath string `json:"repoPath"`
	}
	if text, failed = c.tool("create_project", map[string]any{"repoPath": repo2, "name": "Kho thứ hai"}, &project); failed || project.Name != "Kho thứ hai" || project.RepoPath == "" {
		t.Fatalf("create_project: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_project", map[string]any{"repoPath": repo2, "name": "Tên khác"}, nil); !failed || !strings.Contains(text, "đã là project") {
		t.Errorf("thêm lại cùng thư mục: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_project", map[string]any{"repoPath": testutil.NewRepo(t), "name": "kho THỨ hai"}, nil); !failed || !strings.Contains(text, "Đã có project tên") {
		t.Errorf("thêm project trùng tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_project", map[string]any{"repoPath": filepath.Join(t.TempDir(), "khong-co")}, nil); !failed || !strings.Contains(text, "Đường dẫn không dùng được") {
		t.Errorf("thêm project sai đường dẫn: failed=%v %s", failed, text)
	}
	if projects, _ := e.st.ListProjects(context.Background()); len(projects) != 2 {
		t.Errorf("có %d project, muốn 2", len(projects))
	}
}

func TestMCPRiskyGroups(t *testing.T) {
	e := newEnv(t)
	projectID, claudeID, _ := e.seed()
	e.allowGroups(store.MCPGroups...)
	c := e.mcp(MCPPath, "codex-test")
	ctx := context.Background()

	// ----- Provider: không bao giờ nhận API key -----
	text, failed := c.tool("create_provider", map[string]any{
		"name": "Hub nội bộ", "baseUrl": "https://hub.noi-bo/v1/", "models": "m1, m2", "priceIn": 0.5, "contextLimit": 32000, "apiKey": "sk-khong-duoc-luu",
	}, nil)
	if failed || !strings.Contains(text, `"hasKey":false`) || !strings.Contains(text, `"baseUrl":"https://hub.noi-bo/v1"`) || strings.Contains(text, "sk-khong-duoc-luu") {
		t.Fatalf("create_provider: failed=%v %s", failed, text)
	}
	providers, _ := e.st.ListProviders(ctx)
	made := providers[slices.IndexFunc(providers, func(p store.Provider) bool { return p.Name == "Hub nội bộ" })]
	if made.APIKey != "" || made.Kind != store.KindOpenAI || strings.Join(made.Models, ",") != "m1,m2" || made.PriceIn != 0.5 || made.ContextLimit != 32000 {
		t.Errorf("provider vừa tạo: %+v", made)
	}
	if text, failed = c.tool("create_provider", map[string]any{"name": "hub NỘI bộ", "baseUrl": "https://x/v1", "models": []string{"m"}}, nil); !failed || !strings.Contains(text, "Đã có provider tên") {
		t.Errorf("provider trùng tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_provider", map[string]any{"name": "Sai", "baseUrl": "hub", "models": []string{"m"}}, nil); !failed || !strings.Contains(text, "Base URL phải có dạng") {
		t.Errorf("provider sai địa chỉ: failed=%v %s", failed, text)
	}

	// ----- MCP server cho agent: không nhận và không trả giá trị biến -----
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "jira", "kind": "http", "url": "https://jira/mcp", "vars": map[string]string{"Authorization": "Bearer bi-mat"}}, nil)
	text, failed = c.tool("create_mcp_server", map[string]any{
		"name": "files", "command": "npx", "args": []string{"-y", "@x/mcp-files"}, "vars": map[string]string{"TOKEN": "bi-mat-2"},
	}, nil)
	if failed || !strings.Contains(text, `"kind":"stdio"`) || !strings.Contains(text, `"args":["-y","@x/mcp-files"]`) || strings.Contains(text, "bi-mat-2") {
		t.Fatalf("create_mcp_server: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_mcp_server", map[string]any{"name": "wiki", "url": "https://wiki/mcp"}, nil); failed || !strings.Contains(text, `"kind":"http"`) {
		t.Errorf("create_mcp_server với url: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_mcp_server", map[string]any{"name": "files", "command": "npx"}, nil); !failed || !strings.Contains(text, "đã được dùng") {
		t.Errorf("MCP server trùng tên: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("create_mcp_server", map[string]any{"name": "workbench", "command": "x"}, nil); !failed || !strings.Contains(text, "dành cho workbench") {
		t.Errorf("MCP server lấy tên của workbench: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("list_mcp_servers", nil, nil); failed || !strings.Contains(text, `"variables":["Authorization"]`) || strings.Contains(text, "bi-mat") ||
		!strings.Contains(text, `"name":"files"`) || !strings.Contains(text, `"name":"wiki"`) {
		t.Errorf("list_mcp_servers: failed=%v %s", failed, text)
	}
	servers, _ := e.st.ListMCPServers(ctx)
	for _, m := range servers {
		if m.Name == "files" && len(m.Vars) != 0 {
			t.Errorf("MCP server tạo qua tool không được có biến: %+v", m.Vars)
		}
	}

	// ----- Quyền của agent -----
	var perm struct {
		All     bool     `json:"claudeAllTools"`
		Chrome  bool     `json:"claudeChrome"`
		Shell   bool     `json:"allowCommands"`
		Extra   []string `json:"claudeExtraTools"`
		Denied  []string `json:"claudeDeniedTools"`
		Illegal string   `json:"mcpGroups"`
	}
	if text, failed = c.tool("get_permissions", nil, &perm); failed || !perm.All || perm.Chrome || perm.Shell || len(perm.Extra) != 0 || perm.Illegal != "" {
		t.Fatalf("get_permissions: failed=%v %s", failed, text)
	}
	text, failed = c.tool("update_permissions", map[string]any{
		"claudeAllTools": false, "allowCommands": true, "claudeExtraTools": []string{"Bash(git log, git diff)", "WebSearch"}, "claudeDeniedTools": "Bash(rm *)",
	}, &perm)
	if failed || perm.All || !perm.Shell || perm.Chrome || len(perm.Extra) != 2 || perm.Extra[0] != "Bash(git log, git diff)" || strings.Join(perm.Denied, "|") != "Bash(rm *)" {
		t.Fatalf("update_permissions: failed=%v %s", failed, text)
	}
	set, _ := e.st.GetSettings(ctx)
	if set.ClaudeAllTools || !set.AllowCommands || set.ClaudeExtraTools != "Bash(git log, git diff), WebSearch" || set.MaxTurns != 50 ||
		set.MCPGroups != store.JoinMCPGroups(store.MCPGroups) {
		t.Errorf("cài đặt sau khi đổi quyền: %+v", set)
	}
	activity, _ := e.st.ListActivity(ctx, 1)
	if len(activity) != 1 || activity[0].Kind != "settings.changed" || !strings.HasPrefix(activity[0].Message, "Agent ngoài (codex-test) đổi quyền của agent: ") {
		t.Errorf("nhật ký đổi quyền: %+v", activity)
	}
	if text, failed = c.tool("update_permissions", map[string]any{"claudeExtraTools": []string{}}, &perm); failed || len(perm.Extra) != 0 || len(perm.Denied) != 1 {
		t.Errorf("bỏ hết tool cấp thêm: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_permissions", map[string]any{"claudeChrome": "có"}, nil); !failed || !strings.Contains(text, "true hoặc false") {
		t.Errorf("quyền sai kiểu: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_permissions", map[string]any{"mcpGroups": "view"}, nil); !failed || !strings.Contains(text, "Chưa gửi quyền nào") {
		t.Errorf("update_permissions không được đổi nhóm tool: failed=%v %s", failed, text)
	}

	// ----- Duyệt plan, nhận kết quả -----
	var planned detail
	e.call("POST", "/api/tasks", map[string]any{
		"title": "Có plan", "prompt": "tạo out.txt", "projectId": projectID, "providerId": claudeID, "planFirst": true, "run": true,
	}, &planned.Task)
	e.waitStatus(planned.Task.ID, store.StatusWaiting)
	if text, failed = c.tool("accept_task", map[string]any{"id": planned.Task.ID}, nil); !failed || !strings.Contains(text, "đang chờ duyệt") {
		t.Errorf("nhận kết quả khi chưa tới lúc: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("approve_plan", map[string]any{"id": planned.Task.ID}, nil); failed {
		t.Fatalf("approve_plan: %s", text)
	}
	e.waitStatus(planned.Task.ID, store.StatusReview)
	var out mcpTaskOut
	if text, failed = c.tool("accept_task", map[string]any{"id": planned.Task.ID}, &out); failed || out.Task.Status != store.StatusDone {
		t.Fatalf("accept_task: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("approve_plan", map[string]any{"id": planned.Task.ID}, nil); !failed || !strings.Contains(text, "không có plan") {
		t.Errorf("duyệt plan của task đã xong: failed=%v %s", failed, text)
	}
	activity, _ = e.st.ListActivity(ctx, 30)
	seen := map[string]bool{}
	for _, it := range activity {
		seen[it.Kind+": "+it.Message] = true
	}
	for _, want := range []string{
		"mcp.approve_plan: Agent ngoài (codex-test) duyệt plan của task #" + itoa(planned.Task.ID) + ".",
		"mcp.accept_task: Agent ngoài (codex-test) nhận kết quả task #" + itoa(planned.Task.ID) + ".",
	} {
		if !seen[want] {
			t.Errorf("nhật ký thiếu dòng %q", want)
		}
	}

	// ----- Bỏ task, xóa task -----
	var agentTask, mine store.Task
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc bỏ", "prompt": "x", "projectId": projectID, "providerId": claudeID}, &agentTask)
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc xóa", "assignee": "me"}, &mine)
	if text, failed = c.tool("discard_task", map[string]any{"id": mine.ID}, nil); !failed {
		t.Errorf("bỏ task của người phải báo lỗi: %s", text)
	}
	if text, failed = c.tool("discard_task", map[string]any{"id": agentTask.ID}, &out); failed || out.Task.Status != store.StatusDiscarded {
		t.Errorf("discard_task: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("delete_task", map[string]any{"id": planned.Task.ID}, nil); !failed || !strings.Contains(text, "đã có lần chạy") {
		t.Errorf("xóa task đã chạy: failed=%v %s", failed, text)
	}
	before := e.taskCount()
	if text, failed = c.tool("delete_task", map[string]any{"id": mine.ID}, nil); failed || !strings.Contains(text, `"title":"Việc xóa"`) || e.taskCount() != before-1 {
		t.Errorf("delete_task: failed=%v %s", failed, text)
	}
	activity, _ = e.st.ListActivity(ctx, 1)
	if len(activity) != 1 || activity[0].Message != `Agent ngoài (codex-test) xóa task #`+itoa(mine.ID)+` "Việc xóa".` {
		t.Errorf("nhật ký xóa task: %+v", activity)
	}
	if text, failed = c.tool("delete_task", map[string]any{"id": 9999}, nil); !failed || !strings.Contains(text, "Không tìm thấy") {
		t.Errorf("xóa task không có: failed=%v %s", failed, text)
	}
}

// Agent trong trang Chat theo đúng cài đặt nhóm tool: tắt hết thì phiên không được nối vào MCP server của workbench,
// tắt nhóm task thì lời dặn không còn bảo agent dùng create_task.
func TestChatFollowsMCPGroups(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindCrew: fakeRunner{}})
	_, claudeID, _ := e.seed()
	var chat store.Chat
	e.call("POST", "/api/chats", map[string]any{"providerId": claudeID}, &chat)
	send := func() runner.Request {
		t.Helper()
		if code := e.call("POST", "/api/chats/"+itoa(chat.ID)+"/messages", map[string]any{"text": "xin chào"}, nil); code != http.StatusCreated {
			t.Fatalf("gửi tin nhắn: HTTP %d", code)
		}
		e.waitChat(chat.ID)
		return agent.last()
	}

	e.allowGroups("view")
	req := send()
	if len(req.MCPServers) != 1 || !strings.Contains(req.System, "tool của Workbench") || strings.Contains(req.System, "create_task") ||
		!strings.Contains(req.System, "Không hỏi và không nhận API key") {
		t.Errorf("chỉ nhóm xem: MCP %v\n%s", req.MCPServers, req.System)
	}

	e.allowGroups()
	if req = send(); len(req.MCPServers) != 0 || len(req.Extra) != 0 || strings.Contains(req.System, "tool của Workbench") {
		t.Errorf("tắt hết nhóm: MCP %v, %d tool\n%s", req.MCPServers, len(req.Extra), req.System)
	}

	e.allowGroups("view", "task")
	if req = send(); len(req.MCPServers) != 1 || !strings.Contains(req.System, "create_task") {
		t.Errorf("bật lại nhóm task: MCP %v\n%s", req.MCPServers, req.System)
	}
}

// Mức effort của cụm và của từng agent qua cổng MCP: chọn trong các mức của provider, không gửi thì giữ mức đang có, chuỗi
// rỗng là về mức mặc định. Xóa cụm: nằm ở nhóm tắt sẵn, và từ chối khi cụm còn được task, lịch hoặc mẫu task dùng.
func TestMCPCrewEffortAndDelete(t *testing.T) {
	e := newEnv(t)
	_, claudeID, _ := e.seed()
	if code := e.call("PUT", "/api/providers/"+itoa(claudeID), map[string]any{"name": "Claude Code (CLI)", "models": []string{"sonnet", "haiku"}, "efforts": []string{"medium", "high", "low"}}, nil); code != http.StatusOK {
		t.Fatalf("khai mức effort cho provider: HTTP %d", code)
	}
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, nil)
	c := e.mcp(MCPPath, "codex-test")
	type crewOut struct {
		Name    string            `json:"name"`
		Effort  string            `json:"effort"`
		Efforts []string          `json:"efforts"`
		Agents  []store.CrewAgent `json:"agents"`
		Calls   []string          `json:"calls"`
	}
	var got crewOut
	// fresh xóa trắng got rồi đưa nó cho lần đọc kế tiếp: trường để trống không có trong JSON, nên đọc đè lên bản cũ sẽ
	// giữ lại giá trị của lần trước.
	fresh := func() *crewOut {
		got = crewOut{}
		return &got
	}
	efforts := func() string { return got.Effort + "|" + got.Agents[0].Effort + "|" + got.Agents[1].Effort }
	steps := []map[string]any{{"agent": "a", "description": "Làm {yeu_cau}"}, {"agent": "b", "description": "Soát"}}

	// ----- Mức effort -----
	// Tạo cụm không nói mức: cụm lấy mức đứng đầu của provider; agent nói mức thì được mức đó, không nói thì theo cụm.
	text, failed := c.tool("create_crew", map[string]any{
		"name": "Soát", "provider": "Claude Code (CLI)", "steps": steps,
		"agents": []map[string]any{{"key": "a", "role": "Người làm"}, {"key": "b", "role": "Người soát", "effort": " LOW "}},
	}, fresh())
	if failed || efforts() != "medium||low" || strings.Join(got.Efforts, ",") != "medium,high,low" {
		t.Fatalf("create_crew có effort: failed=%v %s", failed, text)
	}
	// Đổi mức của cụm: mức riêng của agent giữ nguyên.
	if text, failed = c.tool("update_crew", map[string]any{"name": "Soát", "effort": "high"}, fresh()); failed || efforts() != "high||low" {
		t.Fatalf("đổi mức của cụm: failed=%v %s", failed, text)
	}
	// Gửi lại danh sách agent: agent không nói mức thì giữ mức đang có, agent nói mức thì đổi.
	if text, failed = c.tool("update_crew", map[string]any{"name": "Soát", "agents": []map[string]any{
		{"key": "a", "role": "Người làm", "effort": "low"}, {"key": "b", "role": "Người soát kỹ"},
	}}, fresh()); failed || efforts() != "high|low|low" || got.Agents[1].Role != "Người soát kỹ" {
		t.Fatalf("gửi lại agent: failed=%v %s", failed, text)
	}
	// Chuỗi rỗng: agent về theo mức của cụm, cụm về mức mặc định của provider.
	if text, failed = c.tool("update_crew", map[string]any{"name": "Soát", "effort": "", "agents": []map[string]any{
		{"key": "a", "role": "Người làm", "effort": ""}, {"key": "b", "role": "Người soát kỹ"},
	}}, fresh()); failed || efforts() != "medium||low" {
		t.Fatalf("bỏ mức: failed=%v %s", failed, text)
	}
	// Mức không có ở provider bị từ chối, kèm các mức đúng; cụm giữ nguyên.
	if text, failed = c.tool("update_crew", map[string]any{"name": "Soát", "effort": "turbo"}, nil); !failed || !strings.Contains(text, "của cụm") || !strings.Contains(text, "medium, high, low") {
		t.Errorf("mức lạ của cụm: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("update_crew", map[string]any{"name": "Soát", "agents": []map[string]any{
		{"key": "a", "role": "Người làm", "effort": "turbo"}, {"key": "b", "role": "Người soát kỹ"},
	}}, nil); !failed || !strings.Contains(text, `của agent "a"`) || !strings.Contains(text, "medium, high, low") {
		t.Errorf("mức lạ của agent: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("get_crew", map[string]any{"name": "Soát"}, fresh()); failed || efforts() != "medium||low" {
		t.Errorf("sau khi bị từ chối cụm phải giữ nguyên: failed=%v %s", failed, text)
	}
	// Provider chuẩn OpenAI không có mức effort: gửi mức thì báo, không gửi thì tạo được và danh sách mức rỗng.
	other := map[string]any{"name": "Điều phối", "provider": "hub", "effort": "high", "calls": []string{"Soát"},
		"agents": []map[string]any{{"key": "lead", "role": "Trưởng nhóm"}}, "steps": []map[string]any{{"agent": "lead", "description": "Chia việc"}}}
	if text, failed = c.tool("create_crew", other, nil); !failed || !strings.Contains(text, "không có mức effort nào để chọn") {
		t.Errorf("effort cho provider chuẩn OpenAI: failed=%v %s", failed, text)
	}
	delete(other, "effort")
	if text, failed = c.tool("create_crew", other, fresh()); failed || got.Effort != "" || got.Efforts == nil || len(got.Efforts) != 0 || strings.Join(got.Calls, ",") != "Soát" {
		t.Fatalf("cụm chạy bằng provider chuẩn OpenAI: failed=%v %s", failed, text)
	}

	// ----- Xóa cụm -----
	crewCount := func() int {
		crews, _ := e.st.ListCrews(context.Background())
		return len(crews)
	}
	// Nhóm Duyệt và xóa task tắt sẵn: tool không hiện, gọi thẳng tên cũng bị từ chối.
	if slices.Contains(c.toolNames(), "delete_crew") {
		t.Error("delete_crew hiện ra dù nhóm Duyệt và xóa task đang tắt")
	}
	if text, failed = c.tool("delete_crew", map[string]any{"name": "Soát"}, nil); !failed || !strings.Contains(text, "đang tắt") || crewCount() != 2 {
		t.Fatalf("delete_crew khi nhóm tắt: failed=%v %s", failed, text)
	}
	e.allowGroups(store.MCPGroups...)

	// Cụm còn task, lịch và mẫu task giao cho nó: không xóa, lời báo nêu đủ cả ba.
	var made struct {
		Task struct {
			ID int64 `json:"id"`
		} `json:"task"`
	}
	if text, failed = c.tool("create_task", map[string]any{"title": "Việc của cụm", "prompt": "Làm.", "assignee": "Cụm Soát", "project": "repo"}, &made); failed || made.Task.ID == 0 {
		t.Fatalf("tạo task cho cụm: failed=%v %s", failed, text)
	}
	task := made.Task
	if text, failed = c.tool("create_schedule", map[string]any{"name": "Soát mỗi sáng", "cron": "@daily", "project": "repo", "assignee": "Cụm Soát", "prompt": "Soát.", "enabled": false}, nil); failed {
		t.Fatalf("tạo lịch cho cụm: %s", text)
	}
	if text, failed = c.tool("create_template", map[string]any{"title": "Soát PR", "assignee": "Cụm Soát", "project": "repo"}, nil); failed {
		t.Fatalf("tạo mẫu cho cụm: %s", text)
	}
	text, failed = c.tool("delete_crew", map[string]any{"name": "Cụm soát"}, nil)
	if !failed || crewCount() != 2 || !strings.Contains(text, fmt.Sprintf("1 task (#%d)", task.ID)) || !strings.Contains(text, `lịch định kỳ "Soát mỗi sáng"`) || !strings.Contains(text, `mẫu task "Soát PR"`) {
		t.Fatalf("xóa cụm đang được dùng: failed=%v %s", failed, text)
	}

	// Gỡ hết rồi xóa được: cụm gọi sang nó mất đường giao đó, và việc xóa có trong nhật ký.
	if text, failed = c.tool("delete_task", map[string]any{"id": task.ID}, nil); failed {
		t.Fatalf("xóa task của cụm: %s", text)
	}
	if text, failed = c.tool("update_template", map[string]any{"template": "Soát PR", "assignee": "Tôi"}, nil); failed {
		t.Fatalf("đổi người nhận của mẫu: %s", text)
	}
	schedules, _ := e.st.ListSchedules(context.Background())
	if len(schedules) != 1 {
		t.Fatalf("có %d lịch, muốn 1", len(schedules))
	}
	if code := e.call("DELETE", "/api/schedules/"+itoa(schedules[0].ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa lịch: HTTP %d", code)
	}
	var gone struct {
		Deleted string   `json:"deleted"`
		Callers []string `json:"noLongerCalledBy"`
	}
	if text, failed = c.tool("delete_crew", map[string]any{"name": "Soát"}, &gone); failed || gone.Deleted != "Soát" || strings.Join(gone.Callers, ",") != "Điều phối" || crewCount() != 1 {
		t.Fatalf("delete_crew: failed=%v %s", failed, text)
	}
	activity, _ := e.st.ListActivity(context.Background(), 1)
	if len(activity) != 1 || activity[0].Kind+": "+activity[0].Message != `mcp.delete_crew: Agent ngoài (codex-test) xóa cụm agent "Soát".` {
		t.Errorf("nhật ký xóa cụm: %+v", activity)
	}
	if text, failed = c.tool("get_crew", map[string]any{"name": "Điều phối"}, fresh()); failed || len(got.Calls) != 0 {
		t.Errorf("cụm gọi sang cụm đã xóa: failed=%v %s", failed, text)
	}
	if text, failed = c.tool("delete_crew", map[string]any{"name": "Soát"}, nil); !failed || !strings.Contains(text, "Không có cụm agent") {
		t.Errorf("xóa cụm không có: failed=%v %s", failed, text)
	}
}
