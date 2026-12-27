package mantis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const testToken = "token-thu-bi-mat"

// fakeMantis đóng vai REST API của MantisBT 2.25: cùng đường dẫn, cùng dạng JSON và cùng cách báo lỗi (lời báo nằm ở
// dòng trạng thái HTTP).
type fakeMantis struct {
	mu     sync.Mutex
	issues []map[string]any
	posted []map[string]any // body của các lần POST, theo thứ tự
	paths  []string         // các đường dẫn đã được gọi
}

func enum(id int, name string) map[string]any { return map[string]any{"id": id, "name": name} }

func newFake() *fakeMantis {
	f := &fakeMantis{}
	for i := 1; i <= 120; i++ {
		issue := map[string]any{
			"id": i, "summary": fmt.Sprintf("Ticket số %d", i), "description": "Mô tả thường.",
			"project": enum(1, "Core Banking"), "category": enum(1, "General"), "status": enum(10, "new"),
			"priority": enum(30, "normal"), "severity": enum(50, "minor"),
			"reporter":   map[string]any{"id": 2, "name": "lan.tran", "real_name": "Trần Lan"},
			"created_at": "2026-12-01T08:00:00+07:00", "updated_at": "2026-12-20T08:00:00+07:00",
		}
		if i%2 == 0 {
			issue["project"] = enum(2, "Mobile App")
		}
		f.issues = append(f.issues, issue)
	}
	f.issues[6]["summary"] = "Lỗi đăng nhập trên trang chủ"
	f.issues[6]["handler"] = map[string]any{"id": 3, "name": "minh.le"}
	f.issues[6]["tags"] = []any{enum(1, "uat")}
	f.issues[6]["custom_fields"] = []any{map[string]any{"field": enum(5, "Môi trường"), "value": "UAT"}}
	f.issues[6]["attachments"] = []any{map[string]any{"id": 1, "filename": "man-hinh.png", "size": 2048, "content_type": "image/png", "content": "QUJD"}}
	f.issues[6]["relationships"] = []any{map[string]any{"type": enum(1, "related-to"), "issue": map[string]any{"id": 3, "summary": "Ticket số 3"}}}
	f.issues[6]["history"] = []any{map[string]any{"message": "lịch sử dài"}}
	notes := []any{}
	for n := 1; n <= 70; n++ {
		note := map[string]any{"id": n, "text": fmt.Sprintf("ghi chú %d", n), "reporter": map[string]any{"name": "lan.tran"},
			"view_state": enum(10, "public"), "created_at": "2026-12-02T08:00:00+07:00"}
		if n == 70 {
			note["view_state"], note["text"] = enum(50, "private"), strings.Repeat("dài ", 4000)
		}
		notes = append(notes, note)
	}
	f.issues[6]["notes"] = notes
	f.issues[110]["description"] = "Khách báo LỖI ĐĂNG NHẬP khi dùng OTP."
	return f
}

// refuse trả lời theo kiểu Mantis: lời báo nằm ở dòng trạng thái, có khi kèm JSON.
func refuse(w http.ResponseWriter, code int, reason, body string) {
	conn, buf, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprintf(buf, "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", code, reason, len(body), body)
	buf.Flush()
}

