package redmine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Giới hạn để một lời gọi tool không trả về quá nhiều chữ cho agent.
const (
	defaultPage = 25
	maxPage     = 100
	maxJournals = 60
	maxText     = 20000 // mô tả của một issue
	maxNote     = 6000
	maxExcerpt  = 400 // đoạn trích trong kết quả tìm
	maxMembers  = 200
)

// tool là một việc agent gọi được. write: tool làm thay đổi Redmine, chỉ có khi server được bật quyền ghi.
type tool struct {
	name, title, desc string
	props             map[string]any
	required          []string
	write             bool
	run               func(ctx context.Context, c *Client, a args) (any, error)
}

const (
	projectDesc = "Tên, mã (identifier) hoặc id của project trên Redmine."
	personDesc  = "me (chính tôi), id của người đó, hoặc tên (tra trong thành viên của project, nên phải cho biết project)."
)

var tools = []tool{
	{
		name: "whoami", title: "Tài khoản Redmine đang dùng",
		desc: "Cho biết API key đang dùng thuộc tài khoản nào và server này có được phép tạo issue hay chỉ xem. Gọi đầu tiên khi cần kiểm tra kết nối.",
		run:  whoami,
	},
	{
		name: "list_projects", title: "Liệt kê project",
		desc: "Các project trên Redmine mà tài khoản xem được, kèm mã (identifier) và project cha.",
		run:  listProjects,
	},
	{
		name: "get_project", title: "Chi tiết một project",
		desc:  "Tracker, category, phiên bản, trường tùy chỉnh và thành viên của một project. Gọi trước khi tạo issue, hoặc khi cần tên người để lọc theo người xử lý.",
		props: map[string]any{"project": prop("string", projectDesc)}, required: []string{"project"},
		run: getProject,
	},
	{
		name: "list_options", title: "Các giá trị dùng để lọc và tạo issue",
		desc: "Tracker, trạng thái, mức ưu tiên và các bộ lọc đã lưu (saved query) của trang Redmine này. Tên của chúng dùng cho tham số của list_issues và create_issue.",
		run:  listOptions,
	},
	{
		name: "list_issues", title: "Liệt kê issue",
		desc: "Một trang issue kèm tổng số, mới cập nhật đứng trước: id, tiêu đề, tracker, trạng thái, mức ưu tiên, người tạo, người xử lý. Mặc định chỉ lấy issue đang mở. " +
			"Đọc tiếp bằng page. Muốn tìm theo chữ trong cả mô tả và ghi chú thì dùng search_issues; muốn đọc nội dung thì dùng get_issue.",
		props: map[string]any{
			"project":     prop("string", projectDesc+" Bỏ trống: mọi project."),
			"status":      prop("string", "open (đang mở, mặc định), closed (đã đóng), all (tất cả), hoặc tên hay id của một trạng thái (xem list_options)."),
			"assigned_to": prop("string", "Người xử lý: "+personDesc),
			"author":      prop("string", "Người tạo: "+personDesc),
			"tracker":     prop("string", "Tên hoặc id của tracker, ví dụ Bug, Feature."),
			"priority":    prop("string", "Tên hoặc id của mức ưu tiên."),
			"query":       prop("string", "Tên hoặc id của một bộ lọc đã lưu (xem list_options). Bộ lọc tự mang điều kiện trạng thái của nó."),
			"subject":     prop("string", "Chỉ lấy issue có tiêu đề chứa cụm chữ này."),
			"page":        prop("integer", "Trang, bắt đầu từ 1."),
			"page_size":   prop("integer", fmt.Sprintf("Số issue mỗi trang, tối đa %d, mặc định %d.", maxPage, defaultPage)),
		},
		run: listIssues,
	},
	{
		name: "search_issues", title: "Tìm issue theo từ khóa",
		desc: "Tìm issue bằng ô tìm kiếm của chính Redmine: trong tiêu đề, mô tả và ghi chú. Trả về id, dòng tiêu đề (kèm tracker và trạng thái), đoạn trích và tổng số kết quả. " +
			"Redmine tìm theo đúng chữ đã gõ, nên thử cả có dấu và không dấu nếu chưa thấy.",
		props: map[string]any{
			"text":        prop("string", "Các từ cần tìm."),
			"project":     prop("string", projectDesc+" Bỏ trống: mọi project."),
			"titles_only": prop("boolean", "true: chỉ tìm trong tiêu đề."),
			"open_only":   prop("boolean", "true: chỉ lấy issue đang mở."),
			"any_word":    prop("boolean", "true: khớp một từ bất kỳ là được. Mặc định phải có đủ mọi từ."),
			"page":        prop("integer", "Trang, bắt đầu từ 1."),
			"page_size":   prop("integer", fmt.Sprintf("Số kết quả mỗi trang, tối đa %d, mặc định %d.", maxPage, defaultPage)),
		},
		required: []string{"text"},
		run:      searchIssues,
	},
	{
		name: "get_issue", title: "Đọc một issue",
		desc:  "Toàn bộ một issue: mô tả, trường tùy chỉnh, ghi chú và lịch sử đổi trạng thái, tên file đính kèm, issue con, issue liên quan và link mở trên Redmine.",
		props: map[string]any{"id": prop("integer", "Số của issue.")}, required: []string{"id"},
		run: getIssue,
	},
	{
		name: "create_issue", title: "Tạo issue", write: true,
		desc: "Tạo một issue mới trên Redmine. Người khác sẽ thấy issue này và Redmine có thể gửi email báo cho họ, nên chỉ tạo khi người dùng đã yêu cầu rõ và đã thấy nội dung. " +
			"Gọi get_project trước để biết tracker, category và trường tùy chỉnh. Redmine từ chối thì lời báo của nó được trả nguyên văn.",
		props: map[string]any{
			"project": prop("string", projectDesc), "subject": prop("string", "Tiêu đề issue."), "description": prop("string", "Mô tả."),
			"tracker":         prop("string", "Tên hoặc id của tracker, ví dụ Bug, Feature. Bỏ trống: tracker mặc định của project."),
			"priority":        prop("string", "Tên hoặc id của mức ưu tiên. Bỏ trống: mức mặc định."),
			"category":        prop("string", "Tên hoặc id của category trong project."),
			"version":         prop("string", "Tên hoặc id của phiên bản đích (target version) trong project."),
			"assigned_to":     prop("string", "Người xử lý: me (chính tôi), id, hoặc tên một thành viên của project."),
			"parent_id":       prop("integer", "Số của issue cha, nếu đây là issue con."),
			"start_date":      prop("string", "Ngày bắt đầu, dạng YYYY-MM-DD."),
			"due_date":        prop("string", "Hạn xong, dạng YYYY-MM-DD."),
			"estimated_hours": prop("number", "Số giờ ước tính."),
			"custom_fields":   map[string]any{"type": "object", "description": "Trường tùy chỉnh: tên trường (hoặc id) -> giá trị.", "additionalProperties": true},
			"private":         prop("boolean", "true: issue riêng tư. Mặc định là không."),
		},
		required: []string{"project", "subject"},
		run:      createIssue,
	},
	{
		name: "add_note", title: "Thêm ghi chú vào issue", write: true,
		desc: "Thêm một ghi chú vào issue đã có. Người theo dõi issue sẽ thấy và có thể nhận email, nên chỉ thêm khi người dùng đã yêu cầu rõ.",
		props: map[string]any{
			"id": prop("integer", "Số của issue."), "text": prop("string", "Nội dung ghi chú."),
			"private": prop("boolean", "true: ghi chú riêng tư. Mặc định là công khai."),
		},
		required: []string{"id", "text"},
		run:      addNote,
	},
}

