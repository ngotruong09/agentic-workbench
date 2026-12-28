package api

import (
	"context"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"workbench/internal/store"
	"workbench/internal/xlsx"
)

func localAt(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.Local)
}

func TestReportPeriods(t *testing.T) {
	// 27/12/2026 là chủ nhật: tuần của nó bắt đầu từ thứ hai 21/12.
	week, ok := periodOf(periodWeek, localAt(2026, 12, 27, 23, 59))
	if !ok || !week.From.Equal(localAt(2026, 12, 21, 0, 0)) || !week.To.Equal(localAt(2026, 12, 28, 0, 0)) {
		t.Fatalf("tuần: %+v", week)
	}
	if got := week.label(); got != "Tuần 52/2026 (21/12 – 27/12/2026)" {
		t.Errorf("nhãn tuần: %q", got)
	}
	if got := week.slug(); got != "tuan-2026-W52" {
		t.Errorf("tên file tuần: %q", got)
	}
	if next := week.shift(1); next.label() != "Tuần 53/2026 (28/12 – 03/01/2027)" {
		t.Errorf("tuần sau: %q", next.label())
	}
	if monday, _ := periodOf(periodWeek, localAt(2026, 12, 21, 0, 0)); !monday.From.Equal(week.From) {
		t.Errorf("thứ hai phải thuộc tuần bắt đầu từ chính nó: %+v", monday)
	}
	buckets := week.buckets()
	if len(buckets) != 7 || buckets[0].Label != "T2 21/12" || buckets[0].Name != "Thứ hai 21/12/2026" || buckets[6].Label != "CN 27/12" {
		t.Errorf("ngày của tuần: %+v", buckets)
	}

	month, _ := periodOf(periodMonth, localAt(2026, 12, 27, 10, 0))
	if !month.From.Equal(localAt(2026, 12, 1, 0, 0)) || !month.To.Equal(localAt(2027, 1, 1, 0, 0)) || month.label() != "Tháng 12/2026" || month.slug() != "thang-2026-12" {
		t.Errorf("tháng: %+v %q %q", month, month.label(), month.slug())
	}
	if b := month.buckets(); len(b) != 31 || b[0].Label != "1" || b[30].Name != "31/12/2026" {
		t.Errorf("ngày của tháng: %d", len(b))
	}
	if feb := month.shift(2); feb.label() != "Tháng 2/2027" || len(feb.buckets()) != 28 {
		t.Errorf("tháng 2: %q %d ngày", feb.label(), len(feb.buckets()))
	}

	year, _ := periodOf(periodYear, localAt(2026, 6, 15, 0, 0))
	if !year.From.Equal(localAt(2026, 1, 1, 0, 0)) || !year.To.Equal(localAt(2027, 1, 1, 0, 0)) || year.label() != "Năm 2026" || year.slug() != "nam-2026" {
		t.Errorf("năm: %+v", year)
	}
	if b := year.buckets(); len(b) != 12 || b[0].Label != "Th1" || b[11].Name != "Tháng 12/2026" {
		t.Errorf("tháng của năm: %+v", b)
	}
	if prev := year.shift(-1); prev.label() != "Năm 2025" {
		t.Errorf("năm trước: %q", prev.label())
	}
	if _, ok := periodOf("quarter", time.Now()); ok {
		t.Error("loại kỳ lạ phải bị từ chối")
	}
}

