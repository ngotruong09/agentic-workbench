package mantis

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Giới hạn để một lời gọi tool không trả về quá nhiều chữ cho agent.
const (
	defaultPage   = 25
	maxPage       = 50
	searchPage    = 50 // số ticket đọc mỗi trang khi tìm theo từ khóa
	searchPages   = 5  // số trang đọc mặc định khi tìm
	maxSearchPage = 20
	maxMatches    = 50
	maxNotes      = 60
	maxText       = 20000 // mô tả của một ticket
	maxNote       = 6000
)

// tool là một việc agent gọi được. write: tool làm thay đổi Mantis, chỉ có khi server được bật quyền ghi.
type tool struct {
	name, title, desc string
	props             map[string]any
	required          []string
	write             bool
	run               func(ctx context.Context, c *Client, a args) (any, error)
}

func prop(kind, desc string) map[string]any { return map[string]any{"type": kind, "description": desc} }

const (
	projectDesc = "Tên hoặc id của project trên Mantis."
	filterDesc  = "Bộ lọc: assigned (giao cho tôi), reported (tôi tạo), monitored (tôi theo dõi), unassigned (chưa giao ai), any (mọi ticket, mặc định), " +
		"hoặc id của một bộ lọc đã lưu (xem list_filters)."
)

var tools = []tool{
	{
		name: "whoami", title: "Tài khoản Mantis đang dùng",
		desc: "Cho biết API token đang dùng thuộc tài khoản nào, quyền gì, và server này có được phép tạo ticket hay chỉ xem. Gọi đầu tiên khi cần kiểm tra kết nối.",
		run:  whoami,
	},
	{
		name: "list_projects", title: "Liệt kê project",
		desc: "Các project trên Mantis mà tài khoản xem được, kể cả project con.",
		run:  listProjects,
	},
	{
		name: "get_project", title: "Chi tiết một project",
		desc:  "Category, phiên bản và các trường tùy chỉnh của một project (trường nào bắt buộc khi tạo ticket, nhận giá trị nào). Gọi trước khi tạo ticket.",
		props: map[string]any{"project": prop("string", projectDesc)}, required: []string{"project"},
		run: getProject,
	},
	{
		name: "list_filters", title: "Liệt kê bộ lọc đã lưu",
		desc:  "Các bộ lọc đã lưu trên Mantis mà tài khoản dùng được. Id của chúng dùng cho tham số filter của list_issues và search_issues.",
		props: map[string]any{"project": prop("string", projectDesc+" Bỏ trống: mọi project.")},
		run:   listFilters,
	},
	{
		name: "list_issues", title: "Liệt kê ticket",
		desc: "Một trang ticket, mới cập nhật đứng trước theo cách sắp của bộ lọc: id, tiêu đề, trạng thái, mức ưu tiên, người tạo, người xử lý. Đọc tiếp bằng page. " +
			"Muốn tìm theo chữ thì dùng search_issues; muốn đọc nội dung thì dùng get_issue.",
		props: map[string]any{
			"project": prop("string", projectDesc+" Bỏ trống: mọi project."), "filter": prop("string", filterDesc),
			"page": prop("integer", "Trang, bắt đầu từ 1."), "page_size": prop("integer", fmt.Sprintf("Số ticket mỗi trang, tối đa %d, mặc định %d.", maxPage, defaultPage)),
		},
		run: listIssues,
	},
	{
		name: "search_issues", title: "Tìm ticket theo từ khóa",
		desc: "Tìm ticket có chứa một cụm chữ trong tiêu đề, mô tả, ghi chú, category, tag hay trường tùy chỉnh; không phân biệt hoa thường và dấu tiếng Việt. " +
			"Mantis không tự tìm theo chữ, nên tool này đọc lần lượt từng trang ticket rồi lọc: thu hẹp bằng project và filter để nhanh và đủ hơn. " +
			"Kết quả cho biết đã đọc bao nhiêu ticket và còn ticket chưa đọc hay không.",
		props: map[string]any{
			"text": prop("string", "Cụm chữ cần tìm."), "project": prop("string", projectDesc+" Bỏ trống: mọi project."), "filter": prop("string", filterDesc),
			"max_pages": prop("integer", fmt.Sprintf("Số trang (mỗi trang %d ticket) đọc tối đa, mặc định %d, nhiều nhất %d.", searchPage, searchPages, maxSearchPage)),
		},
		required: []string{"text"},
		run:      searchIssues,
	},
	{
		name: "get_issue", title: "Đọc một ticket",
		desc:  "Toàn bộ một ticket: mô tả, các bước tái hiện, trường tùy chỉnh, ghi chú, tên file đính kèm, ticket liên quan và link mở trên Mantis.",
		props: map[string]any{"id": prop("integer", "Số của ticket.")}, required: []string{"id"},
		run: getIssue,
	},
	{
		name: "create_issue", title: "Tạo ticket", write: true,
		desc: "Tạo một ticket mới trên Mantis. Người khác sẽ thấy ticket này và Mantis có thể gửi email báo cho họ, nên chỉ tạo khi người dùng đã yêu cầu rõ và đã thấy nội dung. " +
			"Gọi get_project trước để biết category và trường tùy chỉnh bắt buộc. Mantis từ chối thì lời báo của nó được trả nguyên văn.",
		props: map[string]any{
			"project": prop("string", projectDesc), "summary": prop("string", "Tiêu đề ticket."), "description": prop("string", "Mô tả."),
			"category":               prop("string", "Tên category của project."),
			"priority":               prop("string", "Mức ưu tiên, ví dụ none, low, normal, high, urgent, immediate."),
			"severity":               prop("string", "Mức nghiêm trọng, ví dụ feature, trivial, text, tweak, minor, major, crash, block."),
			"reproducibility":        prop("string", "Khả năng tái hiện, ví dụ always, sometimes, random, have not tried, unable to reproduce, N/A."),
			"handler":                prop("string", "Tên đăng nhập của người được giao xử lý."),
			"steps_to_reproduce":     prop("string", "Các bước tái hiện."),
			"additional_information": prop("string", "Thông tin thêm."),
			"version":                prop("string", "Phiên bản sản phẩm gặp lỗi."),
			"target_version":         prop("string", "Phiên bản dự kiến sửa."),
			"tags":                   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Các tag."},
			"custom_fields":          map[string]any{"type": "object", "description": "Trường tùy chỉnh: tên trường -> giá trị.", "additionalProperties": true},
			"private":                prop("boolean", "true: ticket riêng tư. Mặc định là công khai trong project."),
		},
		required: []string{"project", "summary", "description"},
		run:      createIssue,
	},
	{
		name: "add_note", title: "Thêm ghi chú vào ticket", write: true,
		desc: "Thêm một ghi chú vào ticket đã có. Người theo dõi ticket sẽ thấy và có thể nhận email, nên chỉ thêm khi người dùng đã yêu cầu rõ.",
		props: map[string]any{
			"id": prop("integer", "Số của ticket."), "text": prop("string", "Nội dung ghi chú."),
			"private": prop("boolean", "true: ghi chú riêng tư. Mặc định là công khai."),
		},
		required: []string{"id", "text"},
		run:      addNote,
	},
}

