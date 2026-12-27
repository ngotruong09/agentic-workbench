package api

import (
	"bytes"
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"workbench/internal/store"
	"workbench/internal/xlsx"
)

// Danh sách task dạng lưới: lọc, sắp xếp, phân trang và xuất Excel. Việc lọc làm trong Go thay vì SQL để tìm chữ
// không phân biệt hoa thường với cả tiếng Việt có dấu (LIKE của SQLite chỉ làm được với chữ không dấu).

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// statusOrder là thứ tự các trạng thái khi sắp xếp theo cột trạng thái: theo tiến trình của một task.
var statusOrder = []string{
	store.StatusTodo, store.StatusDoing, store.StatusQueued, store.StatusRunning, store.StatusWaiting,
	store.StatusReview, store.StatusDone, store.StatusFailed, store.StatusCanceled, store.StatusDiscarded,
}

var statusLabels = map[string]string{
	store.StatusTodo: "Cần làm", store.StatusDoing: "Đang làm", store.StatusQueued: "Trong hàng chờ",
	store.StatusRunning: "Agent đang chạy", store.StatusReview: "Chờ duyệt", store.StatusWaiting: "Chờ bạn",
	store.StatusDone: "Xong", store.StatusFailed: "Lỗi", store.StatusCanceled: "Đã hủy", store.StatusDiscarded: "Đã bỏ",
}

var priorityLabels = map[string]string{store.PriorityHigh: "Cao", store.PriorityNormal: "Thường", store.PriorityLow: "Thấp"}

func statusLabel(t store.Task) string {
	if t.Status == store.StatusWaiting {
		if t.WaitingFor == store.WaitPlan {
			return "Chờ duyệt plan"
		}
		return "Agent đang hỏi"
	}
	if label, ok := statusLabels[t.Status]; ok {
		return label
	}
	return t.Status
}

func assigneeLabel(t store.Task) string {
	switch t.Assignee {
	case store.AssigneeMe:
		return "Tôi"
	case store.AssigneeAgent:
		name := cmp.Or(t.ProviderName, "Agent")
		if t.Model != "" {
			name += " · " + t.Model
		}
		return name
	case store.AssigneeCrew:
		return "Cụm " + cmp.Or(t.CrewName, "agent")
	}
	return "Chưa gán"
}

// taskFilter là bộ lọc và cách sắp xếp của danh sách task, đọc từ query string.
type taskFilter struct {
	q        string          // chữ thường; rỗng = không lọc
	statuses map[string]bool // rỗng = mọi trạng thái
	project  int64           // 0 = mọi project
	who      string          // "", none, me, agent, crew
	whoID    int64           // id provider (who = agent) hoặc id cụm (who = crew); 0 = bất kỳ
	priority string          // rỗng = mọi độ ưu tiên
	// Ngày tạo trong [createdFrom, createdTo); zero = không giới hạn. Tính theo giờ của máy.
	createdFrom, createdTo time.Time
	// Hạn chót từ ngày dueFrom đến hết ngày dueTo, dạng YYYY-MM-DD; rỗng = không giới hạn. Có lọc thì task không hạn bị loại.
	dueFrom, dueTo string
	sort           string
	desc           bool
}

var taskSorts = map[string]func(a, b store.Task) int{
	"id":    func(a, b store.Task) int { return cmp.Compare(a.ID, b.ID) },
	"title": func(a, b store.Task) int { return cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) },
	"status": func(a, b store.Task) int {
		return cmp.Compare(slices.Index(statusOrder, a.Status), slices.Index(statusOrder, b.Status))
	},
	"assignee": func(a, b store.Task) int {
		return cmp.Compare(strings.ToLower(assigneeLabel(a)), strings.ToLower(assigneeLabel(b)))
	},
	"project": func(a, b store.Task) int {
		return cmp.Compare(strings.ToLower(a.ProjectName), strings.ToLower(b.ProjectName))
	},
	"priority": func(a, b store.Task) int {
		return cmp.Compare(slices.Index(priorityOrder, a.Priority), slices.Index(priorityOrder, b.Priority))
	},
	"due":     func(a, b store.Task) int { return cmp.Compare(a.DueDate, b.DueDate) },
	"created": func(a, b store.Task) int { return a.CreatedAt.Compare(b.CreatedAt) },
	"updated": func(a, b store.Task) int { return a.UpdatedAt.Compare(b.UpdatedAt) },
	"tokens":  func(a, b store.Task) int { return cmp.Compare(a.Tokens, b.Tokens) },
}

var priorityOrder = []string{store.PriorityLow, store.PriorityNormal, store.PriorityHigh}

func parseDay(name, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	day, err := time.ParseInLocation("2006-01-02", value, time.Local)
	if err != nil {
		return time.Time{}, badRequest(name + " phải có dạng YYYY-MM-DD.")
	}
	return day, nil
}