// reportFixture là dữ liệu của hai tuần liền nhau (14–20/12 và 21–27/12/2026), xem ở thời điểm thứ bảy 26/12 15:00.
func reportFixture() (reportData, time.Time) {
	id := func(n int64) *int64 { return &n }
	at := func(d, h, min int) time.Time { return localAt(2026, 12, d, h, min) }
	end := func(t time.Time) *time.Time { return &t }
	agent := func(t store.Task) store.Task {
		t.Assignee, t.ProviderName, t.Model = store.AssigneeAgent, "Claude Code (CLI)", "haiku"
		return t
	}
	tasks := []store.Task{
		// 1: tạo và xong trong tuần, đúng hạn.
		agent(store.Task{ID: 1, Title: "API đăng nhập", ProjectID: id(1), ProjectName: "A", Status: store.StatusDone, DueDate: "2026-12-25",
			CreatedAt: at(22, 9, 0), StatusAt: at(24, 9, 0), Tokens: 1500, Cost: 0.5}),
		// 2: tạo tuần trước, xong trong tuần, trễ hạn.
		{ID: 2, Title: "Viết báo cáo", ProjectID: id(1), ProjectName: "A", Assignee: store.AssigneeMe, Status: store.StatusDone, DueDate: "2026-12-23",
			CreatedAt: at(14, 10, 0), StatusAt: at(25, 10, 0)},
		// 3: còn mở và đã quá hạn hai ngày.
		{ID: 3, Title: "Kiểm thử", ProjectID: id(2), ProjectName: "B", Assignee: store.AssigneeCrew, CrewName: "Dev", Status: store.StatusReview,
			DueDate: "2026-12-24", CreatedAt: at(23, 8, 0), StatusAt: at(24, 8, 0)},
		// 4: tạo từ trước, bị bỏ trong tuần.
		{ID: 4, Title: "Ý tưởng cũ", Status: store.StatusDiscarded, CreatedAt: at(10, 8, 0), StatusAt: at(22, 8, 0)},
		// 5: tạo và xong trong tuần trước.
		agent(store.Task{ID: 5, Title: "Dọn log", ProjectID: id(1), ProjectName: "A", Status: store.StatusDone, CreatedAt: at(15, 8, 0), StatusAt: at(16, 8, 0)}),
		// 6: còn mở, chưa tới hạn.
		agent(store.Task{ID: 6, Title: "Trang cài đặt", ProjectID: id(2), ProjectName: "B", Status: store.StatusTodo, DueDate: "2026-12-30T17:00",
			CreatedAt: at(26, 10, 0), StatusAt: at(26, 10, 0)}),
	}
	runs := []store.Run{
		{ID: 1, TaskID: 1, ProviderName: "Claude Code (CLI)", Model: "haiku", Status: store.RunSucceeded, InputTokens: 1000, OutputTokens: 200, CachedTokens: 5000, Cost: 0.5,
			StartedAt: at(22, 10, 0), FinishedAt: end(at(22, 10, 30))},
		{ID: 2, TaskID: 1, ProviderName: "Claude Code (CLI)", Model: "haiku", Status: store.RunFailed, InputTokens: 300,
			StartedAt: at(23, 10, 0), FinishedAt: end(at(23, 10, 10))},
		{ID: 3, TaskID: 3, ProviderName: "hub", Model: "m1", Status: store.RunRunning, InputTokens: 50, OutputTokens: 10, StartedAt: at(23, 11, 0)},
		{ID: 4, TaskID: 5, ProviderName: "Claude Code (CLI)", Model: "haiku", Status: store.RunSucceeded, InputTokens: 100, OutputTokens: 100,
			StartedAt: at(15, 9, 0), FinishedAt: end(at(15, 9, 5))},
		{ID: 5, TaskID: 3, ProviderName: "hub", Model: "m1", Status: store.RunCanceled, StartedAt: at(24, 9, 0), FinishedAt: end(at(24, 9, 2))},
	}
	turns := []store.ChatTurn{
		{ChatID: 1, Title: "hỏi đáp", ProjectID: 1, ProjectName: "A", ProviderName: "Claude Code (CLI)", Model: "haiku", InputTokens: 10, OutputTokens: 5,
			StartedAt: at(25, 9, 0), FinishedAt: end(at(25, 9, 1))},
	}
	acts := []store.Activity{
		{Kind: "run.failed", TaskID: id(5), Message: "lỗi tuần trước", CreatedAt: at(15, 9, 5)},
		{Kind: "run.question", TaskID: id(1), Message: "agent hỏi", CreatedAt: at(22, 10, 30)},
		{Kind: "run.failed", TaskID: id(1), Message: "lần chạy #2 lỗi", CreatedAt: at(23, 10, 10)},
		{Kind: "run.stalled", TaskID: id(3), Message: "im lặng 10 phút", CreatedAt: at(23, 12, 0)},
		{Kind: "cap.daily", Message: "chạm trần ngày", CreatedAt: at(24, 13, 0)},
		{Kind: "task.created", TaskID: id(6), Message: "tạo task", CreatedAt: at(26, 10, 0)},
	}
	return reportData{tasks: tasks, runs: runs, turns: turns, acts: acts}, localAt(2026, 12, 26, 15, 0)
}

