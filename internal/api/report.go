package api

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"workbench/internal/store"
	"workbench/internal/telegram"
	"workbench/internal/xlsx"
)

// Báo cáo theo kỳ: một tuần (thứ hai tới chủ nhật), một tháng hoặc một năm, theo giờ của máy. Mỗi báo cáo gồm:
//   - tổng quan của kỳ, đặt cạnh kỳ liền trước để thấy tăng giảm;
//   - diễn biến theo thời gian (tuần và tháng chia theo ngày, năm chia theo tháng);
//   - theo project, theo người nhận, theo model;
//   - danh sách task xong trong kỳ, task quá hạn chưa xong, và các sự cố (lần chạy lỗi, agent kẹt, chạm trần token).
//
// Số liệu tính từ dữ liệu đang có: task đã xóa không còn trong báo cáo, và "còn mở cuối kỳ" của một kỳ đã qua tính theo
// trạng thái hiện tại của task (task xong rồi được mở lại thì coi như chưa từng xong).

const (
	periodWeek  = "week"
	periodMonth = "month"
	periodYear  = "year"
)

// reportPeriod là một kỳ báo cáo: khoảng [From, To) theo giờ máy.
type reportPeriod struct {
	Kind string
	From time.Time
	To   time.Time
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// periodOf trả về kỳ loại kind chứa ngày day.
func periodOf(kind string, day time.Time) (reportPeriod, bool) {
	day = dayStart(day)
	switch kind {
	case periodWeek:
		from := day.AddDate(0, 0, -(int(day.Weekday())+6)%7) // tuần bắt đầu từ thứ hai
		return reportPeriod{kind, from, from.AddDate(0, 0, 7)}, true
	case periodMonth:
		from := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, day.Location())
		return reportPeriod{kind, from, from.AddDate(0, 1, 0)}, true
	case periodYear:
		from := time.Date(day.Year(), 1, 1, 0, 0, 0, 0, day.Location())
		return reportPeriod{kind, from, from.AddDate(1, 0, 0)}, true
	}
	return reportPeriod{}, false
}

// shift trả về kỳ cùng loại cách kỳ này n kỳ: âm là về trước, dương là về sau.
func (p reportPeriod) shift(n int) reportPeriod {
	var day time.Time
	switch p.Kind {
	case periodWeek:
		day = p.From.AddDate(0, 0, 7*n)
	case periodMonth:
		day = p.From.AddDate(0, n, 0)
	default:
		day = p.From.AddDate(n, 0, 0)
	}
	out, _ := periodOf(p.Kind, day)
	return out
}

func (p reportPeriod) label() string {
	switch p.Kind {
	case periodWeek:
		year, week := p.From.ISOWeek()
		return fmt.Sprintf("Tuần %d/%d (%s – %s)", week, year, p.From.Format("02/01"), p.To.AddDate(0, 0, -1).Format("02/01/2006"))
	case periodMonth:
		return fmt.Sprintf("Tháng %d/%d", int(p.From.Month()), p.From.Year())
	}
	return fmt.Sprintf("Năm %d", p.From.Year())
}

// slug là phần tên file của kỳ: tuan-2026-W52, thang-2026-12, nam-2026.
func (p reportPeriod) slug() string {
	switch p.Kind {
	case periodWeek:
		year, week := p.From.ISOWeek()
		return fmt.Sprintf("tuan-%d-W%02d", year, week)
	case periodMonth:
		return "thang-" + p.From.Format("2006-01")
	}
	return "nam-" + p.From.Format("2006")
}

var (
	weekdayShort = [7]string{"CN", "T2", "T3", "T4", "T5", "T6", "T7"}
	weekdayLong  = [7]string{"Chủ nhật", "Thứ hai", "Thứ ba", "Thứ tư", "Thứ năm", "Thứ sáu", "Thứ bảy"}
)

// reportBucket là một khoảng con của kỳ: một ngày (kỳ tuần, tháng) hoặc một tháng (kỳ năm).
type reportBucket struct {
	Label string // nhãn ngắn cho trục biểu đồ
	Name  string // tên đầy đủ cho bảng và file Excel
	From  time.Time
	To    time.Time
}

func (p reportPeriod) buckets() []reportBucket {
	var out []reportBucket
	if p.Kind == periodYear {
		for m := p.From; m.Before(p.To); m = m.AddDate(0, 1, 0) {
			out = append(out, reportBucket{
				Label: fmt.Sprintf("Th%d", int(m.Month())), Name: fmt.Sprintf("Tháng %d/%d", int(m.Month()), m.Year()),
				From: m, To: m.AddDate(0, 1, 0),
			})
		}
		return out
	}
	for d := p.From; d.Before(p.To); d = d.AddDate(0, 0, 1) {
		b := reportBucket{Label: strconv.Itoa(d.Day()), Name: d.Format("02/01/2006"), From: d, To: d.AddDate(0, 0, 1)}
		if p.Kind == periodWeek {
			b.Label = weekdayShort[d.Weekday()] + " " + d.Format("02/01")
			b.Name = weekdayLong[d.Weekday()] + " " + d.Format("02/01/2006")
		}
		out = append(out, b)
	}
	return out
}