func (f *fakeMantis) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const root = "/mantis/api/rest/index.php"
	if !strings.HasPrefix(r.URL.Path, root) {
		http.Redirect(w, r, "/mantis/login_page.php", http.StatusFound)
		return
	}
	switch r.Header.Get("Authorization") {
	case "":
		refuse(w, 401, "API token required", "")
		return
	case testToken:
	default:
		refuse(w, 403, "API token not found", "")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, root)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+path+"?"+r.URL.RawQuery)
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	var body map[string]any
	if r.Method == http.MethodPost {
		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &body) != nil {
			refuse(w, 400, "Invalid request body or format", "")
			return
		}
		f.posted = append(f.posted, body)
	}
	switch {
	case r.Method == http.MethodGet && path == "/users/me":
		reply(200, map[string]any{"id": 9, "name": "truong", "real_name": "Người Thử", "email": "khong-duoc-lo@example.com", "access_level": enum(55, "developer")})
	case r.Method == http.MethodGet && path == "/projects":
		reply(200, map[string]any{"projects": []any{
			map[string]any{"id": 1, "name": "Core Banking", "enabled": true, "status": enum(10, "development"), "description": "Hệ thống lõi",
				"categories": []any{enum(1, "General"), enum(2, "Báo cáo")}, "versions": []any{map[string]any{"name": "1.2", "released": true}},
				"custom_fields": []any{map[string]any{"id": 5, "name": "Môi trường", "type": "enum", "possible_values": "DEV|UAT|PROD", "require_report": true, "display_report": true}},
				"subProjects":   []any{map[string]any{"id": 3, "name": "Core Banking - Thẻ"}}},
			map[string]any{"id": 2, "name": "Mobile App", "enabled": true},
		}})
	case r.Method == http.MethodGet && path == "/filters":
		reply(200, map[string]any{"filters": []any{map[string]any{"id": 7, "name": "Lỗi đang mở", "public": true, "owner": map[string]any{"name": "lan.tran"}}}})
	case r.Method == http.MethodGet && path == "/issues":
		q := r.URL.Query()
		if id := q.Get("filter_id"); id == "khong-co" {
			refuse(w, 404, "Unknown filter 'khong-co'", `{"message":"Unknown filter 'khong-co'"}`)
			return
		}
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("page_size"))
		var list []any
		for _, it := range f.issues {
			if pid := q.Get("project_id"); pid != "" && fmt.Sprint(it["project"].(map[string]any)["id"]) != pid {
				continue
			}
			list = append(list, it)
		}
		start := min((page-1)*size, len(list))
		reply(200, map[string]any{"issues": list[start:min(start+size, len(list))]})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/issues/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, "/issues/"))
		if id < 1 || id > len(f.issues) {
			refuse(w, 404, fmt.Sprintf("Issue #%d not found", id), fmt.Sprintf(`{"message":"Issue #%d not found","code":1100,"localized":"Issue %d not found."}`, id, id))
			return
		}
		reply(200, map[string]any{"issues": []any{f.issues[id-1]}})
	case r.Method == http.MethodPost && path == "/issues":
		if body["category"] == nil {
			refuse(w, 400, "Category field must be supplied", `{"message":"Category field must be supplied","code":11,"localized":"A necessary field \"category\" was empty."}`)
			return
		}
		created := map[string]any{"id": 501, "summary": body["summary"], "project": enum(1, "Core Banking"), "category": body["category"], "status": enum(10, "new")}
		reply(201, map[string]any{"issue": created})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/notes"):
		reply(201, map[string]any{"note": map[string]any{"id": 9001, "text": body["text"]}, "issue": map[string]any{"id": 7}})
	default:
		refuse(w, 404, "Not Found", "")
	}
}