func rowByKey(t *testing.T, rows []*reportRow, key string) reportRow {
	t.Helper()
	for _, r := range rows {
		if r.Key == key {
			return *r
		}
	}
	t.Fatalf("không có dòng %q", key)
	return reportRow{}
}

func TestBuildReportForAWeek(t *testing.T) {
	data, now := reportFixture()
	week, _ := periodOf(periodWeek, now)
	b := buildReport(data, week, 0, "", now)

	if b.Period.Label != "Tuần 52/2026 (21/12 – 27/12/2026)" || b.Period.Date != "2026-12-21" || b.Period.Prev != "2026-12-14" || b.Period.Next != "2026-12-28" ||
		!b.Period.Current || b.Period.PrevLabel != "Tuần 51/2026 (14/12 – 20/12/2026)" || !b.AsOf.Equal(now) {
		t.Fatalf("kỳ: %+v, tính tới %v", b.Period, b.AsOf)
	}
	s := b.Summary
	if s.Created != 3 || s.Done != 2 || s.DoneOnTime != 1 || s.DoneLate != 1 || s.Discarded != 1 || s.Open != 2 || s.Overdue != 1 {
		t.Errorf("task của tuần: %+v", s)
	}
	// Task 1 mất 2 ngày, task 2 mất 11 ngày: trung bình 6,5 ngày.
	if math.Abs(s.LeadSeconds-6.5*86400) > 1 {
		t.Errorf("thời gian hoàn thành trung bình: %v giây", s.LeadSeconds)
	}
	if s.Runs != 4 || s.RunsOK != 1 || s.RunsFailed != 1 || s.RunsCanceled != 1 || s.ChatTurns != 1 {
		t.Errorf("lần chạy của tuần: %+v", s)
	}
	if s.InputTokens != 1360 || s.OutputTokens != 215 || s.Tokens != 1575 || s.CachedTokens != 5000 || s.Cost != 0.5 || s.RunSeconds != 1800+600+120+60 {
		t.Errorf("token của tuần: %+v", s)
	}
	if rate, ok := s.successRate(); !ok || rate != 50 {
		t.Errorf("tỷ lệ thành công: %v %v", rate, ok)
	}
	if s.Questions != 1 || s.Stalled != 1 || s.Caps != 1 || s.Looping != 0 || s.Plans != 0 {
		t.Errorf("sự kiện của tuần: %+v", s)
	}
	if p := b.Previous; p.Created != 2 || p.Done != 1 || p.Runs != 1 || p.RunsOK != 1 || p.Tokens != 200 || p.Open != 2 || p.Discarded != 0 {
		t.Errorf("tuần trước: %+v", p)
	}

	if len(b.Buckets) != 7 {
		t.Fatalf("muốn 7 ngày, nhận %d", len(b.Buckets))
	}
	if tue := b.Buckets[1]; tue.Key != "T3 22/12" || tue.Name != "Thứ ba 22/12/2026" || tue.Created != 1 || tue.Discarded != 1 || tue.Runs != 1 || tue.Questions != 1 || tue.Tokens != 1200 {
		t.Errorf("thứ ba: %+v", *tue)
	}
	if thu := b.Buckets[3]; thu.Done != 1 || thu.Runs != 1 || thu.RunsCanceled != 1 || thu.Caps != 1 {
		t.Errorf("thứ năm: %+v", *thu)
	}
	if sun := b.Buckets[6]; sun.Created != 0 || sun.Done != 0 || sun.Runs != 0 {
		t.Errorf("chủ nhật chưa tới mà đã có số: %+v", *sun)
	}

	if len(b.Projects) != 3 || b.Projects[0].Key != "A" || b.Projects[1].Key != "B" || b.Projects[2].Key != noProject {
		t.Fatalf("thứ tự project: %v %v %v", b.Projects[0].Key, b.Projects[1].Key, b.Projects[2].Key)
	}
	if a := rowByKey(t, b.Projects, "A"); a.Created != 1 || a.Done != 2 || a.Runs != 2 || a.ChatTurns != 1 || a.Tokens != 1515 || a.Open != 0 {
		t.Errorf("project A: %+v", a)
	}
	if p := rowByKey(t, b.Projects, "B"); p.Created != 2 || p.Open != 2 || p.Overdue != 1 || p.Runs != 2 || p.Stalled != 1 {
		t.Errorf("project B: %+v", p)
	}
	if p := rowByKey(t, b.Projects, noProject); p.Discarded != 1 || p.Created != 0 {
		t.Errorf("task không có project: %+v", p)
	}

	if a := rowByKey(t, b.Assignees, "Claude Code (CLI) · haiku"); a.Created != 2 || a.Done != 1 || a.Runs != 2 || a.Open != 1 {
		t.Errorf("agent haiku: %+v", a)
	}
	if a := rowByKey(t, b.Assignees, "Tôi"); a.Done != 1 || a.DoneLate != 1 || a.Runs != 0 {
		t.Errorf("tôi: %+v", a)
	}
	if a := rowByKey(t, b.Assignees, "Cụm Dev"); a.Created != 1 || a.Overdue != 1 || a.Runs != 2 {
		t.Errorf("cụm Dev: %+v", a)
	}
	if a := rowByKey(t, b.Assignees, chatAssignee); a.ChatTurns != 1 || a.Tokens != 15 || a.Runs != 0 {
		t.Errorf("chat: %+v", a)
	}

	if len(b.Models) != 2 || b.Models[0].Key != "Claude Code (CLI) · haiku" || b.Models[0].Runs != 2 || b.Models[0].ChatTurns != 1 || b.Models[0].Tokens != 1515 ||
		b.Models[1].Key != "hub · m1" || b.Models[1].Runs != 2 || b.Models[1].Tokens != 60 {
		t.Errorf("theo model: %+v %+v", *b.Models[0], *b.Models[1])
	}

	if len(b.Done) != 2 || b.Done[0].ID != 1 || b.Done[0].Late || b.Done[0].LeadSeconds != 2*86400 || b.Done[1].ID != 2 || !b.Done[1].Late || b.Done[1].Assignee != "Tôi" {
		t.Errorf("task xong: %+v", b.Done)
	}
	if len(b.Overdue) != 1 || b.Overdue[0].ID != 3 || b.Overdue[0].DaysLate != 2 || b.Overdue[0].Status != store.StatusReview {
		t.Errorf("task quá hạn: %+v", b.Overdue)
	}
	if len(b.Problems) != 3 || b.Problems[0].Label != "Lần chạy lỗi" || b.Problems[0].Title != "API đăng nhập" || b.Problems[1].Kind != "run.stalled" ||
		b.Problems[2].TaskID != nil || b.Problems[2].Label != "Chạm trần token của ngày" {
		t.Errorf("sự cố: %+v", b.Problems)
	}
}