func parseTaskFilter(q url.Values) (taskFilter, error) {
	f := taskFilter{q: strings.ToLower(strings.TrimSpace(q.Get("q"))), statuses: map[string]bool{}}
	for _, st := range strings.Split(q.Get("status"), ",") {
		if st = strings.TrimSpace(st); st == "" {
			continue
		}
		if _, ok := statusLabels[st]; !ok {
			return f, badRequest("Trạng thái không hợp lệ: " + st + ".")
		}
		f.statuses[st] = true
	}
	if v := q.Get("project"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			return f, badRequest("project phải là id của một project.")
		}
		f.project = id
	}
	who, id, hasID := strings.Cut(q.Get("who"), ":")
	switch who {
	case "", "none", "me", "agent", "crew":
		f.who = who
	default:
		return f, badRequest("Người nhận phải là none, me, agent, crew, agent:<id provider> hoặc crew:<id cụm>.")
	}
	if hasID {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 || (who != "agent" && who != "crew") {
			return f, badRequest("Người nhận phải là none, me, agent, crew, agent:<id provider> hoặc crew:<id cụm>.")
		}
		f.whoID = n
	}
	if f.priority = q.Get("priority"); f.priority != "" && !store.ValidPriority(f.priority) {
		return f, badRequest("Độ ưu tiên phải là low, normal hoặc high.")
	}
	var err error
	if f.createdFrom, err = parseDay("createdFrom", q.Get("createdFrom")); err != nil {
		return f, err
	}
	to, err := parseDay("createdTo", q.Get("createdTo"))
	if err != nil {
		return f, err
	}
	if !to.IsZero() {
		f.createdTo = to.AddDate(0, 0, 1) // đến hết ngày đó
	}
	for name, dst := range map[string]*string{"dueFrom": &f.dueFrom, "dueTo": &f.dueTo} {
		if _, err := parseDay(name, q.Get(name)); err != nil {
			return f, err
		}
		*dst = q.Get(name)
	}
	f.sort = cmp.Or(q.Get("sort"), "id")
	if _, ok := taskSorts[f.sort]; !ok {
		return f, badRequest("Không sắp xếp được theo " + f.sort + ".")
	}
	switch q.Get("dir") {
	case "asc":
	case "desc":
		f.desc = true
	case "":
		f.desc = f.sort == "id" || f.sort == "created" || f.sort == "updated" // mặc định: mới nhất trước
	default:
		return f, badRequest("dir phải là asc hoặc desc.")
	}
	return f, nil
}

func (f taskFilter) match(t store.Task) bool {
	if len(f.statuses) > 0 && !f.statuses[t.Status] {
		return false
	}
	if f.project != 0 && (t.ProjectID == nil || *t.ProjectID != f.project) {
		return false
	}
	switch f.who {
	case "none":
		if t.Assignee != store.AssigneeNone {
			return false
		}
	case "me":
		if t.Assignee != store.AssigneeMe {
			return false
		}
	case "agent":
		if t.Assignee != store.AssigneeAgent || (f.whoID != 0 && (t.ProviderID == nil || *t.ProviderID != f.whoID)) {
			return false
		}
	case "crew":
		if t.Assignee != store.AssigneeCrew || (f.whoID != 0 && (t.CrewID == nil || *t.CrewID != f.whoID)) {
			return false
		}
	}
	if f.priority != "" && t.Priority != f.priority {
		return false
	}
	if !f.createdFrom.IsZero() && t.CreatedAt.Before(f.createdFrom) {
		return false
	}
	if !f.createdTo.IsZero() && !t.CreatedAt.Before(f.createdTo) {
		return false
	}
	if f.dueFrom != "" || f.dueTo != "" {
		if len(t.DueDate) < 10 {
			return false
		}
		day := t.DueDate[:10]
		if (f.dueFrom != "" && day < f.dueFrom) || (f.dueTo != "" && day > f.dueTo) {
			return false
		}
	}
	if f.q != "" && !strings.Contains(strings.ToLower(fmt.Sprintf("#%d %s %s", t.ID, t.Title, t.Prompt)), f.q) {
		return false
	}
	return true
}

// apply trả về các task khớp bộ lọc, đã sắp xếp. Hai task bằng nhau theo cột sắp xếp thì task mới hơn đứng trước.
func (f taskFilter) apply(tasks []store.Task) []store.Task {
	out := []store.Task{}
	for _, t := range tasks {
		if f.match(t) {
			out = append(out, t)
		}
	}
	compare := taskSorts[f.sort]
	slices.SortStableFunc(out, func(a, b store.Task) int {
		// Task không có hạn luôn nằm cuối khi sắp theo hạn chót, dù tăng hay giảm.
		if f.sort == "due" && (a.DueDate == "") != (b.DueDate == "") {
			if a.DueDate == "" {
				return 1
			}
			return -1
		}
		c := compare(a, b)
		if f.desc {
			c = -c
		}
		return cmp.Or(c, cmp.Compare(b.ID, a.ID))
	})
	return out
}

func (s *server) filteredTasks(r *http.Request) ([]store.Task, error) {
	f, err := parseTaskFilter(r.URL.Query())
	if err != nil {
		return nil, err
	}
	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		return nil, err
	}
	return f.apply(tasks), nil
}