// current đọc tài khoản đang dùng. API key của tài khoản có trong phản hồi của Redmine và không bao giờ được trả ra ngoài.
func current(ctx context.Context, c *Client) (map[string]any, error) {
	return c.object(ctx, "/users/current.json", "user", nil)
}

func whoami(ctx context.Context, c *Client, _ args) (any, error) {
	m, err := current(ctx, c)
	if err != nil {
		return nil, err
	}
	out := compact(map[string]any{
		"id": m["id"], "login": m["login"], "name": strings.TrimSpace(text(m["firstname"]) + " " + text(m["lastname"])), "site": c.site,
	})
	if admin, ok := m["admin"].(bool); ok && admin {
		out["admin"] = true
	}
	return out, nil
}

func listProjects(ctx context.Context, c *Client, _ args) (any, error) {
	all, err := c.Projects(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(all))
	for _, p := range all {
		rows = append(rows, projectRow(p, 200))
	}
	return map[string]any{"projects": rows, "total": len(rows)}, nil
}

func projectRow(p map[string]any, descLimit int) map[string]any {
	row := compact(map[string]any{
		"id": p["id"], "name": p["name"], "identifier": p["identifier"], "parent": name(p["parent"]),
		"description": clip(text(p["description"]), descLimit),
	})
	switch text(p["status"]) { // 1 là đang hoạt động
	case "5":
		row["status"] = "closed"
	case "9":
		row["status"] = "archived"
	}
	return row
}

