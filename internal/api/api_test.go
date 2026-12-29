package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/telegram"
	"workbench/internal/testutil"
)

type fakeRunner struct{}

func (fakeRunner) Run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	if err := os.WriteFile(filepath.Join(req.Workdir, "out.txt"), []byte("kết quả\n"), 0o644); err != nil {
		return runner.Result{}, err
	}
	sink.Event(runner.EventText, "đang làm: "+req.Prompt)
	u := runner.Usage{Input: 120, Output: 30, Turns: 1}
	sink.Usage(u)
	return runner.Result{Text: "Xong.", SessionID: "s1", Usage: u}, nil
}

type env struct {
	t   *testing.T
	srv *httptest.Server
	st  *store.Store
	eng *engine.Engine
}

func newEnv(t *testing.T) *env { return newEnvWith(t, fakeRunner{}) }

// newEnvWith dựng server thử với runner của cụm agent do bài thử chọn; các cụm gọi nhau qua chính server này.
func newEnvWith(t *testing.T, crewRunner runner.Runner) *env {
	return newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: fakeRunner{}, store.KindCrew: crewRunner})
}

// newEnvRunners dựng server thử với đúng các runner bài thử đưa vào.
func newEnvRunners(t *testing.T, runners map[string]runner.Runner) *env {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "workbench.db"))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(st, dataDir, runners)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	dist := fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><title>Workbench</title>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	bot := telegram.New(st, eng, nil, telegram.Options{APIBase: "http://127.0.0.1:1"})
	if err := bot.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(st, eng, dist, nil, bot))
	eng.SetA2AURL(srv.URL + A2APath)
	eng.SetCrewClaudeURL(srv.URL + CrewClaudePath)
	eng.SetMCPURL(srv.URL + MCPPath)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		eng.Wait()
		bot.Wait()
		st.Close()
	})
	return &env{t: t, srv: srv, st: st, eng: eng}
}

