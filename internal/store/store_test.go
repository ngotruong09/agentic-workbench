package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "workbench.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// seed tạo một project và trả về id của nó cùng id provider Claude Code có sẵn.
func seed(t *testing.T, st *Store) (projectID, providerID int64) {
	t.Helper()
	ctx := context.Background()
	p, err := st.CreateProject(ctx, "demo", `C:\repo`)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	providers, err := st.ListProviders(ctx)
	if err != nil || len(providers) != 1 || providers[0].Kind != KindClaudeCLI {
		t.Fatalf("muốn đúng một provider Claude Code có sẵn, nhận %+v (%v)", providers, err)
	}
	return p.ID, providers[0].ID
}

func TestTasksRoundTripAndSurviveReopen(t *testing.T) {
	ctx := context.Background()
	// Tên thư mục có dấu cách và ký tự đặc biệt của URI để kiểm tra việc dựng DSN.
	path := filepath.Join(t.TempDir(), "thư mục #1 100%", "workbench.db")

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	projectID, providerID := seed(t, st)
	first, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "Việc đầu", Prompt: "làm gì đó", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID, Model: "haiku"}})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	second, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "Việc hai", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID}, DependsOn: []int64{first.ID}})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if first.ID == second.ID || first.Status != StatusTodo || first.CreatedAt.IsZero() || first.ProjectName != "demo" {
		t.Fatalf("task tạo ra không hợp lệ: %+v %+v", first, second)
	}
	if len(first.DependsOn) != 0 || len(second.DependsOn) != 1 || second.DependsOn[0] != first.ID {
		t.Fatalf("phụ thuộc sai: %v %v", first.DependsOn, second.DependsOn)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Mở lại: migration không chạy lại, dữ liệu còn nguyên.
	st, err = Open(path)
	if err != nil {
		t.Fatalf("Open lần hai: %v", err)
	}
	defer st.Close()

	tasks, err := st.ListTasks(ctx)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 2 || tasks[0].ID != second.ID || tasks[1].ID != first.ID {
		t.Fatalf("muốn 2 task, mới nhất trước; nhận %+v", tasks)
	}
	got, err := st.GetTask(ctx, first.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Title != "Việc đầu" || got.Prompt != "làm gì đó" || got.Model != "haiku" || !got.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("GetTask trả sai: %+v", got)
	}
	if _, err := st.GetTask(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("task không tồn tại: muốn ErrNotFound, nhận %v", err)
	}
}

func TestListTasksEmptyIsNotNil(t *testing.T) {
	st := open(t)
	tasks, err := st.ListTasks(context.Background())
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if tasks == nil || len(tasks) != 0 {
		t.Fatalf("muốn slice rỗng (JSON []), nhận %#v", tasks)
	}
}

