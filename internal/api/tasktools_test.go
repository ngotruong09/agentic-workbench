package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"workbench/internal/store"
)

// Trang task đổi MCP server, skill, model và effort bằng cách gửi riêng từng trường: task đã chạy vẫn đổi được, các trường
// khác giữ nguyên; task đang trong hàng chờ thì không.
func TestChangeTaskToolsOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var a, b store.MCPServer
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "a", "kind": "stdio", "command": "npx"}, &a)
	e.call("POST", "/api/mcp-servers", map[string]any{"name": "b", "kind": "http", "url": "https://b/mcp"}, &b)
	if code := e.call("POST", "/api/skills", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil); code != http.StatusCreated {
		t.Fatalf("tạo skill: HTTP %d", code)
	}
	base := map[string]any{"title": "Việc", "prompt": "Làm", "projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku"}
	create := func(extra map[string]any) taskView {
		t.Helper()
		body := map[string]any{}
		for _, m := range []map[string]any{base, extra} {
			for k, v := range m {
				body[k] = v
			}
		}
		var out taskView
		if code := e.call("POST", "/api/tasks", body, &out); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", extra, code)
		}
		return out
	}
	task := create(map[string]any{"mcpIds": []int64{a.ID}, "status": "doing"})
	before := e.waitStatus(task.ID, store.StatusReview).Task
	path := "/api/tasks/" + itoa(task.ID)
	patch := func(body map[string]any) detail {
		t.Helper()
		var d detail
		if code := e.call("PATCH", path, body, &d); code != http.StatusOK {
			t.Fatalf("đổi %v: HTTP %d", body, code)
		}
		if d.Task.Status != store.StatusReview || d.Task.Prompt != before.Prompt || d.Task.Model != before.Model || d.Task.Effort != before.Effort {
			t.Fatalf("đổi %v không được động tới phần khác của task: %+v", body, d.Task.Task)
		}
		return d
	}
	if got := patch(map[string]any{"mcpIds": []int64{a.ID, b.ID}}).Task; !slices.Equal(got.MCPIDs, []int64{a.ID, b.ID}) {
		t.Fatalf("thêm MCP server: %v", got.MCPIDs)
	}
	if got := patch(map[string]any{"mcpTools": map[string]any{itoa(b.ID): []string{"tra_cuu"}}}).Task; !slices.Equal(got.MCPTools[b.ID], []string{"tra_cuu"}) || len(got.MCPIDs) != 2 {
		t.Fatalf("chọn riêng tool: %v / %v", got.MCPIDs, got.MCPTools)
	}
	// Bỏ tick một server: phần chọn tool của nó đi theo.
	if got := patch(map[string]any{"mcpIds": []int64{a.ID}}).Task; !slices.Equal(got.MCPIDs, []int64{a.ID}) || len(got.MCPTools) != 0 {
		t.Fatalf("bỏ MCP server: %v / %v", got.MCPIDs, got.MCPTools)
	}
	if got := patch(map[string]any{"skills": []string{"viet-api"}, "skillsRequired": true}).Task; !slices.Equal(got.Skills, []string{"viet-api"}) || !got.SkillsMust {
		t.Fatalf("thêm skill: %v bắt buộc %t", got.Skills, got.SkillsMust)
	}
	if got := patch(map[string]any{"skills": []string{}}).Task; len(got.Skills) != 0 || got.SkillsMust || !slices.Equal(got.MCPIDs, []int64{a.ID}) {
		t.Fatalf("bỏ skill: %v bắt buộc %t, MCP %v", got.Skills, got.SkillsMust, got.MCPIDs)
	}

	// Model và effort: đổi được sang model khác của cùng agent; nội dung giao việc thì vẫn khóa.
	var d detail
	if code := e.call("PATCH", path, map[string]any{"model": "sonnet", "effort": "low"}, &d); code != http.StatusOK || d.Task.Model != "sonnet" || d.Task.Effort != "low" ||
		d.Task.Status != store.StatusReview || d.Task.Prompt != before.Prompt || !slices.Equal(d.Task.MCPIDs, []int64{a.ID}) {
		t.Fatalf("đổi model và effort của task đã chạy: HTTP %d, %+v", code, d.Task.Task)
	}
	var locked struct{ Error string }
	if code := e.call("PATCH", path, map[string]any{"prompt": "đề bài khác"}, &locked); code != http.StatusConflict || !strings.Contains(locked.Error, "Agent đã bắt đầu làm task này") {
		t.Fatalf("đổi nội dung của task đã chạy: HTTP %d %q", code, locked.Error)
	}

	// Task đang trong hàng chờ: agent sắp chạy bằng lựa chọn đang có nên không đổi được.
	first := create(map[string]any{"title": "Việc trước"})
	queued := create(map[string]any{"title": "Việc sau", "dependsOn": []int64{first.ID}, "run": true})
	var bad struct{ Error string }
	if code := e.call("PATCH", "/api/tasks/"+itoa(queued.ID), map[string]any{"mcpIds": []int64{a.ID}}, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "hàng chờ") {
		t.Fatalf("đổi MCP server của task đang chờ lượt: HTTP %d %q", code, bad.Error)
	}
	if code := e.call("PATCH", "/api/tasks/"+itoa(queued.ID), map[string]any{"model": "sonnet"}, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "hàng chờ") {
		t.Fatalf("đổi model của task đang chờ lượt: HTTP %d %q", code, bad.Error)
	}
}