func getProject(ctx context.Context, c *Client, a args) (any, error) {
	found, err := c.Project(ctx, a.Str("project"))
	if err != nil {
		return nil, err
	}
	id := text(found["id"])
	p, err := c.object(ctx, "/projects/"+id+".json", "project", url.Values{"include": {"trackers,issue_categories,issue_custom_fields"}})
	if err != nil {
		return nil, err
	}
	out := projectRow(p, 2000)
	out["url"] = c.site + "/projects/" + url.PathEscape(text(p["identifier"]))
	out["trackers"] = names(p["trackers"])
	out["categories"] = names(p["issue_categories"])
	// Phiên bản, thành viên và chi tiết trường tùy chỉnh cần quyền riêng: không đọc được thì bỏ qua, không coi là lỗi.
	if versions, err := c.list(ctx, "/projects/"+id+"/versions.json", "versions"); err == nil {
		rows := []map[string]any{}
		for _, v := range versions {
			rows = append(rows, compact(map[string]any{"id": v["id"], "name": v["name"], "status": v["status"], "due_date": v["due_date"]}))
		}
		out["versions"] = rows
	}
	if fields := objects(p["issue_custom_fields"]); len(fields) > 0 {
		detail := map[string]map[string]any{}
		if all, err := c.list(ctx, "/custom_fields.json", "custom_fields"); err == nil { // chỉ quản trị đọc được
			for _, f := range all {
				detail[text(f["id"])] = f
			}
		}
		rows := []map[string]any{}
		for _, f := range fields {
			row := compact(map[string]any{"id": f["id"], "name": f["name"]})
			if d := detail[text(f["id"])]; d != nil {
				row["format"], row["required"] = d["field_format"], d["is_required"]
				if values := possibleValues(d["possible_values"]); len(values) > 0 {
					row["possible_values"] = values
				}
				compact(row)
			}
			rows = append(rows, row)
		}
		out["custom_fields"] = rows
	}
	if members, err := c.members(ctx, id); err == nil {
		rows := []map[string]any{}
		for _, m := range members {
			if len(rows) == maxMembers {
				out["members_omitted"] = fmt.Sprintf("còn %d thành viên không hiện ở đây", len(members)-maxMembers)
				break
			}
			rows = append(rows, m)
		}
		out["members"] = rows
	}
	return out, nil
}

