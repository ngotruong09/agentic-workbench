package redmine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"workbench/internal/mcpkit"
)

const testKey = "khoa-thu-bi-mat"

// fakeRedmine đóng vai REST API của Redmine 5: cùng đường dẫn, cùng dạng JSON, cùng cách chia trang và cùng cách báo
// lỗi (thân trống, riêng lỗi dữ liệu có danh sách errors). Nó nằm dưới /rm để thử cả trang không đặt ở gốc máy chủ.
type fakeRedmine struct {
	mu      sync.Mutex
	issues  []map[string]any
	calls   []string // các lời gọi đã nhận: "METHOD đường-dẫn?tham-số"
	sent    []string // thân của các lần POST và PUT, theo thứ tự
	admin   bool     // tài khoản là quản trị: đọc được /custom_fields.json
	restOff bool     // trang chưa bật REST API
	old     bool     // Redmine cũ, chưa có API tìm kiếm
}

func ref(id int, name string) map[string]any { return map[string]any{"id": id, "name": name} }

var (
	fakeStatuses   = []any{map[string]any{"id": 1, "name": "New", "is_closed": false}, map[string]any{"id": 2, "name": "In Progress", "is_closed": false}, map[string]any{"id": 5, "name": "Closed", "is_closed": true}}
	fakeTrackers   = []any{ref(1, "Bug"), ref(2, "Feature"), ref(3, "Support")}
	fakePriorities = []any{map[string]any{"id": 1, "name": "Low", "is_default": false}, map[string]any{"id": 2, "name": "Normal", "is_default": true}, ref(3, "High")}
	fakeProjects   = []any{
		map[string]any{"id": 1, "name": "Core Banking", "identifier": "core-banking", "description": "Hệ thống lõi", "status": 1},
		map[string]any{"id": 2, "name": "Mobile App", "identifier": "mobile-app", "parent": ref(1, "Core Banking"), "status": 1},
		map[string]any{"id": 3, "name": "Hệ thống Thẻ", "identifier": "the", "status": 5},
	}
)

func newFake() *fakeRedmine {
	f := &fakeRedmine{}
	for i := 1; i <= 60; i++ {
		issue := map[string]any{
			"id": i, "subject": fmt.Sprintf("Issue số %d", i), "description": "Mô tả thường.",
			"project": ref(1, "Core Banking"), "tracker": ref(1, "Bug"), "status": ref(1, "New"), "priority": ref(2, "Normal"),
			"author": ref(5, "Trần Lan"), "created_on": "2026-12-01T01:00:00Z", "updated_on": "2026-12-20T01:00:00Z",
		}
		if i%2 == 0 {
			issue["project"] = ref(2, "Mobile App")
		}
		if i%4 == 0 {
			issue["tracker"] = ref(2, "Feature")
		}
		if i%5 == 0 {
			issue["status"] = ref(5, "Closed")
		} else if i%3 == 0 {
			issue["status"] = ref(2, "In Progress")
		}
		if i%6 == 0 {
			issue["assigned_to"] = ref(9, "Người Thử")
		}
		f.issues = append(f.issues, issue)
	}
	it := f.issues[6] // issue #7
	it["subject"], it["assigned_to"] = "Lỗi đăng nhập trên trang chủ", ref(6, "Lê Minh")
	it["description"] = "Khách báo không đăng nhập được bằng OTP."
	it["category"], it["fixed_version"], it["parent"] = ref(11, "Giao diện"), ref(4, "1.2"), map[string]any{"id": 3}
	it["due_date"], it["done_ratio"], it["is_private"] = "2026-12-31", 40, true
	it["custom_fields"] = []any{
		map[string]any{"id": 5, "name": "Môi trường", "value": "UAT"},
		map[string]any{"id": 7, "name": "Kênh", "multiple": true, "value": []any{"Web", "App"}},
		map[string]any{"id": 8, "name": "Mã khách", "value": ""},
	}
	return f
}

// detail là issue #7 kèm những phần chỉ có khi đọc riêng một issue.
func (f *fakeRedmine) detail() map[string]any {
	d := map[string]any{}
	for k, v := range f.issues[6] {
		d[k] = v
	}
	journals := []any{}
	for n := 1; n <= 70; n++ {
		j := map[string]any{"id": n, "user": ref(5, "Trần Lan"), "notes": fmt.Sprintf("ghi chú %d", n), "created_on": "2026-12-02T01:00:00Z", "private_notes": false, "details": []any{}}
		switch n {
		case 62:
			j["notes"] = ""
			j["details"] = []any{map[string]any{"property": "attr", "name": "status_id", "old_value": "1", "new_value": "2"}}
		case 64:
			j["notes"] = "đã giao cho Minh"
			j["details"] = []any{
				map[string]any{"property": "attr", "name": "assigned_to_id", "old_value": nil, "new_value": "6"},
				map[string]any{"property": "cf", "name": "5", "old_value": "DEV", "new_value": "UAT"},
				map[string]any{"property": "attachment", "name": "31", "old_value": nil, "new_value": "man-hinh.png"},
				map[string]any{"property": "attr", "name": "description", "old_value": strings.Repeat("cũ ", 500), "new_value": strings.Repeat("mới ", 500)},
				map[string]any{"property": "attr", "name": "priority_id", "old_value": "2", "new_value": "3"},
			}
		case 66:
			j["notes"] = "" // không ghi chú, không thay đổi: bỏ qua
		case 70:
			j["notes"], j["private_notes"] = strings.Repeat("dài ", 4000), true
		}
		journals = append(journals, j)
	}
	d["journals"] = journals
	d["attachments"] = []any{map[string]any{"id": 31, "filename": "man-hinh.png", "filesize": 2048, "content_type": "image/png", "description": "màn hình lỗi",
		"content_url": "https://rm.example.com/attachments/download/31/man-hinh.png", "author": ref(5, "Trần Lan"), "created_on": "2026-12-02T01:00:00Z"}}
	d["relations"] = []any{
		map[string]any{"id": 1, "issue_id": 7, "issue_to_id": 9, "relation_type": "blocks", "delay": nil},
		map[string]any{"id": 2, "issue_id": 3, "issue_to_id": 7, "relation_type": "relates", "delay": nil},
	}
	d["children"] = []any{map[string]any{"id": 21, "tracker": ref(1, "Bug"), "subject": "Issue số 21"}}
	d["watchers"] = []any{ref(5, "Trần Lan")}
	d["spent_hours"] = 1.5
	return d
}