func TestBuildReportFiltersAndOtherPeriods(t *testing.T) {
	data, now := reportFixture()
	week, _ := periodOf(periodWeek, now)

	// Chỉ project A: việc chung của workbench (chạm trần ngày) và việc của project khác không được tính.
	a := buildReport(data, week, 1, "A", now)
	if s := a.Summary; s.Created != 1 || s.Done != 2 || s.Discarded != 0 || s.Open != 0 || s.Runs != 2 || s.ChatTurns != 1 || s.Caps != 0 || s.Stalled != 0 || s.Tokens != 1515 {
		t.Errorf("project A: %+v", s)
	}
	if len(a.Projects) != 1 || len(a.Problems) != 1 || len(a.Overdue) != 0 || a.ProjectName != "A" || a.Previous.Done != 1 {
		t.Errorf("project A: %d project, %d sự cố, %d quá hạn, kỳ trước %+v", len(a.Projects), len(a.Problems), len(a.Overdue), a.Previous)
	}

	// Tuần đã qua: "còn mở" tính ở cuối tuần đó. Lúc ấy task 2 chưa xong và task 4 chưa bị bỏ.
	last := buildReport(data, week.shift(-1), 0, "", now)
	if s := last.Summary; last.Period.Current || !last.AsOf.Equal(localAt(2026, 12, 21, 0, 0)) || s.Created != 2 || s.Done != 1 || s.Open != 2 || s.Overdue != 0 || s.Runs != 1 {
		t.Errorf("tuần trước: %+v, tính tới %v", s, last.AsOf)
	}
	if len(last.Problems) != 1 || last.Problems[0].Message != "lỗi tuần trước" {
		t.Errorf("sự cố tuần trước: %+v", last.Problems)
	}

	month, _ := periodOf(periodMonth, now)
	m := buildReport(data, month, 0, "", now)
	if s := m.Summary; len(m.Buckets) != 31 || s.Created != 6 || s.Done != 3 || s.Discarded != 1 || s.Runs != 5 || m.Buckets[21].Created != 1 || m.Buckets[14].Runs != 1 {
		t.Errorf("tháng 12: %+v", s)
	}
	if m.Previous.Created != 0 || m.Previous.Runs != 0 {
		t.Errorf("tháng 11 phải trống: %+v", m.Previous)
	}

	year, _ := periodOf(periodYear, now)
	y := buildReport(data, year, 0, "", now)
	if len(y.Buckets) != 12 || y.Buckets[11].Key != "Th12" || y.Buckets[11].Created != 6 || y.Buckets[11].Done != 3 || y.Buckets[10].Created != 0 || y.Summary.Tokens != 1775 {
		t.Errorf("năm 2026: %+v", y.Summary)
	}

	// Kỳ chưa tới: không có gì, và các danh sách vẫn là mảng rỗng chứ không phải nil.
	future := buildReport(data, week.shift(4), 0, "", now)
	if s := future.Summary; s.Created != 0 || s.Done != 0 || s.Runs != 0 || future.Done == nil || future.Overdue == nil || future.Problems == nil || future.Models == nil {
		t.Errorf("kỳ chưa tới: %+v", s)
	}
}