// possibleValues đọc danh sách giá trị của một trường tùy chỉnh: mỗi phần tử là chuỗi hoặc {"value", "label"}.
func possibleValues(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, it := range list {
		s := text(it)
		if m, ok := it.(map[string]any); ok {
			s = text(m["value"])
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// members trả về thành viên của một project dưới dạng {id, name, roles}; nhóm có thêm group: true.
func (c *Client) members(ctx context.Context, projectID string) ([]map[string]any, error) {
	list, err := c.list(ctx, "/projects/"+projectID+"/memberships.json", "memberships")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, m := range list {
		who, group := m["user"], false
		if who == nil {
			who, group = m["group"], true
		}
		w, _ := who.(map[string]any)
		if w == nil {
			continue
		}
		row := map[string]any{"id": w["id"], "name": w["name"], "roles": names(m["roles"])}
		if group {
			row["group"] = true
		}
		out = append(out, row)
	}
	return out, nil
}

func listOptions(ctx context.Context, c *Client, _ args) (any, error) {
	out := map[string]any{}
	for _, kind := range []struct{ key, path, field string }{
		{"trackers", "/trackers.json", "trackers"}, {"statuses", "/issue_statuses.json", "issue_statuses"},
		{"priorities", "/enumerations/issue_priorities.json", "issue_priorities"}, {"queries", "/queries.json", "queries"},
	} {
		list, err := c.list(ctx, kind.path, kind.field)
		if err != nil {
			if kind.key == "trackers" {
				return nil, err // lỗi ngay từ lời gọi đầu thì là lỗi kết nối hay API key, báo luôn
			}
			out[kind.key+"_error"] = err.Error()
			continue
		}
		rows := []map[string]any{}
		for _, it := range list {
			row := compact(map[string]any{"id": it["id"], "name": it["name"]})
			for _, flag := range []string{"is_closed", "is_default"} {
				if on, ok := it[flag].(bool); ok && on {
					row[strings.TrimPrefix(flag, "is_")] = true
				}
			}
			if kind.key == "queries" {
				if pid := text(it["project_id"]); pid != "" {
					row["project_id"] = it["project_id"]
				}
			}
			rows = append(rows, row)
		}
		out[kind.key] = rows
	}
	return out, nil
}

// lookup đổi tên của một tracker, trạng thái hay mức ưu tiên thành id.
func (c *Client) lookup(ctx context.Context, path, field, ref, what string) (string, error) {
	if _, err := strconv.ParseUint(strings.TrimSpace(ref), 10, 63); err == nil {
		return strings.TrimSpace(ref), nil // đã là id thì không cần gọi Redmine
	}
	list, err := c.list(ctx, path, field)
	if err != nil {
		return "", err
	}
	return pick(list, ref, what)
}

// who đổi một người (me, id hoặc tên) thành giá trị Redmine nhận. projectID trống thì không tra được theo tên.
// literalMe: giữ nguyên chữ "me" (bộ lọc của Redmine hiểu), nếu không thì đổi thành id của tài khoản đang dùng.
func (c *Client) who(ctx context.Context, ref, projectID string, literalMe bool) (string, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) { // không bỏ dấu: "Minh" là tên người, không phải "mình"
	case "me", "tôi", "chính tôi":
		if literalMe {
			return "me", nil
		}
		m, err := current(ctx, c)
		if err != nil {
			return "", err
		}
		return text(m["id"]), nil
	}
	if _, err := strconv.ParseUint(ref, 10, 63); err == nil {
		return ref, nil
	}
	if projectID == "" {
		return "", fmt.Errorf("muốn tìm người theo tên %q thì phải cho biết project; hoặc dùng me hay id của người đó", ref)
	}
	members, err := c.members(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("không đọc được thành viên của project để tìm %q (%v); hãy dùng me hoặc id của người đó", ref, err)
	}
	return pick(members, ref, "thành viên")
}

func listIssues(ctx context.Context, c *Client, a args) (any, error) {
	q := url.Values{}
	projectID := ""
	if ref := a.Str("project"); ref != "" {
		p, err := c.Project(ctx, ref)
		if err != nil {
			return nil, err
		}
		projectID = text(p["id"])
		q.Set("project_id", projectID)
	}
	if ref := a.Str("query"); ref != "" {
		id, err := c.lookup(ctx, "/queries.json", "queries", ref, "bộ lọc đã lưu")
		if err != nil {
			return nil, err
		}
		q.Set("query_id", id)
	}
	switch status := a.Str("status"); fold(status) {
	case "":
		if q.Get("query_id") == "" { // bộ lọc đã lưu tự mang điều kiện trạng thái
			q.Set("status_id", "open")
		}
	case "open", "mo", "dang mo":
		q.Set("status_id", "open")
	case "closed", "dong", "da dong":
		q.Set("status_id", "closed")
	case "all", "any", "*", "tat ca":
		q.Set("status_id", "*")
	default:
		id, err := c.lookup(ctx, "/issue_statuses.json", "issue_statuses", status, "trạng thái")
		if err != nil {
			return nil, err
		}
		q.Set("status_id", id)
	}
	for _, f := range []struct{ arg, param, path, field, what string }{
		{"tracker", "tracker_id", "/trackers.json", "trackers", "tracker"},
		{"priority", "priority_id", "/enumerations/issue_priorities.json", "issue_priorities", "mức ưu tiên"},
	} {
		if ref := a.Str(f.arg); ref != "" {
			id, err := c.lookup(ctx, f.path, f.field, ref, f.what)
			if err != nil {
				return nil, err
			}
			q.Set(f.param, id)
		}
	}
	for arg, param := range map[string]string{"assigned_to": "assigned_to_id", "author": "author_id"} {
		if ref := a.Str(arg); ref != "" {
			id, err := c.who(ctx, ref, projectID, true)
			if err != nil {
				return nil, err
			}
			q.Set(param, id)
		}
	}
	if s := a.Str("subject"); s != "" {
		q.Set("subject", "~"+s)
	}
	page, size := max(a.Num("page", 1), 1), min(max(a.Num("page_size", defaultPage), 1), maxPage)
	q.Set("offset", strconv.Itoa((page-1)*size))
	q.Set("limit", strconv.Itoa(size))
	if q.Get("query_id") == "" {
		q.Set("sort", "updated_on:desc")
	}
	list, total, err := c.page(ctx, "/issues.json", "issues", q)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, it := range list {
		rows = append(rows, issueRow(it))
	}
	return map[string]any{"issues": rows, "total": total, "page": page, "page_size": size, "more": (page-1)*size+len(list) < total}, nil
}

func searchIssues(ctx context.Context, c *Client, a args) (any, error) {
	needle := a.Str("text")
	if needle == "" {
		return nil, errors.New("thiếu text: các từ cần tìm")
	}
	path := "/search.json"
	q := url.Values{"q": {needle}, "issues": {"1"}}
	if ref := a.Str("project"); ref != "" {
		p, err := c.Project(ctx, ref)
		if err != nil {
			return nil, err
		}
		path = "/projects/" + url.PathEscape(text(p["identifier"])) + "/search.json"
	} else {
		q.Set("scope", "all")
	}
	if a.Flag("titles_only") {
		q.Set("titles_only", "1")
	}
	if a.Flag("open_only") {
		q.Set("open_issues", "1")
	}
	if a.Flag("any_word") {
		q.Set("all_words", "")
	} else {
		q.Set("all_words", "1")
	}
	page, size := max(a.Num("page", 1), 1), min(max(a.Num("page_size", defaultPage), 1), maxPage)
	q.Set("offset", strconv.Itoa((page-1)*size))
	q.Set("limit", strconv.Itoa(size))
	list, total, err := c.page(ctx, path, "results", q)
	if err != nil {
		if notFound(err) {
			return nil, errors.New("trang Redmine này không cho tìm qua API (cần Redmine 3.3 trở lên). Hãy dùng list_issues với tham số subject để tìm theo tiêu đề")
		}
		return nil, err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, r := range list {
		row := compact(map[string]any{
			"id": r["id"], "title": r["title"], "excerpt": clip(strings.Join(strings.Fields(text(r["description"])), " "), maxExcerpt),
			"updated_on": r["datetime"], "url": c.IssueURL(text(r["id"])),
		})
		if text(r["type"]) == "issue-closed" {
			row["closed"] = true
		}
		rows = append(rows, row)
	}
	return map[string]any{"issues": rows, "total": total, "page": page, "page_size": size, "more": (page-1)*size+len(list) < total}, nil
}

// issueID đọc số của issue từ tham số id.
func issueID(a args, key string) (string, error) {
	id, err := a.ID(key)
	if err != nil {
		return "", fmt.Errorf("thiếu %s: số của issue", key)
	}
	return id, nil
}

func getIssue(ctx context.Context, c *Client, a args) (any, error) {
	id, err := issueID(a, "id")
	if err != nil {
		return nil, err
	}
	m, err := c.object(ctx, "/issues/"+id+".json", "issue", url.Values{"include": {"journals,attachments,relations,children,watchers"}})
	if err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("không thấy issue #%s: nó không có, hoặc tài khoản không được xem", id)
		}
		return nil, err
	}
	return issueDetail(ctx, c, m), nil
}

func createIssue(ctx context.Context, c *Client, a args) (any, error) {
	subject := a.Str("subject")
	if subject == "" {
		return nil, errors.New("thiếu subject: tiêu đề issue")
	}
	p, err := c.Project(ctx, a.Str("project"))
	if err != nil {
		return nil, err
	}
	projectID := text(p["id"])
	issue := map[string]any{"project_id": p["id"], "subject": subject}
	if s := a.Str("description"); s != "" {
		issue["description"] = s
	}
	for _, f := range []struct{ arg, param, path, field, what string }{
		{"tracker", "tracker_id", "/trackers.json", "trackers", "tracker"},
		{"priority", "priority_id", "/enumerations/issue_priorities.json", "issue_priorities", "mức ưu tiên"},
		{"version", "fixed_version_id", "/projects/" + projectID + "/versions.json", "versions", "phiên bản"},
		{"category", "category_id", "/projects/" + projectID + "/issue_categories.json", "issue_categories", "category"},
	} {
		if ref := a.Str(f.arg); ref != "" {
			id, err := c.lookup(ctx, f.path, f.field, ref, f.what)
			if err != nil {
				return nil, err
			}
			issue[f.param] = id
		}
	}
	if ref := a.Str("assigned_to"); ref != "" {
		id, err := c.who(ctx, ref, projectID, false)
		if err != nil {
			return nil, err
		}
		issue["assigned_to_id"] = id
	}
	if ref := a.Str("parent_id"); ref != "" {
		id, err := issueID(a, "parent_id")
		if err != nil {
			return nil, err
		}
		issue["parent_issue_id"] = id
	}
	for _, key := range []string{"start_date", "due_date", "estimated_hours"} {
		if v := a.Str(key); v != "" {
			issue[key] = v
		}
	}
	if a.Flag("private") {
		issue["is_private"] = true
	}
	if custom, _ := a["custom_fields"].(map[string]any); len(custom) > 0 {
		fields, err := c.customFields(ctx, projectID, custom)
		if err != nil {
			return nil, err
		}
		issue["custom_fields"] = fields
	}
	data, err := c.call(ctx, http.MethodPost, "/issues.json", nil, map[string]any{"issue": issue})
	if err != nil {
		return nil, err
	}
	m, _ := data.(map[string]any)
	created, _ := m["issue"].(map[string]any)
	if created == nil {
		return nil, errors.New("Redmine không trả về issue vừa tạo; hãy kiểm tra trên Redmine trước khi tạo lại, kẻo tạo trùng")
	}
	row := issueRow(created)
	row["url"] = c.IssueURL(text(created["id"]))
	return row, nil
}

// customFields đổi {tên hoặc id: giá trị} thành dạng Redmine nhận, tra tên trong các trường tùy chỉnh của project.
func (c *Client) customFields(ctx context.Context, projectID string, custom map[string]any) ([]map[string]any, error) {
	var known []map[string]any
	if p, err := c.object(ctx, "/projects/"+projectID+".json", "project", url.Values{"include": {"issue_custom_fields"}}); err == nil {
		known = objects(p["issue_custom_fields"])
	}
	keys := make([]string, 0, len(custom))
	for key := range custom {
		keys = append(keys, key)
	}
	sort.Strings(keys) // thứ tự cố định
	var out []map[string]any
	for _, key := range keys {
		id, err := pick(known, key, "trường tùy chỉnh")
		if err != nil {
			return nil, err
		}
		value := custom[key]
		if list, ok := value.([]any); ok { // trường nhận nhiều giá trị
			values := []string{}
			for _, it := range list {
				values = append(values, text(it))
			}
			value = values
		} else {
			value = text(value)
		}
		out = append(out, map[string]any{"id": id, "value": value})
	}
	return out, nil
}

func addNote(ctx context.Context, c *Client, a args) (any, error) {
	id, err := issueID(a, "id")
	if err != nil {
		return nil, err
	}
	body := a.Str("text")
	if body == "" {
		return nil, errors.New("thiếu text: nội dung ghi chú")
	}
	change := map[string]any{"notes": body}
	if a.Flag("private") {
		change["private_notes"] = true
	}
	if _, err := c.call(ctx, http.MethodPut, "/issues/"+id+".json", nil, map[string]any{"issue": change}); err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("không thấy issue #%s: nó không có, hoặc tài khoản không được xem", id)
		}
		return nil, err
	}
	return map[string]any{"issue_id": id, "private": a.Flag("private"), "url": c.IssueURL(id)}, nil
}