// Database tạo bởi bản giai đoạn 1 (chỉ có migration 1) phải nâng cấp được mà không mất task cũ.
func TestUpgradeFromPhase1Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		migrations[0],
		`INSERT INTO tasks (title, prompt, status, created_at, updated_at) VALUES ('task cũ', 'p', 'todo', 1, 1)`,
		`PRAGMA user_version = 1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open database giai đoạn 1: %v", err)
	}
	defer st.Close()
	tasks, err := st.ListTasks(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("ListTasks: %v %+v", err, tasks)
	}
	if got := tasks[0]; got.Title != "task cũ" || got.ProjectID != nil || got.ProviderID != nil || got.ProjectName != "" {
		t.Fatalf("task cũ sau nâng cấp sai: %+v", got)
	}
	if got := tasks[0]; got.Assignee != AssigneeNone || got.Priority != PriorityNormal || got.DueDate != "" {
		t.Fatalf("task cũ không có provider phải thành chưa gán, ưu tiên thường: %+v", got)
	}
}

// Database của bản trước khi có danh mục (migration 1 và 2): task đã có provider phải được coi là giao cho agent.
func TestUpgradeMarksOldAgentTasks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		migrations[0], migrations[1],
		`INSERT INTO projects (name, repo_path, created_at) VALUES ('demo', 'C:/repo', 1)`,
		`INSERT INTO tasks (title, status, project_id, provider_id, model, created_at, updated_at) VALUES ('của agent', 'review', 1, 1, 'haiku', 1, 1)`,
		`PRAGMA user_version = 2`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.GetTask(context.Background(), 1)
	if err != nil || got.Assignee != AssigneeAgent || got.Status != StatusReview || got.Priority != PriorityNormal {
		t.Fatalf("task cũ của agent sau nâng cấp: %+v %v", got, err)
	}
}

func TestCatalogFieldsQueueOrderAndDelete(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, providerID := seed(t, st)

	// Task tự làm không cần project hay provider.
	mine, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "tự làm", Assignee: AssigneeMe, Priority: PriorityHigh, DueDate: "2027-01-15"}})
	if err != nil || mine.ProjectID != nil || mine.ProviderID != nil || mine.Assignee != AssigneeMe || mine.Priority != PriorityHigh || mine.DueDate != "2027-01-15" {
		t.Fatalf("task tự làm: %+v %v", mine, err)
	}

	agent := func(title, priority string) Task {
		task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: title, Assignee: AssigneeAgent, Priority: priority, ProjectID: projectID, ProviderID: providerID}})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.QueueTask(ctx, task.ID); err != nil {
			t.Fatal(err)
		}
		return task
	}
	low, normal, high := agent("thấp", PriorityLow), agent("thường", ""), agent("cao", PriorityHigh)
	queued, err := st.QueuedTasks(ctx)
	if err != nil || len(queued) != 3 || queued[0].ID != high.ID || queued[1].ID != normal.ID || queued[2].ID != low.ID {
		t.Fatalf("hàng chờ phải xếp ưu tiên cao trước: %+v %v", queued, err)
	}

	// Sửa: giữ thông báo lỗi khi trạng thái không đổi, xóa khi đổi.
	st.SetTaskStatus(ctx, low.ID, StatusFailed, "hỏng")
	f := low.Fields()
	f.Title, f.Priority = "thấp, đã sửa", PriorityHigh
	if err := st.UpdateTask(ctx, low.ID, f, StatusFailed); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, low.ID); got.Title != "thấp, đã sửa" || got.Priority != PriorityHigh || got.Error != "hỏng" {
		t.Fatalf("sửa mà không đổi trạng thái: %+v", got)
	}
	f.Assignee, f.ProviderID = AssigneeMe, 0
	if err := st.UpdateTask(ctx, low.ID, f, StatusTodo); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, low.ID); got.Assignee != AssigneeMe || got.ProviderID != nil || got.ProjectID == nil || got.Error != "" || got.Status != StatusTodo {
		t.Fatalf("đổi người nhận: %+v", got)
	}
	if err := st.UpdateTask(ctx, 9999, f, StatusTodo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sửa task không tồn tại: %v", err)
	}

	// Xóa: quan hệ phụ thuộc và bình luận đi theo task.
	waiting, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "chờ"}, DependsOn: []int64{mine.ID}})
	if deps, err := st.OpenDependents(ctx, mine.ID); err != nil || len(deps) != 1 || deps[0] != waiting.ID {
		t.Fatalf("OpenDependents: %v %v", deps, err)
	}
	st.SetTaskStatus(ctx, waiting.ID, StatusDone, "")
	if deps, _ := st.OpenDependents(ctx, mine.ID); len(deps) != 0 {
		t.Fatalf("task đã xong không còn tính là đang chờ: %v", deps)
	}
	st.AddComment(ctx, mine.ID, AuthorUser, "ghi chú", nil)
	if err := st.DeleteTask(ctx, mine.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetTask(ctx, mine.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("task đã xóa vẫn còn: %v", err)
	}
	if got, _ := st.GetTask(ctx, waiting.ID); len(got.DependsOn) != 0 {
		t.Fatalf("phụ thuộc vào task đã xóa phải mất theo: %v", got.DependsOn)
	}
	if err := st.DeleteTask(ctx, mine.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa lần hai: %v", err)
	}
}

func TestRunsUsageAndComments(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, providerID := seed(t, st)
	task, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "t", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID}})

	c1, err := st.AddComment(ctx, task.ID, AuthorUser, "ghi chú", nil)
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if err := st.QueueTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	queued, _ := st.QueuedTasks(ctx)
	if len(queued) != 1 || queued[0].QueuedAt == nil {
		t.Fatalf("QueuedTasks: %+v", queued)
	}

	run, err := st.StartRun(ctx, task.ID, "Claude Code (CLI)", "haiku", "manual", c1.ID)
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if got, _ := st.GetTask(ctx, task.ID); got.Status != StatusRunning {
		t.Fatalf("StartRun phải chuyển task sang running, nhận %s", got.Status)
	}
	if err := st.AddRunEvent(ctx, run.ID, "text", "xin chào"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateRunUsage(ctx, run.ID, 100, 5000, 20, 0.5, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(ctx, task.ID, AuthorAgent, "xong", &run.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, run.ID, RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	got, _ := st.GetRun(ctx, run.ID)
	if got.Status != RunSucceeded || got.FinishedAt == nil || got.InputTokens != 100 || got.CachedTokens != 5000 || got.Turns != 3 {
		t.Fatalf("GetRun: %+v", got)
	}
	// Trần tính theo token mới (vào + ra), không tính phần đọc từ cache.
	if n, _ := st.TaskTokens(ctx, task.ID); n != 120 {
		t.Fatalf("TaskTokens = %d, muốn 120", n)
	}
	if n, _ := st.TokensSince(ctx, time.Now().Add(-time.Hour)); n != 120 {
		t.Fatalf("TokensSince = %d, muốn 120", n)
	}
	if n, _ := st.TokensSince(ctx, time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("TokensSince tương lai = %d, muốn 0", n)
	}
	if after, _ := st.GetTask(ctx, task.ID); after.Tokens != 120 || after.Cost != 0.5 {
		t.Fatalf("tổng trên task sai: %+v", after)
	}
	if last, _ := st.LastRunCommentID(ctx, task.ID); last != c1.ID {
		t.Fatalf("LastRunCommentID = %d, muốn %d", last, c1.ID)
	}
	events, _ := st.ListRunEvents(ctx, run.ID, 0, 10)
	if len(events) != 1 || events[0].Content != "xin chào" {
		t.Fatalf("ListRunEvents: %+v", events)
	}
	if more, _ := st.ListRunEvents(ctx, run.ID, events[0].ID, 10); len(more) != 0 {
		t.Fatalf("ListRunEvents sau id cuối phải rỗng: %+v", more)
	}
	userOnly, _ := st.ListComments(ctx, task.ID, 0, AuthorUser)
	all, _ := st.ListComments(ctx, task.ID, 0, "")
	if len(userOnly) != 1 || len(all) != 2 || all[1].RunID == nil || *all[1].RunID != run.ID {
		t.Fatalf("ListComments: %+v / %+v", userOnly, all)
	}
	rows, _ := st.UsageRows(ctx, time.Now().Add(-time.Hour))
	if len(rows) != 1 || rows[0].Model != "haiku" || rows[0].TaskTitle != "t" {
		t.Fatalf("UsageRows: %+v", rows)
	}
}

func TestFailInterrupted(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, providerID := seed(t, st)
	task, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "t", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID}})
	run, _ := st.StartRun(ctx, task.ID, "p", "m", "manual", 0)

	n, err := st.FailInterrupted(ctx, "bị tắt")
	if err != nil || n != 1 {
		t.Fatalf("FailInterrupted: %d %v", n, err)
	}
	gotTask, _ := st.GetTask(ctx, task.ID)
	gotRun, _ := st.GetRun(ctx, run.ID)
	if gotTask.Status != StatusFailed || gotTask.Error != "bị tắt" || gotRun.Status != RunFailed || gotRun.FinishedAt == nil {
		t.Fatalf("sau FailInterrupted: %+v %+v", gotTask, gotRun)
	}
}

func TestProviderKeyIsKeptAndInUseIsProtected(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, _ := seed(t, st)

	p, err := st.CreateProvider(ctx, Provider{Name: "hub", Kind: KindOpenAI, BaseURL: "https://x/v1", APIKey: "k1", Models: []string{"a", "b"}, PriceIn: 1, PriceOut: 2})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if !p.HasKey || len(p.Models) != 2 {
		t.Fatalf("provider: %+v", p)
	}
	// Sửa mà để trống key thì giữ key cũ.
	p.Name, p.APIKey = "hub 2", ""
	p, err = st.UpdateProvider(ctx, p)
	if err != nil || p.Name != "hub 2" || p.APIKey != "k1" {
		t.Fatalf("UpdateProvider phải giữ key cũ: %+v %v", p, err)
	}
	p.APIKey = "k2"
	if p, _ = st.UpdateProvider(ctx, p); p.APIKey != "k2" {
		t.Fatalf("UpdateProvider phải đổi key: %+v", p)
	}

	if _, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "t", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: p.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProvider(ctx, p.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa provider đang dùng: muốn ErrInUse, nhận %v", err)
	}
	if err := st.DeleteProject(ctx, projectID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa project đang dùng: muốn ErrInUse, nhận %v", err)
	}
	if err := st.DeleteProject(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa project không tồn tại: muốn ErrNotFound, nhận %v", err)
	}
}

func TestSettingsAndSchedules(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, providerID := seed(t, st)

	set, err := st.GetSettings(ctx)
	if err != nil || set != DefaultSettings() {
		t.Fatalf("mặc định: %+v %v", set, err)
	}
	set.DailyTokenCap, set.AllowCommands, set.ClaudeAllTools = 123, true, false
	if err := st.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetSettings(ctx); got != set {
		t.Fatalf("GetSettings sau khi lưu: %+v", got)
	}

	next := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	sc, err := st.CreateSchedule(ctx, Schedule{Name: "sáng", Cron: "0 8 * * *", ProjectID: projectID, ProviderID: providerID, Prompt: "p", Enabled: true, NextRunAt: &next})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if !sc.Enabled || sc.NextRunAt == nil || !sc.NextRunAt.Equal(next) || sc.LastRunAt != nil || sc.ProjectName != "demo" {
		t.Fatalf("schedule: %+v", sc)
	}
	last, after := time.Now().Truncate(time.Millisecond), next.Add(24*time.Hour)
	if err := st.MarkScheduleRun(ctx, sc.ID, last, after); err != nil {
		t.Fatal(err)
	}
	// last = zero nghĩa là chỉ dời giờ chạy kế tiếp, giữ nguyên lần chạy gần nhất.
	if err := st.MarkScheduleRun(ctx, sc.ID, time.Time{}, after); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetSchedule(ctx, sc.ID)
	if got.LastRunAt == nil || !got.LastRunAt.Equal(last) || !got.NextRunAt.Equal(after) {
		t.Fatalf("sau MarkScheduleRun: %+v", got)
	}
	if err := st.DeleteSchedule(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSchedule(ctx, sc.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa lần hai: muốn ErrNotFound, nhận %v", err)
	}
}

// Database của bản trước khi lịch giao được cho cụm (migration 1 đến 4): lịch cũ còn nguyên, id của lịch đã xóa không bị
// cấp lại, và lịch mới giao được cho cụm kèm skill.
func TestScheduleUpgradeAndCrewSchedules(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		migrations[0], migrations[1], migrations[2], migrations[3],
		`INSERT INTO projects (name, repo_path, created_at) VALUES ('demo', 'C:\repo', 1)`,
		`INSERT INTO schedules (name, cron, project_id, provider_id, model, prompt, enabled, next_run_at, last_run_at, created_at)
			VALUES ('sáng', '0 8 * * *', 1, 1, 'haiku', 'tổng hợp', 1, 5000, 4000, 1), ('đã xóa', '@daily', 1, 1, '', 'p', 0, 0, 0, 1)`,
		`DELETE FROM schedules WHERE id = 2`,
		`PRAGMA user_version = 4`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open database cũ: %v", err)
	}
	defer st.Close()
	old, err := st.GetSchedule(ctx, 1)
	if err != nil {
		t.Fatalf("lịch cũ: %v", err)
	}
	if old.Name != "sáng" || old.ProviderID != 1 || old.ProviderName != "Claude Code (CLI)" || old.CrewID != 0 || old.Model != "haiku" ||
		old.Prompt != "tổng hợp" || !old.Enabled || old.Skills == nil || len(old.Skills) != 0 || old.SkillsMust ||
		old.NextRunAt == nil || old.NextRunAt.UnixMilli() != 5000 || old.LastRunAt == nil || old.LastRunAt.UnixMilli() != 4000 {
		t.Fatalf("lịch cũ sau nâng cấp sai: %+v", old)
	}

	hub, err := st.CreateProvider(ctx, Provider{Name: "hub", Kind: KindOpenAI, BaseURL: "https://x/v1", Models: []string{"m1", "m2"}})
	if err != nil {
		t.Fatal(err)
	}
	crew, err := st.SaveCrew(ctx, sampleCrew(hub.ID, "Dev-UAT"))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := st.CreateSchedule(ctx, Schedule{Name: "cụm", Cron: "@daily", ProjectID: 1, CrewID: crew.ID, Prompt: "p", Skills: []string{"viet-api", "bao-cao"}, SkillsMust: true, Enabled: true})
	if err != nil {
		t.Fatalf("lịch giao cho cụm: %v", err)
	}
	if sc.ID != 3 {
		t.Fatalf("id của lịch đã xóa không được cấp lại: lịch mới có id %d, muốn 3", sc.ID)
	}
	if sc.CrewID != crew.ID || sc.CrewName != "Dev-UAT" || sc.ProviderID != 0 || sc.ProviderName != "" ||
		len(sc.Skills) != 2 || sc.Skills[0] != "bao-cao" || sc.Skills[1] != "viet-api" || !sc.SkillsMust {
		t.Fatalf("lịch giao cho cụm: %+v", sc)
	}
	if err := st.DeleteCrew(ctx, crew.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa cụm đang được lịch dùng: muốn ErrInUse, nhận %v", err)
	}

	// Chuyển lịch sang agent đơn: cụm không còn bị giữ, skill bỏ hết.
	sc.CrewID, sc.ProviderID, sc.Model, sc.Skills, sc.SkillsMust = 0, 1, "sonnet", nil, false
	if sc, err = st.UpdateSchedule(ctx, sc); err != nil || sc.CrewID != 0 || sc.CrewName != "" || sc.ProviderID != 1 || sc.Model != "sonnet" || len(sc.Skills) != 0 || sc.SkillsMust {
		t.Fatalf("chuyển lịch sang agent: %v %+v", err, sc)
	}
	if err := st.DeleteCrew(ctx, crew.ID); err != nil {
		t.Fatalf("xóa cụm không còn lịch nào dùng: %v", err)
	}
}

// Mức đầy ngữ cảnh của phiên chat: ghi được, giữ sức chứa cũ khi lượt sau chưa biết sức chứa, và về 0 khi bỏ phiên.
func TestChatContextAndProviderLimit(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	p, err := st.CreateProvider(ctx, Provider{Name: "hub", Kind: KindOpenAI, BaseURL: "https://hub/v1", Models: []string{"m"}, ContextLimit: 32000})
	if err != nil || p.ContextLimit != 32000 {
		t.Fatalf("CreateProvider: %+v %v", p, err)
	}
	p.ContextLimit = 0
	if p, err = st.UpdateProvider(ctx, p); err != nil || p.ContextLimit != 0 {
		t.Fatalf("UpdateProvider: %+v %v", p, err)
	}
	chat, err := st.CreateChat(ctx, "", p, "m", "", nil, true, []int64{7, 3, 7}, ToolPick{7: {"xem", " doc ", "xem"}})
	if err != nil || chat.HasSession || chat.ContextTokens != 0 || !chat.WorkbenchMCP || !slices.Equal(chat.MCPIDs, []int64{3, 7}) ||
		len(chat.MCPTools) != 1 || !slices.Equal(chat.MCPTools[7], []string{"doc", "xem"}) {
		t.Fatalf("CreateChat: %+v %v", chat, err)
	}
	if err := st.SetChatWorkbench(ctx, chat.ID, false); err != nil {
		t.Fatal(err)
	}
	if chat, _ = st.GetChat(ctx, chat.ID); chat.WorkbenchMCP || !slices.Equal(chat.MCPIDs, []int64{3, 7}) {
		t.Fatalf("bỏ tick workbench: %+v", chat)
	}
	if err := st.SetChatWorkbench(ctx, chat.ID+100, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("phiên không tồn tại: %v", err)
	}
	if off, err := st.CreateChat(ctx, "", p, "m", "", nil, false, nil, nil); err != nil || off.WorkbenchMCP || off.MCPTools == nil || len(off.MCPTools) != 0 {
		t.Fatalf("tạo phiên không có tool của workbench: %+v %v", off, err)
	}
	if err := st.SetChatMCP(ctx, chat.ID, []int64{3}, ToolPick{3: {"a"}}); err != nil {
		t.Fatal(err)
	}
	if chat, _ = st.GetChat(ctx, chat.ID); !slices.Equal(chat.MCPIDs, []int64{3}) || !slices.Equal(chat.MCPTools[3], []string{"a"}) || len(chat.MCPTools) != 1 {
		t.Fatalf("đổi MCP server và tool: %+v", chat)
	}
	if err := st.SetChatMCP(ctx, chat.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if chat, _ = st.GetChat(ctx, chat.ID); chat.MCPIDs == nil || len(chat.MCPIDs) != 0 || len(chat.MCPTools) != 0 {
		t.Fatalf("bỏ hết MCP server: %+v", chat.MCPIDs)
	}
	if err := st.SetChatMCP(ctx, chat.ID+100, []int64{1}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("phiên không tồn tại: %v", err)
	}
	st.SetChatSession(ctx, chat.ID, "", `{"messages":[]}`)
	st.SetChatContext(ctx, chat.ID, 9000, 32000)
	st.SetChatContext(ctx, chat.ID, 9500, 0)
	if chat, _ = st.GetChat(ctx, chat.ID); !chat.HasSession || chat.ContextTokens != 9500 || chat.ContextLimit != 32000 {
		t.Fatalf("sau khi ghi mức đầy: %+v", chat)
	}
	st.SetChatSession(ctx, chat.ID, "", "")
	if chat, _ = st.GetChat(ctx, chat.ID); chat.HasSession || chat.ContextTokens != 0 || chat.ContextLimit != 0 {
		t.Fatalf("bỏ phiên thì mức đầy phải về 0: %+v", chat)
	}
}

// Database của bản trước khi có model fable: provider Claude Code được thêm fable vào cuối danh sách, model mặc định giữ nguyên.
// Danh sách đã có fable và provider chuẩn OpenAI không bị đụng tới; bỏ fable ở Cài đặt rồi thì mở lại nó không quay về.
func TestUpgradeAddsFableToClaudeModels(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	const old = 10 // schema ngay trước khi thêm fable
	for _, q := range migrations[:old] {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO providers (id, name, kind, models, created_at) VALUES (2, 'đã có fable', 'claude_cli', 'opus, Fable', 1)`,
		`INSERT INTO providers (id, name, kind, models, created_at) VALUES (3, 'trống', 'claude_cli', '', 1)`,
		`INSERT INTO providers (id, name, kind, base_url, models, created_at) VALUES (4, 'hub', 'openai', 'https://x/v1', 'm1', 1)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, old),
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64][]string{1: {"sonnet", "haiku", "opus", "fable"}, 2: {"opus", "Fable"}, 3: {"fable"}, 4: {"m1"}} {
		if p, err := st.GetProvider(ctx, id); err != nil || !slices.Equal(p.Models, want) {
			t.Errorf("provider %d: model %q, muốn %q (%v)", id, p.Models, want, err)
		}
	}
	claude, _ := st.GetProvider(ctx, 1)
	claude.Models = []string{"haiku", "claude-opus-5-6"}
	if _, err := st.UpdateProvider(ctx, claude); err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	st.Close()

	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if p, err := st.GetProvider(ctx, 1); err != nil || !slices.Equal(p.Models, []string{"haiku", "claude-opus-5-6"}) {
		t.Errorf("sau khi sửa và mở lại: %q (%v)", p.Models, err)
	}
}

// Database của bản trước khi có nối tiếp phiên: task và chuỗi cũ không nối phiên nào. Task nối tiếp phiên của một task
// bị xóa thì quay về phiên mới chứ không hỏng.
func TestUpgradeAddsContinueFrom(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	old := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "ADD COLUMN continue_from") })
	for _, q := range append(slices.Clone(migrations[:old]),
		`INSERT INTO projects (id, name, repo_path, created_at) VALUES (1, 'demo', 'x', 1)`,
		`INSERT INTO tasks (id, title, assignee, project_id, provider_id, model, created_at, updated_at) VALUES (1, 'việc cũ', 'agent', 1, 1, 'haiku', 1, 1)`,
		`INSERT INTO task_chains (id, name, steps, created_at, updated_at) VALUES (1, 'chuỗi cũ', '[]', 1, 1)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, old)) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first, err := st.GetTask(ctx, 1)
	chain, cerr := st.GetTaskChain(ctx, 1)
	if err != nil || cerr != nil || first.ContinueFrom != nil || chain.ShareSession {
		t.Fatalf("sau khi nâng cấp: task %v (%v), chuỗi %v (%v)", first.ContinueFrom, err, chain.ShareSession, cerr)
	}
	next, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "việc mới", Assignee: AssigneeAgent, ProjectID: 1, ProviderID: 1}, DependsOn: []int64{1}, ContinueFrom: 1})
	if err != nil || next.ContinueFrom == nil || *next.ContinueFrom != 1 {
		t.Fatalf("task nối tiếp phiên: %v (%v)", next.ContinueFrom, err)
	}
	// Tóm gọn trước khi làm: mặc định tắt, bật được khi đang nối phiên, và mất theo khi bỏ nối.
	if next.ContinueCompact {
		t.Fatal("task nối tiếp phiên mặc định không tóm gọn")
	}
	if err := st.SetTaskContinueCompact(ctx, next.ID, true); err != nil {
		t.Fatal(err)
	}
	if next, _ = st.GetTask(ctx, next.ID); !next.ContinueCompact {
		t.Fatal("bật tóm gọn trước khi làm không được ghi lại")
	}
	if err := st.SetTaskContinue(ctx, next.ID, 0); err != nil {
		t.Fatal(err)
	}
	if next, _ = st.GetTask(ctx, next.ID); next.ContinueFrom != nil || next.ContinueCompact {
		t.Fatalf("bỏ nối: %v, tóm gọn %t", next.ContinueFrom, next.ContinueCompact)
	}
	st.SetTaskContinueCompact(ctx, next.ID, true)
	if next, _ = st.GetTask(ctx, next.ID); next.ContinueCompact {
		t.Fatal("task không nối phiên thì không bật tóm gọn được")
	}
	both, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "việc gọn", Assignee: AssigneeAgent, ProjectID: 1, ProviderID: 1}, DependsOn: []int64{1}, ContinueFrom: 1, ContinueCompact: true})
	if err != nil || !both.ContinueCompact {
		t.Fatalf("tạo task nối phiên có tóm gọn: %+v (%v)", both.ContinueCompact, err)
	}
	if lone, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "việc lẻ"}, ContinueCompact: true}); err != nil || lone.ContinueCompact {
		t.Fatalf("task phiên mới không có tóm gọn: %+v (%v)", lone.ContinueCompact, err)
	}
	st.SetTaskContinue(ctx, next.ID, 1)
	if err := st.DeleteTask(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if next, err = st.GetTask(ctx, next.ID); err != nil || next.ContinueFrom != nil {
		t.Fatalf("task trước bị xóa thì quay về phiên mới: %v (%v)", next.ContinueFrom, err)
	}
	chain.ShareSession = true
	if chain, err = st.UpdateTaskChain(ctx, chain); err != nil || !chain.ShareSession {
		t.Fatalf("lưu chuỗi nối tiếp phiên: %v (%v)", chain.ShareSession, err)
	}
	// Tóm gọn giữa các bước: mặc định tắt, lưu được khi chuỗi nối tiếp phiên, và mất theo khi chuỗi thôi nối.
	if chain.CompactSession {
		t.Fatal("chuỗi nối tiếp phiên mặc định không tóm gọn")
	}
	chain.CompactSession = true
	if chain, err = st.UpdateTaskChain(ctx, chain); err != nil || !chain.CompactSession {
		t.Fatalf("lưu chuỗi có tóm gọn: %v (%v)", chain.CompactSession, err)
	}
	chain.ShareSession = false
	if chain, err = st.UpdateTaskChain(ctx, chain); err != nil || chain.CompactSession {
		t.Fatalf("chuỗi thôi nối tiếp phiên thì thôi tóm gọn: %v (%v)", chain.CompactSession, err)
	}
	lone, err := st.CreateTaskChain(ctx, TaskChain{Name: "chuỗi lẻ", Steps: []int64{}, CompactSession: true})
	if err != nil || lone.CompactSession {
		t.Fatalf("chuỗi không nối tiếp phiên thì không có tóm gọn: %v (%v)", lone.CompactSession, err)
	}
}