// call gửi một request JSON và giải mã phản hồi vào out (nếu có); trả về mã HTTP.
func (e *env) call(method, path string, body, out any) int {
	e.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader([]byte("{}"))
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s: phản hồi không phải JSON: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

type detail struct {
	Task struct {
		store.Task
		BlockedBy []int64 `json:"blockedBy"`
	} `json:"task"`
	Comments []store.Comment `json:"comments"`
	Runs     []store.Run     `json:"runs"`
}

func (e *env) waitStatus(id int64, want string) detail {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var d detail
		e.call("GET", "/api/tasks/"+itoa(id), nil, &d)
		if d.Task.Status == want {
			return d
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("task #%d: chờ %s nhưng vẫn là %s (%s)", id, want, d.Task.Status, d.Task.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func itoa(n int64) string { return strings.TrimSpace(string(json.RawMessage(mustJSON(n)))) }

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func (e *env) seed() (projectID, providerID int64, repo string) {
	e.t.Helper()
	repo = testutil.NewRepo(e.t)
	var project store.Project
	if code := e.call("POST", "/api/projects", map[string]any{"repoPath": repo}, &project); code != http.StatusCreated {
		e.t.Fatalf("tạo project: HTTP %d", code)
	}
	if project.Name != "repo" {
		e.t.Fatalf("tên project mặc định phải lấy theo tên thư mục: %+v", project)
	}
	var providers struct {
		Providers []store.Provider `json:"providers"`
	}
	e.call("GET", "/api/providers", nil, &providers)
	return project.ID, providers.Providers[0].ID, repo
}

func TestTaskFlowOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, repo := e.seed()

	var task struct {
		store.Task
		BlockedBy []int64 `json:"blockedBy"`
	}
	code := e.call("POST", "/api/tasks", map[string]any{
		"title": "  Viết file  ", "prompt": "tạo out.txt", "projectId": projectID, "providerId": providerID, "run": true,
	}, &task)
	if code != http.StatusCreated || task.Title != "Viết file" || task.Model != "sonnet" || task.Status != store.StatusQueued || task.BlockedBy == nil {
		t.Fatalf("tạo task: HTTP %d %+v", code, task)
	}
	d := e.waitStatus(task.ID, store.StatusReview)
	if len(d.Runs) != 1 || d.Runs[0].InputTokens != 120 || len(d.Comments) != 1 || d.Comments[0].Author != store.AuthorAgent {
		t.Fatalf("chi tiết sau khi chạy: %+v", d)
	}

	// Log của lần chạy: dạng hỏi một lần và dạng SSE.
	var log struct {
		Events []store.RunEvent `json:"events"`
		Done   bool             `json:"done"`
	}
	e.call("GET", "/api/runs/"+itoa(d.Runs[0].ID)+"/events", nil, &log)
	if !log.Done || len(log.Events) < 2 || !strings.HasPrefix(log.Events[0].Content, "đang làm: Viết file") {
		t.Fatalf("log: %+v", log)
	}
	resp, err := http.Get(e.srv.URL + "/api/runs/" + itoa(d.Runs[0].ID) + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type của SSE: %q", ct)
	}
	var stream strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		stream.WriteString(sc.Text() + "\n")
	}
	if got := stream.String(); !strings.Contains(got, "đang làm: Viết file") || !strings.HasSuffix(strings.TrimSpace(got), "event: done\ndata: {}") {
		t.Fatalf("luồng SSE phải có log và kết thúc bằng sự kiện done:\n%s", got)
	}

	var diff engine.Diff
	e.call("GET", "/api/tasks/"+itoa(task.ID)+"/diff", nil, &diff)
	if !diff.Direct || diff.HasWorktree || !strings.Contains(diff.Patch, "+kết quả") {
		t.Fatalf("diff: %+v", diff)
	}

	// Bình luận rồi chạy tiếp, sau đó nhận kết quả.
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/comments", map[string]any{"body": "sửa thêm", "run": true}, nil); code != http.StatusOK {
		t.Fatalf("bình luận: HTTP %d", code)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		d = e.waitStatus(task.ID, store.StatusReview)
		if len(d.Runs) == 2 && d.Runs[1].Status == store.RunSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lần chạy thứ hai chưa xong: %+v", d.Runs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if d.Runs[1].Cause != "comment" || len(d.Comments) != 3 {
		t.Fatalf("sau bình luận: runs=%+v comments=%d", d.Runs, len(d.Comments))
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/accept", nil, &d); code != http.StatusOK || d.Task.Status != store.StatusDone {
		t.Fatalf("accept: HTTP %d %+v", code, d.Task)
	}
	if !testutil.Exists(filepath.Join(repo, "out.txt")) {
		t.Fatal("kết quả phải nằm trong thư mục dự án")
	}
	var errBody map[string]string
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/accept", nil, &errBody); code != http.StatusConflict || errBody["error"] == "" {
		t.Fatalf("accept lần hai: HTTP %d %v", code, errBody)
	}

	// Mở lại task đã xong: task về chờ duyệt, không có lần chạy mới. Lỡ tay thì hoàn tác: task về xong với giờ xong cũ.
	doneAt := d.Task.StatusAt
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/reopen", nil, &d); code != http.StatusOK || d.Task.Status != store.StatusReview || !d.Task.Reopened || len(d.Runs) != 2 {
		t.Fatalf("reopen: HTTP %d %+v, số lần chạy=%d", code, d.Task, len(d.Runs))
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/reopen", nil, &errBody); code != http.StatusConflict || errBody["error"] == "" {
		t.Fatalf("reopen task chưa xong: HTTP %d %v", code, errBody)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/undo-reopen", nil, &d); code != http.StatusOK || d.Task.Status != store.StatusDone || d.Task.Reopened || !d.Task.StatusAt.Equal(doneAt) {
		t.Fatalf("undo-reopen: HTTP %d %+v, giờ xong cũ %v", code, d.Task, doneAt)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/undo-reopen", nil, &errBody); code != http.StatusConflict || errBody["error"] == "" {
		t.Fatalf("undo-reopen lần hai: HTTP %d %v", code, errBody)
	}

	var usage struct {
		Today  usageTotals   `json:"today"`
		ByDay  []usageGroup  `json:"byDay"`
		ByTask []*usageGroup `json:"byTask"`
	}
	e.call("GET", "/api/usage?days=7", nil, &usage)
	if usage.Today.Runs != 2 || usage.Today.InputTokens != 240 || usage.Today.OutputTokens != 60 || len(usage.ByDay) != 1 || usage.ByTask[0].TaskID != task.ID {
		t.Fatalf("usage: %+v", usage)
	}
	var status engine.Status
	e.call("GET", "/api/status", nil, &status)
	if status.TokensToday != 300 || status.Running != 0 {
		t.Fatalf("status: %+v", status)
	}
	var activity struct {
		Activity []store.Activity `json:"activity"`
	}
	e.call("GET", "/api/activity", nil, &activity)
	kinds := map[string]bool{}
	for _, a := range activity.Activity {
		kinds[a.Kind] = true
	}
	for _, want := range []string{"project.created", "task.created", "task.queued", "run.started", "run.succeeded", "task.accepted", "task.reopened"} {
		if !kinds[want] {
			t.Errorf("nhật ký thiếu loại %s", want)
		}
	}
}