// session chạy Serve với các tin cho trước và trả về các phản hồi theo thứ tự.
func session(t *testing.T, cfg Config, msgs ...string) []map[string]any {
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

func TestNewClient(t *testing.T) {
	for _, c := range []struct{ in, site, base string }{
		{"https://m.example.com", "https://m.example.com", "https://m.example.com/api/rest/index.php"},
		{" https://m.example.com/ ", "https://m.example.com", "https://m.example.com/api/rest/index.php"},
		{"https://m.example.com/login_page.php", "https://m.example.com", "https://m.example.com/api/rest/index.php"},
		{"http://m.example.com:8080/mantis/my_view_page.php?x=1", "http://m.example.com:8080/mantis", "http://m.example.com:8080/mantis/api/rest/index.php"},
		{"https://m.example.com/mantis/api/rest/", "https://m.example.com/mantis", "https://m.example.com/mantis/api/rest"},
		{"https://m.example.com/api/rest/index.php", "https://m.example.com", "https://m.example.com/api/rest/index.php"},
	} {
		got, err := NewClient(c.in, "t")
		if err != nil || got.site != c.site || got.base != c.base {
			t.Errorf("%q: site %q base %q (%v), muốn %q %q", c.in, got.site, got.base, err, c.site, c.base)
		}
	}
	for _, bad := range []string{"", "m.example.com", "ftp://m.example.com", "https://"} {
		if _, err := NewClient(bad, "t"); err == nil || !strings.Contains(err.Error(), "MANTIS_URL") {
			t.Errorf("địa chỉ %q phải bị từ chối: %v", bad, err)
		}
	}
	if _, err := NewClient("https://m.example.com", "  "); err == nil || !strings.Contains(err.Error(), "MANTIS_TOKEN") {
		t.Errorf("thiếu token: %v", err)
	}
	if c, _ := NewClient("https://m.example.com/x", "t"); c.IssueURL("12") != "https://m.example.com/x/view.php?id=12" {
		t.Errorf("link ticket: %s", c.IssueURL("12"))
	}
}

func TestReadOnlySession(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := Config{URL: srv.URL + "/mantis/login_page.php", Token: testToken}

	replies := session(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`không phải json`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		call(5, "whoami", ""),
		call(6, "list_projects", ""),
		call(7, "get_project", `{"project":"core banking"}`),
		call(8, "list_filters", ""),
		call(9, "list_issues", `{"project":"Mobile App","page":"2","page_size":10}`),
		call(10, "list_issues", `{"page_size":999,"filter":"ANY"}`),
		call(11, "search_issues", `{"text":"loi  DANG nhap"}`),
		call(12, "search_issues", `{"text":"lỗi đăng nhập","max_pages":1}`),
		call(13, "get_issue", `{"id":"#7"}`),
		call(14, "get_issue", `{"id":9999}`),
		call(15, "get_issue", `{}`),
		call(16, "create_issue", `{"project":"Core Banking","summary":"x","description":"y"}`),
		call(17, "list_issues", `{"filter":"khong-co"}`),
		call(18, "list_issues", `{"project":"Không Có"}`),
		call(19, "khong_co_tool", ""),
	)
	if len(replies) != 20 { // 21 tin, trừ một thông báo không cần phản hồi
		t.Fatalf("số phản hồi: %d", len(replies))
	}
	init := replies[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || !strings.Contains(init["instructions"].(string), "chỉ xem") {
		t.Errorf("initialize: %v", init)
	}
	var names []string
	for _, tl := range replies[1]["result"].(map[string]any)["tools"].([]any) {
		m := tl.(map[string]any)
		names = append(names, m["name"].(string))
		if m["annotations"].(map[string]any)["readOnlyHint"] != true || m["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("tool %v phải là tool chỉ đọc có schema", m["name"])
		}
	}
	if got := strings.Join(names, ","); got != "whoami,list_projects,get_project,list_filters,list_issues,search_issues,get_issue" {
		t.Errorf("tool khi chỉ xem: %s", got)
	}
	if replies[2]["result"] == nil || replies[3]["error"].(map[string]any)["code"].(float64) != rpcParseError ||
		replies[4]["error"].(map[string]any)["code"].(float64) != rpcMethodNotFound {
		t.Errorf("ping, tin hỏng, method lạ: %v %v %v", replies[2], replies[3], replies[4])
	}

	who, failed := result(t, replies[5])
	if failed || !strings.Contains(who, `"name":"truong"`) || !strings.Contains(who, `"access_level":"developer"`) ||
		!strings.Contains(who, `"can_create_issues_and_notes":false`) || strings.Contains(who, "example.com") {
		t.Errorf("whoami: %s", who)
	}
	projects, _ := result(t, replies[6])
	if !strings.Contains(projects, `"total":3`) || !strings.Contains(projects, `"name":"Core Banking - Thẻ","parent":"Core Banking"`) {
		t.Errorf("list_projects: %s", projects)
	}
	project, _ := result(t, replies[7])
	for _, want := range []string{`"categories":["General","Báo cáo"]`, `"possible_values":"DEV|UAT|PROD"`, `"required_when_creating":true`, `"sub_projects":["Core Banking - Thẻ"]`, `"released":true`} {
		if !strings.Contains(project, want) {
			t.Errorf("get_project thiếu %s: %s", want, project)
		}
	}
	if filters, _ := result(t, replies[8]); !strings.Contains(filters, `"id":7`) || !strings.Contains(filters, `"owner":"lan.tran"`) {
		t.Errorf("list_filters: %s", filters)
	}

	// Trang 2 của project Mobile App (ticket chẵn): 22..40, và trang đầy thì báo có thể còn nữa.
	page, _ := result(t, replies[9])
	if !strings.Contains(page, `"id":22`) || !strings.Contains(page, `"id":40`) || strings.Contains(page, `"id":21,`) || !strings.Contains(page, `"maybe_more":true`) ||
		!strings.Contains(page, `"reporter":"lan.tran (Trần Lan)"`) || strings.Contains(page, "Mô tả thường") {
		t.Errorf("list_issues trang 2: %s", page)
	}
	if big, _ := result(t, replies[10]); !strings.Contains(big, `"page_size":50`) || !strings.Contains(big, `"id":50`) || strings.Contains(big, `"id":51,`) {
		t.Errorf("page_size quá lớn phải về 50: %s", clip(big, 300))
	}

	// Tìm không dấu ra cả tiêu đề (#7) lẫn mô tả (#111, nằm ở trang 3); chỉ đọc 1 trang thì chỉ thấy #7 và báo còn nữa.
	found, _ := result(t, replies[11])
	if !strings.Contains(found, `"id":7`) || !strings.Contains(found, `"id":111`) || !strings.Contains(found, `"scanned":120`) || !strings.Contains(found, `"maybe_more":false`) {
		t.Errorf("search_issues: %s", found)
	}
	short, _ := result(t, replies[12])
	if !strings.Contains(short, `"id":7`) || strings.Contains(short, `"id":111`) || !strings.Contains(short, `"scanned":50`) || !strings.Contains(short, "còn ticket chưa đọc") {
		t.Errorf("search_issues 1 trang: %s", short)
	}

	issue, failed := result(t, replies[13])
	for _, want := range []string{`"url":"` + srv.URL + `/mantis/view.php?id=7"`, `"handler":"minh.le"`, `"tags":["uat"]`, `"custom_fields":{"Môi trường":"UAT"}`,
		`"filename":"man-hinh.png"`, `"related":[{"id":3,"summary":"Ticket số 3","type":"related-to"}]`, `"notes_omitted":"10 ghi chú cũ hơn không hiện ở đây"`,
		`"text":"ghi chú 11"`, `"private":true`, "đã cắt"} {
		if !strings.Contains(issue, want) {
			t.Errorf("get_issue thiếu %s", want)
		}
	}
	if failed || strings.Contains(issue, `"ghi chú 10"`) || strings.Contains(issue, "QUJD") || strings.Contains(issue, "lịch sử dài") || len(issue) > 40000 {
		t.Errorf("get_issue không được kèm ghi chú quá cũ, nội dung file hay lịch sử (dài %d)", len(issue))
	}
	if msg, failed := result(t, replies[14]); !failed || !strings.Contains(msg, "HTTP 404") || !strings.Contains(msg, "Issue #9999 not found") {
		t.Errorf("ticket không có: %s", msg)
	}
	if msg, failed := result(t, replies[15]); !failed || !strings.Contains(msg, "thiếu id") {
		t.Errorf("thiếu id: %s", msg)
	}
	// Tool ghi không tồn tại khi server chỉ xem, và không có gì được gửi lên Mantis.
	if replies[16]["error"] == nil || len(fake.posted) != 0 {
		t.Errorf("create_issue khi chỉ xem: %v, %d lần POST", replies[16], len(fake.posted))
	}
	if msg, failed := result(t, replies[17]); !failed || !strings.Contains(msg, "Unknown filter 'khong-co'") {
		t.Errorf("bộ lọc lạ: %s", msg)
	}
	if msg, failed := result(t, replies[18]); !failed || !strings.Contains(msg, "Core Banking, Core Banking - Thẻ, Mobile App") {
		t.Errorf("project lạ phải kèm danh sách project: %s", msg)
	}
	if replies[19]["error"] == nil {
		t.Errorf("tool lạ: %v", replies[19])
	}
	for _, r := range replies {
		if raw, _ := json.Marshal(r); strings.Contains(string(raw), testToken) {
			t.Fatalf("token lọt vào phản hồi: %s", raw)
		}
	}
}

func TestWriteSession(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := Config{URL: srv.URL + "/mantis", Token: testToken, Write: true}

	replies := session(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "create_issue", `{"project":"Core Banking","summary":" Lỗi xuất báo cáo ","description":"Bấm Xuất thì trắng trang.","category":"Báo cáo","priority":"high",`+
			`"handler":"minh.le","tags":["uat","bao-cao"],"custom_fields":{"Môi trường":"UAT"},"private":true,"steps_to_reproduce":"1. Mở báo cáo"}`),
		call(4, "create_issue", `{"project":"Core Banking","summary":"Thiếu category","description":"y"}`),
		call(5, "create_issue", `{"project":"Core Banking","summary":"","description":"y"}`),
		call(6, "add_note", `{"id":7,"text":"Đã kiểm tra lại trên UAT."}`),
		call(7, "add_note", `{"id":7,"text":"Nội bộ","private":"true"}`),
		call(8, "add_note", `{"id":"7/../1","text":"x"}`),
		call(9, "whoami", ""),
	)
	init := replies[0]["result"].(map[string]any)
	if init["protocolVersion"] != protocols[0] || !strings.Contains(init["instructions"].(string), "đã yêu cầu rõ") {
		t.Errorf("initialize: %v", init)
	}
	list := replies[1]["result"].(map[string]any)["tools"].([]any)
	last := list[len(list)-1].(map[string]any)
	if len(list) != len(tools) || last["name"] != "add_note" || last["annotations"].(map[string]any)["readOnlyHint"] != false {
		t.Errorf("tool khi được ghi: %d tool, cuối là %v", len(list), last)
	}

	created, failed := result(t, replies[2])
	if failed || !strings.Contains(created, `"id":501`) || !strings.Contains(created, `"url":"`+srv.URL+`/mantis/view.php?id=501"`) {
		t.Errorf("create_issue: %s", created)
	}
	sent, _ := json.Marshal(fake.posted[0])
	for _, want := range []string{`"summary":"Lỗi xuất báo cáo"`, `"project":{"id":1}`, `"category":{"name":"Báo cáo"}`, `"priority":{"name":"high"}`, `"handler":{"name":"minh.le"}`,
		`"tags":[{"name":"uat"},{"name":"bao-cao"}]`, `"custom_fields":[{"field":{"name":"Môi trường"},"value":"UAT"}]`, `"view_state":{"name":"private"}`,
		`"steps_to_reproduce":"1. Mở báo cáo"`} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("body tạo ticket thiếu %s: %s", want, sent)
		}
	}
	// Mantis từ chối thì lời báo của nó được trả nguyên, để agent biết thiếu trường nào.
	if msg, failed := result(t, replies[3]); !failed || !strings.Contains(msg, "HTTP 400") || !strings.Contains(msg, "Category field must be supplied") {
		t.Errorf("Mantis từ chối: %s", msg)
	}
	if msg, failed := result(t, replies[4]); !failed || !strings.Contains(msg, "thiếu summary") || len(fake.posted) != 4 {
		t.Errorf("thiếu tiêu đề không được gửi lên Mantis: %s, %d lần POST", msg, len(fake.posted))
	}
	note, failed := result(t, replies[5])
	if failed || !strings.Contains(note, `"note_id":9001`) || !strings.Contains(note, `view.php?id=7`) || !strings.Contains(note, `"private":false`) {
		t.Errorf("add_note: %s", note)
	}
	if sent, _ := json.Marshal(fake.posted[2]); string(sent) != `{"text":"Đã kiểm tra lại trên UAT.","view_state":{"name":"public"}}` {
		t.Errorf("body ghi chú: %s", sent)
	}
	if sent, _ := json.Marshal(fake.posted[3]); !strings.Contains(string(sent), `"view_state":{"name":"private"}`) {
		t.Errorf("ghi chú riêng tư: %s", sent)
	}
	if msg, failed := result(t, replies[7]); !failed || !strings.Contains(msg, "thiếu id") {
		t.Errorf("id ticket lạ phải bị từ chối trước khi gọi Mantis: %s", msg)
	}
	if who, _ := result(t, replies[8]); !strings.Contains(who, `"can_create_issues_and_notes":true`) {
		t.Errorf("whoami: %s", who)
	}
}

