package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

type crewList struct {
	Crews   []store.Crew      `json:"crews"`
	Runtime runner.CrewStatus `json:"runtime"`
}

// fakeCrewEnv là môi trường chạy cụm chưa cài: bấm cài thì chuyển sang đang cài, bấm lần nữa thì bị từ chối.
type fakeCrewEnv struct{ installing bool }

func (f *fakeCrewEnv) Status() runner.CrewStatus {
	if f.installing {
		return runner.CrewStatus{Installing: true, Message: "Đang cài môi trường chạy cụm agent.", Log: "Resolved 3 packages"}
	}
	return runner.CrewStatus{Message: "Chưa cài môi trường chạy cụm agent. Chạy: uv sync", CanInstall: true}
}

func (f *fakeCrewEnv) Install() error {
	if f.installing {
		return errors.New("Đang cài môi trường rồi, hãy chờ lần cài này xong.")
	}
	f.installing = true
	return nil
}

func crewBody(name string, providerID int64) map[string]any {
	return map[string]any{
		"name": name, "description": "Code rồi review", "providerId": providerID,
		"agents": []map[string]any{
			{"key": "coder", "role": " Lập trình viên ", "goal": "Viết code", "tools": []string{"write", "read", "read"}},
			{"key": "rev", "role": "Người review", "model": "m2", "tools": []string{"read"}},
		},
		"steps": []map[string]any{
			{"agent": "coder", "description": "Làm {yeu_cau}", "expectedOutput": "Tóm tắt"},
			{"agent": "rev", "description": "Review"},
		},
	}
}

func TestCrewsOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, claudeID, repo := e.seed()
	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}

	var list crewList
	if code := e.call("GET", "/api/crews", nil, &list); code != 200 || list.Crews == nil || len(list.Crews) != 0 || !list.Runtime.Ready {
		t.Fatalf("danh sách cụm ban đầu: %d %+v", code, list)
	}

	// Tạo: dữ liệu được chuẩn hóa, model trống lấy model đầu của provider.
	var dev store.Crew
	if code := e.call("POST", "/api/crews", crewBody("  Dev-UAT ", hub.ID), &dev); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}
	if dev.Name != "Dev-UAT" || dev.Model != "m1" || dev.ProviderName != "hub" || dev.Agents[0].Role != "Lập trình viên" ||
		strings.Join(dev.Agents[0].Tools, ",") != "read,write" || len(dev.Steps) != 2 {
		t.Fatalf("cụm vừa tạo: %+v", dev)
	}

	// Kiểm tra dữ liệu.
	bad := func(want string, change func(b map[string]any)) {
		t.Helper()
		body := crewBody("Cụm khác", hub.ID)
		change(body)
		var out struct{ Error string }
		if code := e.call("POST", "/api/crews", body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, want) {
			t.Errorf("muốn 400 chứa %q, nhận %d %q", want, code, out.Error)
		}
	}
	bad("Thiếu tên cụm", func(b map[string]any) { b["name"] = "  " })
	bad("Mỗi cụm cần một tên riêng", func(b map[string]any) { b["name"] = "dev-uat" })
	bad("provider có sẵn", func(b map[string]any) { b["providerId"] = 9999 })
	bad("ít nhất một agent", func(b map[string]any) { b["agents"] = []any{} })
	bad("ít nhất một bước", func(b map[string]any) { b["steps"] = []any{} })
	bad("chưa có vai trò", func(b map[string]any) { b["agents"].([]map[string]any)[0]["role"] = "" })
	bad("bị trùng", func(b map[string]any) { b["agents"].([]map[string]any)[1]["key"] = "coder" })
	bad("mã không hợp lệ", func(b map[string]any) { b["agents"].([]map[string]any)[0]["key"] = "Có Dấu" })
	bad("quyền không hợp lệ", func(b map[string]any) { b["agents"].([]map[string]any)[0]["tools"] = []string{"read", "root"} })
	bad("chưa chọn agent phụ trách", func(b map[string]any) { b["steps"].([]map[string]any)[1]["agent"] = "ai-do" })
	bad("chưa có mô tả", func(b map[string]any) { b["steps"].([]map[string]any)[0]["description"] = " " })
	bad("không tồn tại", func(b map[string]any) { b["calls"] = []int64{9999} })

	// Cụm thứ hai được gọi cụm đầu; sửa thì giữ được tên của chính nó và không tự gọi mình.
	body := crewBody("Kiểm thử", hub.ID)
	body["calls"] = []int64{dev.ID, dev.ID}
	var qa store.Crew
	if code := e.call("POST", "/api/crews", body, &qa); code != http.StatusCreated || len(qa.Calls) != 1 || qa.Calls[0] != dev.ID {
		t.Fatalf("cụm gọi cụm khác: %d %+v", code, qa)
	}
	body["description"], body["calls"] = "mới", []int64{qa.ID}
	var out struct{ Error string }
	if code := e.call("PUT", "/api/crews/"+itoa(qa.ID), body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, "không tự gọi chính nó") {
		t.Fatalf("tự gọi: %d %q", code, out.Error)
	}
	body["calls"] = []int64{}
	if code := e.call("PUT", "/api/crews/"+itoa(qa.ID), body, &qa); code != 200 || qa.Description != "mới" || len(qa.Calls) != 0 || qa.Name != "Kiểm thử" {
		t.Fatalf("sửa cụm: %d %+v", code, qa)
	}
	if code := e.call("PUT", "/api/crews/9999", body, nil); code != http.StatusNotFound {
		t.Fatalf("sửa cụm không tồn tại: HTTP %d", code)
	}

	// Giao task cho cụm: provider và model của task bị bỏ, cụm chạy và trả kết quả về chờ duyệt.
	var bare struct{ Error string }
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "x", "assignee": "crew", "projectId": projectID, "crewId": 9999}, &bare); code != http.StatusBadRequest || !strings.Contains(bare.Error, "cụm agent có sẵn") {
		t.Fatalf("cụm không tồn tại: %d %q", code, bare.Error)
	}
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "x", "assignee": "crew", "crewId": dev.ID}, &bare); code != http.StatusBadRequest || !strings.Contains(bare.Error, "cần chọn project") {
		t.Fatalf("thiếu project: %d %q", code, bare.Error)
	}
	var made struct {
		store.Task
	}
	// Không nói người nhận nhưng có cụm: hiểu là giao cho cụm.
	code := e.call("POST", "/api/tasks", map[string]any{"title": "Phát triển API", "prompt": "viết api chào hỏi", "projectId": projectID, "crewId": dev.ID, "providerId": claudeID, "model": "opus", "run": true}, &made)
	if code != http.StatusCreated || made.Assignee != store.AssigneeCrew || made.CrewID == nil || *made.CrewID != dev.ID || made.CrewName != "Dev-UAT" || made.ProviderID != nil || made.Model != "" {
		t.Fatalf("task giao cho cụm: %d %+v", code, made.Task)
	}
	d := e.waitStatus(made.ID, store.StatusReview)
	if len(d.Runs) != 1 || d.Runs[0].ProviderName != "cụm Dev-UAT" || d.Runs[0].Model != "m1" {
		t.Fatalf("lần chạy của cụm: %+v", d.Runs)
	}

	// Cụm đang có task thì không xóa được; bỏ task rồi (vẫn tham chiếu) cũng vậy. Cụm không có task thì xóa được.
	if code := e.call("DELETE", "/api/crews/"+itoa(dev.ID), nil, &out); code != http.StatusConflict || !strings.Contains(out.Error, "đang được task") {
		t.Fatalf("xóa cụm đang dùng: %d %q", code, out.Error)
	}
	if code := e.call("DELETE", "/api/crews/"+itoa(qa.ID), nil, nil); code != 200 {
		t.Fatalf("xóa cụm không dùng: HTTP %d", code)
	}
	e.call("GET", "/api/crews", nil, &list)
	if len(list.Crews) != 1 || list.Crews[0].ID != dev.ID {
		t.Fatalf("danh sách sau khi xóa: %+v", list.Crews)
	}
	// Provider đang được cụm dùng cũng không xóa được.
	if code := e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil); code != http.StatusConflict {
		t.Fatalf("xóa provider đang được cụm dùng: HTTP %d", code)
	}

	// Đổi task sang tự làm thì cụm bị gỡ khỏi task.
	var own struct{ store.Task }
	e.call("POST", "/api/tasks", map[string]any{"title": "của tôi", "assignee": "crew", "projectId": projectID, "crewId": dev.ID}, &own)
	var changed detail
	if code := e.call("PATCH", "/api/tasks/"+itoa(own.ID), map[string]any{"assignee": "me"}, &changed); code != 200 || changed.Task.CrewID != nil || changed.Task.Assignee != store.AssigneeMe {
		t.Fatalf("đổi sang tự làm: %d %+v", code, changed.Task.Task)
	}
	_ = repo
}