// Database của bản trước khi có effort: provider Claude Code có sẵn năm mức với high đứng đầu, provider chuẩn OpenAI
// không có mức nào. Xóa trống danh sách ở Cài đặt rồi thì mở lại nó không tự quay về.
func TestUpgradeGivesClaudeProviderEfforts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	// Schema ngay trước khi thêm effort.
	old := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "ADD COLUMN efforts") })
	for _, q := range append(slices.Clone(migrations[:old]),
		`INSERT INTO providers (id, name, kind, base_url, models, created_at) VALUES (2, 'hub', 'openai', 'https://x/v1', 'm1', 1)`,
		`INSERT INTO projects (id, name, repo_path, created_at) VALUES (1, 'demo', 'x', 1)`,
		`INSERT INTO tasks (id, title, assignee, project_id, provider_id, model, created_at, updated_at) VALUES (1, 'việc cũ', 'agent', 1, 1, 'haiku', 1, 1)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, old)) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := st.GetProvider(ctx, 1)
	hub, _ := st.GetProvider(ctx, 2)
	if !slices.Equal(claude.Efforts, []string{"high", "low", "medium", "xhigh", "max"}) || len(hub.Efforts) != 0 {
		t.Fatalf("mức effort sau khi nâng cấp: Claude Code %q, chuẩn OpenAI %q", claude.Efforts, hub.Efforts)
	}
	// Task cũ chưa chọn mức: chạy bằng mức đứng đầu. Provider chuẩn OpenAI không bao giờ có mức.
	if task, err := st.GetTask(ctx, 1); err != nil || task.Effort != "" || claude.EffortFor(task.Effort) != "high" {
		t.Fatalf("task cũ: %+v (%v)", task, err)
	}
	if claude.EffortFor("max") != "max" || hub.EffortFor("max") != "" {
		t.Fatalf("EffortFor: %q %q", claude.EffortFor("max"), hub.EffortFor("max"))
	}
	claude.Efforts = []string{}
	if _, err := st.UpdateProvider(ctx, claude); err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	st.Close()

	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if p, err := st.GetProvider(ctx, 1); err != nil || len(p.Efforts) != 0 || p.EffortFor("max") != "" {
		t.Errorf("xóa trống danh sách rồi mở lại: %q (%v)", p.Efforts, err)
	}
}

// Hình đính kèm của lời trao đổi: tên hình lưu cùng bình luận. Bình luận có từ bản trước và bình luận không hình trả về
// danh sách rỗng chứ không phải null, để giao diện không phải kiểm.
func TestCommentImages(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	old := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "comments ADD COLUMN files") })
	for _, q := range append(slices.Clone(migrations[:old]),
		`INSERT INTO projects (id, name, repo_path, created_at) VALUES (1, 'demo', 'x', 1)`,
		`INSERT INTO tasks (id, title, assignee, project_id, provider_id, model, created_at, updated_at) VALUES (1, 'việc cũ', 'agent', 1, 1, 'haiku', 1, 1)`,
		`INSERT INTO comments (task_id, author, body, created_at) VALUES (1, 'user', 'lời cũ', 1)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, old)) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	plain, err := st.AddComment(ctx, 1, AuthorUser, "chỉ chữ", nil)
	if err != nil || plain.Files == nil || len(plain.Files) != 0 {
		t.Fatalf("bình luận không hình: %+v (%v)", plain, err)
	}
	names := []string{"màn hình.png", "lỗi (2).jpg"}
	with, err := st.AddCommentFiles(ctx, 1, AuthorUser, "", nil, names)
	if err != nil || !slices.Equal(with.Files, names) {
		t.Fatalf("bình luận chỉ có hình: %+v (%v)", with, err)
	}
	list, err := st.ListComments(ctx, 1, 0, "")
	if err != nil || len(list) != 3 {
		t.Fatalf("ListComments: %+v (%v)", list, err)
	}
	for _, c := range list[:2] {
		if c.Files == nil || len(c.Files) != 0 {
			t.Errorf("bình luận %q phải có danh sách hình rỗng: %#v", c.Body, c.Files)
		}
	}
	if list[2].Body != "" || !slices.Equal(list[2].Files, names) {
		t.Errorf("bình luận có hình đọc lại: %+v", list[2])
	}
}