// reportRow là một dòng số liệu: tổng của cả kỳ, của một khoảng con, một project, một người nhận hoặc một model.
type reportRow struct {
	Key  string `json:"key"`
	Name string `json:"name,omitempty"`

	Created    int `json:"created"`    // task tạo trong kỳ
	Done       int `json:"done"`       // task xong trong kỳ
	DoneOnTime int `json:"doneOnTime"` // trong số task xong có hạn chót: xong đúng hạn
	DoneLate   int `json:"doneLate"`   // trong số task xong có hạn chót: xong trễ hạn
	Discarded  int `json:"discarded"`  // task bị bỏ trong kỳ
	Open       int `json:"open"`       // task còn mở ở cuối kỳ (hoặc lúc này, nếu kỳ chưa hết)
	Overdue    int `json:"overdue"`    // trong số còn mở: đã quá hạn chót
	// LeadSeconds là thời gian trung bình từ lúc tạo tới lúc xong của các task xong trong kỳ; 0 nếu không có task nào.
	LeadSeconds float64 `json:"leadSeconds"`

	Runs         int `json:"runs"` // lần chạy của agent bắt đầu trong kỳ
	RunsOK       int `json:"runsOk"`
	RunsFailed   int `json:"runsFailed"`
	RunsCanceled int `json:"runsCanceled"`
	ChatTurns    int `json:"chatTurns"` // lượt trả lời của agent trong trang Chat

	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CachedTokens int64   `json:"cachedTokens"`
	Tokens       int64   `json:"tokens"` // token mới: vào (không tính cache) cộng ra
	Cost         float64 `json:"cost"`
	RunSeconds   int64   `json:"runSeconds"` // tổng thời gian agent chạy, tính các lần chạy và lượt chat đã kết thúc

	Questions int `json:"questions"` // lần agent dừng lại hỏi
	Plans     int `json:"plans"`     // lần agent lập xong plan và chờ duyệt
	Stalled   int `json:"stalled"`   // cảnh báo agent im lặng quá lâu
	Looping   int `json:"looping"`   // cảnh báo agent lặp một thao tác
	Caps      int `json:"caps"`      // lần chạm trần token (của task hoặc của ngày)

	leadTotal float64
}

func (r *reportRow) finish() {
	r.Tokens = r.InputTokens + r.OutputTokens
	if r.Done > 0 {
		r.LeadSeconds = r.leadTotal / float64(r.Done)
	}
}

// successRate là tỷ lệ phần trăm lần chạy thành công trên số lần chạy có kết quả (thành công hoặc lỗi); ok là false khi
// chưa có lần chạy nào như vậy. Lần chạy bị người dùng dừng và lần đang chạy không tính.
func (r reportRow) successRate() (rate float64, ok bool) {
	if n := r.RunsOK + r.RunsFailed; n > 0 {
		return float64(r.RunsOK) * 100 / float64(n), true
	}
	return 0, false
}

// rowSet gom các dòng theo khóa, giữ thứ tự xuất hiện.
type rowSet struct {
	byKey map[string]*reportRow
	list  []*reportRow
}

func (s *rowSet) get(key string) *reportRow {
	if s.byKey == nil {
		s.byKey = map[string]*reportRow{}
	}
	if r, ok := s.byKey[key]; ok {
		return r
	}
	r := &reportRow{Key: key}
	s.byKey[key] = r
	s.list = append(s.list, r)
	return r
}

// reportTask là một task trong danh sách của báo cáo.
type reportTask struct {
	ID          int64      `json:"id"`
	Title       string     `json:"title"`
	Project     string     `json:"project"`
	Assignee    string     `json:"assignee"`
	Priority    string     `json:"priority"`
	Status      string     `json:"status"`
	WaitingFor  string     `json:"waitingFor"`
	DueDate     string     `json:"dueDate"`
	CreatedAt   time.Time  `json:"createdAt"`
	DoneAt      *time.Time `json:"doneAt"`
	LeadSeconds float64    `json:"leadSeconds"` // từ lúc tạo tới lúc xong
	Late        bool       `json:"late"`        // xong sau hạn chót
	DaysLate    int        `json:"daysLate"`    // số ngày đã quá hạn, với task chưa xong
	Tokens      int64      `json:"tokens"`      // token mới của mọi lần chạy của task
	Cost        float64    `json:"cost"`

	task store.Task
}

// reportProblem là một sự cố ghi trong nhật ký của kỳ.
type reportProblem struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Label   string    `json:"label"`
	TaskID  *int64    `json:"taskId"`
	Title   string    `json:"title"`
	Message string    `json:"message"`
}

// problemLabels là các loại dòng nhật ký được coi là sự cố, kèm tên để hiển thị.
var problemLabels = map[string]string{
	"run.failed":      "Lần chạy lỗi",
	"run.interrupted": "Bị ngắt giữa chừng",
	"start.failed":    "Không khởi động được",
	"accept.failed":   "Không nhận được kết quả",
	"cap.task":        "Chạm trần token của task",
	"cap.daily":       "Chạm trần token của ngày",
	"run.stalled":     "Agent im lặng quá lâu",
	"run.looping":     "Agent lặp một thao tác",
}

const (
	noProject    = "(không có project)"
	chatAssignee = "Chat với agent"
)

// dueEnd trả về thời điểm hạn chót hết hiệu lực: hạn không có giờ thì tính tới hết ngày đó.
func dueEnd(due string) (time.Time, bool) {
	if t, err := time.ParseInLocation("2006-01-02T15:04", due, time.Local); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01-02", due, time.Local); err == nil {
		return t.AddDate(0, 0, 1), true
	}
	return time.Time{}, false
}

// reportData là dữ liệu thô để lập báo cáo; runs, turns và acts phải phủ cả kỳ báo cáo lẫn kỳ liền trước.
type reportData struct {
	tasks []store.Task
	runs  []store.Run
	turns []store.ChatTurn
	acts  []store.Activity
}

// periodReport là số liệu của một kỳ.
type periodReport struct {
	asOf      time.Time
	summary   reportRow
	buckets   []*reportRow
	projects  []*reportRow
	assignees []*reportRow
	models    []*reportRow
	done      []reportTask
	overdue   []reportTask
	problems  []reportProblem
}