func whoami(ctx context.Context, c *Client, _ args) (any, error) {
	data, err := c.call(ctx, http.MethodGet, "/users/me", nil, nil)
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	return compact(map[string]any{
		"id": m["id"], "name": m["name"], "real_name": m["real_name"], "access_level": name(m["access_level"]), "site": c.site,
	}), nil
}

func listProjects(ctx context.Context, c *Client, _ args) (any, error) {
	all, err := c.Projects(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(all))
	for _, p := range all {
		rows = append(rows, compact(map[string]any{
			"id": p["id"], "name": p["name"], "parent": p["parent"], "status": name(p["status"]), "enabled": p["enabled"],
			"description": clip(text(p["description"]), 200),
		}))
	}
	return map[string]any{"projects": rows, "total": len(rows)}, nil
}

func getProject(ctx context.Context, c *Client, a args) (any, error) {
	p, err := c.Project(ctx, a.str("project"))
	if err != nil {
		return nil, err
	}
	out := compact(map[string]any{
		"id": p["id"], "name": p["name"], "parent": p["parent"], "status": name(p["status"]), "enabled": p["enabled"],
		"view_state": name(p["view_state"]), "description": clip(text(p["description"]), 2000),
	})
	out["categories"] = names(p["categories"])
	var versions []map[string]any
	for _, v := range objects(p["versions"]) {
		versions = append(versions, compact(map[string]any{"name": v["name"], "released": v["released"], "obsolete": v["obsolete"]}))
	}
	if versions != nil {
		out["versions"] = versions
	}
	var fields []map[string]any
	for _, f := range objects(p["custom_fields"]) {
		fields = append(fields, compact(map[string]any{
			"name": f["name"], "type": f["type"], "possible_values": f["possible_values"], "default_value": f["default_value"],
			"required_when_creating": f["require_report"], "shown_when_creating": f["display_report"],
		}))
	}
	if fields != nil {
		out["custom_fields"] = fields
	}
	if subs := names(p["subProjects"]); len(subs) > 0 {
		out["sub_projects"] = subs
	}
	return out, nil
}