// Project không bắt buộc là repo git: thư mục thường thêm được, agent chạy trong đó, chỉ có phần Thay đổi là không
// liệt kê được gì.
func TestProjectFolderWithoutGit(t *testing.T) {
	e := newEnv(t)
	_, providerID, _ := e.seed()
	dir := filepath.Join(t.TempDir(), "tai-lieu")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var project store.Project
	if code := e.call("POST", "/api/projects", map[string]any{"repoPath": dir + string(filepath.Separator)}, &project); code != http.StatusCreated {
		t.Fatalf("thêm thư mục không dùng git: HTTP %d", code)
	}
	if project.Name != "tai-lieu" || project.RepoPath != dir {
		t.Fatalf("project: %+v, muốn thư mục %s", project, dir)
	}

	var task store.Task
	body := map[string]any{"title": "Viết ghi chú", "prompt": "đề bài", "assignee": store.AssigneeAgent, "projectId": project.ID, "providerId": providerID, "model": "haiku", "run": true}
	if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	d := e.waitStatus(task.ID, store.StatusReview)
	if d.Task.BaseSHA == "" || !testutil.Exists(filepath.Join(dir, "out.txt")) {
		t.Fatalf("agent phải chạy trong thư mục của project: %+v", d.Task)
	}
	var diff engine.Diff
	if code := e.call("GET", "/api/tasks/"+itoa(task.ID)+"/diff", nil, &diff); code != http.StatusOK || !diff.NoGit || !diff.Direct || diff.Patch != "" {
		t.Fatalf("diff của thư mục không dùng git: HTTP %d %+v", code, diff)
	}
	if code := e.call("POST", "/api/tasks/"+itoa(task.ID)+"/accept", nil, &d); code != http.StatusOK || d.Task.Status != store.StatusDone {
		t.Fatalf("accept: HTTP %d %+v", code, d.Task)
	}
}