func TestReportAPIAndExcelExport(t *testing.T) {
	e := newEnv(t)
	projectID, _, _ := e.seed()
	create := func(body map[string]any) int64 {
		t.Helper()
		var task store.Task
		if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", body["title"], code)
		}
		return task.ID
	}
	done := create(map[string]any{"title": "Việc đã xong", "assignee": "me", "projectId": projectID, "dueDate": "2000-01-01"})
	create(map[string]any{"title": "Việc quá hạn", "assignee": "me", "dueDate": "2000-01-02"})
	create(map[string]any{"title": "Việc còn lâu", "assignee": "me", "projectId": projectID, "dueDate": "2199-01-01"})
	if code := e.call("PATCH", "/api/tasks/"+itoa(done), map[string]any{"status": "done"}, nil); code != http.StatusOK {
		t.Fatalf("đánh dấu xong: HTTP %d", code)
	}

	for _, period := range []string{"", "week", "month", "year"} {
		var b reportBody
		if code := e.call("GET", "/api/reports?period="+period, nil, &b); code != http.StatusOK {
			t.Fatalf("period=%q: HTTP %d", period, code)
		}
		wantKind := period
		if wantKind == "" {
			wantKind = periodWeek
		}
		s := b.Summary
		if b.Period.Kind != wantKind || !b.Period.Current || s.Created != 3 || s.Done != 1 || s.DoneLate != 1 || s.Open != 2 || s.Overdue != 1 {
			t.Errorf("period=%q: kỳ %+v, tổng %+v", period, b.Period, s)
		}
		if len(b.Done) != 1 || b.Done[0].ID != done || !b.Done[0].Late || len(b.Overdue) != 1 || b.Overdue[0].Title != "Việc quá hạn" || b.Overdue[0].DaysLate < 9000 {
			t.Errorf("period=%q: xong %+v, quá hạn %+v", period, b.Done, b.Overdue)
		}
	}

	var b reportBody
	if code := e.call("GET", "/api/reports?period=month&project="+itoa(projectID), nil, &b); code != 200 || b.Summary.Created != 2 || b.Summary.Overdue != 0 || b.ProjectName == "" {
		t.Errorf("lọc theo project: HTTP %d %+v", code, b.Summary)
	}
	if code := e.call("GET", "/api/reports?period=year&date=2020-06-15", nil, &b); code != 200 || b.Period.Label != "Năm 2020" || b.Period.Current || b.Summary.Created != 0 ||
		b.Period.Prev != "2019-01-01" || b.Period.Next != "2021-01-01" {
		t.Errorf("năm 2020: HTTP %d %+v %+v", code, b.Period, b.Summary)
	}
	for _, bad := range []string{"period=quarter", "date=27/12/2026", "date=1800-01-01", "project=abc", "project=-1"} {
		var out struct{ Error string }
		if code := e.call("GET", "/api/reports?"+bad, nil, &out); code != http.StatusBadRequest || out.Error == "" {
			t.Errorf("%s: HTTP %d %q, muốn 400", bad, code, out.Error)
		}
	}
	if code := e.call("GET", "/api/reports?project=9999", nil, nil); code != http.StatusNotFound {
		t.Errorf("project không có: HTTP %d, muốn 404", code)
	}

	// File Excel: đủ các sheet, và đọc lại được đúng số liệu.
	resp, err := http.Get(e.srv.URL + "/api/reports/export?period=month")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	wantName := `attachment; filename="workbench-bao-cao-thang-` + time.Now().Format("2006-01") + `.xlsx"`
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ||
		resp.Header.Get("Content-Disposition") != wantName {
		t.Fatalf("xuất Excel: HTTP %d, header %v", resp.StatusCode, resp.Header)
	}
	sheet := func(name string) xlsx.Table {
		t.Helper()
		table, err := xlsx.Read(raw, name, 0)
		if err != nil || table.Sheet != name {
			t.Fatalf("sheet %q: đọc được %q (%v)", name, table.Sheet, err)
		}
		return table
	}
	metric := func(table xlsx.Table, label string) xlsx.Value {
		t.Helper()
		for _, row := range table.Rows {
			if strings.TrimSpace(row.Cell(0).Text) == label {
				return row.Cell(1)
			}
		}
		t.Fatalf("sheet %s không có dòng %q", table.Sheet, label)
		return xlsx.Value{}
	}
	overview := sheet("Tổng quan")
	if v := metric(overview, "Task tạo mới"); !v.IsNum || v.Num != 3 {
		t.Errorf("Task tạo mới: %+v", v)
	}
	if v := metric(overview, "Task xong"); v.Num != 1 {
		t.Errorf("Task xong: %+v", v)
	}
	if v := metric(overview, "trong đó đã quá hạn"); v.Num != 1 {
		t.Errorf("quá hạn: %+v", v)
	}
	if v := metric(overview, "Kỳ báo cáo"); !strings.HasPrefix(v.Text, "Tháng ") {
		t.Errorf("kỳ báo cáo: %+v", v)
	}
	if v := metric(overview, "Project"); v.Text != "Tất cả" {
		t.Errorf("project: %+v", v)
	}
	if got := len(sheet("Theo thời gian").Rows); got < 29 || got > 32 {
		t.Errorf("sheet Theo thời gian có %d dòng", got)
	}
	if rows := sheet("Task xong").Rows; len(rows) != 2 || rows[1].Cell(1).Text != "Việc đã xong" || rows[1].Cell(9).Text != "Trễ hạn" || rows[1].Cell(3).Text != "Tôi" {
		t.Errorf("sheet Task xong: %+v", rows)
	}
	if rows := sheet("Task quá hạn").Rows; len(rows) != 2 || rows[1].Cell(1).Text != "Việc quá hạn" || rows[1].Cell(4).Text != "Cần làm" {
		t.Errorf("sheet Task quá hạn: %+v", rows)
	}
	for _, name := range []string{"Theo project", "Theo người nhận", "Theo model", "Sự cố"} {
		if rows := sheet(name).Rows; len(rows) < 1 {
			t.Errorf("sheet %s thiếu dòng tiêu đề", name)
		}
	}
	if resp, err := http.Get(e.srv.URL + "/api/reports/export?period=abc"); err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Errorf("xuất với period sai: %v %v", resp.StatusCode, err)
	}
}