func listFilters(ctx context.Context, c *Client, a args) (any, error) {
	q := url.Values{}
	if ref := a.str("project"); ref != "" {
		p, err := c.Project(ctx, ref)
		if err != nil {
			return nil, err
		}
		q.Set("project_id", text(p["id"]))
	}
	list, err := c.list(ctx, "/filters", "filters", q)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, f := range list {
		rows = append(rows, compact(map[string]any{
			"id": f["id"], "name": f["name"], "owner": user(f["owner"]), "public": f["public"], "project": name(f["project"]),
		}))
	}
	return map[string]any{"filters": rows}, nil
}

// issueQuery dựng tham số chung của list_issues và search_issues.
func issueQuery(ctx context.Context, c *Client, a args) (url.Values, error) {
	q := url.Values{}
	if ref := a.str("project"); ref != "" {
		p, err := c.Project(ctx, ref)
		if err != nil {
			return nil, err
		}
		q.Set("project_id", text(p["id"]))
	}
	if f := strings.ToLower(a.str("filter")); f != "" && f != "any" {
		q.Set("filter_id", f)
	}
	return q, nil
}

func listIssues(ctx context.Context, c *Client, a args) (any, error) {
	q, err := issueQuery(ctx, c, a)
	if err != nil {
		return nil, err
	}
	page, size := max(a.num("page", 1), 1), min(max(a.num("page_size", defaultPage), 1), maxPage)
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(size))
	list, err := c.list(ctx, "/issues", "issues", q)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, it := range list {
		rows = append(rows, issueRow(it))
	}
	// Mantis không cho biết tổng số ticket: trang đầy thì có thể còn trang sau.
	return map[string]any{"issues": rows, "page": page, "page_size": size, "maybe_more": len(list) == size}, nil
}

func searchIssues(ctx context.Context, c *Client, a args) (any, error) {
	needle := fold(a.str("text"))
	if needle == "" {
		return nil, errors.New("thiếu text: cụm chữ cần tìm")
	}
	q, err := issueQuery(ctx, c, a)
	if err != nil {
		return nil, err
	}
	pages := min(max(a.num("max_pages", searchPages), 1), maxSearchPage)
	q.Set("page_size", strconv.Itoa(searchPage))
	matches := []map[string]any{}
	scanned, more := 0, false
	for page := 1; page <= pages; page++ {
		q.Set("page", strconv.Itoa(page))
		list, err := c.list(ctx, "/issues", "issues", q)
		if err != nil {
			if scanned == 0 {
				return nil, err
			}
			return map[string]any{"issues": matches, "scanned": scanned, "maybe_more": true,
				"note": "Dừng giữa chừng vì Mantis báo lỗi: " + err.Error()}, nil
		}
		for i, it := range list {
			scanned++
			if !strings.Contains(fold(haystack(it)), needle) {
				continue
			}
			matches = append(matches, issueRow(it))
			if len(matches) == maxMatches {
				more = i < len(list)-1 || len(list) == searchPage
				break
			}
		}
		if len(matches) == maxMatches {
			break
		}
		if len(list) < searchPage {
			break // hết ticket
		}
		more = page == pages
	}
	out := map[string]any{"issues": matches, "scanned": scanned, "maybe_more": more}
	if more {
		out["note"] = fmt.Sprintf("Mới đọc %d ticket đầu của bộ lọc và còn ticket chưa đọc. Thu hẹp bằng project hoặc filter, hoặc tăng max_pages.", scanned)
	}
	return out, nil
}

func getIssue(ctx context.Context, c *Client, a args) (any, error) {
	id, err := a.id("id")
	if err != nil {
		return nil, err
	}
	list, err := c.list(ctx, "/issues/"+id, "issues", nil)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("không thấy ticket #%s", id)
	}
	return issueDetail(c, list[0]), nil
}