// Danh mục: tạo task chưa gán, tự làm, rồi giao cho agent; sửa và xóa theo đúng quy tắc.
func TestCatalogOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()

	var task store.Task
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "Việc trong danh mục"}, &task); code != http.StatusCreated {
		t.Fatalf("tạo task chưa gán: HTTP %d", code)
	}
	if task.Assignee != store.AssigneeNone || task.Status != store.StatusTodo || task.Priority != store.PriorityNormal || task.ProjectID != nil {
		t.Fatalf("task chưa gán: %+v", task)
	}
	path := "/api/tasks/" + itoa(task.ID)

	var d detail
	if code := e.call("PATCH", path, map[string]any{"status": "doing", "priority": "high", "dueDate": "2027-03-01"}, &d); code != http.StatusOK {
		t.Fatalf("bắt đầu làm: HTTP %d", code)
	}
	if d.Task.Status != store.StatusDoing || d.Task.Assignee != store.AssigneeMe || d.Task.Priority != store.PriorityHigh || d.Task.DueDate != "2027-03-01" || d.Task.Title != "Việc trong danh mục" {
		t.Fatalf("sau khi bắt đầu làm: %+v", d.Task.Task)
	}

	for name, body := range map[string]map[string]any{
		"độ ưu tiên lạ":            {"priority": "gấp"},
		"hạn chót sai dạng":        {"dueDate": "01/03/2027"},
		"trạng thái không tự đổi":  {"status": "queued"},
		"người nhận lạ":            {"assignee": "ai đó"},
		"giao agent thiếu project": {"assignee": "agent", "providerId": providerID},
		"xóa tiêu đề":              {"title": " "},
	} {
		var errBody map[string]string
		if code := e.call("PATCH", path, body, &errBody); code != http.StatusBadRequest || errBody["error"] == "" {
			t.Errorf("%s: muốn 400 kèm thông báo, nhận %d %v", name, code, errBody)
		}
	}

	// Giao cho agent: task tự vào hàng chờ và chạy.
	if code := e.call("PATCH", path, map[string]any{"assignee": "agent", "projectId": projectID, "providerId": providerID, "run": true}, &d); code != http.StatusOK {
		t.Fatalf("giao cho agent: HTTP %d", code)
	}
	if d.Task.Assignee != store.AssigneeAgent || d.Task.Model != "sonnet" || (d.Task.Status != store.StatusQueued && d.Task.Status != store.StatusRunning && d.Task.Status != store.StatusReview) {
		t.Fatalf("sau khi giao cho agent: %+v", d.Task.Task)
	}
	e.waitStatus(task.ID, store.StatusReview)

	var errBody map[string]string
	if code := e.call("PATCH", path, map[string]any{"prompt": "đổi đề bài"}, &errBody); code != http.StatusConflict || errBody["error"] == "" {
		t.Fatalf("đổi đề bài sau khi agent làm: HTTP %d %v", code, errBody)
	}
	if code := e.call("PATCH", path, map[string]any{"status": "done"}, &errBody); code != http.StatusConflict {
		t.Fatalf("tự đánh dấu xong task của agent: HTTP %d", code)
	}
	if code := e.call("DELETE", path, nil, &errBody); code != http.StatusConflict {
		t.Fatalf("xóa task đã chạy: HTTP %d", code)
	}
	if code := e.call("PATCH", path, map[string]any{"title": "Tên mới"}, &d); code != http.StatusOK || d.Task.Title != "Tên mới" || d.Task.Status != store.StatusReview {
		t.Fatalf("đổi tiêu đề khi chờ duyệt: HTTP %d %+v", code, d.Task.Task)
	}

	var other store.Task
	e.call("POST", "/api/tasks", map[string]any{"title": "Sẽ xóa", "assignee": "me", "projectId": projectID}, &other)
	if other.Assignee != store.AssigneeMe || other.ProjectID == nil || other.ProviderID != nil {
		t.Fatalf("task tự làm có project: %+v", other)
	}
	if code := e.call("DELETE", "/api/tasks/"+itoa(other.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa task chưa chạy: HTTP %d", code)
	}
	if code := e.call("GET", "/api/tasks/"+itoa(other.ID), nil, nil); code != http.StatusNotFound {
		t.Fatalf("task đã xóa: HTTP %d", code)
	}
	if code := e.call("PATCH", "/api/tasks/"+itoa(other.ID), map[string]any{"title": "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("sửa task đã xóa: HTTP %d", code)
	}
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	ok := map[string]any{"title": "t", "projectId": projectID, "providerId": providerID}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for key, val := range ok {
			m[key] = val
		}
		m[k] = v
		return m
	}
	for name, tc := range map[string]struct {
		method, path string
		body         any
	}{
		"task thiếu tiêu đề":           {"POST", "/api/tasks", with("title", "  ")},
		"task tiêu đề quá dài":         {"POST", "/api/tasks", with("title", strings.Repeat("a", maxTitleRunes+1))},
		"task project lạ":              {"POST", "/api/tasks", with("projectId", 999)},
		"task provider lạ":             {"POST", "/api/tasks", with("providerId", 999)},
		"task phụ thuộc lạ":            {"POST", "/api/tasks", with("dependsOn", []int64{999})},
		"project thư mục không có":     {"POST", "/api/projects", map[string]any{"repoPath": filepath.Join(t.TempDir(), "khong-co")}},
		"project đường dẫn tương đối":  {"POST", "/api/projects", map[string]any{"repoPath": "."}},
		"project là cả ổ đĩa":          {"POST", "/api/projects", map[string]any{"repoPath": filepath.VolumeName(t.TempDir()) + string(filepath.Separator)}},
		"project thiếu đường dẫn":      {"POST", "/api/projects", map[string]any{"name": "x"}},
		"provider thiếu model":         {"POST", "/api/providers", map[string]any{"name": "x", "baseUrl": "https://a/v1"}},
		"provider url sai":             {"POST", "/api/providers", map[string]any{"name": "x", "baseUrl": "ftp://a", "models": []string{"m"}}},
		"lịch cron sai":                {"POST", "/api/schedules", map[string]any{"name": "x", "cron": "sai", "prompt": "p", "projectId": projectID, "providerId": providerID}},
		"lịch thiếu nội dung":          {"POST", "/api/schedules", map[string]any{"name": "x", "cron": "@daily", "projectId": projectID, "providerId": providerID}},
		"cài đặt trần âm":              {"PUT", "/api/settings", map[string]any{"dailyTokenCap": -1}},
		"cài đặt chạy cùng lúc bằng 0": {"PUT", "/api/settings", map[string]any{"maxConcurrency": 0}},
		"bình luận trống":              {"POST", "/api/tasks/1/comments", map[string]any{"body": " "}},
		"xóa provider Claude Code":     {"DELETE", "/api/providers/" + itoa(providerID), nil},
	} {
		var body map[string]string
		if code := e.call(tc.method, tc.path, tc.body, &body); code != http.StatusBadRequest || body["error"] == "" {
			t.Errorf("%s: muốn 400 kèm thông báo, nhận %d %v", name, code, body)
		}
	}
	if code := e.call("GET", "/api/tasks/999", nil, nil); code != http.StatusNotFound {
		t.Errorf("task không tồn tại: %d", code)
	}
	if code := e.call("POST", "/api/tasks/999/run", nil, nil); code != http.StatusNotFound {
		t.Errorf("chạy task không tồn tại: %d", code)
	}
	if code := e.call("GET", "/api/khong-co", nil, nil); code != http.StatusNotFound {
		t.Errorf("API không tồn tại: %d", code)
	}
}