// Agent nối qua MCP đọc được báo cáo bằng get_report: cùng số liệu với trang Báo cáo, project gọi bằng tên.
func TestReportOverMCP(t *testing.T) {
	e := newEnv(t)
	projectID, _, _ := e.seed()
	var done store.Task
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc đã xong", "assignee": "me", "projectId": projectID, "dueDate": "2000-01-01"}, &done)
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc quá hạn", "assignee": "me", "dueDate": "2000-01-02"}, nil)
	e.call("PATCH", "/api/tasks/"+itoa(done.ID), map[string]any{"status": "done"}, nil)
	var projects struct {
		Projects []store.Project `json:"projects"`
	}
	e.call("GET", "/api/projects", nil, &projects)
	projectName := projects.Projects[0].Name

	type out struct {
		Period struct {
			Kind       string `json:"kind"`
			Label      string `json:"label"`
			From       string `json:"from"`
			To         string `json:"to"`
			InProgress bool   `json:"inProgress"`
			Previous   string `json:"previous"`
		} `json:"period"`
		Project         string           `json:"project"`
		Summary         map[string]any   `json:"summary"`
		PreviousSummary map[string]any   `json:"previousSummary"`
		ByTime          []map[string]any `json:"byTime"`
		ByProject       []map[string]any `json:"byProject"`
		ByAssignee      []map[string]any `json:"byAssignee"`
		DoneTasks       []map[string]any `json:"doneTasks"`
		DoneTasksTotal  int              `json:"doneTasksTotal"`
		OverdueTasks    []map[string]any `json:"overdueTasks"`
		Problems        []map[string]any `json:"problems"`
	}
	c := e.mcp(MCPPath, "codex-test")
	if !slices.Contains(c.toolNames(), "get_report") {
		t.Fatal("get_report phải có sẵn trong nhóm Xem")
	}

	var week out
	text, failed := c.tool("get_report", nil, &week)
	if failed || week.Period.Kind != "week" || !week.Period.InProgress || !strings.HasPrefix(week.Period.Label, "Tuần ") || week.Project != "mọi project" {
		t.Fatalf("get_report mặc định: failed=%v %s", failed, text)
	}
	if week.Summary["tasksCreated"] != float64(2) || week.Summary["tasksDone"] != float64(1) || week.Summary["tasksDoneLate"] != float64(1) ||
		week.Summary["tasksOverdue"] != float64(1) || week.Summary["runs"] != float64(0) || week.Summary["name"] != nil {
		t.Errorf("tổng của tuần: %v", week.Summary)
	}
	// Dòng tổng giữ cả số bằng 0; dòng chia nhỏ thì bỏ, và chỉ ngày có số liệu mới được liệt kê.
	if v, ok := week.PreviousSummary["tasksCreated"]; !ok || v != float64(0) {
		t.Errorf("tổng kỳ trước phải có đủ các số, kể cả 0: %v", week.PreviousSummary)
	}
	if len(week.ByTime) != 1 || week.ByTime[0]["tasksCreated"] != float64(2) || week.ByTime[0]["runs"] != nil {
		t.Errorf("theo thời gian: %v", week.ByTime)
	}
	if len(week.ByProject) != 2 || len(week.ByAssignee) != 1 || week.ByAssignee[0]["name"] != "Tôi" {
		t.Errorf("theo project %v, theo người nhận %v", week.ByProject, week.ByAssignee)
	}
	if week.DoneTasksTotal != 1 || len(week.DoneTasks) != 1 || week.DoneTasks[0]["title"] != "Việc đã xong" || week.DoneTasks[0]["late"] != true ||
		len(week.OverdueTasks) != 1 || week.OverdueTasks[0]["status"] != "Cần làm" || week.Problems == nil {
		t.Errorf("danh sách: xong %v, quá hạn %v, sự cố %v", week.DoneTasks, week.OverdueTasks, week.Problems)
	}

	var year out
	if text, failed = c.tool("get_report", map[string]any{"period": "Year", "date": "2020-06-15", "project": strings.ToUpper(projectName)}, &year); failed ||
		year.Period.Label != "Năm 2020" || year.Period.From != "2020-01-01" || year.Period.To != "2020-12-31" || year.Period.InProgress ||
		year.Period.Previous != "Năm 2019" || year.Project != projectName || year.Summary["tasksCreated"] != float64(0) || len(year.ByTime) != 0 {
		t.Errorf("năm 2020 theo project: failed=%v %s", failed, text)
	}
	for _, bad := range []map[string]any{{"period": "quarter"}, {"date": "15/06/2020"}, {"project": "không có"}} {
		if text, failed = c.tool("get_report", bad, nil); !failed {
			t.Errorf("%v phải bị từ chối, nhận %s", bad, text)
		}
	}
}

