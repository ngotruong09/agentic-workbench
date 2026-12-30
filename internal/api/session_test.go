package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"workbench/internal/store"
)

// Nối tiếp phiên qua API: task chọn một task khác để nối tiếp phiên thì cũng chờ task đó; hai task phải cùng agent và
// cùng project. Chuỗi mẫu bật "nối tiếp phiên" thì mỗi bước nối phiên của bước gần nhất trước nó cùng agent.
func TestContinueSessionOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}}, &hub)
	var bad struct{ Error string }
	task := func(body map[string]any) taskView {
		t.Helper()
		var out taskView
		full := map[string]any{"title": "Việc", "projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku"}
		for k, v := range body {
			full[k] = v
		}
		if code := e.call("POST", "/api/tasks", full, &out); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", body, code)
		}
		return out
	}
	first := task(map[string]any{"title": "Tìm hiểu"})
	second := task(map[string]any{"title": "Làm tiếp", "continueFrom": first.ID})
	if second.ContinueFrom == nil || *second.ContinueFrom != first.ID || !slices.Equal(second.DependsOn, []int64{first.ID}) {
		t.Fatalf("task mới nối tiếp phiên: nối %v, chờ %v", second.ContinueFrom, second.DependsOn)
	}
	// Khác agent thì không nối được, và không task nào được tạo.
	body := map[string]any{"title": "Agent khác", "projectId": projectID, "assignee": "agent", "providerId": hub.ID, "model": "m1", "continueFrom": first.ID}
	if code := e.call("POST", "/api/tasks", body, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "cùng một agent") {
		t.Fatalf("khác agent: HTTP %d %q", code, bad.Error)
	}

	patch := func(id int64, body map[string]any, want int) detail {
		t.Helper()
		var out detail
		if code := e.call("PATCH", "/api/tasks/"+itoa(id), body, &out); code != want {
			t.Fatalf("sửa task #%d %v: HTTP %d, muốn %d", id, body, code, want)
		}
		return out
	}
	// Bỏ nối: vẫn chờ. Nối lại chỉ bằng continueFrom: tự chờ.
	if got := patch(second.ID, map[string]any{"continueFrom": 0}, http.StatusOK).Task; got.ContinueFrom != nil || !slices.Equal(got.DependsOn, []int64{first.ID}) {
		t.Fatalf("bỏ nối: nối %v, chờ %v", got.ContinueFrom, got.DependsOn)
	}
	third := task(map[string]any{"title": "Làm sau cùng"})
	if got := patch(third.ID, map[string]any{"continueFrom": second.ID}, http.StatusOK).Task; got.ContinueFrom == nil || !slices.Equal(got.DependsOn, []int64{second.ID}) {
		t.Fatalf("nối bằng PATCH: nối %v, chờ %v", got.ContinueFrom, got.DependsOn)
	}
	// Gửi danh sách chờ không còn task đang nối: thôi nối luôn.
	if got := patch(third.ID, map[string]any{"dependsOn": []int64{}}, http.StatusOK).Task; got.ContinueFrom != nil {
		t.Fatalf("thôi chờ thì thôi nối: %v", got.ContinueFrom)
	}
	patch(third.ID, map[string]any{"continueFrom": third.ID}, http.StatusConflict)

	// Tóm gọn trước khi làm: chỉ đi cùng nối tiếp phiên, bật tắt được bằng PATCH, và mất theo khi bỏ nối.
	lean := task(map[string]any{"title": "Làm gọn", "continueFrom": first.ID, "continueCompact": true})
	if !lean.ContinueCompact || second.ContinueCompact {
		t.Fatalf("tạo task có tóm gọn: %t; task không chọn: %t", lean.ContinueCompact, second.ContinueCompact)
	}
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Lẻ", "projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku", "continueCompact": true}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "nối tiếp phiên") {
		t.Fatalf("tóm gọn mà không nối phiên: HTTP %d %q", code, bad.Error)
	}
	if got := patch(lean.ID, map[string]any{"continueCompact": false}, http.StatusOK).Task; got.ContinueCompact || got.ContinueFrom == nil {
		t.Fatalf("tắt tóm gọn: %t, nối %v", got.ContinueCompact, got.ContinueFrom)
	}
	if got := patch(lean.ID, map[string]any{"continueCompact": true}, http.StatusOK).Task; !got.ContinueCompact {
		t.Fatal("bật lại tóm gọn bằng PATCH")
	}
	if got := patch(lean.ID, map[string]any{"continueFrom": 0}, http.StatusOK).Task; got.ContinueCompact || got.ContinueFrom != nil {
		t.Fatalf("bỏ nối thì bỏ luôn tóm gọn: %t, nối %v", got.ContinueCompact, got.ContinueFrom)
	}
	patch(lean.ID, map[string]any{"continueCompact": true}, http.StatusConflict)
	if got := patch(lean.ID, map[string]any{"continueFrom": first.ID, "continueCompact": true}, http.StatusOK).Task; !got.ContinueCompact || got.ContinueFrom == nil {
		t.Fatalf("nối và bật tóm gọn trong một lần sửa: %t, nối %v", got.ContinueCompact, got.ContinueFrom)
	}

	// Chuỗi mẫu: code (agent) → tự kiểm tra (người) → review (agent) → tóm tắt (agent khác).
	tpl := func(body map[string]any) int64 {
		t.Helper()
		var v templateView
		if code := e.call("POST", "/api/task-templates", body, &v); code != http.StatusCreated {
			t.Fatalf("tạo mẫu %v: HTTP %d", body["title"], code)
		}
		return v.ID
	}
	code := tpl(map[string]any{"title": "Viết code", "projectId": projectID, "providerId": providerID, "model": "haiku"})
	check := tpl(map[string]any{"title": "Tự kiểm tra", "assignee": "me"})
	review := tpl(map[string]any{"title": "Review", "projectId": projectID, "providerId": providerID, "model": "haiku"})
	byHub := tpl(map[string]any{"title": "Tóm tắt", "projectId": projectID, "providerId": hub.ID, "model": "m1"})
	var chain chainView
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Một mạch", "steps": []int64{code, check, review, byHub}, "shareSession": true}, &chain); c != http.StatusCreated || !chain.ShareSession {
		t.Fatalf("tạo chuỗi nối tiếp phiên: HTTP %d %+v", c, chain)
	}
	var made struct{ Tasks []taskView }
	if c := e.call("POST", "/api/task-chains/"+itoa(chain.ID)+"/tasks", map[string]any{}, &made); c != http.StatusCreated || len(made.Tasks) != 4 {
		t.Fatalf("tạo task từ chuỗi: HTTP %d, %d task", c, len(made.Tasks))
	}
	ts := made.Tasks
	if ts[0].ContinueFrom != nil || ts[1].ContinueFrom != nil || ts[3].ContinueFrom != nil {
		t.Fatalf("bước đầu, bước của người và bước của agent khác chạy phiên mới: %v %v %v", ts[0].ContinueFrom, ts[1].ContinueFrom, ts[3].ContinueFrom)
	}
	// Bước review nối phiên của bước code (bước gần nhất cùng agent), và chờ cả bước ngay trước nó.
	if ts[2].ContinueFrom == nil || *ts[2].ContinueFrom != ts[0].ID || !slices.Equal(ts[2].DependsOn, []int64{ts[0].ID, ts[1].ID}) {
		t.Fatalf("bước review: nối %v, chờ %v", ts[2].ContinueFrom, ts[2].DependsOn)
	}
	if slices.ContainsFunc(ts, func(v taskView) bool { return v.ContinueCompact }) {
		t.Fatal("chuỗi không chọn tóm gọn thì không task nào tóm gọn")
	}
	// Chuỗi có tóm gọn: chỉ bước nối được phiên mới tóm gọn bản sao; bước chạy phiên mới thì không.
	if c := e.call("PUT", "/api/task-chains/"+itoa(chain.ID), map[string]any{"compactSession": true}, &chain); c != http.StatusOK || !chain.CompactSession || !chain.ShareSession {
		t.Fatalf("bật tóm gọn cho chuỗi: HTTP %d %+v", c, chain)
	}
	e.call("POST", "/api/task-chains/"+itoa(chain.ID)+"/tasks", map[string]any{}, &made)
	ts = made.Tasks
	if len(ts) != 4 || !ts[2].ContinueCompact || ts[0].ContinueCompact || ts[1].ContinueCompact || ts[3].ContinueCompact {
		t.Fatalf("chuỗi có tóm gọn: %d task, chỉ bước review (thứ ba) được tóm gọn", len(ts))
	}
	// Tắt nối tiếp phiên: task tạo ra như trước, và chuỗi thôi luôn tóm gọn.
	if c := e.call("PUT", "/api/task-chains/"+itoa(chain.ID), map[string]any{"shareSession": false}, &chain); c != http.StatusOK || chain.ShareSession || chain.CompactSession {
		t.Fatalf("tắt nối tiếp phiên: HTTP %d %+v", c, chain)
	}
	// Tóm gọn mà chuỗi không nối tiếp phiên thì bị từ chối, lúc sửa cũng như lúc tạo.
	if c := e.call("PUT", "/api/task-chains/"+itoa(chain.ID), map[string]any{"compactSession": true}, &bad); c != http.StatusBadRequest || !strings.Contains(bad.Error, "nối tiếp phiên") {
		t.Fatalf("bật tóm gọn cho chuỗi không nối phiên: HTTP %d %q", c, bad.Error)
	}
	if c := e.call("POST", "/api/task-chains", map[string]any{"name": "Gọn mà lẻ", "steps": []int64{code, review}, "compactSession": true}, &bad); c != http.StatusBadRequest {
		t.Fatalf("tạo chuỗi tóm gọn mà không nối phiên: HTTP %d", c)
	}
	e.call("POST", "/api/task-chains/"+itoa(chain.ID)+"/tasks", map[string]any{}, &made)
	if slices.ContainsFunc(made.Tasks, func(v taskView) bool { return v.ContinueFrom != nil }) {
		t.Fatal("chuỗi không bật nối tiếp phiên thì mọi task chạy phiên mới")
	}
}