func TestProvidersNeverReturnTheKey(t *testing.T) {
	e := newEnv(t)
	var raw json.RawMessage
	code := e.call("POST", "/api/providers", map[string]any{
		"name": "Hub", "baseUrl": "https://hub.example/v1/", "apiKey": "sk-bi-mat", "models": []string{" a ", "b"}, "priceIn": 1.5, "priceOut": 6,
	}, &raw)
	if code != http.StatusCreated || strings.Contains(string(raw), "sk-bi-mat") {
		t.Fatalf("tạo provider: HTTP %d %s", code, raw)
	}
	var p store.Provider
	json.Unmarshal(raw, &p)
	if !p.HasKey || p.BaseURL != "https://hub.example/v1" || len(p.Models) != 2 || p.Models[0] != "a" || p.Kind != store.KindOpenAI {
		t.Fatalf("provider: %+v", p)
	}
	e.call("GET", "/api/providers", nil, &raw)
	if strings.Contains(string(raw), "sk-bi-mat") {
		t.Fatalf("danh sách provider làm lộ key: %s", raw)
	}
	// Sửa mà không gửi key: key cũ được giữ.
	code = e.call("PUT", "/api/providers/"+itoa(p.ID), map[string]any{"name": "Hub 2", "baseUrl": "https://hub.example/v1", "models": []string{"a"}}, &p)
	if code != http.StatusOK || p.Name != "Hub 2" || !p.HasKey {
		t.Fatalf("sửa provider: HTTP %d %+v", code, p)
	}
	if stored, _ := e.st.GetProvider(context.Background(), p.ID); stored.APIKey != "sk-bi-mat" {
		t.Fatalf("key trong database bị đổi: %q", stored.APIKey)
	}
	if code := e.call("DELETE", "/api/providers/"+itoa(p.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa provider chưa dùng: %d", code)
	}
}

func TestSchedulesAndSettings(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()

	var sc store.Schedule
	code := e.call("POST", "/api/schedules", map[string]any{
		"name": "sáng", "cron": "0 8 * * 1-5", "prompt": "tổng hợp", "projectId": projectID, "providerId": providerID, "enabled": true,
	}, &sc)
	if code != http.StatusCreated || sc.NextRunAt == nil || !sc.NextRunAt.After(time.Now()) || sc.Model != "sonnet" {
		t.Fatalf("tạo lịch: HTTP %d %+v", code, sc)
	}
	code = e.call("PUT", "/api/schedules/"+itoa(sc.ID), map[string]any{
		"name": "sáng", "cron": "0 8 * * 1-5", "prompt": "tổng hợp", "projectId": projectID, "providerId": providerID, "enabled": false,
	}, &sc)
	if code != http.StatusOK || sc.Enabled || sc.NextRunAt != nil {
		t.Fatalf("tắt lịch: HTTP %d %+v", code, sc)
	}
	var fired store.Task
	if code := e.call("POST", "/api/schedules/"+itoa(sc.ID)+"/run", nil, &fired); code != http.StatusOK || fired.ScheduleID == nil || fired.Prompt != "tổng hợp" {
		t.Fatalf("chạy lịch ngay: HTTP %d %+v", code, fired)
	}
	e.waitStatus(fired.ID, store.StatusReview)
	if code := e.call("DELETE", "/api/projects/"+itoa(projectID), nil, nil); code != http.StatusConflict {
		t.Fatalf("xóa project đang dùng: %d", code)
	}
	if code := e.call("DELETE", "/api/schedules/"+itoa(sc.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("xóa lịch: %d", code)
	}

	var set store.Settings
	e.call("GET", "/api/settings", nil, &set)
	if set != store.DefaultSettings() {
		t.Fatalf("cài đặt mặc định: %+v", set)
	}
	// Gửi một phần: các trường khác giữ nguyên.
	if code := e.call("PUT", "/api/settings", map[string]any{"dailyTokenCap": 0, "claudeAllTools": false, "claudeChrome": true}, &set); code != http.StatusOK {
		t.Fatalf("lưu cài đặt: %d", code)
	}
	want := store.DefaultSettings()
	want.DailyTokenCap, want.ClaudeAllTools, want.ClaudeChrome = 0, false, true
	if set != want {
		t.Fatalf("cài đặt sau khi lưu: %+v", set)
	}
}

func TestGuardBlocksCrossSiteRequests(t *testing.T) {
	e := newEnv(t)
	do := func(method, path string, mutate func(*http.Request)) int {
		req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(`{"title":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		mutate(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := do("GET", "/api/tasks", func(r *http.Request) { r.Host = "evil.example" }); code != http.StatusForbidden {
		t.Errorf("Host lạ: muốn 403, nhận %d", code)
	}
	if code := do("GET", "/api/tasks", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); code != http.StatusForbidden {
		t.Errorf("Origin lạ: muốn 403, nhận %d", code)
	}
	if code := do("POST", "/api/tasks/1/accept", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); code != http.StatusUnsupportedMediaType {
		t.Errorf("POST không phải JSON: muốn 415, nhận %d", code)
	}
	if code := do("GET", "/api/tasks", func(r *http.Request) { r.Header.Set("Origin", "http://localhost:5173") }); code != http.StatusOK {
		t.Errorf("Origin localhost (Vite dev): muốn 200, nhận %d", code)
	}
}

func TestSPAFallback(t *testing.T) {
	e := newEnv(t)
	get := func(path string) (int, string) {
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var sb strings.Builder
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			sb.WriteString(sc.Text())
		}
		return resp.StatusCode, sb.String()
	}
	if code, body := get("/assets/app.js"); code != 200 || body != "console.log(1)" {
		t.Errorf("file tĩnh: %d %q", code, body)
	}
	if code, body := get("/tasks/12"); code != 200 || !strings.Contains(body, "<title>Workbench</title>") {
		t.Errorf("đường dẫn của SPA phải trả index.html: %d %q", code, body)
	}

	st, _ := store.Open(filepath.Join(t.TempDir(), "w.db"))
	defer st.Close()
	eng, _ := engine.New(st, t.TempDir(), nil)
	empty := httptest.NewServer(New(st, eng, fstest.MapFS{}, nil, nil))
	defer empty.Close()
	resp, err := http.Get(empty.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("chưa build giao diện: muốn 503, nhận %d", resp.StatusCode)
	}
}

// Xóa nhiều task một lần: task xóa được thì xóa (kể cả cặp task chờ nhau cùng nằm trong danh sách), task không xóa được
// thì để nguyên và được báo lại kèm lý do.
func TestDeleteManyTasks(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	create := func(body map[string]any) store.Task {
		t.Helper()
		var task store.Task
		if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", body["title"], code)
		}
		return task
	}
	first := create(map[string]any{"title": "Việc trước"})
	second := create(map[string]any{"title": "Việc sau", "dependsOn": []int64{first.ID}})
	keep := create(map[string]any{"title": "Giữ lại"})
	ran := create(map[string]any{"title": "Đã chạy", "assignee": "agent", "projectId": projectID, "providerId": providerID, "status": "doing"})
	e.waitStatus(ran.ID, store.StatusReview)

	var bad struct{ Error string }
	if code := e.call("POST", "/api/tasks/delete", map[string]any{"ids": []int64{}}, &bad); code != http.StatusBadRequest || bad.Error == "" {
		t.Fatalf("danh sách rỗng: HTTP %d %q", code, bad.Error)
	}

	var out struct {
		Deleted []int64         `json:"deleted"`
		Failed  []deleteFailure `json:"failed"`
	}
	// "Việc trước" đứng trước task đang chờ nó, lại bị lặp lại; 99999 không tồn tại.
	ids := []int64{first.ID, second.ID, ran.ID, 99999, first.ID}
	if code := e.call("POST", "/api/tasks/delete", map[string]any{"ids": ids}, &out); code != http.StatusOK {
		t.Fatalf("xóa nhiều: HTTP %d", code)
	}
	if len(out.Deleted) != 2 || out.Deleted[0] != second.ID || out.Deleted[1] != first.ID {
		t.Fatalf("phải xóa được cả hai task chờ nhau: %v", out.Deleted)
	}
	if len(out.Failed) != 2 || out.Failed[0].ID != ran.ID || out.Failed[0].Title != "Đã chạy" || !strings.Contains(out.Failed[0].Reason, "đã có lần chạy") ||
		out.Failed[1].ID != 99999 || !strings.Contains(out.Failed[1].Reason, "không còn tồn tại") {
		t.Fatalf("task không xóa được: %+v", out.Failed)
	}
	for id, want := range map[int64]int{first.ID: http.StatusNotFound, second.ID: http.StatusNotFound, ran.ID: http.StatusOK, keep.ID: http.StatusOK} {
		if code := e.call("GET", "/api/tasks/"+itoa(id), nil, nil); code != want {
			t.Errorf("task #%d sau khi xóa nhiều: HTTP %d, muốn %d", id, code, want)
		}
	}
	activity, _ := e.st.ListActivity(context.Background(), 10)
	logged := 0
	for _, a := range activity {
		if strings.HasPrefix(a.Message, "Xóa task #") {
			logged++
		}
	}
	if logged != 2 {
		t.Errorf("mỗi task bị xóa phải có một dòng nhật ký: %d", logged)
	}
}
