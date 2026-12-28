package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"workbench/internal/store"
	"workbench/internal/xlsx"
)

// Nhập task từ file Excel. File mẫu có sheet "Task" để điền, mỗi dòng một task, và sheet "Hướng dẫn". Tên cột trùng với
// file xuất ra (exportColumns) và được nhận theo tên chứ không theo vị trí, nên file xuất ra sửa lại rồi nhập vào được.
// Task nhập vào luôn nằm ở cột cần làm và chưa chạy; file còn dòng lỗi thì không task nào được tạo.

const (
	maxImportRows  = 500
	maxImportBytes = 5 << 20
	importSheet    = "Task"
	previewRunes   = 200 // phần nội dung giao việc gửi về để xem trước
)

// Các cột của file nhập, theo thứ tự trong file mẫu.
const (
	colTitle = iota
	colPrompt
	colAssignee
	colProject
	colPriority
	colStart
	colDue
	colSkills
	importColCount
)

type importColumn struct {
	col      xlsx.Column
	aliases  []string // tên khác của cột cũng được nhận, viết thường
	required string   // cột "Bắt buộc" trong sheet hướng dẫn
	how      string   // cách điền
}

var importColumns = [importColCount]importColumn{
	colTitle: {col: xlsx.Column{Title: "Tiêu đề", Width: 46}, aliases: []string{"title"}, required: "Có",
		how: "Tên ngắn của việc, tối đa 200 ký tự."},
	colPrompt: {col: xlsx.Column{Title: "Nội dung giao việc", Width: 70}, aliases: []string{"nội dung", "prompt"}, required: "Không",
		how: "Mô tả việc cần làm. Với agent và cụm agent, đây là lời giao việc."},
	colAssignee: {col: xlsx.Column{Title: "Người nhận", Width: 28}, aliases: []string{"assignee"}, required: "Không",
		how: `Để trống là chưa gán. "Tôi" là bạn tự làm. "Cụm <tên cụm>" là giao cho một cụm agent. "<tên provider> · <model>" là giao cho một agent; bỏ phần model thì dùng model đầu tiên của provider.`},
	colProject: {col: xlsx.Column{Title: "Project", Width: 22}, required: "Khi giao cho agent hoặc cụm agent",
		how: "Tên một project đã có trong Cài đặt: thư mục mà agent sẽ làm việc."},
	colPriority: {col: xlsx.Column{Title: "Ưu tiên", Width: 10}, aliases: []string{"độ ưu tiên", "priority"}, required: "Không",
		how: "Cao, Thường hoặc Thấp. Để trống là Thường."},
	colStart: {col: xlsx.Column{Title: "Giờ bắt đầu", Width: 18, AsText: true}, required: "Không",
		how: "Ngày giờ dạng ngày/tháng/năm giờ:phút, phải ở tương lai. Tới giờ đó, task giao cho agent hoặc cụm agent tự chạy, còn task của bạn chuyển sang Đang làm."},
	colDue: {col: xlsx.Column{Title: "Hạn chót", Width: 18, AsText: true}, required: "Không",
		how: "Ngày dạng ngày/tháng/năm, có thể kèm giờ:phút."},
	colSkills: {col: xlsx.Column{Title: "Skill", Width: 24}, aliases: []string{"skills"}, required: "Không",
		how: "Tên các skill trong thư viện, cách nhau bằng dấu phẩy. Chỉ dùng cho task giao cho agent hoặc cụm agent."},
}

// fold đưa chữ về dạng để so sánh: chữ thường, bỏ khoảng trắng thừa.
func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// importRow là một dòng task của file: phần để xem trước và các lỗi của dòng.
type importRow struct {
	Line     int        `json:"line"` // số dòng trong Excel
	Title    string     `json:"title"`
	Prompt   string     `json:"prompt"`   // đã cắt ngắn
	Assignee string     `json:"assignee"` // nhãn người nhận đã nhận ra; chưa nhận ra thì là chữ trong file
	Project  string     `json:"project"`
	Priority string     `json:"priority"` // low, normal, high; rỗng nếu ô ghi sai
	StartAt  *time.Time `json:"startAt"`
	DueDate  string     `json:"dueDate"`
	Skills   []string   `json:"skills"`
	// Automated: task giao cho agent hoặc cụm agent. Kèm giờ bắt đầu thì tới giờ task tự chạy.
	Automated bool     `json:"automated"`
	Errors    []string `json:"errors"`
	// Backlog: số các mục backlog mà task này được tạo ra từ đó (chỉ có ở task do agent đưa ra).
	Backlog []int64 `json:"backlog,omitempty"`

	fields store.TaskFields
}