// issueRow là dòng tóm tắt của một issue trong danh sách.
func issueRow(m map[string]any) map[string]any {
	return compact(map[string]any{
		"id": m["id"], "subject": m["subject"], "project": name(m["project"]), "tracker": name(m["tracker"]),
		"status": name(m["status"]), "priority": name(m["priority"]), "author": name(m["author"]), "assigned_to": name(m["assigned_to"]),
		"category": name(m["category"]), "version": name(m["fixed_version"]), "due_date": m["due_date"],
		"created_on": m["created_on"], "updated_on": m["updated_on"],
	})
}

// issueDetail là toàn bộ một issue, đã cắt bớt chữ quá dài và đổi lịch sử thay đổi sang dạng đọc được.
func issueDetail(ctx context.Context, c *Client, m map[string]any) map[string]any {
	d := issueRow(m)
	d["url"] = c.IssueURL(text(m["id"]))
	if s := text(m["description"]); s != "" {
		d["description"] = clip(s, maxText)
	}
	for _, key := range []string{"start_date", "done_ratio", "estimated_hours", "spent_hours", "closed_on"} {
		if s := text(m[key]); s != "" {
			d[key] = m[key]
		}
	}
	if parent, ok := m["parent"].(map[string]any); ok {
		d["parent_id"] = parent["id"]
	}
	if private, ok := m["is_private"].(bool); ok && private {
		d["private"] = true
	}
	custom, fieldNames := map[string]any{}, map[string]string{}
	for _, f := range objects(m["custom_fields"]) {
		fieldNames[text(f["id"])] = text(f["name"])
		value := any(clip(text(f["value"]), 2000))
		if list, ok := f["value"].([]any); ok {
			value = names(list)
		}
		if key := text(f["name"]); key != "" && value != "" {
			custom[key] = value
		}
	}
	if len(custom) > 0 {
		d["custom_fields"] = custom
	}

	// Ghi chú và lịch sử: mỗi lần sửa issue là một mục, có thể có ghi chú, có thể có các thay đổi, hoặc cả hai.
	all := objects(m["journals"])
	if skipped := len(all) - maxJournals; skipped > 0 {
		all = all[skipped:]
		d["history_omitted"] = fmt.Sprintf("%d mục cũ hơn không hiện ở đây", skipped)
	}
	var history []map[string]any
	for _, j := range all {
		row := compact(map[string]any{"id": j["id"], "user": name(j["user"]), "created_on": j["created_on"], "note": clip(text(j["notes"]), maxNote)})
		if private, ok := j["private_notes"].(bool); ok && private {
			row["private"] = true
		}
		var changes []string
		for _, det := range objects(j["details"]) {
			if s := c.change(ctx, det, fieldNames); s != "" {
				changes = append(changes, s)
			}
		}
		if changes != nil {
			row["changes"] = changes
		}
		if row["note"] == nil && changes == nil {
			continue
		}
		history = append(history, row)
	}
	if history != nil {
		d["history"] = history
	}
	var files []map[string]any
	for _, f := range objects(m["attachments"]) {
		files = append(files, compact(map[string]any{
			"filename": f["filename"], "size": f["filesize"], "content_type": f["content_type"], "description": f["description"],
			"author": name(f["author"]), "created_on": f["created_on"],
		}))
	}
	if files != nil {
		d["attachments"] = files
	}
	var children []map[string]any
	for _, ch := range objects(m["children"]) {
		children = append(children, compact(map[string]any{"id": ch["id"], "subject": ch["subject"], "tracker": name(ch["tracker"])}))
	}
	if children != nil {
		d["children"] = children
	}
	var related []map[string]any
	for _, r := range objects(m["relations"]) {
		// Quan hệ có hướng: issue_id --relation_type--> issue_to_id. Ghi rõ issue kia và chiều của quan hệ.
		row := map[string]any{"type": r["relation_type"], "issue_id": r["issue_to_id"]}
		if text(r["issue_to_id"]) == text(m["id"]) {
			row = map[string]any{"type": r["relation_type"], "issue_id": r["issue_id"], "from_other": true}
		}
		related = append(related, compact(row))
	}
	if related != nil {
		d["related"] = related
	}
	if watchers := names(m["watchers"]); len(watchers) > 0 {
		d["watchers"] = watchers
	}
	return d
}

