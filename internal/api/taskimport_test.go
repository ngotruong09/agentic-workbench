package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"workbench/internal/store"
	"workbench/internal/testutil"
	"workbench/internal/xlsx"
)

type importReply struct {
	File  string `json:"file"`
	Sheet string `json:"sheet"`
	Rows  []struct {
		Line     int        `json:"line"`
		Title    string     `json:"title"`
		Assignee string     `json:"assignee"`
		Project  string     `json:"project"`
		Priority string     `json:"priority"`
		StartAt  *time.Time `json:"startAt"`
		DueDate  string     `json:"dueDate"`
		Skills   []string   `json:"skills"`
		Errors   []string   `json:"errors"`
	} `json:"rows"`
	Valid   int      `json:"valid"`
	Invalid int      `json:"invalid"`
	Ignored []string `json:"ignoredColumns"`
	Created int      `json:"created"`
	FirstID int64    `json:"firstId"`
	LastID  int64    `json:"lastId"`
	Error   string   `json:"error"`
}

// importFile dựng một file nhập: sheet Task với các cột của file mẫu, mỗi phần tử của rows là một dòng.
func importFile(t *testing.T, rows ...[]xlsx.Cell) []byte {
	t.Helper()
	cols := make([]xlsx.Column, importColCount)
	for c, ic := range importColumns {
		cols[c] = ic.col
	}
	var buf bytes.Buffer
	if err := xlsx.WriteBook(&buf, xlsx.Sheet{Name: importSheet, Cols: cols, Rows: rows}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// texts đổi các chuỗi thành một dòng ô chữ, theo thứ tự cột của file mẫu.
func texts(values ...string) []xlsx.Cell {
	row := make([]xlsx.Cell, len(values))
	for i, v := range values {
		row[i] = xlsx.Text(v)
	}
	return row
}

func (e *env) importXLSX(raw []byte, dryRun bool) (int, importReply) {
	e.t.Helper()
	var out importReply
	code := e.call("POST", "/api/tasks/import", map[string]any{
		"name": `C:\Users\ai-do\Tải về\việc tuần.xlsx`, "data": base64.StdEncoding.EncodeToString(raw), "dryRun": dryRun,
	}, &out)
	return code, out
}

func (e *env) download(path string) []byte {
	e.t.Helper()
	resp, err := http.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), ".xlsx") {
		e.t.Fatalf("%s: HTTP %d, %q", path, resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	return raw
}

func (e *env) taskCount() int {
	e.t.Helper()
	var list struct {
		Tasks []store.Task `json:"tasks"`
	}
	e.call("GET", "/api/tasks", nil, &list)
	return len(list.Tasks)
}

func TestImportTasksFromExcel(t *testing.T) {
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

	// File mẫu: sheet Task chỉ có dòng tên cột; sheet Hướng dẫn nêu các tên đang có.
	template := e.download("/api/tasks/import-template")
	blank, err := xlsx.Read(template, importSheet, 0)
	if err != nil || len(blank.Rows) != 1 || len(blank.Rows[0].Cells) != importColCount || blank.Rows[0].Cell(colTitle).Text != "Tiêu đề" {
		t.Fatalf("sheet Task của file mẫu = %+v, %v", blank, err)
	}
	guide, err := xlsx.Read(template, "Hướng dẫn", 0)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range guide.Rows {
		for _, c := range r.Cells {
			all = append(all, c.Text)
		}
	}
	for _, want := range []string{"Cụm Dev-UAT", "hub · m2", "repo", "viet-api", "Người nhận", "Lưu ý"} {
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("sheet Hướng dẫn thiếu %q", want)
		}
	}
	// File mẫu chưa điền thì chưa có gì để nhập.
	if code, out := e.importXLSX(template, true); code != http.StatusBadRequest || !strings.Contains(out.Error, "chưa có dòng task") {
		t.Errorf("nhập file mẫu trống: HTTP %d %q", code, out.Error)
	}

	start := time.Now().AddDate(0, 0, 3).Truncate(time.Minute)
	due := time.Date(2031, 6, 5, 17, 30, 0, 0, time.Local)
	good := importFile(t,
		texts("Việc chưa gán"),
		texts("  Việc của tôi ", "tự làm", "tôi", "", "CAO", start.Format("02/01/2006 15:04"), "05/06/2031"),
		[]xlsx.Cell{xlsx.Text("Việc của cụm"), xlsx.Text("làm đi"), xlsx.Text("cụm dev-uat"), xlsx.Text("REPO"), xlsx.Text("thấp"),
			xlsx.Time(&start), xlsx.Time(&due), xlsx.Text("VIET-API, viet-api")},
		nil, // dòng trống giữa chừng
		texts("Việc của agent", "", " hub  ·  M2 ", "repo", "", "", "2031-06-05 08:00"),
		texts("Agent model đầu", "", "hub", "repo"),
		texts("Cụm không ghi chữ cụm", "", "Dev-UAT", "repo"),
	)
	code, preview := e.importXLSX(good, true)
	if code != http.StatusOK || preview.Valid != 6 || preview.Invalid != 0 || preview.Created != 0 || len(preview.Rows) != 6 {
		t.Fatalf("xem trước: HTTP %d %+v", code, preview)
	}
	if preview.File != "việc tuần.xlsx" || preview.Sheet != importSheet {
		t.Errorf("tên file %q, sheet %q", preview.File, preview.Sheet)
	}
	if r := preview.Rows[2]; r.Line != 4 || r.Assignee != "Cụm Dev-UAT" || r.Project != "repo" || r.Priority != "low" ||
		r.StartAt == nil || !r.StartAt.Equal(start) || r.DueDate != "2031-06-05T17:30" || len(r.Skills) != 2 {
		t.Errorf("dòng của cụm khi xem trước = %+v", r)
	}
	if r := preview.Rows[3]; r.Line != 6 || r.Assignee != "hub · m2" {
		t.Errorf("dòng sau dòng trống = %+v", r)
	}
	if n := e.taskCount(); n != 0 {
		t.Fatalf("xem trước đã tạo %d task", n)
	}

	code, done := e.importXLSX(good, false)
	if code != http.StatusOK || done.Created != 6 || done.LastID-done.FirstID != 5 {
		t.Fatalf("nhập: HTTP %d %+v", code, done)
	}
	var list struct {
		Tasks []store.Task `json:"tasks"`
	}
	e.call("GET", "/api/tasks", nil, &list)
	byTitle := map[string]store.Task{}
	for _, task := range list.Tasks {
		if task.Status != store.StatusTodo {
			t.Errorf("task %q ở trạng thái %s, muốn todo", task.Title, task.Status)
		}
		byTitle[task.Title] = task
	}
	if len(byTitle) != 6 {
		t.Fatalf("có %d task sau khi nhập: %v", len(byTitle), byTitle)
	}
	if task := byTitle["Việc chưa gán"]; task.Assignee != store.AssigneeNone || task.Priority != store.PriorityNormal || task.ProjectID != nil || task.StartAt != nil {
		t.Errorf("task chưa gán = %+v", task)
	}
	if task := byTitle["Việc của tôi"]; task.Assignee != store.AssigneeMe || task.Prompt != "tự làm" || task.Priority != store.PriorityHigh ||
		task.StartAt == nil || !task.StartAt.Equal(start) || task.DueDate != "2031-06-05" {
		t.Errorf("task của tôi = %+v", task)
	}
	if task := byTitle["Việc của cụm"]; task.Assignee != store.AssigneeCrew || task.CrewID == nil || *task.CrewID != crew.ID ||
		task.ProjectID == nil || *task.ProjectID != projectID || task.Priority != store.PriorityLow ||
		task.StartAt == nil || !task.StartAt.Equal(start) || task.DueDate != "2031-06-05T17:30" || !slices.Equal(task.Skills, []string{"viet-api"}) {
		t.Errorf("task của cụm = %+v", task)
	}
	if task := byTitle["Việc của agent"]; task.Assignee != store.AssigneeAgent || task.ProviderID == nil || *task.ProviderID != hub.ID ||
		task.Model != "m2" || task.DueDate != "2031-06-05T08:00" {
		t.Errorf("task của agent = %+v", task)
	}
	if task := byTitle["Agent model đầu"]; task.Model != "m1" {
		t.Errorf("thiếu model thì lấy model đầu của provider: %+v", task)
	}
	if task := byTitle["Cụm không ghi chữ cụm"]; task.Assignee != store.AssigneeCrew {
		t.Errorf("tên cụm viết thẳng: %+v", task)
	}
	var acts struct {
		Activity []struct{ Kind, Message string } `json:"activity"`
	}
	e.call("GET", "/api/activity", nil, &acts)
	logged := 0
	for _, a := range acts.Activity {
		if a.Kind == "task.imported" {
			logged++
			if !strings.Contains(a.Message, "6 task") || !strings.Contains(a.Message, "việc tuần.xlsx") || strings.Contains(a.Message, "ai-do") {
				t.Errorf("dòng nhật ký = %q", a.Message)
			}
		}
		if a.Kind == "task.created" || a.Kind == "task.queued" {
			t.Errorf("nhập không được ghi từng task hay đưa task vào hàng chờ: %s %q", a.Kind, a.Message)
		}
	}
	if logged != 1 {
		t.Errorf("nhật ký có %d dòng nhập, muốn 1", logged)
	}

	// File xuất ra nhập lại được: cột trùng tên, các cột khác bị bỏ qua.
	code, again := e.importXLSX(e.download("/api/tasks/export?sort=id&dir=asc"), true)
	if code != http.StatusOK || again.Valid != 6 || again.Invalid != 0 || !slices.Contains(again.Ignored, "#") || !slices.Contains(again.Ignored, "Trạng thái") {
		t.Fatalf("nhập lại file xuất: HTTP %d %+v", code, again)
	}
	if r := again.Rows[2]; r.Assignee != "Cụm Dev-UAT" || r.DueDate != "2031-06-05T17:30" || r.StartAt == nil || !r.StartAt.Equal(start) {
		t.Errorf("dòng của cụm đọc lại từ file xuất = %+v", r)
	}
	_ = claudeID
}

func TestImportReportsEveryBadRowAndCreatesNothing(t *testing.T) {
	e := newEnv(t)
	e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub)
	if code := e.call("POST", "/api/crews", crewBody("Dev-UAT", hub.ID), nil); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}
	e.call("POST", "/api/skills", map[string]any{"name": "viet-api", "description": "Cách viết API", "body": "Bước 1.\n"}, nil)
	// Hai project cùng tên: không biết chọn cái nào.
	for range 2 {
		if code := e.call("POST", "/api/projects", map[string]any{"name": "trùng", "repoPath": testutil.NewRepo(t)}, nil); code != http.StatusCreated {
			t.Fatalf("tạo project trùng tên: HTTP %d", code)
		}
	}

	cases := []struct {
		row  []xlsx.Cell
		want string // một đoạn của lỗi; rỗng = dòng hợp lệ
	}{
		{texts("", "có nội dung mà không có tiêu đề"), "Thiếu tiêu đề"},
		{texts("a", "", "Cụm Không Có", "repo"), `Không có cụm agent tên "Không Có"`},
		{texts("a", "", "ai đó"), "Không có cụm agent hay provider"},
		{texts("a", "", "hub · m9", "repo"), `không có model "m9"`},
		{texts("a", "", "", "khác"), `Không có project tên "khác"`},
		{texts("a", "", "", "Trùng"), "2 project cùng tên"},
		{texts("a", "", "", "", "gấp"), `Ưu tiên "gấp" không hợp lệ`},
		{texts("a", "", "", "", "", "01/01/2020 08:00"), "đã qua"},
		{texts("a", "", "", "", "", "hôm nay"), "Giờ bắt đầu"},
		{texts("a", "", "", "", "", "", "32/13/2031"), "Hạn chót"},
		{[]xlsx.Cell{xlsx.Text("a"), {}, {}, {}, {}, {}, xlsx.Int(5)}, "Hạn chót"},
		{texts("a", "", "Cụm Dev-UAT", "repo", "", "", "", "khong-co"), `Không có skill "khong-co"`},
		{texts("a", "", "Tôi", "", "", "", "", "viet-api"), "Skill chỉ dùng cho"},
		{texts("a", "", "Cụm Dev-UAT"), "cần chọn project"},
		{texts(strings.Repeat("dài", 67)), "Tiêu đề dài quá"},
		{texts("Dòng đúng duy nhất", "", "Cụm Dev-UAT", "repo", "", "", "", "viet-api"), ""},
	}
	rows := make([][]xlsx.Cell, len(cases))
	for i, c := range cases {
		rows[i] = c.row
	}
	raw := importFile(t, rows...)
	code, out := e.importXLSX(raw, true)
	if code != http.StatusOK || len(out.Rows) != len(cases) || out.Valid != 1 || out.Invalid != len(cases)-1 {
		t.Fatalf("xem trước: HTTP %d, %d dòng, %d đúng, %d lỗi", code, len(out.Rows), out.Valid, out.Invalid)
	}
	for i, c := range cases {
		r := out.Rows[i]
		if r.Line != i+2 {
			t.Errorf("dòng thứ %d mang số dòng %d", i, r.Line)
		}
		switch {
		case c.want == "" && len(r.Errors) != 0:
			t.Errorf("dòng %d phải hợp lệ: %v", r.Line, r.Errors)
		case c.want != "" && (len(r.Errors) != 1 || !strings.Contains(r.Errors[0], c.want)):
			t.Errorf("dòng %d: lỗi %q, muốn đúng một lỗi chứa %q", r.Line, r.Errors, c.want)
		}
	}
	if code, out := e.importXLSX(raw, false); code != http.StatusBadRequest || !strings.Contains(out.Error, "15 dòng lỗi") {
		t.Errorf("nhập file còn lỗi: HTTP %d %q", code, out.Error)
	}
	if n := e.taskCount(); n != 0 {
		t.Errorf("file còn dòng lỗi mà vẫn tạo %d task", n)
	}
}