func createIssue(ctx context.Context, c *Client, a args) (any, error) {
	summary, description := a.str("summary"), a.str("description")
	if summary == "" || description == "" {
		return nil, errors.New("thiếu summary (tiêu đề) hoặc description (mô tả)")
	}
	p, err := c.Project(ctx, a.str("project"))
	if err != nil {
		return nil, err
	}
	issue := map[string]any{"summary": summary, "description": description, "project": map[string]any{"id": p["id"]}}
	for _, key := range []string{"category", "priority", "severity", "reproducibility", "handler", "version", "target_version"} {
		if v := a.str(key); v != "" {
			issue[key] = map[string]any{"name": v}
		}
	}
	for _, key := range []string{"steps_to_reproduce", "additional_information"} {
		if v := a.str(key); v != "" {
			issue[key] = v
		}
	}
	if a.flag("private") {
		issue["view_state"] = map[string]any{"name": "private"}
	}
	var tags []map[string]any
	for _, t := range a.strs("tags") {
		tags = append(tags, map[string]any{"name": t})
	}
	if tags != nil {
		issue["tags"] = tags
	}
	var fields []map[string]any
	custom, _ := a["custom_fields"].(map[string]any)
	for key, value := range custom {
		fields = append(fields, map[string]any{"field": map[string]any{"name": key}, "value": text(value)})
	}
	if fields != nil {
		issue["custom_fields"] = fields
	}
	data, err := c.call(ctx, http.MethodPost, "/issues", nil, issue)
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	created, _ := m["issue"].(map[string]any)
	if created == nil {
		return nil, errors.New("Mantis không trả về ticket vừa tạo; hãy kiểm tra trên Mantis trước khi tạo lại, kẻo tạo trùng")
	}
	row := issueRow(created)
	row["url"] = c.IssueURL(text(created["id"]))
	return row, nil
}

func addNote(ctx context.Context, c *Client, a args) (any, error) {
	id, err := a.id("id")
	if err != nil {
		return nil, err
	}
	body := a.str("text")
	if body == "" {
		return nil, errors.New("thiếu text: nội dung ghi chú")
	}
	state := "public"
	if a.flag("private") {
		state = "private"
	}
	data, err := c.call(ctx, http.MethodPost, "/issues/"+id+"/notes", nil, map[string]any{"text": body, "view_state": map[string]any{"name": state}})
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	note, _ := m["note"].(map[string]any)
	return compact(map[string]any{"issue_id": id, "note_id": note["id"], "private": state == "private", "url": c.IssueURL(id)}), nil
}

// issueRow là dòng tóm tắt của một ticket trong danh sách.
func issueRow(m map[string]any) map[string]any {
	return compact(map[string]any{
		"id": m["id"], "summary": m["summary"], "project": name(m["project"]), "category": name(m["category"]),
		"status": name(m["status"]), "resolution": name(m["resolution"]), "priority": name(m["priority"]), "severity": name(m["severity"]),
		"reporter": user(m["reporter"]), "handler": user(m["handler"]), "created_at": m["created_at"], "updated_at": m["updated_at"],
	})
}

// issueDetail là toàn bộ một ticket, đã bỏ lịch sử thay đổi và nội dung file, và cắt bớt chữ quá dài.
func issueDetail(c *Client, m map[string]any) map[string]any {
	d := issueRow(m)
	d["url"] = c.IssueURL(text(m["id"]))
	for key, limit := range map[string]int{"description": maxText, "steps_to_reproduce": maxNote, "additional_information": maxNote} {
		if s := text(m[key]); s != "" {
			d[key] = clip(s, limit)
		}
	}
	for _, key := range []string{"reproducibility", "view_state", "version", "fixed_in_version", "target_version"} {
		if s := name(m[key]); s != "" {
			d[key] = s
		}
	}
	if s := text(m["due_date"]); s != "" {
		d["due_date"] = s
	}
	if tags := names(m["tags"]); len(tags) > 0 {
		d["tags"] = tags
	}
	custom := map[string]any{}
	for _, f := range objects(m["custom_fields"]) {
		if key, value := name(f["field"]), text(f["value"]); key != "" && value != "" {
			custom[key] = clip(value, 2000)
		}
	}
	if len(custom) > 0 {
		d["custom_fields"] = custom
	}
	all := objects(m["notes"])
	if skipped := len(all) - maxNotes; skipped > 0 {
		all = all[skipped:]
		d["notes_omitted"] = fmt.Sprintf("%d ghi chú cũ hơn không hiện ở đây", skipped)
	}
	var notes []map[string]any
	for _, n := range all {
		row := compact(map[string]any{"id": n["id"], "reporter": user(n["reporter"]), "created_at": n["created_at"], "text": clip(text(n["text"]), maxNote)})
		if name(n["view_state"]) == "private" {
			row["private"] = true
		}
		notes = append(notes, row)
	}
	if notes != nil {
		d["notes"] = notes
	}
	var files []map[string]any
	for _, f := range objects(m["attachments"]) {
		files = append(files, compact(map[string]any{"filename": f["filename"], "size": f["size"], "content_type": f["content_type"], "created_at": f["created_at"]}))
	}
	if files != nil {
		d["attachments"] = files
	}
	var related []map[string]any
	for _, r := range objects(m["relationships"]) {
		other, _ := r["issue"].(map[string]any)
		related = append(related, compact(map[string]any{"type": name(r["type"]), "id": other["id"], "summary": other["summary"], "status": name(other["status"])}))
	}
	if related != nil {
		d["related"] = related
	}
	return d
}

