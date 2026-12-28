package api

import (
	"net/http"
	"strings"
	"testing"

	"workbench/internal/store"
	"workbench/internal/testutil"
)

// Lúc tạo task từ một mẫu hoặc một chuỗi, bạn chọn lại được project, người nhận và ưu tiên. Với một mẫu, thứ chọn lại
// thay cho giá trị của mẫu. Với một chuỗi, lựa chọn chung chỉ điền vào bước còn trống, còn lựa chọn riêng của bước
// thì đè lên mẫu.
func TestTemplateAndChainChoices(t *testing.T) {
	e := newEnv(t)
	p1, providerID, _ := e.seed()
	var second store.Project
	if c := e.call("POST", "/api/projects", map[string]any{"name": "khác", "repoPath": testutil.NewRepo(t)}, &second); c != http.StatusCreated {
		t.Fatalf("tạo project thứ hai: HTTP %d", c)
	}
	p2 := second.ID
	tpl := func(body map[string]any) int64 {
		t.Helper()
		var v templateView
		if code := e.call("POST", "/api/task-templates", body, &v); code != http.StatusCreated {
			t.Fatalf("tạo mẫu %v: HTTP %d", body["title"], code)
		}
		return v.ID
	}
	code := tpl(map[string]any{"title": "Viết code", "projectId": p1, "providerId": providerID, "model": "haiku"})
	note := tpl(map[string]any{"title": "Ghi chú"}) // chưa gán ai, chưa có project
	check := tpl(map[string]any{"title": "Tự kiểm tra", "assignee": "me"})
	id := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	var bad struct{ Error string }
	var task taskView

	// Một mẫu: thứ gửi kèm thay cho giá trị của mẫu, thứ không gửi thì theo mẫu.
	path := "/api/task-templates/" + itoa(code) + "/tasks"
	if c := e.call("POST", path, map[string]any{"projectId": p2, "priority": "high"}, &task); c != http.StatusCreated ||
		id(task.ProjectID) != p2 || task.Priority != "high" || task.Assignee != store.AssigneeAgent || task.Model != "haiku" || task.Status != store.StatusTodo {
		t.Fatalf("đổi project và ưu tiên: HTTP %d %+v", c, task.Task)
	}
	if c := e.call("POST", path, map[string]any{"assignee": "me"}, &task); c != http.StatusCreated || task.Assignee != store.AssigneeMe || task.ProviderID != nil || id(task.ProjectID) != p1 {
		t.Fatalf("đổi người nhận sang tôi: HTTP %d %+v", c, task.Task)
	}
	// Chọn lại mà thành ra thiếu thứ bắt buộc: lỗi nói về lựa chọn, không bảo sửa mẫu, và không tạo task.
	before := e.taskCount()
	notePath := "/api/task-templates/" + itoa(note) + "/tasks"
	if c := e.call("POST", notePath, map[string]any{"providerId": providerID}, &bad); c != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Chưa tạo được task từ mẫu") || !strings.Contains(bad.Error, "project") || strings.Contains(bad.Error, "sửa mẫu") || e.taskCount() != before {
		t.Fatalf("giao cho agent mà thiếu project: HTTP %d %q", c, bad.Error)
	}
	// Có provider mà không nói người nhận thì hiểu là giao cho agent; model lấy cái đầu của provider; run là chạy luôn.
	if c := e.call("POST", notePath, map[string]any{"providerId": providerID, "projectId": p1, "run": true}, &task); c != http.StatusCreated ||
		task.Assignee != store.AssigneeAgent || task.Model == "" || task.Status == store.StatusTodo {
		t.Fatalf("tạo và chạy với người nhận chọn lại: HTTP %d %+v", c, task.Task)
	}
	// Mẫu không đổi theo.
	var tpls struct{ Templates []templateView }
	e.call("GET", "/api/task-templates", nil, &tpls)
	for _, v := range tpls.Templates {
		if v.ID == code && (v.ProjectID != p1 || v.Priority != store.PriorityNormal || v.Assignee != store.AssigneeAgent) {
			t.Errorf("mẫu bị đổi theo lựa chọn lúc tạo task: %+v", v.TaskTemplate)
		}
		if v.ID == note && (v.ProjectID != 0 || v.Assignee != store.AssigneeNone) {
			t.Errorf("mẫu trống bị điền theo lựa chọn lúc tạo task: %+v", v.TaskTemplate)
		}
	}

	// Lưu chuỗi: lựa chọn phải trỏ tới thứ có thật, và mỗi bước đúng một lựa chọn riêng.
	steps := []int64{code, note, check}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Sai project", "steps": steps, "choice": map[string]any{"projectId": 999}}, &bad); c != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "cả chuỗi") {
		t.Fatalf("lựa chọn chung trỏ tới project không có: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Lệch", "steps": steps, "stepChoices": []map[string]any{{}}}, &bad); c != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "stepChoices") {
		t.Fatalf("số lựa chọn riêng không khớp số bước: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Sai ưu tiên", "steps": steps, "stepChoices": []map[string]any{{}, {"priority": "urgent"}, {}}}, &bad); c != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "bước 2") {
		t.Fatalf("ưu tiên riêng không hợp lệ: HTTP %d %q", c, bad.Error)
	}

	// Chuỗi có lựa chọn chung (project khác, agent, ưu tiên thấp) và bước 3 chọn riêng (project gốc, ưu tiên cao).
	var chain chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{
		"name": "Làm rồi kiểm", "steps": steps,
		"choice":      map[string]any{"projectId": p2, "assignee": "agent", "providerId": providerID, "crewId": 7, "model": "haiku", "priority": "low"},
		"stepChoices": []map[string]any{{}, {}, {"projectId": p1, "priority": "high"}},
	}, &chain); c != http.StatusCreated || chain.Problem != "" || chain.Choice.ProjectID != p2 || chain.Choice.CrewID != 0 || len(chain.StepChoices) != 3 || chain.StepChoices[2].Priority != "high" {
		t.Fatalf("tạo chuỗi có lựa chọn: HTTP %d %+v", c, chain)
	}
	type want struct {
		project            int64
		assignee, priority string
	}
	expect := func(label string, tasks []taskView, wants []want) {
		t.Helper()
		if len(tasks) != len(wants) {
			t.Fatalf("%s: %d task, muốn %d", label, len(tasks), len(wants))
		}
		for i, w := range wants {
			if got := tasks[i]; id(got.ProjectID) != w.project || got.Assignee != w.assignee || got.Priority != w.priority {
				t.Errorf("%s, bước %d: project %d, người nhận %q, ưu tiên %q; muốn %d, %q, %q", label, i+1, id(got.ProjectID), got.Assignee, got.Priority, w.project, w.assignee, w.priority)
			}
		}
	}
	var made struct{ Tasks []taskView }
	chainPath := "/api/task-chains/" + itoa(chain.ID) + "/tasks"
	if c := e.call("POST", chainPath, map[string]any{}, &made); c != http.StatusCreated {
		t.Fatalf("tạo task từ chuỗi: HTTP %d", c)
	}
	expect("theo lựa chọn đã lưu", made.Tasks, []want{
		{p1, store.AssigneeAgent, "low"}, // mẫu đã có project và người nhận: giữ; ưu tiên chung áp vào
		{p2, store.AssigneeAgent, "low"}, // mẫu trống: điền project và người nhận chung
		{p1, store.AssigneeMe, "high"},   // chọn riêng đè lên mẫu; người nhận của mẫu giữ nguyên
	})
	if made.Tasks[1].Model != "haiku" || id(made.Tasks[1].ProviderID) != providerID {
		t.Errorf("bước 2 phải nhận agent chung: %+v", made.Tasks[1].Task)
	}

	// Chọn lại lúc tạo: thay cho lựa chọn chung đã lưu, chỉ ở lần này. Người nhận rỗng là không chọn người nhận chung.
	if c := e.call("POST", chainPath, map[string]any{"projectId": p1, "assignee": "", "priority": "high"}, &made); c != http.StatusCreated {
		t.Fatalf("tạo task từ chuỗi có chọn lại: HTTP %d", c)
	}
	expect("chọn lại lúc tạo", made.Tasks, []want{
		{p1, store.AssigneeAgent, "high"},
		{p1, store.AssigneeNone, "high"},
		{p1, store.AssigneeMe, "high"},
	})
	var chains struct{ Chains []chainView }
	if e.call("GET", "/api/task-chains", nil, &chains); len(chains.Chains) != 1 || chains.Chains[0].Choice.ProjectID != p2 || chains.Chains[0].Choice.Priority != "low" {
		t.Fatalf("chuỗi bị đổi theo lựa chọn lúc tạo task: %+v", chains.Chains)
	}

	// Lựa chọn chung làm một bước thiếu project: chuỗi báo cần sửa, và chọn project lúc tạo thì dùng được.
	var loose chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{
		"name": "Thiếu project", "steps": []int64{note, check},
		"choice": map[string]any{"assignee": "agent", "providerId": providerID},
	}, &loose); c != http.StatusCreated || loose.Problem != "" || !loose.NeedsProject {
		t.Fatalf("chuỗi có bước thiếu project: HTTP %d %+v", c, loose)
	}
	loosePath := "/api/task-chains/" + itoa(loose.ID) + "/tasks"
	before = e.taskCount()
	if c := e.call("POST", loosePath, map[string]any{}, &bad); c != http.StatusBadRequest || !strings.Contains(bad.Error, "Bước 1") || !strings.Contains(bad.Error, "project chung") || e.taskCount() != before {
		t.Fatalf("tạo từ chuỗi thiếu project: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", loosePath, map[string]any{"projectId": p2}, &made); c != http.StatusCreated {
		t.Fatalf("chọn project lúc tạo: HTTP %d", c)
	}
	expect("chọn project lúc tạo", made.Tasks, []want{{p2, store.AssigneeAgent, "normal"}, {p2, store.AssigneeMe, "normal"}})

	// Sửa chuỗi: đổi các bước mà không gửi lại lựa chọn riêng thì lựa chọn riêng cũ bị bỏ; lựa chọn chung giữ nguyên.
	if c := e.call("PUT", "/api/task-chains/"+itoa(chain.ID), map[string]any{"steps": []int64{check, code}}, &chain); c != http.StatusOK ||
		len(chain.StepChoices) != 2 || !chain.StepChoices[0].Empty() || !chain.StepChoices[1].Empty() || chain.Choice.ProjectID != p2 {
		t.Fatalf("đổi các bước: HTTP %d %+v", c, chain)
	}
	if c := e.call("PUT", "/api/task-chains/"+itoa(chain.ID), map[string]any{"choice": map[string]any{}}, &chain); c != http.StatusOK || !chain.Choice.Empty() {
		t.Fatalf("bỏ lựa chọn chung: HTTP %d %+v", c, chain.Choice)
	}
}