func TestImportRejectsUnusableFiles(t *testing.T) {
	e := newEnv(t)
	sheet := func(name string, titles []string, rows ...[]xlsx.Cell) []byte {
		cols := make([]xlsx.Column, len(titles))
		for i, title := range titles {
			cols[i] = xlsx.Column{Title: title}
		}
		var buf bytes.Buffer
		if err := xlsx.WriteBook(&buf, xlsx.Sheet{Name: name, Cols: cols, Rows: rows}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	many := make([][]xlsx.Cell, maxImportRows+1)
	for i := range many {
		many[i] = texts("việc")
	}
	for name, c := range map[string]struct {
		raw  []byte
		want string
	}{
		"không phải Excel":   {[]byte("Tiêu đề,Nội dung\nviệc,làm"), "Không đọc được file"},
		"file bị mã hóa":     {append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 504)...), "bị mã hóa"},
		"thiếu cột tiêu đề":  {sheet("Task", []string{"Tên việc", "Project"}, texts("a", "b")), `Không thấy cột "Tiêu đề"`},
		"hai cột trùng":      {sheet("Task", []string{"Tiêu đề", "Title"}, texts("a", "b")), `hai cột "Tiêu đề"`},
		"chỉ có tên cột":     {importFile(t), "chưa có dòng task"},
		"chỉ có cột bị bỏ":   {sheet("Task", []string{"Tiêu đề", "Ghi chú"}, texts("", "ghi chú bên lề")), "chưa có dòng task"},
		"quá nhiều dòng":     {importFile(t, many...), "hơn 500 dòng"},
		"vừa đủ số dòng tối": {importFile(t, many[:maxImportRows]...), ""},
	} {
		code, out := e.importXLSX(c.raw, true)
		if c.want == "" {
			if code != http.StatusOK || out.Valid != maxImportRows {
				t.Errorf("%s: HTTP %d, %d dòng đúng (%s)", name, code, out.Valid, out.Error)
			}
			continue
		}
		if code != http.StatusBadRequest || !strings.Contains(out.Error, c.want) {
			t.Errorf("%s: HTTP %d %q, muốn 400 chứa %q", name, code, out.Error, c.want)
		}
	}

	// Sheet không tên Task thì đọc sheet đầu; tên cột không phân biệt hoa thường và nhận cả tên khác.
	other := sheet("Sheet1", []string{"  TIÊU ĐỀ ", "Nội dung", "Độ ưu tiên"}, texts("Việc ở sheet khác", "mô tả", "cao"))
	if code, out := e.importXLSX(other, false); code != http.StatusOK || out.Created != 1 || out.Sheet != "Sheet1" || out.Rows[0].Priority != "high" {
		t.Errorf("sheet tên khác: HTTP %d %+v", code, out)
	}

	var out importReply
	if code := e.call("POST", "/api/tasks/import", map[string]any{"data": "không phải base64!", "dryRun": true}, &out); code != http.StatusBadRequest {
		t.Errorf("base64 hỏng: HTTP %d", code)
	}
	if code := e.call("POST", "/api/tasks/import", map[string]any{"dryRun": true}, &out); code != http.StatusBadRequest {
		t.Errorf("không có file: HTTP %d", code)
	}
	big := map[string]any{"data": base64.StdEncoding.EncodeToString(make([]byte, maxImportBytes+1)), "dryRun": true}
	if code := e.call("POST", "/api/tasks/import", big, &out); code != http.StatusBadRequest || !strings.Contains(out.Error, "5 MB") {
		t.Errorf("file quá lớn: HTTP %d %q", code, out.Error)
	}
	// Gửi file kiểu form thường (không phải JSON) bị chặn như mọi thay đổi khác.
	resp, err := http.Post(e.srv.URL+"/api/tasks/import", "multipart/form-data; boundary=x", strings.NewReader("--x--"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("gửi form: HTTP %d, muốn 415", resp.StatusCode)
	}
}