type importResult struct {
	File    string      `json:"file"`
	Sheet   string      `json:"sheet"`
	Rows    []importRow `json:"rows"`
	Valid   int         `json:"valid"`
	Invalid int         `json:"invalid"`
	Ignored []string    `json:"ignoredColumns"` // cột trong file mà workbench không nhập
	Created int         `json:"created"`        // số task đã tạo; 0 khi chỉ xem trước
	FirstID int64       `json:"firstId"`
	LastID  int64       `json:"lastId"`
}

// importer giữ những gì cần để hiểu một dòng: các tên đang có trong workbench.
type importer struct {
	s         *server
	now       time.Time
	date1904  bool
	projects  []store.Project
	providers []store.Provider
	crews     []store.Crew
	skills    map[string]string // tên viết thường -> tên trong thư viện
}

func (s *server) newImporter(ctx context.Context) (*importer, error) {
	im := &importer{s: s, now: time.Now(), skills: map[string]string{}}
	var err error
	if im.projects, err = s.store.ListProjects(ctx); err != nil {
		return nil, err
	}
	if im.providers, err = s.store.ListProviders(ctx); err != nil {
		return nil, err
	}
	if im.crews, err = s.store.ListCrews(ctx); err != nil {
		return nil, err
	}
	library, err := s.engine.Skills().List()
	if err != nil {
		return nil, err
	}
	for _, sk := range library {
		im.skills[strings.ToLower(sk.Name)] = sk.Name
	}
	return im, nil
}

// named tìm trong list đúng một phần tử có tên name, không phân biệt hoa thường. n là số phần tử trùng tên.
func named[T any](list []T, name string, nameOf func(T) string) (found T, n int) {
	key := fold(name)
	for _, item := range list {
		if fold(nameOf(item)) == key {
			if n == 0 {
				found = item
			}
			n++
		}
	}
	return found, n
}

func (im *importer) crew(name string) (store.Crew, int) {
	return named(im.crews, name, func(c store.Crew) string { return c.Name })
}

func (im *importer) provider(name string) (store.Provider, int) {
	return named(im.providers, name, func(p store.Provider) string { return p.Name })
}

// assignee hiểu ô Người nhận và ghi vào f. Trả về nhãn người nhận, hoặc lỗi để báo cho người dùng.
func (im *importer) assignee(raw string, f *store.TaskFields) (label, problem string) {
	raw = strings.Join(strings.Fields(raw), " ")
	switch fold(raw) {
	case "", "chưa gán", "chua gan":
		return "", ""
	case "tôi", "toi", "me":
		f.Assignee = store.AssigneeMe
		return "Tôi", ""
	}
	useCrew := func(c store.Crew) (string, string) {
		f.Assignee, f.CrewID = store.AssigneeCrew, c.ID
		return "Cụm " + c.Name, ""
	}
	for _, prefix := range []string{"cụm ", "cum "} {
		if !strings.HasPrefix(fold(raw), prefix) {
			continue
		}
		// Bỏ chữ "Cụm" đầu ô: phần còn lại là tên cụm.
		name := strings.TrimSpace(raw[strings.Index(raw, " ")+1:])
		if c, n := im.crew(name); n > 0 {
			return useCrew(c)
		}
		if c, n := im.crew(raw); n > 0 { // cụm có tên bắt đầu bằng chính chữ "Cụm"
			return useCrew(c)
		}
		return raw, fmt.Sprintf("Không có cụm agent tên %q.", name)
	}
	// "<provider> · <model>", hoặc chỉ tên provider. Tên provider có thể tự chứa dấu "·" nên thử cả ô trước.
	name, model := raw, ""
	p, n := im.provider(name)
	if n == 0 {
		if i := strings.LastIndex(raw, "·"); i >= 0 {
			name, model = strings.TrimSpace(raw[:i]), strings.TrimSpace(raw[i+len("·"):])
			p, n = im.provider(name)
		}
	}
	switch {
	case n > 1:
		return raw, fmt.Sprintf("Có %d provider cùng tên %q; hãy đổi tên cho khác nhau rồi nhập lại.", n, name)
	case n == 1:
		if model != "" && len(p.Models) > 0 {
			i := slices.IndexFunc(p.Models, func(m string) bool { return strings.EqualFold(m, model) })
			if i < 0 {
				return raw, fmt.Sprintf("Provider %q không có model %q (đang có: %s).", p.Name, model, strings.Join(p.Models, ", "))
			}
			model = p.Models[i]
		}
		if model == "" && len(p.Models) > 0 {
			model = p.Models[0]
		}
		f.Assignee, f.ProviderID, f.Model = store.AssigneeAgent, p.ID, model
		if model == "" {
			return p.Name, ""
		}
		return p.Name + " · " + model, ""
	}
	if c, n := im.crew(raw); n > 0 { // viết thẳng tên cụm, không có chữ "Cụm"
		return useCrew(c)
	}
	return raw, fmt.Sprintf(`Không có cụm agent hay provider tên %q. Hãy ghi "Tôi", "Cụm <tên cụm>" hoặc "<tên provider> · <model>".`, raw)
}