// Agent nối qua cổng MCP chọn lại được người nhận, project và ưu tiên cho task tạo từ mẫu, viết bằng tên.
func TestMCPTemplateChoices(t *testing.T) {
	e := newEnv(t)
	projectID, _, _ := e.seed()
	c := e.mcp(MCPPath, "codex")
	e.call("POST", "/api/task-templates", map[string]any{"title": "Họp tuần", "assignee": "me"}, nil)
	var made struct {
		Task struct {
			ID                      int64
			Title, Status, Assignee string
			Project, Priority       string
		}
	}
	text, failed := c.tool("create_task_from_template", map[string]any{"template": "Họp tuần", "assignee": "Claude Code (CLI) · haiku", "project": "repo", "priority": "cao"}, &made)
	if failed || !strings.Contains(made.Task.Assignee, "haiku") || made.Task.Project != "repo" || made.Task.Priority != "high" || made.Task.Status != store.StatusTodo {
		t.Fatalf("chọn lại qua MCP: %s", text)
	}
	var d detail
	if e.call("GET", "/api/tasks/"+itoa(made.Task.ID), nil, &d); d.Task.Assignee != store.AssigneeAgent || d.Task.ProjectID == nil || *d.Task.ProjectID != projectID {
		t.Errorf("task tạo qua MCP: %+v", d.Task)
	}

	// Lỗi nói rõ cách sửa và không tạo task: project không có, người nhận không có, giao agent mà thiếu project.
	before := e.taskCount()
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Họp tuần", "project": "không có"}, nil); !failed || !strings.Contains(text, "list_projects") {
		t.Errorf("project không có: %s", text)
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Họp tuần", "assignee": "ai đó"}, nil); !failed || !strings.Contains(text, "list_assignees") {
		t.Errorf("người nhận không có: %s", text)
	}
	if text, failed = c.tool("create_task_from_template", map[string]any{"template": "Họp tuần", "assignee": "Claude Code (CLI)"}, nil); !failed ||
		!strings.Contains(text, "Chưa tạo được task từ mẫu") || !strings.Contains(text, "project") {
		t.Errorf("giao agent mà thiếu project: %s", text)
	}
	if e.taskCount() != before {
		t.Errorf("lời gọi lỗi mà vẫn tạo task: %d -> %d", before, e.taskCount())
	}
	// Mẫu không đổi theo.
	var tpls struct{ Templates []templateView }
	if e.call("GET", "/api/task-templates", nil, &tpls); len(tpls.Templates) != 1 || tpls.Templates[0].Assignee != store.AssigneeMe || tpls.Templates[0].ProjectID != 0 {
		t.Errorf("mẫu bị đổi theo lựa chọn qua MCP: %+v", tpls.Templates)
	}
}