// summarize tính số liệu của kỳ p. projectID khác 0 thì chỉ tính những gì thuộc project đó.
func summarize(d reportData, p reportPeriod, projectID int64, now time.Time) periodReport {
	// Task còn mở và task quá hạn tính ở cuối kỳ; kỳ chưa hết thì tính ở lúc này.
	asOf := p.To
	if now.Before(asOf) {
		asOf = now
	}
	inPeriod := func(t time.Time) bool { return !t.Before(p.From) && t.Before(p.To) }

	out := periodReport{asOf: asOf, summary: reportRow{Key: p.label()}}
	spans := p.buckets()
	for _, b := range spans {
		out.buckets = append(out.buckets, &reportRow{Key: b.Label, Name: b.Name})
	}
	bucket := func(t time.Time) *reportRow {
		i, _ := slices.BinarySearchFunc(spans, t, func(b reportBucket, t time.Time) int {
			if !b.To.After(t) {
				return -1
			}
			if b.From.After(t) {
				return 1
			}
			return 0
		})
		return out.buckets[min(i, len(spans)-1)]
	}
	var projects, assignees, models rowSet
	projectOf := func(t store.Task) string { return cmp.Or(t.ProjectName, noProject) }
	wanted := func(t store.Task) bool { return projectID == 0 || (t.ProjectID != nil && *t.ProjectID == projectID) }

	byID := make(map[int64]store.Task, len(d.tasks))
	for _, t := range d.tasks {
		byID[t.ID] = t
		if !wanted(t) {
			continue
		}
		project, assignee := projects.get(projectOf(t)), assignees.get(assigneeLabel(t))
		item := reportTask{
			ID: t.ID, Title: t.Title, Project: t.ProjectName, Assignee: assigneeLabel(t), Priority: t.Priority, Status: t.Status,
			WaitingFor: t.WaitingFor, DueDate: t.DueDate, CreatedAt: t.CreatedAt, Tokens: t.Tokens, Cost: t.Cost, task: t,
		}
		due, hasDue := dueEnd(t.DueDate)
		if inPeriod(t.CreatedAt) {
			for _, r := range []*reportRow{&out.summary, bucket(t.CreatedAt), project, assignee} {
				r.Created++
			}
		}
		switch {
		case t.Status == store.StatusDone && inPeriod(t.StatusAt):
			lead := t.StatusAt.Sub(t.CreatedAt).Seconds()
			late := hasDue && t.StatusAt.After(due)
			for _, r := range []*reportRow{&out.summary, bucket(t.StatusAt), project, assignee} {
				r.Done++
				r.leadTotal += lead
				switch {
				case late:
					r.DoneLate++
				case hasDue:
					r.DoneOnTime++
				}
			}
			doneAt := t.StatusAt
			item.DoneAt, item.LeadSeconds, item.Late = &doneAt, lead, late
			out.done = append(out.done, item)
		case t.Status == store.StatusDiscarded && inPeriod(t.StatusAt):
			for _, r := range []*reportRow{&out.summary, bucket(t.StatusAt), project, assignee} {
				r.Discarded++
			}
		}
		if t.CreatedAt.Before(asOf) && !(t.Closed() && t.StatusAt.Before(asOf)) {
			overdue := hasDue && !due.After(asOf)
			for _, r := range []*reportRow{&out.summary, project, assignee} {
				r.Open++
				if overdue {
					r.Overdue++
				}
			}
			if overdue {
				// Đếm theo ngày trên lịch; cuối kỳ là 0 giờ của ngày kế tiếp nên lùi một chút để rơi vào ngày cuối của kỳ.
				last := dayStart(asOf.Add(-time.Nanosecond))
				item.DaysLate = max(0, int(last.Sub(dayStart(due.Add(-time.Nanosecond))).Hours()/24+0.5))
				out.overdue = append(out.overdue, item)
			}
		}
	}

	for _, run := range d.runs {
		t, ok := byID[run.TaskID]
		if !ok || !wanted(t) || !inPeriod(run.StartedAt) {
			continue
		}
		model := models.get(cmp.Or(run.ProviderName, "Agent") + " · " + cmp.Or(run.Model, "(mặc định)"))
		for _, r := range []*reportRow{&out.summary, bucket(run.StartedAt), projects.get(projectOf(t)), assignees.get(assigneeLabel(t)), model} {
			r.Runs++
			switch run.Status {
			case store.RunSucceeded:
				r.RunsOK++
			case store.RunFailed:
				r.RunsFailed++
			case store.RunCanceled:
				r.RunsCanceled++
			}
			r.InputTokens += run.InputTokens
			r.OutputTokens += run.OutputTokens
			r.CachedTokens += run.CachedTokens
			r.Cost += run.Cost
			if run.FinishedAt != nil {
				r.RunSeconds += int64(run.FinishedAt.Sub(run.StartedAt).Seconds())
			}
		}
	}

	for _, u := range d.turns {
		if (projectID != 0 && u.ProjectID != projectID) || !inPeriod(u.StartedAt) {
			continue
		}
		model := models.get(cmp.Or(u.ProviderName, "Agent") + " · " + cmp.Or(u.Model, "(mặc định)"))
		for _, r := range []*reportRow{&out.summary, bucket(u.StartedAt), projects.get(cmp.Or(u.ProjectName, noProject)), assignees.get(chatAssignee), model} {
			r.ChatTurns++
			r.InputTokens += u.InputTokens
			r.OutputTokens += u.OutputTokens
			r.CachedTokens += u.CachedTokens
			r.Cost += u.Cost
			if u.FinishedAt != nil {
				r.RunSeconds += int64(u.FinishedAt.Sub(u.StartedAt).Seconds())
			}
		}
	}

	for _, a := range d.acts {
		if !inPeriod(a.CreatedAt) {
			continue
		}
		rows := []*reportRow{&out.summary, bucket(a.CreatedAt)}
		title := ""
		if a.TaskID != nil {
			if t, ok := byID[*a.TaskID]; ok {
				if !wanted(t) {
					continue
				}
				title = t.Title
				rows = append(rows, projects.get(projectOf(t)), assignees.get(assigneeLabel(t)))
			} else if projectID != 0 {
				continue // task đã xóa: không biết thuộc project nào
			}
		} else if projectID != 0 {
			continue // việc chung của workbench, không thuộc project nào
		}
		for _, r := range rows {
			switch a.Kind {
			case "run.question":
				r.Questions++
			case "run.plan":
				r.Plans++
			case "run.stalled":
				r.Stalled++
			case "run.looping":
				r.Looping++
			case "cap.task", "cap.daily":
				r.Caps++
			}
		}
		if label, ok := problemLabels[a.Kind]; ok {
			out.problems = append(out.problems, reportProblem{At: a.CreatedAt, Kind: a.Kind, Label: label, TaskID: a.TaskID, Title: title, Message: a.Message})
		}
	}

	out.summary.finish()
	for _, list := range [][]*reportRow{out.buckets, projects.list, assignees.list, models.list} {
		for _, r := range list {
			r.finish()
		}
	}
	// Dòng làm được nhiều việc nhất đứng trước; bằng nhau thì theo tên.
	busiest := func(a, b *reportRow) int {
		return cmp.Or(cmp.Compare(b.Done, a.Done), cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(b.Created, a.Created), cmp.Compare(a.Key, b.Key))
	}
	slices.SortFunc(projects.list, busiest)
	slices.SortFunc(assignees.list, busiest)
	slices.SortFunc(models.list, func(a, b *reportRow) int { return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Key, b.Key)) })
	slices.SortFunc(out.done, func(a, b reportTask) int { return cmp.Or(a.DoneAt.Compare(*b.DoneAt), cmp.Compare(a.ID, b.ID)) })
	slices.SortStableFunc(out.problems, func(a, b reportProblem) int { return a.At.Compare(b.At) })
	slices.SortFunc(out.overdue, func(a, b reportTask) int { return cmp.Or(cmp.Compare(b.DaysLate, a.DaysLate), cmp.Compare(a.ID, b.ID)) })
	out.projects, out.assignees, out.models = projects.list, assignees.list, models.list
	return out
}