var importPriorities = map[string]string{
	"": store.PriorityNormal, "thường": store.PriorityNormal, "thuong": store.PriorityNormal, "normal": store.PriorityNormal,
	"cao": store.PriorityHigh, "high": store.PriorityHigh,
	"thấp": store.PriorityLow, "thap": store.PriorityLow, "low": store.PriorityLow,
}

// Các cách viết ngày giờ được nhận ở ô chữ. Ngày đứng trước tháng, như cách viết ở Việt Nam.
var importTimeLayouts = []struct {
	layout string
	clock  bool
}{
	{"2/1/2006 15:04", true}, {"2/1/2006 15:04:05", true}, {"2/1/2006", false},
	{"2-1-2006 15:04", true}, {"2-1-2006", false},
	{"2006-01-02 15:04", true}, {"2006-01-02T15:04", true}, {"2006-01-02 15:04:05", true}, {"2006-01-02T15:04:05", true},
	{"2006-01-02", false},
}

// when đọc một ô ngày giờ theo giờ của máy. clock cho biết ô có kèm giờ trong ngày.
func (im *importer) when(v xlsx.Value) (at time.Time, clock, ok bool) {
	if v.IsNum {
		// Ô ngày giờ thật của Excel: số ngày, phần lẻ là giờ trong ngày.
		at, ok = xlsx.SerialTime(v.Num, im.date1904, time.Local)
		return at, ok && (at.Hour() != 0 || at.Minute() != 0 || at.Second() != 0), ok
	}
	text := strings.Join(strings.Fields(v.Text), " ")
	// Agent hay viết ngày giờ kèm múi giờ (RFC 3339); đổi về giờ của máy.
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at.Local(), true, true
	}
	for _, l := range importTimeLayouts {
		if at, err := time.ParseInLocation(l.layout, text, time.Local); err == nil {
			return at, l.clock, true
		}
	}
	return time.Time{}, false, false
}