func TestCrewRuntimeStatusIsReported(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng, _ := engine.New(st, t.TempDir(), nil)
	srv := httptest.NewServer(New(st, eng, fstest.MapFS{}, &fakeCrewEnv{}, nil))
	defer srv.Close()
	e := &env{t: t, srv: srv, st: st}
	var list crewList
	if code := e.call("GET", "/api/crews", nil, &list); code != 200 || list.Runtime.Ready || !list.Runtime.CanInstall || !strings.Contains(list.Runtime.Message, "uv sync") {
		t.Fatalf("trạng thái môi trường: %d %+v", code, list.Runtime)
	}

	// Bấm cài: trả về ngay tình trạng đang cài, và các lần hỏi lại thấy cùng tình trạng đó kèm log.
	var rt runner.CrewStatus
	if code := e.call("POST", "/api/crews/runtime/install", nil, &rt); code != 200 || !rt.Installing || rt.Ready {
		t.Fatalf("bắt đầu cài: %d %+v", code, rt)
	}
	rt = runner.CrewStatus{}
	if code := e.call("GET", "/api/crews/runtime", nil, &rt); code != 200 || !rt.Installing || rt.Log == "" {
		t.Fatalf("theo dõi lần cài: %d %+v", code, rt)
	}
	// Bấm lần nữa khi đang cài thì bị từ chối kèm lý do, không phải lỗi máy chủ.
	var bad map[string]string
	if code := e.call("POST", "/api/crews/runtime/install", nil, &bad); code != 400 || !strings.Contains(bad["error"], "Đang cài") {
		t.Fatalf("cài hai lần: %d %v", code, bad)
	}
}

// Lịch chọn được cụm agent và skill: provider và model gửi kèm bị bỏ qua, skill không có trong thư viện bị loại.
func TestScheduleForCrewAndSkillsOverHTTP(t *testing.T) {
	e := newEnv(t)
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}
	var crew store.Crew
	if code := e.call("POST", "/api/crews", crewBody("Dev-UAT", hub.ID), &crew); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}
	if code := e.call("POST", "/api/skills", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil); code != http.StatusCreated {
		t.Fatalf("tạo skill: HTTP %d", code)
	}

	body := map[string]any{
		"name": "rà soát", "cron": "@weekly", "prompt": "rà soát code", "projectId": projectID, "enabled": true,
		"crewId": crew.ID, "providerId": claudeID, "model": "opus", "skills": []string{"viet-api", "khong-co"}, "skillsRequired": true,
	}
	var sc store.Schedule
	if code := e.call("POST", "/api/schedules", body, &sc); code != http.StatusCreated {
		t.Fatalf("tạo lịch cho cụm: HTTP %d", code)
	}
	if sc.CrewID != crew.ID || sc.CrewName != "Dev-UAT" || sc.ProviderID != 0 || sc.Model != "" || len(sc.Skills) != 1 || sc.Skills[0] != "viet-api" || !sc.SkillsMust {
		t.Fatalf("lịch cho cụm: %+v", sc)
	}

	var out struct{ Error string }
	body["crewId"] = 9999
	if code := e.call("POST", "/api/schedules", body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, "cụm agent có sẵn") {
		t.Fatalf("cụm không tồn tại: %d %q", code, out.Error)
	}
	body["crewId"], body["providerId"] = 0, 0
	if code := e.call("POST", "/api/schedules", body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, "provider hoặc một cụm agent") {
		t.Fatalf("không chọn ai: %d %q", code, out.Error)
	}

	var fired store.Task
	if code := e.call("POST", "/api/schedules/"+itoa(sc.ID)+"/run", nil, &fired); code != http.StatusOK {
		t.Fatalf("chạy lịch ngay: HTTP %d", code)
	}
	if fired.Assignee != store.AssigneeCrew || fired.CrewID == nil || *fired.CrewID != crew.ID || len(fired.Skills) != 1 || fired.Skills[0] != "viet-api" || !fired.SkillsMust {
		t.Fatalf("task do lịch tạo: %+v", fired)
	}
	e.waitStatus(fired.ID, store.StatusReview)
	if code := e.call("DELETE", "/api/crews/"+itoa(crew.ID), nil, nil); code != http.StatusConflict {
		t.Fatalf("xóa cụm đang được lịch và task dùng: HTTP %d", code)
	}

	// Chuyển lịch về agent đơn, bỏ skill: model trống lấy model đầu của provider, "bắt buộc" tự tắt.
	body["providerId"], body["model"], body["skills"] = claudeID, "", []string{}
	if code := e.call("PUT", "/api/schedules/"+itoa(sc.ID), body, &sc); code != http.StatusOK {
		t.Fatalf("sửa lịch: HTTP %d", code)
	}
	if sc.CrewID != 0 || sc.CrewName != "" || sc.ProviderID != claudeID || sc.Model != "sonnet" || sc.Skills == nil || len(sc.Skills) != 0 || sc.SkillsMust {
		t.Fatalf("lịch sau khi chuyển về agent: %+v", sc)
	}
}