// reportBody là báo cáo trả cho giao diện.
type reportBody struct {
	Period struct {
		Kind      string    `json:"kind"`
		Label     string    `json:"label"`
		Date      string    `json:"date"` // ngày đầu kỳ, YYYY-MM-DD
		From      time.Time `json:"from"`
		To        time.Time `json:"to"`      // hết kỳ: 0 giờ của ngày kế tiếp
		Prev      string    `json:"prev"`    // ngày đầu của kỳ liền trước
		Next      string    `json:"next"`    // ngày đầu của kỳ liền sau
		Current   bool      `json:"current"` // kỳ đang diễn ra
		PrevLabel string    `json:"prevLabel"`
	} `json:"period"`
	ProjectID   int64     `json:"projectId"`
	ProjectName string    `json:"projectName"`
	GeneratedAt time.Time `json:"generatedAt"`
	// AsOf là thời điểm tính "còn mở" và "quá hạn": cuối kỳ, hoặc lúc lập báo cáo nếu kỳ chưa hết.
	AsOf      time.Time       `json:"asOf"`
	Summary   reportRow       `json:"summary"`
	Previous  reportRow       `json:"previous"`
	Buckets   []*reportRow    `json:"buckets"`
	Projects  []*reportRow    `json:"projects"`
	Assignees []*reportRow    `json:"assignees"`
	Models    []*reportRow    `json:"models"`
	Done      []reportTask    `json:"doneTasks"`
	Overdue   []reportTask    `json:"overdueTasks"`
	Problems  []reportProblem `json:"problems"`
}

func buildReport(d reportData, p reportPeriod, projectID int64, projectName string, now time.Time) reportBody {
	cur, prev := summarize(d, p, projectID, now), summarize(d, p.shift(-1), projectID, now)
	var b reportBody
	b.Period.Kind, b.Period.Label, b.Period.Date = p.Kind, p.label(), p.From.Format("2006-01-02")
	b.Period.From, b.Period.To = p.From, p.To
	b.Period.Prev, b.Period.Next = p.shift(-1).From.Format("2006-01-02"), p.shift(1).From.Format("2006-01-02")
	b.Period.Current = !now.Before(p.From) && now.Before(p.To)
	b.Period.PrevLabel = p.shift(-1).label()
	b.ProjectID, b.ProjectName, b.GeneratedAt, b.AsOf = projectID, projectName, now, cur.asOf
	b.Summary, b.Previous = cur.summary, prev.summary
	b.Buckets, b.Projects, b.Assignees, b.Models = cur.buckets, cur.projects, cur.assignees, cur.models
	b.Done, b.Overdue, b.Problems = cur.done, cur.overdue, cur.problems
	// Danh sách rỗng vẫn là [] trong JSON để giao diện không phải kiểm tra null.
	if b.Projects == nil {
		b.Projects = []*reportRow{}
	}
	if b.Assignees == nil {
		b.Assignees = []*reportRow{}
	}
	if b.Models == nil {
		b.Models = []*reportRow{}
	}
	if b.Done == nil {
		b.Done = []reportTask{}
	}
	if b.Overdue == nil {
		b.Overdue = []reportTask{}
	}
	if b.Problems == nil {
		b.Problems = []reportProblem{}
	}
	return b
}

// loadReport đọc tham số (period, date, project) và lập báo cáo. Thiếu period thì lấy tuần; thiếu date thì lấy kỳ đang diễn ra.
func (s *server) loadReport(r *http.Request) (reportBody, reportPeriod, error) {
	ctx, q := r.Context(), r.URL.Query()
	now := time.Now()
	day := now
	if v := q.Get("date"); v != "" {
		parsed, err := parseDay("date", v)
		if err != nil {
			return reportBody{}, reportPeriod{}, err
		}
		if parsed.Year() < 2000 || parsed.Year() > 2200 {
			return reportBody{}, reportPeriod{}, badRequest("date nằm ngoài khoảng năm 2000 tới 2200.")
		}
		day = parsed
	}
	p, ok := periodOf(cmp.Or(q.Get("period"), periodWeek), day)
	if !ok {
		return reportBody{}, reportPeriod{}, badRequest("period phải là week, month hoặc year.")
	}
	var projectID int64
	projectName := ""
	if v := q.Get("project"); v != "" && v != "0" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 1 {
			return reportBody{}, reportPeriod{}, badRequest("project phải là id của một project.")
		}
		project, err := s.store.GetProject(ctx, id)
		if err != nil {
			return reportBody{}, reportPeriod{}, err
		}
		projectID, projectName = project.ID, project.Name
	}

	var d reportData
	var err error
	from := p.shift(-1).From // lấy luôn kỳ liền trước để so sánh
	if d.tasks, err = s.store.ListTasks(ctx); err != nil {
		return reportBody{}, reportPeriod{}, err
	}
	if d.runs, err = s.store.RunsBetween(ctx, from, p.To); err != nil {
		return reportBody{}, reportPeriod{}, err
	}
	if d.turns, err = s.store.ChatTurnsBetween(ctx, from, p.To); err != nil {
		return reportBody{}, reportPeriod{}, err
	}
	if d.acts, err = s.store.ActivityBetween(ctx, from, p.To); err != nil {
		return reportBody{}, reportPeriod{}, err
	}
	return buildReport(d, p, projectID, projectName, now), p, nil
}