// row hiểu một dòng dữ liệu; cols[c] là vị trí của cột c trong file, -1 nếu file không có cột đó.
func (im *importer) row(ctx context.Context, r xlsx.Row, cols [importColCount]int) (importRow, error) {
	cell := func(c int) xlsx.Value {
		if cols[c] < 0 {
			return xlsx.Value{}
		}
		return r.Cell(cols[c])
	}
	text := func(c int) string { return strings.TrimSpace(cell(c).Text) }
	out := importRow{Line: r.Line, Skills: []string{}, Errors: []string{}}
	fail := func(format string, args ...any) { out.Errors = append(out.Errors, fmt.Sprintf(format, args...)) }
	f := &out.fields

	f.Title, f.Prompt = text(colTitle), text(colPrompt)
	out.Title, out.Prompt = f.Title, f.Prompt
	if utf8.RuneCountInString(out.Prompt) > previewRunes {
		out.Prompt = string([]rune(out.Prompt)[:previewRunes]) + "…"
	}
	if f.Title == "" {
		fail("Thiếu tiêu đề.")
	}

	label, problem := im.assignee(text(colAssignee), f)
	out.Assignee, out.Automated = label, store.Automated(f.Assignee)
	if problem != "" {
		fail("%s", problem)
	}

	if name := text(colProject); name != "" {
		out.Project = name
		p, n := named(im.projects, name, func(p store.Project) string { return p.Name })
		switch n {
		case 0:
			fail("Không có project tên %q.", name)
		case 1:
			f.ProjectID, out.Project = p.ID, p.Name
		default:
			fail("Có %d project cùng tên %q; hãy đổi tên cho khác nhau rồi nhập lại.", n, name)
		}
	}

	if p, ok := importPriorities[fold(text(colPriority))]; ok {
		f.Priority, out.Priority = p, p
	} else {
		fail("Ưu tiên %q không hợp lệ: hãy ghi Cao, Thường hoặc Thấp.", text(colPriority))
	}

	if v := cell(colStart); !v.Blank() {
		at, _, ok := im.when(v)
		switch {
		case !ok:
			fail("Giờ bắt đầu %q không đọc được: hãy ghi dạng 27/12/2027 14:05.", strings.TrimSpace(v.Text))
		case !at.After(im.now):
			out.StartAt = &at
			fail("Giờ bắt đầu %s đã qua.", at.Format("02/01/2006 15:04"))
		default:
			out.StartAt, f.StartAt = &at, at.UnixMilli()
		}
	}
	if v := cell(colDue); !v.Blank() {
		at, clock, ok := im.when(v)
		switch {
		case !ok:
			fail("Hạn chót %q không đọc được: hãy ghi dạng 27/12/2027 hoặc 27/12/2027 14:05.", strings.TrimSpace(v.Text))
		case clock:
			f.DueDate = at.Format("2006-01-02T15:04")
		default:
			f.DueDate = at.Format("2006-01-02")
		}
		out.DueDate = f.DueDate
	}

	var names []string
	for _, name := range strings.FieldsFunc(text(colSkills), func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if known, ok := im.skills[strings.ToLower(name)]; ok {
			names = append(names, known)
		} else {
			names = append(names, name)
			fail("Không có skill %q trong thư viện.", name)
		}
	}
	if len(names) > 0 {
		out.Skills = names
		f.Skills = store.NameList(names)
		if problem == "" && !store.Automated(f.Assignee) {
			fail("Skill chỉ dùng cho task giao cho agent hoặc cụm agent.")
		}
	}

	// Các quy tắc chung của mọi task (độ dài, giao cho agent thì cần project, …). Chỉ kiểm khi dòng chưa có lỗi, để
	// không báo thêm lỗi kéo theo của một ô đã sai.
	if len(out.Errors) == 0 {
		var bad badRequest
		if err := im.s.cleanTask(ctx, f); errors.As(err, &bad) {
			fail("%s", bad.Error())
		} else if err != nil {
			return out, err
		}
	}
	return out, nil
}