func statusClosed(it map[string]any) bool {
	return fmt.Sprint(it["status"].(map[string]any)["id"]) == "5"
}

func idOf(v any) string {
	m, _ := v.(map[string]any)
	if m == nil {
		return ""
	}
	return fmt.Sprint(m["id"])
}

func (f *fakeRedmine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const root = "/rm"
	if !strings.HasPrefix(r.URL.Path, root+"/") || !strings.HasSuffix(r.URL.Path, ".json") {
		http.Redirect(w, r, root+"/login", http.StatusFound)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restOff {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Header.Get("X-Redmine-API-Key") != testKey {
		w.Header().Set("WWW-Authenticate", `Basic realm="Redmine API"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, root)
	query, _ := url.QueryUnescape(r.URL.RawQuery)
	f.calls = append(f.calls, r.Method+" "+path+"?"+query)
	q := r.URL.Query()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	// paged trả một danh sách theo offset và limit, như Redmine; cap là số dòng tối đa mỗi lần của danh sách đó.
	paged := func(key string, all []any, cap int) {
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			limit = 25
		}
		limit = min(limit, cap)
		start := min(offset, len(all))
		rows := all[start:min(start+limit, len(all))]
		if rows == nil {
			rows = []any{}
		}
		reply(200, map[string]any{key: rows, "total_count": len(all), "offset": offset, "limit": limit})
	}
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		raw, _ := io.ReadAll(r.Body)
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || json.Unmarshal(raw, &body) != nil {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		sorted, _ := json.Marshal(body)
		f.sent = append(f.sent, string(sorted))
		body, _ = body["issue"].(map[string]any)
	}
	switch {
	case r.Method == http.MethodGet && path == "/users/current.json":
		reply(200, map[string]any{"user": map[string]any{"id": 9, "login": "truong", "firstname": "Người", "lastname": "Thử", "admin": f.admin,
			"mail": "khong-duoc-lo@example.com", "api_key": "api-key-khong-duoc-lo", "created_on": "2020-01-01T00:00:00Z"}})
	case r.Method == http.MethodGet && path == "/projects.json":
		paged("projects", fakeProjects, 2) // mỗi lần chỉ trả 2 dòng, để thử việc đọc nhiều trang
	case r.Method == http.MethodGet && (path == "/projects/1.json" || path == "/projects/2.json"):
		p := map[string]any{}
		for k, v := range fakeProjects[int(path[10]-'1')].(map[string]any) {
			p[k] = v
		}
		p["trackers"] = []any{ref(1, "Bug"), ref(2, "Feature")}
		p["issue_categories"] = []any{ref(11, "Giao diện"), ref(12, "Báo cáo")}
		p["issue_custom_fields"] = []any{ref(5, "Môi trường"), ref(7, "Kênh")}
		reply(200, map[string]any{"project": p})
	case r.Method == http.MethodGet && path == "/projects/1/versions.json":
		reply(200, map[string]any{"versions": []any{map[string]any{"id": 4, "name": "1.2", "status": "open", "due_date": "2027-01-15"}, map[string]any{"id": 3, "name": "1.1", "status": "closed"}}, "total_count": 2})
	case r.Method == http.MethodGet && path == "/projects/1/issue_categories.json":
		reply(200, map[string]any{"issue_categories": []any{ref(11, "Giao diện"), ref(12, "Báo cáo")}, "total_count": 2})
	case r.Method == http.MethodGet && path == "/projects/1/memberships.json":
		paged("memberships", []any{
			map[string]any{"id": 1, "project": ref(1, "Core Banking"), "user": ref(5, "Trần Lan"), "roles": []any{ref(3, "Manager")}},
			map[string]any{"id": 2, "project": ref(1, "Core Banking"), "user": ref(6, "Lê Minh"), "roles": []any{ref(4, "Developer")}},
			map[string]any{"id": 3, "project": ref(1, "Core Banking"), "user": ref(8, "Lê Minh Anh"), "roles": []any{ref(4, "Developer"), ref(5, "Reporter")}},
			map[string]any{"id": 4, "project": ref(1, "Core Banking"), "group": ref(20, "Nhóm QA"), "roles": []any{ref(5, "Reporter")}},
		}, 100)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/projects/2/"):
		w.WriteHeader(http.StatusForbidden) // không có quyền xem phiên bản và thành viên của project 2
	case r.Method == http.MethodGet && path == "/custom_fields.json":
		if !f.admin {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		reply(200, map[string]any{"custom_fields": []any{
			map[string]any{"id": 5, "name": "Môi trường", "customized_type": "issue", "field_format": "list", "is_required": true,
				"possible_values": []any{map[string]any{"value": "DEV", "label": "DEV"}, map[string]any{"value": "UAT", "label": "UAT"}}},
			map[string]any{"id": 7, "name": "Kênh", "customized_type": "issue", "field_format": "list", "is_required": false, "multiple": true},
		}})
	case r.Method == http.MethodGet && path == "/trackers.json":
		reply(200, map[string]any{"trackers": fakeTrackers})
	case r.Method == http.MethodGet && path == "/issue_statuses.json":
		reply(200, map[string]any{"issue_statuses": fakeStatuses})
	case r.Method == http.MethodGet && path == "/enumerations/issue_priorities.json":
		reply(200, map[string]any{"issue_priorities": fakePriorities})
	case r.Method == http.MethodGet && path == "/queries.json":
		paged("queries", []any{
			map[string]any{"id": 7, "name": "Việc của nhóm", "is_public": true, "project_id": nil},
			map[string]any{"id": 8, "name": "Lỗi UAT", "is_public": false, "project_id": 1},
		}, 100)
	case r.Method == http.MethodGet && path == "/issues.json":
		var list []any
		for _, it := range f.issues {
			if v := q.Get("project_id"); v != "" && idOf(it["project"]) != v {
				continue
			}
			switch v := q.Get("status_id"); v {
			case "*":
			case "", "open":
				if q.Get("query_id") == "" && statusClosed(it) {
					continue
				}
			case "closed":
				if !statusClosed(it) {
					continue
				}
			default:
				if idOf(it["status"]) != v {
					continue
				}
			}
			if q.Get("query_id") == "7" && idOf(it["status"]) != "2" {
				continue
			}
			if v := q.Get("assigned_to_id"); v != "" && idOf(it["assigned_to"]) != strings.Replace(v, "me", "9", 1) {
				continue
			}
			if v := q.Get("author_id"); v != "" && idOf(it["author"]) != strings.Replace(v, "me", "9", 1) {
				continue
			}
			if v := q.Get("tracker_id"); v != "" && idOf(it["tracker"]) != v {
				continue
			}
			if v := q.Get("priority_id"); v != "" && idOf(it["priority"]) != v {
				continue
			}
			if v := q.Get("subject"); v != "" && !strings.Contains(strings.ToLower(it["subject"].(string)), strings.ToLower(strings.TrimPrefix(v, "~"))) {
				continue
			}
			list = append(list, it)
		}
		paged("issues", list, 100)
	case r.Method == http.MethodGet && path == "/issues/7.json":
		reply(200, map[string]any{"issue": f.detail()})
	case r.Method == http.MethodGet && (path == "/search.json" || path == "/projects/core-banking/search.json"):
		if f.old {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var list []any
		for _, it := range f.issues {
			if path != "/search.json" && idOf(it["project"]) != "1" {
				continue
			}
			if q.Get("open_issues") == "1" && statusClosed(it) {
				continue
			}
			hay := it["subject"].(string)
			if q.Get("titles_only") != "1" {
				hay += " " + it["description"].(string)
			}
			if !strings.Contains(strings.ToLower(hay), strings.ToLower(q.Get("q"))) {
				continue
			}
			kind := "issue"
			if statusClosed(it) {
				kind = "issue-closed"
			}
			list = append(list, map[string]any{
				"id": it["id"], "title": fmt.Sprintf("%s #%v (%s): %s", it["tracker"].(map[string]any)["name"], it["id"], it["status"].(map[string]any)["name"], it["subject"]),
				"type": kind, "url": fmt.Sprintf("https://rm.example.com/issues/%v", it["id"]), "description": "Khách báo\r\n  không đăng nhập được bằng OTP.", "datetime": it["updated_on"],
			})
		}
		paged("results", list, 100)
	case r.Method == http.MethodPost && path == "/issues.json":
		var problems []any
		if s, _ := body["subject"].(string); strings.TrimSpace(s) == "" {
			problems = append(problems, "Subject cannot be blank")
		}
		if fmt.Sprint(body["tracker_id"]) == "3" {
			problems = append(problems, "Tracker is not included in the list", "Môi trường cannot be blank")
		}
		if problems != nil {
			reply(422, map[string]any{"errors": problems})
			return
		}
		reply(201, map[string]any{"issue": map[string]any{"id": 501, "subject": body["subject"], "project": ref(1, "Core Banking"), "tracker": ref(1, "Bug"),
			"status": ref(1, "New"), "priority": ref(2, "Normal"), "author": ref(9, "Người Thử"), "created_on": "2026-12-27T03:00:00Z"}})
	case r.Method == http.MethodPut && path == "/issues/7.json":
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && path == "/issues/8.json":
		w.WriteHeader(http.StatusForbidden)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// has cho biết fake đã nhận đúng lời gọi đó hay chưa.
func (f *fakeRedmine) has(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func (f *fakeRedmine) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// session chạy Serve với các tin cho trước và trả về các phản hồi theo thứ tự.
func session(t *testing.T, cfg mcpkit.Config, msgs ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(msgs, "\n")+"\n"), &out, cfg); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var replies []map[string]any
	lines := bufio.NewScanner(&out)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var m map[string]any
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatalf("phản hồi không phải JSON trên một dòng: %q", lines.Text())
		}
		replies = append(replies, m)
	}
	return replies
}

func call(id int, tool string, arguments string) string {
	if arguments == "" {
		arguments = "{}"
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, arguments)
}

// result đọc kết quả của một lời gọi tool: chữ trả về và có phải lỗi không.
func result(t *testing.T, reply map[string]any) (string, bool) {
	t.Helper()
	r, ok := reply["result"].(map[string]any)
	if !ok {
		t.Fatalf("không có result: %v", reply)
	}
	content := r["content"].([]any)[0].(map[string]any)
	return content["text"].(string), r["isError"].(bool)
}

// data đọc kết quả của một lời gọi tool thành công dưới dạng object.
func data(t *testing.T, reply map[string]any) map[string]any {
	t.Helper()
	raw, failed := result(t, reply)
	if failed {
		t.Fatalf("tool báo lỗi: %s", raw)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("kết quả không phải object: %s", raw)
	}
	return m
}

// fails kiểm tra một lời gọi tool báo lỗi và lời báo có đủ các cụm chữ mong đợi.
func fails(t *testing.T, reply map[string]any, wants ...string) {
	t.Helper()
	got, failed := result(t, reply)
	if !failed {
		t.Errorf("phải báo lỗi, lại được: %s", got)
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("lời báo thiếu %q: %s", want, got)
		}
	}
}

func TestNewClient(t *testing.T) {
	for _, c := range []struct{ in, site string }{
		{"https://r.example.com", "https://r.example.com"},
		{" https://r.example.com/ ", "https://r.example.com"},
		{"https://r.example.com/login?back_url=x", "https://r.example.com"},
		{"http://r.example.com:3000/redmine/my/page", "http://r.example.com:3000/redmine"},
		{"https://r.example.com/redmine/projects/core-banking/issues?set_filter=1", "https://r.example.com/redmine"},
		{"https://r.example.com/issues/12", "https://r.example.com"},
		{"https://r.example.com/issues.json", "https://r.example.com"},
		{"https://r.example.com/myteam/projects", "https://r.example.com/myteam"},
		{"https://r.example.com/login-portal/redmine", "https://r.example.com/login-portal/redmine"},
	} {
		got, err := NewClient(c.in, "k")
		if err != nil || got.site != c.site {
			t.Errorf("%q: site %q (%v), muốn %q", c.in, got.site, err, c.site)
		}
	}
	for _, bad := range []string{"", "r.example.com", "ftp://r.example.com", "https://"} {
		if _, err := NewClient(bad, "k"); err == nil || !strings.Contains(err.Error(), "REDMINE_URL") {
			t.Errorf("địa chỉ %q phải bị từ chối: %v", bad, err)
		}
	}
	if _, err := NewClient("https://r.example.com", "  "); err == nil || !strings.Contains(err.Error(), "REDMINE_API_KEY") {
		t.Errorf("thiếu key: %v", err)
	}
	if c, _ := NewClient("https://r.example.com/x", "k"); c.IssueURL("12") != "https://r.example.com/x/issues/12" {
		t.Errorf("link issue: %s", c.IssueURL("12"))
	}
}

func TestReadOnlySession(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := mcpkit.Config{URL: srv.URL + "/rm/my/page", Secret: testKey}

	replies := session(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "whoami", ""),
		call(4, "list_projects", ""),
		call(5, "get_project", `{"project":"core banking"}`),
		call(6, "get_project", `{"project":"MOBILE-APP"}`),
		call(7, "list_options", ""),
		call(8, "list_issues", ""),
		call(9, "list_issues", `{"page":2}`),
		call(10, "list_issues", `{"project":"core-banking","status":"closed","page_size":999}`),
		call(11, "list_issues", `{"status":"in progress","tracker":"bug","priority":"Normal"}`),
		call(12, "list_issues", `{"project":1,"assigned_to":"lê minh"}`),
		call(13, "list_issues", `{"project":"Core Banking","assigned_to":"minh"}`),
		call(14, "list_issues", `{"assigned_to":"Lê Minh"}`),
		call(15, "list_issues", `{"assigned_to":"me","status":"all","author":5}`),
		call(16, "list_issues", `{"query":"việc của nhóm"}`),
		call(17, "list_issues", `{"subject":"đăng nhập","status":"Đang mở"}`),
		call(18, "list_issues", `{"status":"không có"}`),
		call(19, "list_issues", `{"project":"Không Có"}`),
		call(20, "search_issues", `{"text":"đăng nhập"}`),
		call(21, "search_issues", `{"text":"issue số","project":"Core Banking","titles_only":true,"open_only":true,"any_word":true,"page":2,"page_size":10}`),
		call(22, "search_issues", `{}`),
		call(23, "get_issue", `{"id":"#7"}`),
		call(24, "get_issue", `{"id":9999}`),
		call(25, "get_issue", `{}`),
		call(26, "create_issue", `{"project":"Core Banking","subject":"x"}`),
		call(27, "add_note", `{"id":7,"text":"x"}`),
	)
	if len(replies) != 27 {
		t.Fatalf("số phản hồi: %d", len(replies))
	}
	init := replies[0]["result"].(map[string]any)
	if init["serverInfo"].(map[string]any)["name"] != "redmine" || !strings.Contains(init["instructions"].(string), "chỉ xem") {
		t.Errorf("initialize: %v", init)
	}
	var listed []string
	for _, it := range replies[1]["result"].(map[string]any)["tools"].([]any) {
		listed = append(listed, it.(map[string]any)["name"].(string))
	}
	if got := strings.Join(listed, ","); got != "whoami,list_projects,get_project,list_options,list_issues,search_issues,get_issue" {
		t.Errorf("tool khi chỉ xem: %s", got)
	}

	// whoami: không để lộ API key và email mà Redmine trả kèm.
	raw, _ := result(t, replies[2])
	if raw != `{"can_create_issues_and_notes":false,"id":9,"login":"truong","name":"Người Thử","site":"`+srv.URL+`/rm"}` {
		t.Errorf("whoami: %s", raw)
	}

	// list_projects: đọc hết các trang.
	projects := data(t, replies[3])
	if rows := projects["projects"].([]any); projects["total"] != float64(3) || len(rows) != 3 ||
		fmt.Sprint(rows[1]) != "map[id:2 identifier:mobile-app name:Mobile App parent:Core Banking]" || rows[2].(map[string]any)["status"] != "closed" {
		t.Errorf("list_projects: %v", projects)
	}
	if !fake.has("GET /projects.json?limit=100&offset=0") || !fake.has("GET /projects.json?limit=100&offset=2") || fake.count("GET /projects.json") != 2 {
		t.Errorf("đọc project phải qua hai trang và chỉ một lượt: %v", fake.calls)
	}

	// get_project: tracker, category, phiên bản, trường tùy chỉnh và thành viên. Không phải quản trị thì trường tùy chỉnh chỉ có tên.
	p := data(t, replies[4])
	if fmt.Sprint(p["trackers"]) != "[Bug Feature]" || fmt.Sprint(p["categories"]) != "[Giao diện Báo cáo]" || p["url"] != srv.URL+"/rm/projects/core-banking" ||
		fmt.Sprint(p["versions"]) != "[map[due_date:2027-01-15 id:4 name:1.2 status:open] map[id:3 name:1.1 status:closed]]" ||
		fmt.Sprint(p["custom_fields"]) != "[map[id:5 name:Môi trường] map[id:7 name:Kênh]]" {
		t.Errorf("get_project: %v", p)
	}
	if members := p["members"].([]any); len(members) != 4 || fmt.Sprint(members[2]) != "map[id:8 name:Lê Minh Anh roles:[Developer Reporter]]" ||
		fmt.Sprint(members[3]) != "map[group:true id:20 name:Nhóm QA roles:[Reporter]]" {
		t.Errorf("thành viên: %v", p["members"])
	}
	// Project không cho xem phiên bản và thành viên: vẫn trả phần đọc được.
	if p := data(t, replies[5]); p["name"] != "Mobile App" || p["parent"] != "Core Banking" || p["versions"] != nil || p["members"] != nil || p["trackers"] == nil {
		t.Errorf("get_project thiếu quyền: %v", p)
	}

	opts := data(t, replies[6])
	if fmt.Sprint(opts["statuses"]) != "[map[id:1 name:New] map[id:2 name:In Progress] map[closed:true id:5 name:Closed]]" ||
		fmt.Sprint(opts["priorities"]) != "[map[id:1 name:Low] map[default:true id:2 name:Normal] map[id:3 name:High]]" ||
		fmt.Sprint(opts["trackers"]) != "[map[id:1 name:Bug] map[id:2 name:Feature] map[id:3 name:Support]]" ||
		fmt.Sprint(opts["queries"]) != "[map[id:7 name:Việc của nhóm] map[id:8 name:Lỗi UAT project_id:1]]" {
		t.Errorf("list_options: %v", opts)
	}

	// list_issues: mặc định chỉ issue đang mở, mới cập nhật trước; có tổng số.
	list := data(t, replies[7])
	if list["total"] != float64(48) || len(list["issues"].([]any)) != 25 || list["more"] != true || list["page"] != float64(1) ||
		!fake.has("GET /issues.json?limit=25&offset=0&sort=updated_on:desc&status_id=open") {
		t.Errorf("list_issues mặc định: total %v, %d dòng, more %v", list["total"], len(list["issues"].([]any)), list["more"])
	}
	if row := fmt.Sprint(list["issues"].([]any)[5]); row != "map[assigned_to:Lê Minh author:Trần Lan category:Giao diện created_on:2026-12-01T01:00:00Z due_date:2026-12-31 id:7 priority:Normal project:Core Banking "+
		"status:New subject:Lỗi đăng nhập trên trang chủ tracker:Bug updated_on:2026-12-20T01:00:00Z version:1.2]" {
		t.Errorf("dòng issue #7: %s", row)
	}
	if list := data(t, replies[8]); len(list["issues"].([]any)) != 23 || list["more"] != false || !fake.has("GET /issues.json?limit=25&offset=25&sort=updated_on:desc&status_id=open") {
		t.Errorf("trang 2: %d dòng, more %v", len(list["issues"].([]any)), list["more"])
	}
	if list := data(t, replies[9]); list["total"] != float64(6) || list["page_size"] != float64(100) ||
		!fake.has("GET /issues.json?limit=100&offset=0&project_id=1&sort=updated_on:desc&status_id=closed") {
		t.Errorf("lọc theo mã project và trạng thái đóng: %v", list["total"])
	}
	// Tên trạng thái, tracker, mức ưu tiên được đổi thành id.
	if list := data(t, replies[10]); list["total"] != float64(12) || !fake.has("GET /issues.json?limit=25&offset=0&priority_id=2&sort=updated_on:desc&status_id=2&tracker_id=1") {
		t.Errorf("lọc theo tên: %v", list["total"])
	}
	// Tên người xử lý được tra trong thành viên của project: khớp nguyên tên thắng khớp một phần.
	if list := data(t, replies[11]); list["total"] != float64(1) || !fake.has("GET /issues.json?assigned_to_id=6&limit=25&offset=0&project_id=1&sort=updated_on:desc&status_id=open") {
		t.Errorf("lọc theo người xử lý: %v", list["total"])
	}
	fails(t, replies[12], "khớp nhiều thành viên", "Lê Minh, Lê Minh Anh")
	fails(t, replies[13], "phải cho biết project", "me hay id")
	if list := data(t, replies[14]); list["total"] != float64(10) || !fake.has("GET /issues.json?assigned_to_id=me&author_id=5&limit=25&offset=0&sort=updated_on:desc&status_id=*") {
		t.Errorf("việc của tôi: %v", list["total"])
	}
	// Bộ lọc đã lưu: không tự thêm điều kiện trạng thái hay cách sắp, để bộ lọc quyết định.
	if list := data(t, replies[15]); list["total"] != float64(16) || !fake.has("GET /issues.json?limit=25&offset=0&query_id=7") {
		t.Errorf("bộ lọc đã lưu: %v", list["total"])
	}
	if list := data(t, replies[16]); list["total"] != float64(1) || !fake.has("GET /issues.json?limit=25&offset=0&sort=updated_on:desc&status_id=open&subject=~đăng nhập") {
		t.Errorf("lọc theo tiêu đề: %v", list["total"])
	}
	fails(t, replies[17], `không thấy trạng thái "không có"`, "New, In Progress, Closed")
	fails(t, replies[18], `không thấy project "Không Có"`, "Core Banking, Mobile App, Hệ thống Thẻ")

	// search_issues: dùng ô tìm kiếm của Redmine.
	found := data(t, replies[19])
	if rows := found["issues"].([]any); found["total"] != float64(1) || fmt.Sprint(rows[0]) != "map[excerpt:Khách báo không đăng nhập được bằng OTP. id:7 title:Bug #7 (New): Lỗi đăng nhập trên trang chủ "+
		"updated_on:2026-12-20T01:00:00Z url:"+srv.URL+"/rm/issues/7]" || !fake.has("GET /search.json?all_words=1&issues=1&limit=25&offset=0&q=đăng nhập&scope=all") {
		t.Errorf("search_issues: %v", found)
	}
	if found := data(t, replies[20]); found["total"] != float64(23) || len(found["issues"].([]any)) != 10 || found["more"] != true ||
		!fake.has("GET /projects/core-banking/search.json?all_words=&issues=1&limit=10&offset=10&open_issues=1&q=issue số&titles_only=1") {
		t.Errorf("search_issues trong project: %v %v", found["total"], fake.calls[len(fake.calls)-8:])
	}
	fails(t, replies[21], "thiếu text")

	// get_issue: đủ nội dung, lịch sử đọc được, không có nội dung file.
	issue := data(t, replies[22])
	for key, want := range map[string]string{
		"id": "7", "subject": "Lỗi đăng nhập trên trang chủ", "status": "New", "assigned_to": "Lê Minh", "version": "1.2", "category": "Giao diện",
		"url": srv.URL + "/rm/issues/7", "description": "Khách báo không đăng nhập được bằng OTP.", "parent_id": "3", "done_ratio": "40", "spent_hours": "1.5", "private": "true",
		"custom_fields": "map[Kênh:[Web App] Môi trường:UAT]", "history_omitted": "10 mục cũ hơn không hiện ở đây", "watchers": "[Trần Lan]",
		"attachments": "[map[author:Trần Lan content_type:image/png created_on:2026-12-02T01:00:00Z description:màn hình lỗi filename:man-hinh.png size:2048]]",
		"children":    "[map[id:21 subject:Issue số 21 tracker:Bug]]",
		"related":     "[map[issue_id:9 type:blocks] map[from_other:true issue_id:3 type:relates]]",
	} {
		if got := fmt.Sprint(issue[key]); got != want {
			t.Errorf("get_issue %s: %s", key, got)
		}
	}
	history := issue["history"].([]any)
	if len(history) != 59 || fmt.Sprint(history[0]) != "map[created_on:2026-12-02T01:00:00Z id:11 note:ghi chú 11 user:Trần Lan]" {
		t.Errorf("lịch sử: %d mục, đầu tiên %v", len(history), history[0])
	}
	if got := fmt.Sprint(history[51]); got != "map[changes:[trạng thái: New → In Progress] created_on:2026-12-02T01:00:00Z id:62 user:Trần Lan]" {
		t.Errorf("đổi trạng thái: %s", got)
	}
	if got := fmt.Sprint(history[53].(map[string]any)["changes"]); got != "[người xử lý (id): (trống) → 6 Môi trường: DEV → UAT đính kèm file: man-hinh.png mô tả: đã sửa mức ưu tiên: Normal → High]" {
		t.Errorf("các thay đổi: %s", got)
	}
	if last := history[58].(map[string]any); last["private"] != true || len([]rune(last["note"].(string))) > maxNote+40 || !strings.Contains(last["note"].(string), "đã cắt") {
		t.Errorf("ghi chú cuối: private %v, dài %d", last["private"], len(last["note"].(string)))
	}
	if !fake.has("GET /issues/7.json?include=journals,attachments,relations,children,watchers") {
		t.Errorf("get_issue phải xin kèm ghi chú và file: %v", fake.calls)
	}
	fails(t, replies[23], "không thấy issue #9999")
	fails(t, replies[24], "thiếu id: số của issue")

	// Chỉ xem: tool ghi không gọi được, và không có gì được gửi đi.
	for _, i := range []int{25, 26} {
		if e, _ := replies[i]["error"].(map[string]any); e == nil || e["code"].(float64) != mcpkit.InvalidParams {
			t.Errorf("tool ghi khi chỉ xem: %v", replies[i])
		}
	}
	if len(fake.sent) != 0 {
		t.Errorf("chỉ xem mà vẫn gửi: %v", fake.sent)
	}
	// Không phản hồi nào để lộ API key của người dùng, API key hay email trong phản hồi của Redmine.
	for _, r := range replies {
		if raw, _ := json.Marshal(r); bytes.Contains(raw, []byte(testKey)) || bytes.Contains(raw, []byte("khong-duoc-lo")) {
			t.Errorf("lộ thông tin: %s", raw)
		}
	}
}

func TestProblems(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()

	// API key sai: Redmine trả 401 với thân trống.
	replies := session(t, mcpkit.Config{URL: srv.URL + "/rm", Secret: "key-sai-xyz"}, call(1, "whoami", ""), call(2, "list_issues", ""))
	for _, r := range replies {
		fails(t, r, "HTTP 401", "REDMINE_API_KEY", "My account")
		if got, _ := result(t, r); strings.Contains(got, "key-sai-xyz") {
			t.Errorf("lộ key: %s", got)
		}
	}
	// Sai địa chỉ: bị đẩy sang trang đăng nhập.
	fails(t, session(t, mcpkit.Config{URL: srv.URL + "/khac", Secret: testKey}, call(1, "whoami", ""))[0], "chuyển hướng", "REDMINE_URL")
	// Trang chưa bật REST API.
	fake.restOff = true
	fails(t, session(t, mcpkit.Config{URL: srv.URL + "/rm", Secret: testKey}, call(1, "list_projects", ""))[0], "HTTP 403", "chưa bật REST API")
	fake.restOff = false
	// Redmine cũ chưa có API tìm kiếm: chỉ cách khác.
	fake.old = true
	fails(t, session(t, mcpkit.Config{URL: srv.URL + "/rm", Secret: testKey}, call(1, "search_issues", `{"text":"x"}`))[0], "3.3", "list_issues", "subject")
	// Máy chủ không tới được, và cấu hình hỏng: báo rõ, không sập.
	srv2 := httptest.NewServer(http.NotFoundHandler())
	gone := srv2.URL
	srv2.Close()
	fails(t, session(t, mcpkit.Config{URL: gone, Secret: testKey}, call(1, "whoami", ""))[0], "không gọi được Redmine")
	fails(t, session(t, mcpkit.Config{}, call(1, "whoami", ""))[0], "REDMINE_URL")
	fails(t, session(t, mcpkit.Config{URL: srv.URL + "/rm", Secret: testKey, Problem: fmt.Errorf("file cấu hình hỏng")}, call(1, "whoami", ""))[0], "file cấu hình hỏng")

	// Quản trị thì get_project có thêm chi tiết trường tùy chỉnh.
	fake.admin, fake.old = true, false
	replies = session(t, mcpkit.Config{URL: srv.URL + "/rm", Secret: testKey}, call(1, "get_project", `{"project":1}`), call(2, "whoami", ""))
	if got := fmt.Sprint(data(t, replies[0])["custom_fields"]); got != "[map[format:list id:5 name:Môi trường possible_values:[DEV UAT] required:true] map[format:list id:7 name:Kênh required:false]]" {
		t.Errorf("trường tùy chỉnh khi là quản trị: %s", got)
	}
	if me := data(t, replies[1]); me["admin"] != true {
		t.Errorf("whoami quản trị: %v", me)
	}
}

func TestWriteSession(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := mcpkit.Config{URL: srv.URL + "/rm", Secret: testKey, Write: true}

	replies := session(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "whoami", ""),
		call(4, "create_issue", `{"project":"core-banking","subject":"Không in được sao kê","description":"Bấm in thì báo lỗi.","tracker":"bug","priority":"high",`+
			`"category":"báo cáo","version":"1.2","assigned_to":"me","parent_id":"#7","due_date":"2026-12-31","estimated_hours":2.5,`+
			`"custom_fields":{"Môi trường":"UAT","7":["a","b"]},"private":true}`),
		call(5, "create_issue", `{"project":"Core Banking","subject":"Chỉ có tiêu đề","assigned_to":"minh anh"}`),
		call(6, "create_issue", `{"project":"Core Banking","subject":"x","tracker":"Support"}`),
		call(7, "create_issue", `{"project":"Core Banking","subject":"  "}`),
		call(8, "create_issue", `{"subject":"x"}`),
		call(9, "create_issue", `{"project":"Core Banking","subject":"x","category":"không có"}`),
		call(10, "create_issue", `{"project":"Core Banking","subject":"x","custom_fields":{"Trường lạ":"1"}}`),
		call(11, "add_note", `{"id":7,"text":"Đã thử lại trên UAT, vẫn lỗi."}`),
		call(12, "add_note", `{"id":"7","text":"ghi riêng","private":true}`),
		call(13, "add_note", `{"id":7,"text":" "}`),
		call(14, "add_note", `{"id":9999,"text":"x"}`),
		call(15, "add_note", `{"id":8,"text":"x"}`),
	)
	if len(replies) != 15 {
		t.Fatalf("số phản hồi: %d", len(replies))
	}
	if s := replies[0]["result"].(map[string]any)["instructions"].(string); !strings.Contains(s, "được phép tạo issue") {
		t.Errorf("lời dặn khi được ghi: %s", s)
	}
	tools := replies[1]["result"].(map[string]any)["tools"].([]any)
	if last := tools[len(tools)-1].(map[string]any); len(tools) != 9 || last["name"] != "add_note" || last["annotations"].(map[string]any)["readOnlyHint"] != false {
		t.Errorf("tool khi được ghi: %d, cuối %v", len(tools), last["name"])
	}
	if me := data(t, replies[2]); me["can_create_issues_and_notes"] != true {
		t.Errorf("whoami: %v", me)
	}

	// Tạo issue: tên được đổi thành id, "me" thành id của tài khoản, trường tùy chỉnh theo tên hoặc id.
	created := data(t, replies[3])
	if created["id"] != float64(501) || created["url"] != srv.URL+"/rm/issues/501" || created["subject"] != "Không in được sao kê" || created["status"] != "New" {
		t.Errorf("create_issue: %v", created)
	}
	want := `{"issue":{"assigned_to_id":"9","category_id":"12","custom_fields":[{"id":"7","value":["a","b"]},{"id":"5","value":"UAT"}],"description":"Bấm in thì báo lỗi.",` +
		`"due_date":"2026-12-31","estimated_hours":"2.5","fixed_version_id":"4","is_private":true,"parent_issue_id":"7","priority_id":"3","project_id":1,` +
		`"subject":"Không in được sao kê","tracker_id":"1"}}`
	if fake.sent[0] != want {
		t.Errorf("thân gửi khi tạo issue:\n%s\nmuốn:\n%s", fake.sent[0], want)
	}
	if data(t, replies[4]); fake.sent[1] != `{"issue":{"assigned_to_id":"8","project_id":1,"subject":"Chỉ có tiêu đề"}}` {
		t.Errorf("tạo issue tối thiểu: %s", fake.sent[1])
	}
	// Redmine từ chối: mọi lý do của nó được trả nguyên văn.
	fails(t, replies[5], "HTTP 422", "Tracker is not included in the list; Môi trường cannot be blank")
	fails(t, replies[6], "thiếu subject")
	fails(t, replies[7], "thiếu project")
	fails(t, replies[8], `không thấy category "không có"`, "Giao diện, Báo cáo")
	fails(t, replies[9], `không thấy trường tùy chỉnh "Trường lạ"`, "Môi trường, Kênh")
	if len(fake.sent) != 7 { // 2 lần tạo được, 1 lần bị Redmine từ chối, 4 lần gửi ghi chú; các lần sai tham số không gửi gì
		t.Fatalf("số lần gửi: %d %v", len(fake.sent), fake.sent)
	}

	// Thêm ghi chú: PUT vào issue với notes; Redmine trả 204 không có thân.
	if note := data(t, replies[10]); fmt.Sprint(note) != "map[issue_id:7 private:false url:"+srv.URL+"/rm/issues/7]" || fake.sent[3] != `{"issue":{"notes":"Đã thử lại trên UAT, vẫn lỗi."}}` ||
		!fake.has("PUT /issues/7.json?") {
		t.Errorf("add_note: %v, gửi %s", note, fake.sent[3])
	}
	if note := data(t, replies[11]); note["private"] != true || fake.sent[4] != `{"issue":{"notes":"ghi riêng","private_notes":true}}` {
		t.Errorf("add_note riêng tư: %v, gửi %s", note, fake.sent[4])
	}
	fails(t, replies[12], "thiếu text")
	fails(t, replies[13], "không thấy issue #9999")
	fails(t, replies[14], "HTTP 403", "không có quyền")
}