// Cụm có project chung: task và lịch giao cho cụm tự lấy project của cụm; cụm đổi project thì task chưa chạy đi theo,
// task agent đã bắt đầu làm ở lại project cũ mà vẫn sửa được; project đang được cụm dùng thì không xóa được.
func TestCrewProjectOverHTTP(t *testing.T) {
	e := newEnv(t)
	shopID, _, _ := e.seed()
	var blog store.Project
	if code := e.call("POST", "/api/projects", map[string]any{"name": "blog", "repoPath": testutil.NewRepo(t)}, &blog); code != http.StatusCreated {
		t.Fatalf("tạo project thứ hai: HTTP %d", code)
	}
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub)

	var out struct{ Error string }
	body := crewBody("Dev-UAT", hub.ID)
	body["projectId"] = 9999
	if code := e.call("POST", "/api/crews", body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, "project có sẵn cho cụm") {
		t.Fatalf("cụm chọn project không tồn tại: %d %q", code, out.Error)
	}
	body["projectId"] = blog.ID
	var crew store.Crew
	if code := e.call("POST", "/api/crews", body, &crew); code != http.StatusCreated || crew.ProjectID != blog.ID || crew.ProjectName != "blog" {
		t.Fatalf("tạo cụm có project: %d %+v", code, crew)
	}

	// Task giao cho cụm: project gửi lên bị thay bằng project của cụm; không gửi project cũng tạo được.
	var ran, waiting struct{ store.Task }
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "chạy ngay", "projectId": shopID, "crewId": crew.ID, "run": true}, &ran); code != http.StatusCreated || ran.ProjectID == nil || *ran.ProjectID != blog.ID {
		t.Fatalf("task theo project của cụm: %d %+v", code, ran.Task)
	}
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "để đó", "crewId": crew.ID}, &waiting); code != http.StatusCreated || waiting.ProjectID == nil || *waiting.ProjectID != blog.ID {
		t.Fatalf("task không gửi project: %d %+v", code, waiting.Task)
	}
	e.waitStatus(ran.ID, store.StatusReview)

	// Lịch giao cho cụm cũng theo project của cụm.
	var sc store.Schedule
	schedule := map[string]any{"name": "rà soát", "cron": "@weekly", "prompt": "rà soát code", "projectId": shopID, "crewId": crew.ID, "enabled": false}
	if code := e.call("POST", "/api/schedules", schedule, &sc); code != http.StatusCreated || sc.ProjectID != blog.ID {
		t.Fatalf("lịch theo project của cụm: %d %+v", code, sc)
	}

	// Cụm đổi project: task chưa chạy đi theo, task đã chạy ở lại và vẫn sửa được tiêu đề.
	body["projectId"] = shopID
	if code := e.call("PUT", "/api/crews/"+itoa(crew.ID), body, &crew); code != http.StatusOK || crew.ProjectID != shopID {
		t.Fatalf("đổi project của cụm: %d %+v", code, crew)
	}
	var d detail
	if e.call("GET", "/api/tasks/"+itoa(waiting.ID), nil, &d); d.Task.ProjectID == nil || *d.Task.ProjectID != shopID {
		t.Fatalf("task chưa chạy phải đi theo cụm: %+v", d.Task.ProjectID)
	}
	if code := e.call("PATCH", "/api/tasks/"+itoa(ran.ID), map[string]any{"title": "đổi tên"}, &d); code != http.StatusOK || d.Task.Title != "đổi tên" || d.Task.ProjectID == nil || *d.Task.ProjectID != blog.ID {
		t.Fatalf("task đã chạy ở lại project cũ và vẫn sửa được: %d %+v", code, d.Task.Task)
	}
	var fired store.Task
	if code := e.call("POST", "/api/schedules/"+itoa(sc.ID)+"/run", nil, &fired); code != http.StatusOK || fired.ProjectID == nil || *fired.ProjectID != shopID {
		t.Fatalf("task do lịch tạo theo project hiện tại của cụm: %d %+v", code, fired)
	}
	e.waitStatus(fired.ID, store.StatusReview)

	if code := e.call("DELETE", "/api/projects/"+itoa(shopID), nil, &out); code != http.StatusConflict {
		t.Fatalf("xóa project đang được cụm dùng: HTTP %d %q", code, out.Error)
	}

	// Cụm bỏ chọn project: task lại tự chọn project như trước.
	body["projectId"] = 0
	if code := e.call("PUT", "/api/crews/"+itoa(crew.ID), body, &crew); code != http.StatusOK || crew.ProjectID != 0 {
		t.Fatalf("bỏ project của cụm: %d %+v", code, crew)
	}
	var own struct{ store.Task }
	if code := e.call("POST", "/api/tasks", map[string]any{"title": "tự chọn", "projectId": blog.ID, "crewId": crew.ID}, &own); code != http.StatusCreated || own.ProjectID == nil || *own.ProjectID != blog.ID {
		t.Fatalf("cụm không có project thì task tự chọn: %d %+v", code, own.Task)
	}
}