// parse đọc file và hiểu từng dòng. Lỗi của cả file (không đọc được, thiếu cột, quá dài) trả về dạng badRequest.
func (s *server) parseImport(ctx context.Context, raw []byte) (importResult, error) {
	// Thêm 1 cho dòng tiêu đề; dòng trống không tính.
	table, err := xlsx.Read(raw, importSheet, maxImportRows+1)
	switch {
	case errors.Is(err, xlsx.ErrEncrypted):
		return importResult{}, badRequest("File đã bị mã hóa nên workbench không đọc được: Excel đã đặt mật khẩu hoặc gắn nhãn bảo mật có mã hóa khi lưu " +
			"(hoặc đây là file .xls đời cũ). Hãy lưu lại thành file .xlsx không mã hóa rồi chọn lại.")
	case errors.Is(err, xlsx.ErrTooManyRows):
		return importResult{}, badRequest(fmt.Sprintf("File có hơn %d dòng task. Hãy tách thành nhiều file.", maxImportRows))
	case err != nil:
		return importResult{}, badRequest("Không đọc được file. Hãy dùng file Excel đuôi .xlsx, tốt nhất là tải file mẫu về rồi điền.")
	}
	res := importResult{Sheet: table.Sheet, Rows: []importRow{}, Ignored: []string{}}
	if len(table.Rows) == 0 {
		return res, badRequest(fmt.Sprintf("Sheet %q trống. Hãy tải file mẫu về rồi điền.", table.Sheet))
	}

	// Dòng có dữ liệu đầu tiên là dòng tên cột.
	var cols [importColCount]int
	for c := range cols {
		cols[c] = -1
	}
	head := table.Rows[0]
	for i, v := range head.Cells {
		name := fold(v.Text)
		if name == "" {
			continue
		}
		c := slices.IndexFunc(importColumns[:], func(ic importColumn) bool {
			return fold(ic.col.Title) == name || slices.Contains(ic.aliases, name)
		})
		switch {
		case c < 0:
			res.Ignored = append(res.Ignored, strings.TrimSpace(v.Text))
		case cols[c] >= 0:
			return res, badRequest(fmt.Sprintf("File có hai cột %q. Hãy giữ lại một cột.", importColumns[c].col.Title))
		default:
			cols[c] = i
		}
	}
	if cols[colTitle] < 0 {
		return res, badRequest(fmt.Sprintf("Không thấy cột %q ở dòng %d của sheet %q. Hãy tải file mẫu về rồi điền, và giữ nguyên dòng tên cột.",
			importColumns[colTitle].col.Title, head.Line, table.Sheet))
	}

	im, err := s.newImporter(ctx)
	if err != nil {
		return res, err
	}
	im.date1904 = table.Date1904
	for _, r := range table.Rows[1:] {
		// Dòng chỉ có dữ liệu ở các cột workbench không nhập (ghi chú bên lề) thì bỏ qua.
		if !slices.ContainsFunc(cols[:], func(i int) bool { return i >= 0 && !r.Cell(i).Blank() }) {
			continue
		}
		row, err := im.row(ctx, r, cols)
		if err != nil {
			return res, err
		}
		if len(row.Errors) > 0 {
			res.Invalid++
		} else {
			res.Valid++
		}
		res.Rows = append(res.Rows, row)
	}
	if len(res.Rows) == 0 {
		return res, badRequest(fmt.Sprintf("Sheet %q chưa có dòng task nào dưới dòng tên cột.", table.Sheet))
	}
	return res, nil
}