func TestBadConfigAndToken(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()

	// Thiếu token: server vẫn bắt tay và liệt kê tool, mỗi lời gọi báo rõ thiếu gì.
	replies := session(t, Config{URL: srv.URL + "/mantis"},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, call(3, "whoami", ""))
	if replies[0]["result"] == nil || len(replies[1]["result"].(map[string]any)["tools"].([]any)) != 7 {
		t.Errorf("thiếu token vẫn phải bắt tay được: %v", replies[:2])
	}
	if msg, failed := result(t, replies[2]); !failed || !strings.Contains(msg, "MANTIS_TOKEN") {
		t.Errorf("thiếu token: %s", msg)
	}

	// Token sai: lời báo của Mantis kèm gợi ý, và token không nằm trong lời báo.
	replies = session(t, Config{URL: srv.URL + "/mantis", Token: "token-sai-xyz"}, call(1, "list_projects", ""))
	if msg, failed := result(t, replies[0]); !failed || !strings.Contains(msg, "HTTP 403") || !strings.Contains(msg, "API token not found") ||
		!strings.Contains(msg, "MANTIS_TOKEN") || strings.Contains(msg, "token-sai-xyz") {
		t.Errorf("token sai: %s", msg)
	}

	// Địa chỉ không phải gốc của Mantis: bị đẩy sang trang đăng nhập.
	replies = session(t, Config{URL: srv.URL + "/cho-khac", Token: testToken}, call(1, "whoami", ""))
	if msg, failed := result(t, replies[0]); !failed || !strings.Contains(msg, "MANTIS_URL") {
		t.Errorf("địa chỉ sai: %s", msg)
	}

	// Mantis không chạy.
	srv.Close()
	replies = session(t, Config{URL: srv.URL + "/mantis", Token: testToken}, call(1, "whoami", ""))
	if msg, failed := result(t, replies[0]); !failed || !strings.Contains(msg, "không gọi được Mantis") || strings.Contains(msg, testToken) {
		t.Errorf("Mantis không chạy: %s", msg)
	}
}

func TestFold(t *testing.T) {
	if got := fold("  Lỗi   ĐĂNG nhập\tỞ Trang Chủ "); got != "loi dang nhap o trang chu" {
		t.Errorf("fold: %q", got)
	}
}