// Reports là lối vào cho kênh khác ngoài HTTP (bot Telegram): cùng số liệu và cùng file Excel với trang Báo cáo.
func TestReportsForOtherChannels(t *testing.T) {
	e := newEnv(t)
	projectID, providerID, _ := e.seed()
	var task taskView
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc một", "projectId": projectID, "providerId": providerID, "model": "haiku", "run": true}, &task)
	e.waitStatus(task.ID, store.StatusReview)
	ctx := context.Background()
	r := NewReports(e.st)

	week, err := r.Brief(ctx, periodWeek, 0)
	if err != nil || !strings.HasPrefix(week.Label, "Tuần ") || !week.Current || week.Now.Created != 1 || week.Now.Runs != 1 || week.Now.Open != 1 {
		t.Fatalf("báo cáo tuần này: %v %+v", err, week)
	}
	last, err := r.Brief(ctx, periodMonth, 1)
	if err != nil || !strings.HasPrefix(last.Label, "Tháng ") || last.Current || last.Now.Created != 0 || last.Label != mustMonth(time.Now(), -1) {
		t.Fatalf("báo cáo tháng trước: %v %+v", err, last)
	}
	if _, err := r.Brief(ctx, "quarter", 0); err == nil {
		t.Error("loại kỳ lạ mà vẫn lập được báo cáo")
	}
	if _, err := r.Brief(ctx, periodWeek, -1); err == nil {
		t.Error("kỳ ở tương lai mà vẫn lập được báo cáo")
	}

	name, data, err := r.File(ctx, periodYear, 0)
	if err != nil || name != "workbench-bao-cao-nam-"+time.Now().Format("2006")+".xlsx" || !strings.HasPrefix(string(data), "PK") {
		t.Fatalf("file báo cáo năm: %v %q, %d byte", err, name, len(data))
	}
}

// mustMonth trả về nhãn của tháng cách tháng chứa day n tháng.
func mustMonth(day time.Time, n int) string {
	p, _ := periodOf(periodMonth, day)
	return p.shift(n).label()
}