// importTasks nhận file Excel (base64 trong JSON, vì API chỉ nhận thay đổi dạng JSON). dryRun là chỉ kiểm tra để xem
// trước; không thì tạo mọi task của file ở cột cần làm, với điều kiện không dòng nào lỗi.
func (s *server) importTasks(r *http.Request) (any, error) {
	const maxBody = maxImportBytes/3*4 + 64<<10 // base64 dài hơn file gốc một phần ba
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, badRequest("Không đọc được file gửi lên.")
	}
	tooBig := badRequest(fmt.Sprintf("File lớn hơn %d MB.", maxImportBytes>>20))
	if len(body) > maxBody {
		return nil, tooBig
	}
	var req struct {
		Name   string `json:"name"`
		Data   string `json:"data"`
		DryRun bool   `json:"dryRun"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, badRequest("body không phải JSON hợp lệ")
	}
	raw, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(raw) == 0 {
		return nil, badRequest("Chưa có file, hoặc file gửi lên bị hỏng.")
	}
	if len(raw) > maxImportBytes {
		return nil, tooBig
	}
	ctx := r.Context()
	res, err := s.parseImport(ctx, raw)
	if err != nil {
		return nil, err
	}
	// Chỉ giữ tên file, bỏ đường dẫn, và không để một tên dài bất thường vào nhật ký.
	res.File = filepath.Base(strings.ReplaceAll(strings.TrimSpace(req.Name), `\`, "/"))
	if res.File == "." || res.File == "/" {
		res.File = ""
	}
	if r := []rune(res.File); len(r) > 120 {
		res.File = string(r[:120]) + "…"
	}
	if req.DryRun {
		return res, nil
	}
	if res.Invalid > 0 {
		return nil, badRequest(fmt.Sprintf("File còn %d dòng lỗi nên chưa tạo task nào. Hãy sửa file rồi nhập lại.", res.Invalid))
	}
	tasks := make([]store.NewTask, len(res.Rows))
	for i, row := range res.Rows {
		tasks[i] = store.NewTask{TaskFields: row.fields, Status: store.StatusTodo}
	}
	ids, err := s.store.CreateTasks(ctx, tasks)
	if err != nil {
		return nil, err
	}
	res.Created, res.FirstID, res.LastID = len(ids), ids[0], ids[len(ids)-1]
	from := "file Excel"
	if res.File != "" {
		from = fmt.Sprintf("file %q", res.File)
	}
	span := "#" + strconv.FormatInt(res.FirstID, 10)
	if res.LastID != res.FirstID {
		span += "–#" + strconv.FormatInt(res.LastID, 10)
	}
	s.note(ctx, "task.imported", nil, fmt.Sprintf("Nhập %d task từ %s vào Cần làm: %s.", len(ids), from, span))
	return res, nil
}

// importTemplate trả về file Excel mẫu: sheet Task chỉ có dòng tên cột để điền, sheet Hướng dẫn giải thích từng cột kèm
// ví dụ và các tên đang có trong workbench này.
func (s *server) importTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	im, err := s.newImporter(ctx)
	if err != nil {
		writeError(w, r, err)
		return
	}
	who := []string{"Tôi"}
	for _, c := range im.crews {
		who = append(who, "Cụm "+c.Name)
	}
	for _, p := range im.providers {
		if len(p.Models) == 0 {
			who = append(who, p.Name)
		}
		for _, m := range p.Models {
			who = append(who, p.Name+" · "+m)
		}
	}
	var projects, skills []string
	for _, p := range im.projects {
		projects = append(projects, p.Name)
	}
	for _, name := range im.skills {
		skills = append(skills, name)
	}
	slices.Sort(skills)
	// Ví dụ lấy từ chính workbench này, để chép vào là nhập được.
	pick := func(list []string, i int, fallback string) string {
		if i < len(list) {
			return list[i]
		}
		return fallback
	}
	tomorrow := im.now.AddDate(0, 0, 1)
	available := [importColCount]string{
		colAssignee: strings.Join(who, "; "), colProject: strings.Join(projects, "; "), colSkills: strings.Join(skills, "; "),
	}
	examples := [importColCount]string{
		colTitle:    "Viết báo cáo tuần",
		colPrompt:   "Tổng hợp các việc đã xong trong tuần thành một báo cáo ngắn.",
		colAssignee: pick(who, 1, "Tôi"),
		colProject:  pick(projects, 0, ""),
		colPriority: "Cao",
		colStart:    tomorrow.Format("02/01/2006") + " 09:00",
		colDue:      tomorrow.AddDate(0, 0, 6).Format("02/01/2006"),
		colSkills:   pick(skills, 0, ""),
	}
	guide := [][]xlsx.Cell{}
	for c, ic := range importColumns {
		guide = append(guide, []xlsx.Cell{
			xlsx.Text(ic.col.Title), xlsx.Text(ic.required), xlsx.Text(ic.how), xlsx.Text(examples[c]), xlsx.Text(available[c]),
		})
	}
	for _, note := range []string{
		fmt.Sprintf("Điền task ở sheet %q, mỗi dòng một task, bắt đầu từ dòng 2. Giữ nguyên dòng tên cột; cột thêm vào bị bỏ qua.", importSheet),
		fmt.Sprintf("Task nhập vào nằm ở cột Cần làm và chưa chạy. File còn dòng lỗi thì không task nào được tạo. Mỗi file tối đa %d task.", maxImportRows),
		"Nhập chỉ tạo task mới, không sửa task đã có: nhập lại cùng một file sẽ tạo task trùng.",
	} {
		guide = append(guide, []xlsx.Cell{xlsx.Text("Lưu ý"), {}, xlsx.Text(note)})
	}
	cols := make([]xlsx.Column, importColCount)
	for c, ic := range importColumns {
		cols[c] = ic.col
	}
	var buf bytes.Buffer
	err = xlsx.WriteBook(&buf,
		xlsx.Sheet{Name: importSheet, Cols: cols},
		xlsx.Sheet{Name: "Hướng dẫn", Cols: []xlsx.Column{
			{Title: "Cột", Width: 20}, {Title: "Bắt buộc", Width: 30}, {Title: "Cách điền", Width: 110},
			{Title: "Ví dụ", Width: 50}, {Title: "Đang có trong workbench", Width: 70},
		}, Rows: guide},
	)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="workbench-task-mau.xlsx"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}