func (s *server) report(r *http.Request) (any, error) {
	body, _, err := s.loadReport(r)
	if err != nil {
		return nil, err
	}
	return body, nil
}

// ---------- Báo cáo cho agent nối qua MCP ----------

// mcpReportList là số dòng tối đa của mỗi danh sách (task xong, task quá hạn, sự cố) trả cho agent.
const mcpReportList = 50

// mcpReportRow viết một dòng số liệu cho agent. full là dòng tổng: giữ cả các số bằng 0 để agent khỏi phải đoán; các
// dòng chia nhỏ thì bỏ số bằng 0 cho gọn.
func mcpReportRow(r reportRow, full bool) map[string]any {
	out := map[string]any{}
	if r.Key != "" {
		out["name"] = cmp.Or(r.Name, r.Key)
	}
	put := func(key string, v float64, value any) {
		if full || v != 0 {
			out[key] = value
		}
	}
	count := func(key string, n int) { put(key, float64(n), n) }
	round1 := func(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
	count("tasksCreated", r.Created)
	count("tasksDone", r.Done)
	count("tasksDoneOnTime", r.DoneOnTime)
	count("tasksDoneLate", r.DoneLate)
	count("tasksDiscarded", r.Discarded)
	count("tasksOpenAtEnd", r.Open)
	count("tasksOverdue", r.Overdue)
	put("avgDaysToFinish", r.LeadSeconds, round1(r.LeadSeconds/86400))
	count("runs", r.Runs)
	count("runsSucceeded", r.RunsOK)
	count("runsFailed", r.RunsFailed)
	count("runsStoppedByUser", r.RunsCanceled)
	if rate, ok := r.successRate(); ok {
		out["runSuccessPercent"] = round1(rate)
	}
	count("chatTurns", r.ChatTurns)
	put("newTokens", float64(r.Tokens), r.Tokens)
	put("inputTokens", float64(r.InputTokens), r.InputTokens)
	put("outputTokens", float64(r.OutputTokens), r.OutputTokens)
	put("cachedTokens", float64(r.CachedTokens), r.CachedTokens)
	put("costUsd", r.Cost, float64(int64(r.Cost*10000+0.5))/10000)
	put("agentHours", float64(r.RunSeconds), round1(float64(r.RunSeconds)/3600))
	count("agentQuestions", r.Questions)
	count("plansWaiting", r.Plans)
	count("stallWarnings", r.Stalled)
	count("loopWarnings", r.Looping)
	count("tokenCapHits", r.Caps)
	return out
}

// mcpReport trả báo cáo của một kỳ cho agent: cùng số liệu với trang Báo cáo, viết gọn và cắt bớt các danh sách dài.
func (s *server) mcpReport(ctx context.Context, a mcpArgs) (any, int64, error) {
	q := url.Values{}
	if v := strings.ToLower(strings.TrimSpace(a.text("period"))); v != "" {
		q.Set("period", v)
	}
	if v := a.text("date"); v != "" {
		q.Set("date", v)
	}
	if name := a.text("project"); name != "" {
		projects, err := s.store.ListProjects(ctx)
		if err != nil {
			return nil, 0, err
		}
		p, n := named(projects, name, func(p store.Project) string { return p.Name })
		if n == 0 {
			return nil, 0, badRequest(fmt.Sprintf("Không có project tên %q. Gọi list_projects để xem các project đang có.", name))
		}
		q.Set("project", strconv.FormatInt(p.ID, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/api/reports?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	b, _, err := s.loadReport(req)
	if err != nil {
		return nil, 0, err
	}

	rows := func(list []*reportRow, skipEmpty bool) []map[string]any {
		out := []map[string]any{}
		for _, r := range list {
			row := mcpReportRow(*r, false)
			if skipEmpty && len(row) <= 1 { // chỉ có tên: khoảng thời gian này không có gì
				continue
			}
			out = append(out, row)
		}
		return out
	}
	done := []map[string]any{}
	for _, t := range b.Done[:min(len(b.Done), mcpReportList)] {
		row := map[string]any{
			"id": t.ID, "title": t.Title, "project": t.Project, "assignee": t.Assignee, "doneAt": mcpTime(t.DoneAt),
			"daysToFinish": float64(int64(t.LeadSeconds/86400*10+0.5)) / 10, "tokens": t.Tokens,
		}
		if t.DueDate != "" {
			row["dueDate"], row["late"] = strings.Replace(t.DueDate, "T", " ", 1), t.Late
		}
		done = append(done, row)
	}
	overdue := []map[string]any{}
	for _, t := range b.Overdue[:min(len(b.Overdue), mcpReportList)] {
		overdue = append(overdue, map[string]any{
			"id": t.ID, "title": t.Title, "project": t.Project, "assignee": t.Assignee, "status": statusLabel(t.task),
			"dueDate": strings.Replace(t.DueDate, "T", " ", 1), "daysLate": t.DaysLate,
		})
	}
	// Sự cố nhiều thì giữ các sự cố mới nhất.
	problems := []map[string]any{}
	for _, p := range b.Problems[max(0, len(b.Problems)-mcpReportList):] {
		row := map[string]any{"at": p.At.Local().Format(mcpTimeLayout), "type": p.Label, "message": clip(p.Message, 300)}
		if p.TaskID != nil {
			row["taskId"], row["taskTitle"] = *p.TaskID, p.Title
		}
		problems = append(problems, row)
	}
	period := map[string]any{
		"kind": b.Period.Kind, "label": b.Period.Label, "from": b.Period.From.Format("2006-01-02"),
		"to": b.Period.To.AddDate(0, 0, -1).Format("2006-01-02"), "inProgress": b.Period.Current, "previous": b.Period.PrevLabel,
		"previousDate": b.Period.Prev, "openAndOverdueCountedAt": b.AsOf.Local().Format(mcpTimeLayout),
	}
	return map[string]any{
		"period":            period,
		"project":           cmp.Or(b.ProjectName, "mọi project"),
		"summary":           mcpReportRow(unnamed(b.Summary), true),
		"previousSummary":   mcpReportRow(unnamed(b.Previous), true),
		"byTime":            rows(b.Buckets, true),
		"byProject":         rows(b.Projects, false),
		"byAssignee":        rows(b.Assignees, false),
		"byModel":           rows(b.Models, false),
		"doneTasks":         done,
		"doneTasksTotal":    len(b.Done),
		"overdueTasks":      overdue,
		"overdueTasksTotal": len(b.Overdue),
		"problems":          problems,
		"problemsTotal":     len(b.Problems),
		"notes": "Tuần tính từ thứ hai tới chủ nhật, theo giờ máy. byTime chỉ liệt kê ngày (hoặc tháng) có số liệu. Dòng chia nhỏ bỏ các số bằng 0. " +
			"newTokens là token vào không lấy từ cache cộng token ra, gồm cả lượt trả lời trong Chat. runSuccessPercent tính trên lần chạy thành công hoặc lỗi, không tính lần người dùng bấm dừng. " +
			"Task đã xóa không còn trong báo cáo.",
	}, 0, nil
}

// unnamed trả về bản sao số liệu của r không kèm tên, để dòng tổng không lặp lại nhãn của kỳ.
func unnamed(r reportRow) reportRow {
	r.Key, r.Name = "", ""
	return r
}

// ---------- Xuất Excel ----------

// reportMetric là một dòng của sheet Tổng quan: tên chỉ số và cách lấy giá trị từ số liệu của kỳ.
type reportMetric struct {
	label string
	cell  func(v float64) xlsx.Cell
	get   func(r reportRow) float64
}

func intCell(v float64) xlsx.Cell { return xlsx.Int(int64(v)) }

var reportMetrics = []reportMetric{
	{"Task tạo mới", intCell, func(r reportRow) float64 { return float64(r.Created) }},
	{"Task xong", intCell, func(r reportRow) float64 { return float64(r.Done) }},
	{"   trong đó xong đúng hạn", intCell, func(r reportRow) float64 { return float64(r.DoneOnTime) }},
	{"   trong đó xong trễ hạn", intCell, func(r reportRow) float64 { return float64(r.DoneLate) }},
	{"Task bị bỏ", intCell, func(r reportRow) float64 { return float64(r.Discarded) }},
	{"Task còn mở cuối kỳ", intCell, func(r reportRow) float64 { return float64(r.Open) }},
	{"   trong đó đã quá hạn", intCell, func(r reportRow) float64 { return float64(r.Overdue) }},
	{"Thời gian hoàn thành trung bình (ngày)", xlsx.Fixed, func(r reportRow) float64 { return r.LeadSeconds / 86400 }},
	{"Lần chạy của agent", intCell, func(r reportRow) float64 { return float64(r.Runs) }},
	{"   thành công", intCell, func(r reportRow) float64 { return float64(r.RunsOK) }},
	{"   lỗi", intCell, func(r reportRow) float64 { return float64(r.RunsFailed) }},
	{"   bị dừng", intCell, func(r reportRow) float64 { return float64(r.RunsCanceled) }},
	{"Tỷ lệ chạy thành công (%)", xlsx.Fixed, func(r reportRow) float64 { rate, _ := r.successRate(); return rate }},
	{"Lượt trả lời trong Chat", intCell, func(r reportRow) float64 { return float64(r.ChatTurns) }},
	{"Token mới", intCell, func(r reportRow) float64 { return float64(r.Tokens) }},
	{"   token vào", intCell, func(r reportRow) float64 { return float64(r.InputTokens) }},
	{"   token ra", intCell, func(r reportRow) float64 { return float64(r.OutputTokens) }},
	{"Token đọc từ cache", intCell, func(r reportRow) float64 { return float64(r.CachedTokens) }},
	{"Chi phí (USD)", xlsx.Decimal, func(r reportRow) float64 { return r.Cost }},
	{"Thời gian agent chạy (giờ)", xlsx.Fixed, func(r reportRow) float64 { return float64(r.RunSeconds) / 3600 }},
	{"Lần agent dừng lại hỏi", intCell, func(r reportRow) float64 { return float64(r.Questions) }},
	{"Lần agent lập plan chờ duyệt", intCell, func(r reportRow) float64 { return float64(r.Plans) }},
	{"Cảnh báo agent im lặng quá lâu", intCell, func(r reportRow) float64 { return float64(r.Stalled) }},
	{"Cảnh báo agent lặp một thao tác", intCell, func(r reportRow) float64 { return float64(r.Looping) }},
	{"Lần chạm trần token", intCell, func(r reportRow) float64 { return float64(r.Caps) }},
}

func localTime(t time.Time) xlsx.Cell {
	l := t.Local()
	return xlsx.Time(&l)
}

func rateCell(r reportRow) xlsx.Cell {
	if rate, ok := r.successRate(); ok {
		return xlsx.Fixed(rate)
	}
	return xlsx.Cell{}
}

func hours(seconds int64) xlsx.Cell { return xlsx.Fixed(float64(seconds) / 3600) }

// reportSheets dựng các sheet của file Excel từ báo cáo.
func reportSheets(b reportBody) []xlsx.Sheet {
	lastDay := b.Period.To.AddDate(0, 0, -1)
	overview := [][]xlsx.Cell{
		{xlsx.Text("Kỳ báo cáo"), xlsx.Text(b.Period.Label)},
		{xlsx.Text("Từ ngày"), xlsx.Date(&b.Period.From)},
		{xlsx.Text("Đến ngày"), xlsx.Date(&lastDay)},
		{xlsx.Text("Project"), xlsx.Text(cmp.Or(b.ProjectName, "Tất cả"))},
		{xlsx.Text("Lập lúc"), localTime(b.GeneratedAt)},
		{xlsx.Text("Kỳ trước để so sánh"), xlsx.Text(b.Period.PrevLabel)},
		{},
	}
	for _, m := range reportMetrics {
		cur, prev := m.get(b.Summary), m.get(b.Previous)
		overview = append(overview, []xlsx.Cell{xlsx.Text(m.label), m.cell(cur), m.cell(prev), m.cell(cur - prev)})
	}

	var byTime [][]xlsx.Cell
	for _, r := range b.Buckets {
		byTime = append(byTime, []xlsx.Cell{
			xlsx.Text(r.Name), xlsx.Int(int64(r.Created)), xlsx.Int(int64(r.Done)), xlsx.Int(int64(r.Discarded)),
			xlsx.Int(int64(r.Runs)), xlsx.Int(int64(r.RunsFailed)), xlsx.Int(int64(r.ChatTurns)),
			xlsx.Int(r.Tokens), xlsx.Int(r.CachedTokens), xlsx.Decimal(r.Cost), hours(r.RunSeconds),
		})
	}
	group := func(rows []*reportRow) [][]xlsx.Cell {
		var out [][]xlsx.Cell
		for _, r := range rows {
			out = append(out, []xlsx.Cell{
				xlsx.Text(r.Key), xlsx.Int(int64(r.Created)), xlsx.Int(int64(r.Done)), xlsx.Int(int64(r.DoneLate)), xlsx.Int(int64(r.Discarded)),
				xlsx.Int(int64(r.Open)), xlsx.Int(int64(r.Overdue)), xlsx.Fixed(r.LeadSeconds / 86400),
				xlsx.Int(int64(r.Runs)), xlsx.Int(int64(r.RunsOK)), xlsx.Int(int64(r.RunsFailed)), rateCell(*r), xlsx.Int(int64(r.ChatTurns)),
				xlsx.Int(r.Tokens), xlsx.Decimal(r.Cost), hours(r.RunSeconds),
			})
		}
		return out
	}
	groupCols := func(first string) []xlsx.Column {
		return []xlsx.Column{
			{Title: first, Width: 34}, {Title: "Task tạo mới", Width: 13}, {Title: "Task xong", Width: 11}, {Title: "Xong trễ hạn", Width: 13},
			{Title: "Task bị bỏ", Width: 11}, {Title: "Còn mở cuối kỳ", Width: 15}, {Title: "Quá hạn", Width: 10}, {Title: "Hoàn thành TB (ngày)", Width: 20},
			{Title: "Lần chạy", Width: 10}, {Title: "Thành công", Width: 12}, {Title: "Lỗi", Width: 8}, {Title: "Tỷ lệ thành công (%)", Width: 20},
			{Title: "Lượt chat", Width: 10}, {Title: "Token mới", Width: 14}, {Title: "Chi phí (USD)", Width: 14}, {Title: "Agent chạy (giờ)", Width: 16},
		}
	}

	var models [][]xlsx.Cell
	for _, r := range b.Models {
		models = append(models, []xlsx.Cell{
			xlsx.Text(r.Key), xlsx.Int(int64(r.Runs)), xlsx.Int(int64(r.ChatTurns)), xlsx.Int(r.Tokens), xlsx.Int(r.InputTokens),
			xlsx.Int(r.OutputTokens), xlsx.Int(r.CachedTokens), xlsx.Decimal(r.Cost), hours(r.RunSeconds),
		})
	}

	var done [][]xlsx.Cell
	for _, t := range b.Done {
		onTime := ""
		if t.DueDate != "" {
			onTime = "Đúng hạn"
			if t.Late {
				onTime = "Trễ hạn"
			}
		}
		done = append(done, []xlsx.Cell{
			xlsx.Int(t.ID), xlsx.Text(t.Title), xlsx.Text(t.Project), xlsx.Text(t.Assignee), xlsx.Text(cmp.Or(priorityLabels[t.Priority], t.Priority)),
			localTime(t.CreatedAt), localTime(*t.DoneAt), xlsx.Fixed(t.LeadSeconds / 86400), dueCell(t.DueDate), xlsx.Text(onTime),
			xlsx.Int(t.Tokens), xlsx.Decimal(t.Cost),
		})
	}

	var overdue [][]xlsx.Cell
	for _, t := range b.Overdue {
		overdue = append(overdue, []xlsx.Cell{
			xlsx.Int(t.ID), xlsx.Text(t.Title), xlsx.Text(t.Project), xlsx.Text(t.Assignee), xlsx.Text(statusLabel(t.task)),
			xlsx.Text(cmp.Or(priorityLabels[t.Priority], t.Priority)), dueCell(t.DueDate), xlsx.Int(int64(t.DaysLate)), localTime(t.CreatedAt),
		})
	}

	var problems [][]xlsx.Cell
	for _, p := range b.Problems {
		task := xlsx.Cell{}
		if p.TaskID != nil {
			task = xlsx.Int(*p.TaskID)
		}
		problems = append(problems, []xlsx.Cell{localTime(p.At), xlsx.Text(p.Label), task, xlsx.Text(p.Title), xlsx.Text(p.Message)})
	}

	return []xlsx.Sheet{
		{Name: "Tổng quan", Rows: overview, Cols: []xlsx.Column{
			{Title: "Chỉ số", Width: 40}, {Title: "Kỳ này", Width: 30}, {Title: "Kỳ trước", Width: 16}, {Title: "Chênh lệch", Width: 14},
		}},
		{Name: "Theo thời gian", Rows: byTime, Cols: []xlsx.Column{
			{Title: "Thời gian", Width: 24}, {Title: "Task tạo mới", Width: 13}, {Title: "Task xong", Width: 11}, {Title: "Task bị bỏ", Width: 11},
			{Title: "Lần chạy", Width: 10}, {Title: "Lần chạy lỗi", Width: 13}, {Title: "Lượt chat", Width: 10},
			{Title: "Token mới", Width: 14}, {Title: "Token từ cache", Width: 15}, {Title: "Chi phí (USD)", Width: 14}, {Title: "Agent chạy (giờ)", Width: 16},
		}},
		{Name: "Theo project", Rows: group(b.Projects), Cols: groupCols("Project")},
		{Name: "Theo người nhận", Rows: group(b.Assignees), Cols: groupCols("Người nhận")},
		{Name: "Theo model", Rows: models, Cols: []xlsx.Column{
			{Title: "Provider · model", Width: 34}, {Title: "Lần chạy", Width: 10}, {Title: "Lượt chat", Width: 10}, {Title: "Token mới", Width: 14},
			{Title: "Token vào", Width: 14}, {Title: "Token ra", Width: 14}, {Title: "Token từ cache", Width: 15}, {Title: "Chi phí (USD)", Width: 14},
			{Title: "Agent chạy (giờ)", Width: 16},
		}},
		{Name: "Task xong", Rows: done, Cols: []xlsx.Column{
			{Title: "#", Width: 7}, {Title: "Tiêu đề", Width: 46}, {Title: "Project", Width: 20}, {Title: "Người nhận", Width: 28}, {Title: "Ưu tiên", Width: 10},
			{Title: "Tạo lúc", Width: 17}, {Title: "Xong lúc", Width: 17}, {Title: "Số ngày hoàn thành", Width: 19}, {Title: "Hạn chót", Width: 17},
			{Title: "So với hạn", Width: 12}, {Title: "Token", Width: 12}, {Title: "Chi phí (USD)", Width: 14},
		}},
		{Name: "Task quá hạn", Rows: overdue, Cols: []xlsx.Column{
			{Title: "#", Width: 7}, {Title: "Tiêu đề", Width: 46}, {Title: "Project", Width: 20}, {Title: "Người nhận", Width: 28}, {Title: "Trạng thái", Width: 18},
			{Title: "Ưu tiên", Width: 10}, {Title: "Hạn chót", Width: 17}, {Title: "Số ngày trễ", Width: 12}, {Title: "Tạo lúc", Width: 17},
		}},
		{Name: "Sự cố", Rows: problems, Cols: []xlsx.Column{
			{Title: "Lúc", Width: 17}, {Title: "Loại", Width: 28}, {Title: "Task #", Width: 8}, {Title: "Tiêu đề task", Width: 40}, {Title: "Chi tiết", Width: 90},
		}},
	}
}

// exportReport trả về file Excel của báo cáo: mỗi phần của báo cáo là một sheet.
func (s *server) exportReport(w http.ResponseWriter, r *http.Request) {
	body, p, err := s.loadReport(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	// Ghi vào bộ nhớ trước: có lỗi thì vẫn trả được JSON báo lỗi thay vì một file dở dang.
	var buf bytes.Buffer
	if err := xlsx.WriteBook(&buf, reportSheets(body)...); err != nil {
		writeError(w, r, err)
		return
	}
	name := "workbench-bao-cao-" + p.slug() + ".xlsx"
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

// ---------- Báo cáo cho kênh khác ngoài HTTP ----------

// Reports cho kênh khác ngoài HTTP (bot Telegram) đọc báo cáo theo kỳ: cùng số liệu với trang Báo cáo.
type Reports struct{ s *server }

func NewReports(st *store.Store) Reports { return Reports{&server{store: st}} }

// load lập báo cáo của kỳ loại kind (week, month, year), lùi back kỳ so với kỳ đang diễn ra.
func (r Reports) load(ctx context.Context, kind string, back int) (reportBody, reportPeriod, error) {
	p, ok := periodOf(kind, time.Now())
	if !ok || back < 0 {
		return reportBody{}, reportPeriod{}, badRequest("Kỳ báo cáo phải là week, month hoặc year, và không nằm ở tương lai.")
	}
	q := url.Values{"period": {kind}, "date": {p.shift(-back).From.Format("2006-01-02")}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/api/reports?"+q.Encode(), nil)
	if err != nil {
		return reportBody{}, reportPeriod{}, err
	}
	return r.s.loadReport(req)
}

func reportNumbers(r reportRow) telegram.ReportNumbers {
	return telegram.ReportNumbers{
		Created: r.Created, Done: r.Done, Discarded: r.Discarded, Open: r.Open, Overdue: r.Overdue,
		Runs: r.Runs, RunsOK: r.RunsOK, RunsFailed: r.RunsFailed, Tokens: r.Tokens, Cost: r.Cost, RunSeconds: r.RunSeconds,
	}
}

// Brief trả về các số tổng của một kỳ, đặt cạnh kỳ liền trước.
func (r Reports) Brief(ctx context.Context, kind string, back int) (telegram.ReportBrief, error) {
	b, _, err := r.load(ctx, kind, back)
	if err != nil {
		return telegram.ReportBrief{}, err
	}
	return telegram.ReportBrief{
		Label: b.Period.Label, PrevLabel: b.Period.PrevLabel, Current: b.Period.Current,
		Now: reportNumbers(b.Summary), Prev: reportNumbers(b.Previous), Problems: len(b.Problems),
	}, nil
}

// File trả về file Excel của một kỳ, giống file tải từ trang Báo cáo.
func (r Reports) File(ctx context.Context, kind string, back int) (name string, data []byte, err error) {
	b, p, err := r.load(ctx, kind, back)
	if err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	if err := xlsx.WriteBook(&buf, reportSheets(b)...); err != nil {
		return "", nil, err
	}
	return "workbench-bao-cao-" + p.slug() + ".xlsx", buf.Bytes(), nil
}