// Bước chạy phiên riêng: cụm chạy bằng Claude Code giữ lựa chọn này, cụm chạy bằng provider chuẩn OpenAI thì bỏ vì nó
// không có phiên nào.
func TestCrewStepOwnSessionOverHTTP(t *testing.T) {
	e := newEnv(t)
	_, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub)

	for _, c := range []struct {
		name     string
		provider int64
		want     bool
	}{{"Claude", claudeID, true}, {"Hub", hub.ID, false}} {
		body := crewBody(c.name, c.provider)
		for _, a := range body["agents"].([]map[string]any) {
			delete(a, "model")
		}
		body["steps"].([]map[string]any)[1]["fresh"] = true
		var crew store.Crew
		if code := e.call("POST", "/api/crews", body, &crew); code != http.StatusCreated {
			t.Fatalf("tạo cụm %s: HTTP %d", c.name, code)
		}
		if crew.Steps[0].Fresh || crew.Steps[1].Fresh != c.want {
			t.Fatalf("cụm %s: bước chạy phiên riêng %v, cần %v: %+v", c.name, crew.Steps[1].Fresh, c.want, crew.Steps)
		}
	}
}

// Bước chấm của cụm: số vòng sửa từ 1 tới 5, mỗi cụm một bước chấm, và sau nó phải còn bước để sửa.
func TestCrewCheckStepOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1", "m2"}}, &hub)

	steps := func(rounds ...int) []map[string]any {
		out := []map[string]any{}
		for i, r := range rounds {
			out = append(out, map[string]any{"agent": []string{"coder", "rev"}[i%2], "description": "việc " + itoa(int64(i+1)), "rounds": r})
		}
		return out
	}
	for _, c := range []struct {
		rounds []int
		want   string
	}{
		{[]int{0, 6, 0}, "phải từ 1 tới 5"},
		{[]int{0, -1, 0}, "phải từ 1 tới 5"},
		{[]int{0, 2, 1, 0}, "chỉ có một bước chấm"},
		{[]int{0, 0, 2}, "ít nhất một bước đứng sau nó"},
	} {
		body := crewBody("Hỏng", hub.ID)
		body["steps"] = steps(c.rounds...)
		var out struct{ Error string }
		if code := e.call("POST", "/api/crews", body, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, c.want) {
			t.Fatalf("bước chấm %v: HTTP %d %q, cần lỗi có %q", c.rounds, code, out.Error, c.want)
		}
	}

	body := crewBody("Viết soát sửa", hub.ID)
	body["steps"] = steps(0, 3, 0)
	var crew store.Crew
	if code := e.call("POST", "/api/crews", body, &crew); code != http.StatusCreated || crew.Steps[1].Rounds != 3 || crew.Steps[0].Rounds != 0 {
		t.Fatalf("tạo cụm có bước chấm: HTTP %d %+v", code, crew.Steps)
	}
	var list struct{ Crews []store.Crew }
	if e.call("GET", "/api/crews", nil, &list); len(list.Crews) != 1 || len(list.Crews[0].Steps) != 3 || list.Crews[0].Steps[1].Rounds != 3 {
		t.Fatalf("đọc lại cụm: %+v", list.Crews)
	}
}