// Task đã bấm chạy và đang chờ lượt sau một task khác, chưa chạy lần nào: vẫn nối phiên và tick tóm gọn được qua API,
// task ở nguyên trong hàng chờ. Sửa nội dung của task đang chờ lượt thì vẫn bị từ chối.
func TestLinkSessionForQueuedTaskOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var first, second taskView
	base := map[string]any{"projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku"}
	create := func(extra map[string]any, out *taskView) {
		t.Helper()
		body := map[string]any{}
		for _, m := range []map[string]any{base, extra} {
			for k, v := range m {
				body[k] = v
			}
		}
		if code := e.call("POST", "/api/tasks", body, out); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", extra, code)
		}
	}
	create(map[string]any{"title": "Việc trước"}, &first)
	create(map[string]any{"title": "Việc sau", "dependsOn": []int64{first.ID}, "run": true}, &second)
	if second.Status != store.StatusQueued {
		t.Fatalf("task sau phải vào hàng chờ: %s", second.Status)
	}

	path := "/api/tasks/" + itoa(second.ID)
	var d detail
	if code := e.call("PATCH", path, map[string]any{"continueFrom": first.ID, "continueCompact": true}, &d); code != http.StatusOK {
		t.Fatalf("nối phiên cho task đang chờ lượt: HTTP %d", code)
	}
	if d.Task.Status != store.StatusQueued || d.Task.ContinueFrom == nil || *d.Task.ContinueFrom != first.ID || !d.Task.ContinueCompact {
		t.Fatalf("sau khi nối: %s, nối %v, tóm gọn %v", d.Task.Status, d.Task.ContinueFrom, d.Task.ContinueCompact)
	}
	if code := e.call("PATCH", path, map[string]any{"continueFrom": 0}, &d); code != http.StatusOK || d.Task.ContinueFrom != nil || d.Task.Status != store.StatusQueued {
		t.Fatalf("bỏ nối phiên cho task đang chờ lượt: HTTP %d, nối %v, %s", code, d.Task.ContinueFrom, d.Task.Status)
	}
	var bad struct{ Error string }
	if code := e.call("PATCH", path, map[string]any{"prompt": "đề bài khác"}, &bad); code != http.StatusConflict || !strings.Contains(bad.Error, "hàng chờ") {
		t.Fatalf("sửa nội dung task đang chờ lượt: HTTP %d %q", code, bad.Error)
	}
}