// haystack gom mọi chữ của một ticket mà search_issues tìm trong đó.
func haystack(m map[string]any) string {
	parts := []string{"#" + text(m["id"]), text(m["summary"]), text(m["description"]), text(m["steps_to_reproduce"]), text(m["additional_information"]),
		name(m["category"]), name(m["project"]), user(m["reporter"]), user(m["handler"])}
	parts = append(parts, names(m["tags"])...)
	for _, f := range objects(m["custom_fields"]) {
		parts = append(parts, text(f["value"]))
	}
	for _, n := range objects(m["notes"]) {
		parts = append(parts, text(n["text"]))
	}
	return strings.Join(parts, "\n")
}

// objects trả về các phần tử là object của một mảng JSON.
func objects(v any) []map[string]any {
	list, _ := v.([]any)
	var out []map[string]any
	for _, it := range list {
		if o, ok := it.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// name lấy tên của một giá trị kiểu {"id", "name"} của Mantis (trạng thái, project, category…); chuỗi thì giữ nguyên.
func name(v any) string {
	if m, ok := v.(map[string]any); ok {
		return text(m["name"])
	}
	return text(v)
}

// names lấy tên của từng phần tử trong một mảng.
func names(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, it := range list {
		if s := name(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// user là tên đăng nhập của một người, kèm tên thật nếu có.
func user(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return text(v)
	}
	login, real := text(m["name"]), text(m["real_name"])
	if real != "" && real != login {
		return login + " (" + real + ")"
	}
	return login
}

// compact bỏ các trường trống để kết quả gọn.
func compact(m map[string]any) map[string]any {
	for key, v := range m {
		switch x := v.(type) {
		case nil:
			delete(m, key)
		case string:
			if x == "" {
				delete(m, key)
			}
		}
	}
	return m
}

// Bảng bỏ dấu tiếng Việt, để tìm "loi dang nhap" ra "Lỗi đăng nhập".
var accents = func() *strings.Replacer {
	groups := map[string]string{
		"a": "àáạảãâầấậẩẫăằắặẳẵ", "e": "èéẹẻẽêềếệểễ", "i": "ìíịỉĩ", "o": "òóọỏõôồốộổỗơờớợởỡ", "u": "ùúụủũưừứựửữ", "y": "ỳýỵỷỹ", "d": "đ",
	}
	var pairs []string
	for plain, marked := range groups {
		for _, r := range marked {
			pairs = append(pairs, string(r), plain)
		}
	}
	return strings.NewReplacer(pairs...)
}()

// fold đưa chuỗi về chữ thường, không dấu, khoảng trắng gọn, để so sánh.
func fold(s string) string {
	return accents.Replace(strings.ToLower(strings.Join(strings.Fields(s), " ")))
}

// args là tham số của một lời gọi tool. Model có khi gửi số dưới dạng chuỗi và ngược lại, nên các hàm đọc đều nhận cả hai.
type args map[string]any

func (a args) str(key string) string { return strings.TrimSpace(text(a[key])) }

func (a args) num(key string, fallback int) int {
	if n, err := strconv.Atoi(a.str(key)); err == nil {
		return n
	}
	return fallback
}

func (a args) flag(key string) bool {
	b, err := strconv.ParseBool(a.str(key))
	return err == nil && b
}

// id đọc một số ticket: chỉ gồm chữ số, có thể có dấu # đứng trước.
func (a args) id(key string) (string, error) {
	s := strings.TrimPrefix(a.str(key), "#")
	if n, err := strconv.ParseUint(s, 10, 63); err != nil || n == 0 {
		return "", fmt.Errorf("thiếu %s: số của ticket", key)
	}
	return s, nil
}

// strs đọc một danh sách chuỗi: mảng, hoặc một chuỗi ngăn bằng dấu phẩy.
func (a args) strs(key string) []string {
	var out []string
	switch v := a[key].(type) {
	case []any:
		for _, it := range v {
			if s := strings.TrimSpace(text(it)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}
