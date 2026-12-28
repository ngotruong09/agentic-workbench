package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"workbench/internal/store"
)

// Chuỗi task tuần tự: một dãy mẫu nối đuôi nhau; tạo từ chuỗi là tạo mỗi bước một task, task sau chờ task trước.
func TestTaskChains(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	tpl := func(body map[string]any) int64 {
		t.Helper()
		var v templateView
		if code := e.call("POST", "/api/task-templates", body, &v); code != http.StatusCreated {
			t.Fatalf("tạo mẫu %v: HTTP %d", body["title"], code)
		}
		return v.ID
	}
	code := tpl(map[string]any{"title": "Viết code", "prompt": "Làm tính năng.", "projectId": projectID, "providerId": providerID, "model": "haiku"})
	review := tpl(map[string]any{"title": "Review", "prompt": "Soát lại thay đổi.", "projectId": projectID, "providerId": providerID, "model": "haiku"})
	check := tpl(map[string]any{"title": "Tự kiểm tra trên UAT", "assignee": "me"})
	byHub := tpl(map[string]any{"title": "Tóm tắt", "projectId": projectID, "providerId": hub.ID, "model": "m1"})
	var bad struct{ Error string }

	// Kiểm tra lúc lưu: thiếu tên, dưới hai bước, bước không phải mẫu có thật.
	if c := e.call("POST", "/api/task-chains", map[string]any{"steps": []int64{code, review}}, &bad); c != http.StatusBadRequest || !strings.Contains(bad.Error, "tên") {
		t.Fatalf("chuỗi thiếu tên: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Ngắn", "steps": []int64{code}}, &bad); c != http.StatusBadRequest || !strings.Contains(bad.Error, "ít nhất 2 bước") {
		t.Fatalf("chuỗi một bước: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Lạ", "steps": []int64{code, 999}}, &bad); c != http.StatusBadRequest || !strings.Contains(bad.Error, "Bước 2") {
		t.Fatalf("bước không có thật: HTTP %d %q", c, bad.Error)
	}

	// Tạo chuỗi: giữ đúng thứ tự, một mẫu lặp lại được; mặc định không chạy liền mạch.
	var chain chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": " Làm tính năng ", "steps": []int64{code, review, check, review}}, &chain); c != http.StatusCreated ||
		chain.Name != "Làm tính năng" || !slices.Equal(chain.Steps, []int64{code, review, check, review}) || chain.AutoAccept || chain.Problem != "" {
		t.Fatalf("tạo chuỗi: HTTP %d %+v", c, chain)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Làm tính năng", "steps": []int64{code, review}}, nil); c != http.StatusConflict {
		t.Fatalf("tên chuỗi trùng: HTTP %d", c)
	}

	// Tạo task từ chuỗi: mỗi bước một task ở Cần làm, task sau chờ task trước, không task nào tự chạy.
	var made struct{ Tasks []taskView }
	if c := e.call("POST", "/api/task-chains/"+itoa(chain.ID)+"/tasks", map[string]any{}, &made); c != http.StatusCreated || len(made.Tasks) != 4 {
		t.Fatalf("tạo task từ chuỗi: HTTP %d, %d task", c, len(made.Tasks))
	}
	for i, task := range made.Tasks {
		want := []string{"Viết code", "Review", "Tự kiểm tra trên UAT", "Review"}[i]
		var deps []int64
		if i > 0 {
			deps = []int64{made.Tasks[i-1].ID}
		}
		if task.Title != want || task.Status != store.StatusTodo || !slices.Equal(task.DependsOn, deps) || task.AutoAccept {
			t.Errorf("bước %d: %q %s chờ %v, muốn %q todo chờ %v", i+1, task.Title, task.Status, task.DependsOn, want, deps)
		}
	}
	if made.Tasks[2].Assignee != store.AssigneeMe || len(made.Tasks[1].BlockedBy) != 1 {
		t.Errorf("bước tự làm và bước đang chờ: %+v", made.Tasks[1:3])
	}

	// Sửa chuỗi: trường không gửi thì giữ nguyên. Chạy liền mạch: các bước của agent trước bước cuối tự nhận kết quả.
	var flow chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Code rồi review", "steps": []int64{code, check}}, &flow); c != http.StatusCreated {
		t.Fatalf("tạo chuỗi thứ hai: HTTP %d", c)
	}
	if c := e.call("PUT", "/api/task-chains/"+itoa(flow.ID), map[string]any{"steps": []int64{code, review, review}, "autoAccept": true}, &flow); c != http.StatusOK ||
		flow.Name != "Code rồi review" || len(flow.Steps) != 3 || !flow.AutoAccept {
		t.Fatalf("sửa chuỗi: HTTP %d %+v", c, flow)
	}
	// Tạo và chạy: bước đầu chạy ngay, bước sau tự chạy khi bước trước xong; bước cuối dừng lại chờ bạn duyệt.
	if c := e.call("POST", "/api/task-chains/"+itoa(flow.ID)+"/tasks", map[string]any{"run": true}, &made); c != http.StatusCreated || len(made.Tasks) != 3 {
		t.Fatalf("tạo và chạy chuỗi: HTTP %d, %d task", c, len(made.Tasks))
	}
	if !made.Tasks[0].AutoAccept || !made.Tasks[1].AutoAccept || made.Tasks[2].AutoAccept {
		t.Errorf("tự nhận kết quả của ba bước: %v %v %v", made.Tasks[0].AutoAccept, made.Tasks[1].AutoAccept, made.Tasks[2].AutoAccept)
	}
	e.waitStatus(made.Tasks[0].ID, store.StatusDone)
	e.waitStatus(made.Tasks[1].ID, store.StatusDone)
	e.waitStatus(made.Tasks[2].ID, store.StatusReview)

	// Mẫu của một bước hỏng hoặc bị xóa: chuỗi báo lý do và không tạo task nào, kể cả các bước còn tốt.
	var broken chainView
	e.call("POST", "/api/task-chains", map[string]any{"name": "Có hub", "steps": []int64{code, byHub}}, &broken)
	e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil)
	e.call("DELETE", "/api/task-templates/"+itoa(check), nil, nil)
	var list struct{ Chains []chainView }
	e.call("GET", "/api/task-chains", nil, &list)
	problems := map[string]string{}
	for _, c := range list.Chains {
		problems[c.Name] = c.Problem
	}
	if len(list.Chains) != 3 || !strings.Contains(problems["Có hub"], `Bước 2 (mẫu "Tóm tắt")`) || !strings.Contains(problems["Làm tính năng"], "Bước 3 trỏ tới một mẫu đã bị xóa") || problems["Code rồi review"] != "" {
		t.Fatalf("lý do chuỗi hỏng: %v", problems)
	}
	before := e.taskCount()
	if c := e.call("POST", "/api/task-chains/"+itoa(broken.ID)+"/tasks", map[string]any{"run": true}, &bad); c != http.StatusBadRequest ||
		!strings.Contains(bad.Error, "Có hub") || !strings.Contains(bad.Error, "Bước 2") || e.taskCount() != before {
		t.Fatalf("tạo từ chuỗi hỏng: HTTP %d %q, %d -> %d task", c, bad.Error, before, e.taskCount())
	}

	// Xóa chuỗi không đụng tới mẫu và task đã tạo.
	if c := e.call("DELETE", "/api/task-chains/"+itoa(chain.ID), nil, nil); c != http.StatusOK {
		t.Fatalf("xóa chuỗi: HTTP %d", c)
	}
	if c := e.call("POST", "/api/task-chains/"+itoa(chain.ID)+"/tasks", map[string]any{}, nil); c != http.StatusNotFound {
		t.Errorf("tạo từ chuỗi đã xóa: HTTP %d", c)
	}
	var tpls struct{ Templates []templateView }
	if e.call("GET", "/api/task-templates", nil, &tpls); len(tpls.Templates) != 3 || e.taskCount() != before {
		t.Errorf("sau khi xóa chuỗi: %d mẫu, %d task", len(tpls.Templates), e.taskCount())
	}
}