// Các trường của issue mà lịch sử ghi bằng id: tra tên để agent đọc được.
var attrLookups = map[string]struct{ label, path, field string }{
	"status_id":   {"trạng thái", "/issue_statuses.json", "issue_statuses"},
	"tracker_id":  {"tracker", "/trackers.json", "trackers"},
	"priority_id": {"mức ưu tiên", "/enumerations/issue_priorities.json", "issue_priorities"},
}

var attrLabels = map[string]string{
	"assigned_to_id": "người xử lý (id)", "fixed_version_id": "phiên bản (id)", "category_id": "category (id)", "project_id": "project (id)",
	"parent_id": "issue cha", "subject": "tiêu đề", "due_date": "hạn xong", "start_date": "ngày bắt đầu", "done_ratio": "% hoàn thành",
	"estimated_hours": "giờ ước tính", "is_private": "riêng tư",
}

// change đổi một dòng thay đổi của lịch sử thành câu "trường: cũ → mới".
func (c *Client) change(ctx context.Context, det map[string]any, fieldNames map[string]string) string {
	property, key := text(det["property"]), text(det["name"])
	from, to := text(det["old_value"]), text(det["new_value"])
	label := key
	switch property {
	case "attr":
		if key == "description" {
			return "mô tả: đã sửa"
		}
		if lk, ok := attrLookups[key]; ok {
			label = lk.label
			if list, err := c.list(ctx, lk.path, lk.field); err == nil {
				for _, it := range list {
					if id := text(it["id"]); id == from {
						from = name(it)
					} else if id == to {
						to = name(it)
					}
				}
			}
		} else if l, ok := attrLabels[key]; ok {
			label = l
		}
	case "cf":
		if n := fieldNames[key]; n != "" {
			label = n
		} else {
			label = "trường tùy chỉnh " + key
		}
	case "attachment":
		if to != "" {
			return "đính kèm file: " + to
		}
		return "gỡ file: " + from
	case "relation":
		label = "quan hệ " + key
	}
	if from == "" {
		from = "(trống)"
	}
	if to == "" {
		to = "(trống)"
	}
	return fmt.Sprintf("%s: %s → %s", label, clip(from, 200), clip(to, 200))
}

// person là tên một người kèm tên đăng nhập, dùng khi in ra màn hình.
func person(m map[string]any) string {
	n, login := text(m["name"]), text(m["login"])
	if n == "" {
		return login
	}
	if login == "" || login == n {
		return n
	}
	return login + " (" + n + ")"
}