// pageParams đọc page và pageSize của một danh sách có phân trang; thiếu thì là trang 1 với cỡ trang mặc định.
func pageParams(q url.Values) (page, size int, err error) {
	page, size = 1, defaultPageSize
	if v := q.Get("pageSize"); v != "" {
		if size, err = strconv.Atoi(v); err != nil || size < 1 || size > maxPageSize {
			return 0, 0, badRequest("pageSize phải từ 1 đến " + strconv.Itoa(maxPageSize) + ".")
		}
	}
	if v := q.Get("page"); v != "" {
		if page, err = strconv.Atoi(v); err != nil || page < 1 {
			return 0, 0, badRequest("page phải là số từ 1 trở lên.")
		}
	}
	return page, size, nil
}

// pageOf trả về số trang của total dòng và trang thật sự được xem: danh sách vừa ngắn lại làm trang đang xem không còn
// thì về trang cuối.
func pageOf(total, page, size int) (shown, pages int) {
	pages = max(1, (total+size-1)/size)
	return min(page, pages), pages
}

// searchTasks trả về một trang của danh sách task đã lọc và sắp xếp, kèm tổng số task khớp.
func (s *server) searchTasks(r *http.Request) (any, error) {
	page, size, err := pageParams(r.URL.Query())
	if err != nil {
		return nil, err
	}
	tasks, err := s.filteredTasks(r)
	if err != nil {
		return nil, err
	}
	total := len(tasks)
	page, pages := pageOf(total, page, size)
	tasks = tasks[(page-1)*size : min(page*size, total)]
	views := make([]taskView, 0, len(tasks))
	for _, t := range tasks {
		v, err := s.view(r.Context(), t)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return map[string]any{"tasks": views, "total": total, "page": page, "pageSize": size, "pages": pages}, nil
}

var exportColumns = []xlsx.Column{
	{Title: "#", Width: 7}, {Title: "Tiêu đề", Width: 46}, {Title: "Trạng thái", Width: 18}, {Title: "Người nhận", Width: 28},
	{Title: "Project", Width: 20}, {Title: "Ưu tiên", Width: 10}, {Title: "Giờ bắt đầu", Width: 17}, {Title: "Hạn chót", Width: 17},
	{Title: "Tạo lúc", Width: 17}, {Title: "Cập nhật lúc", Width: 17}, {Title: "Bắt đầu chạy", Width: 17}, {Title: "Chạy xong", Width: 17},
	{Title: "Token", Width: 12}, {Title: "Chi phí (USD)", Width: 14}, {Title: "Skill", Width: 22}, {Title: "Chờ task", Width: 12},
	{Title: "Lỗi", Width: 40}, {Title: "Nội dung giao việc", Width: 80},
}

// dueCell đổi hạn chót (YYYY-MM-DD hoặc YYYY-MM-DDTHH:MM theo giờ máy) thành ô ngày của Excel để lọc và sắp xếp được.
func dueCell(due string) xlsx.Cell {
	if t, err := time.ParseInLocation("2006-01-02T15:04", due, time.Local); err == nil {
		return xlsx.Time(&t)
	}
	if t, err := time.ParseInLocation("2006-01-02", due, time.Local); err == nil {
		return xlsx.Date(&t)
	}
	return xlsx.Text(due)
}

func exportRow(t store.Task) []xlsx.Cell {
	deps := make([]string, len(t.DependsOn))
	for i, id := range t.DependsOn {
		deps[i] = "#" + strconv.FormatInt(id, 10)
	}
	local := func(at *time.Time) xlsx.Cell {
		if at == nil {
			return xlsx.Cell{}
		}
		l := at.Local()
		return xlsx.Time(&l)
	}
	return []xlsx.Cell{
		xlsx.Int(t.ID), xlsx.Text(t.Title), xlsx.Text(statusLabel(t)), xlsx.Text(assigneeLabel(t)),
		xlsx.Text(t.ProjectName), xlsx.Text(cmp.Or(priorityLabels[t.Priority], t.Priority)), local(t.StartAt), dueCell(t.DueDate),
		local(&t.CreatedAt), local(&t.UpdatedAt), local(t.RunStartedAt), local(t.RunEndedAt),
		xlsx.Int(t.Tokens), xlsx.Decimal(t.Cost), xlsx.Text(strings.Join(t.Skills, ", ")), xlsx.Text(strings.Join(deps, ", ")),
		xlsx.Text(t.Error), xlsx.Text(t.Prompt),
	}
}

// exportTasks trả về file Excel gồm mọi task khớp bộ lọc (không phân trang), theo đúng thứ tự đang sắp xếp.
func (s *server) exportTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.filteredTasks(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	rows := make([][]xlsx.Cell, len(tasks))
	for i, t := range tasks {
		rows[i] = exportRow(t)
	}
	// Ghi vào bộ nhớ trước: có lỗi thì vẫn trả được JSON báo lỗi thay vì một file dở dang.
	var buf bytes.Buffer
	if err := xlsx.Write(&buf, "Task", exportColumns, rows); err != nil {
		writeError(w, r, err)
		return
	}
	name := "workbench-task-" + time.Now().Format("20060102-1504") + ".xlsx"
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}