// Templates là lối vào cho kênh khác ngoài HTTP (bot Telegram): cùng quy tắc với API, và run thì cho chạy ngay.
func TestTemplatesForOtherChannels(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	ctx := context.Background()
	tpl := func(body map[string]any) store.TaskTemplate {
		t.Helper()
		var v templateView
		if code := e.call("POST", "/api/task-templates", body, &v); code != http.StatusCreated {
			t.Fatalf("tạo mẫu %v: HTTP %d", body["title"], code)
		}
		return v.TaskTemplate
	}
	code := tpl(map[string]any{"title": "Viết code", "projectId": projectID, "providerId": providerID, "model": "haiku"})
	mine := tpl(map[string]any{"title": "Tự kiểm tra", "assignee": "me"})
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	byHub := tpl(map[string]any{"title": "Tóm tắt", "projectId": projectID, "providerId": hub.ID, "model": "m1"})
	var chain, hubChain chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Làm rồi kiểm", "steps": []int64{code.ID, mine.ID}}, &chain); c != http.StatusCreated {
		t.Fatalf("tạo chuỗi: HTTP %d", c)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Tóm tắt rồi kiểm", "steps": []int64{byHub.ID, mine.ID}}, &hubChain); c != http.StatusCreated {
		t.Fatalf("tạo chuỗi thứ hai: HTTP %d", c)
	}
	ts := NewTemplates(e.st, e.eng)
	if err := ts.CheckTemplate(ctx, code, store.TaskChoice{}); err != nil {
		t.Errorf("mẫu lành: %v", err)
	}
	if err := ts.CheckChain(ctx, chain.TaskChain, chain.Choice); err != nil {
		t.Errorf("chuỗi lành: %v", err)
	}

	// Tạo và chạy: task của agent vào hàng chờ ngay; mẫu của việc tự làm thì run không có tác dụng.
	task, err := ts.FromTemplate(ctx, code.ID, store.TaskChoice{}, true)
	if err != nil || task.Title != "Viết code" || (task.Status != store.StatusQueued && task.Status != store.StatusRunning) {
		t.Fatalf("tạo và chạy từ mẫu: %v %+v", err, task)
	}
	if own, err := ts.FromTemplate(ctx, mine.ID, store.TaskChoice{}, true); err != nil || own.Status != store.StatusTodo {
		t.Fatalf("mẫu việc tự làm: %v %+v", err, own)
	}
	tasks, err := ts.FromChain(ctx, chain.ID, chain.Choice, false)
	if err != nil || len(tasks) != 2 || tasks[0].Status != store.StatusTodo || !slices.Equal(tasks[1].DependsOn, []int64{tasks[0].ID}) {
		t.Fatalf("tạo task từ chuỗi: %v %+v", err, tasks)
	}

	// Provider của mẫu bị xóa: mẫu và chuỗi báo lý do, và không task nào được tạo thêm.
	var before, after struct{ Tasks []taskView }
	e.call("GET", "/api/tasks", nil, &before)
	if c := e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil); c != http.StatusOK {
		t.Fatalf("xóa provider: HTTP %d", c)
	}
	if err := ts.CheckTemplate(ctx, byHub, store.TaskChoice{}); err == nil {
		t.Error("mẫu mất provider mà vẫn báo dùng được")
	}
	if err := ts.CheckChain(ctx, hubChain.TaskChain, hubChain.Choice); err == nil || !strings.Contains(err.Error(), "Bước 1") {
		t.Errorf("chuỗi có bước hỏng: %v", err)
	}
	if _, err := ts.FromTemplate(ctx, byHub.ID, store.TaskChoice{}, true); err == nil || !strings.Contains(err.Error(), "chưa dùng được") {
		t.Errorf("tạo task từ mẫu hỏng: %v", err)
	}
	if _, err := ts.FromChain(ctx, hubChain.ID, hubChain.Choice, true); err == nil || !strings.Contains(err.Error(), "chưa dùng được") {
		t.Errorf("tạo task từ chuỗi hỏng: %v", err)
	}
	e.call("GET", "/api/tasks", nil, &after)
	if len(after.Tasks) != len(before.Tasks) {
		t.Errorf("mẫu hỏng mà vẫn tạo thêm task: trước %d, sau %d", len(before.Tasks), len(after.Tasks))
	}
}
