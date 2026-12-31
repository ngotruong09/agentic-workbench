package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"workbench/internal/applog"
)

// ---------- Bình luận ----------

const (
	AuthorUser  = "user"
	AuthorAgent = "agent"
	// AuthorSystem: lời do workbench ghi vào cuộc trao đổi, ví dụ bản tóm tắt gửi cho agent khi phiên cũ không còn.
	AuthorSystem = "system"

	// StopNote là lời workbench ghi vào cuộc trao đổi ở chỗ bạn dừng agent giữa chừng. Giao diện nhận ra lời này để
	// hiện thành một dòng đánh dấu (web/src/pages/TaskDetail.tsx, STOP_NOTE): đổi câu ở đây thì đổi cả ở đó.
	StopNote = "Bạn đã dừng agent ở đây."
)

type Comment struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"taskId"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	RunID     *int64    `json:"runId"`
	Files     []string  `json:"files"` // tên các hình đính kèm (chỉ lời của bạn); lời chỉ có hình thì Body rỗng
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) AddComment(ctx context.Context, taskID int64, author, body string, runID *int64) (Comment, error) {
	return s.AddCommentFiles(ctx, taskID, author, body, runID, nil)
}

// AddCommentFiles ghi một bình luận kèm tên các hình đã lưu trong thư mục dữ liệu của task.
func (s *Store) AddCommentFiles(ctx context.Context, taskID int64, author, body string, runID *int64, files []string) (Comment, error) {
	now := nowMs()
	var list string
	if len(files) > 0 {
		raw, err := json.Marshal(files)
		if err != nil {
			return Comment{}, err
		}
		list = string(raw)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO comments (task_id, author, body, run_id, files, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		taskID, author, body, runID, list, now)
	if err != nil {
		return Comment{}, err
	}
	id, _ := res.LastInsertId()
	if files == nil {
		files = []string{}
	}
	return Comment{ID: id, TaskID: taskID, Author: author, Body: body, RunID: runID, Files: files, CreatedAt: fromMs(now)}, nil
}

// ListComments trả về bình luận của task có id lớn hơn afterID; author rỗng nghĩa là mọi tác giả.
func (s *Store) ListComments(ctx context.Context, taskID, afterID int64, author string) ([]Comment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, task_id, author, body, run_id, files, created_at FROM comments
		 WHERE task_id = ? AND id > ? AND (? = '' OR author = ?) ORDER BY id`, taskID, afterID, author, author)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Comment{}
	for rows.Next() {
		var c Comment
		var runID sql.NullInt64
		var created int64
		var files string
		if err := rows.Scan(&c.ID, &c.TaskID, &c.Author, &c.Body, &runID, &files, &created); err != nil {
			return nil, err
		}
		c.RunID, c.CreatedAt = optID(runID), fromMs(created)
		c.Files = []string{}
		if files != "" {
			json.Unmarshal([]byte(files), &c.Files) // danh sách hỏng thì coi như không có hình
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LastAgentComment trả về bình luận gần nhất của agent trong task (rỗng nếu chưa có).
func (s *Store) LastAgentComment(ctx context.Context, taskID int64) (string, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM comments WHERE task_id = ? AND author = ? ORDER BY id DESC LIMIT 1`, taskID, AuthorAgent).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// ---------- Lần chạy ----------

type Run struct {
	ID            int64      `json:"id"`
	TaskID        int64      `json:"taskId"`
	ProviderName  string     `json:"providerName"`
	Model         string     `json:"model"`
	Cause         string     `json:"cause"`
	Status        string     `json:"status"`
	Error         string     `json:"error"`
	InputTokens   int64      `json:"inputTokens"`  // token vào không tính phần đọc từ cache
	CachedTokens  int64      `json:"cachedTokens"` // token vào đọc từ cache
	OutputTokens  int64      `json:"outputTokens"`
	Cost          float64    `json:"cost"`
	Turns         int        `json:"turns"`
	UptoCommentID int64      `json:"-"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
}

const runSelect = `SELECT id, task_id, provider_name, model, cause, status, error, input_tokens, cached_tokens, output_tokens,
	cost, turns, upto_comment_id, started_at, finished_at FROM runs`

func scanRun(row scanner) (Run, error) {
	var r Run
	var started, finished int64
	err := row.Scan(&r.ID, &r.TaskID, &r.ProviderName, &r.Model, &r.Cause, &r.Status, &r.Error, &r.InputTokens,
		&r.CachedTokens, &r.OutputTokens, &r.Cost, &r.Turns, &r.UptoCommentID, &started, &finished)
	if err != nil {
		return Run{}, err
	}
	r.StartedAt, r.FinishedAt = fromMs(started), optTime(finished)
	return r, nil
}

// StartRun tạo một lần chạy và chuyển task sang trạng thái đang chạy trong cùng một transaction.
func (s *Store) StartRun(ctx context.Context, taskID int64, providerName, model, cause string, uptoCommentID int64) (Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	now := nowMs()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO runs (task_id, provider_name, model, cause, status, upto_comment_id, started_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		taskID, providerName, model, cause, RunRunning, uptoCommentID, now)
	if err != nil {
		return Run{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, error = '', updated_at = ? WHERE id = ?`, StatusRunning, now, taskID); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	return s.GetRun(ctx, id)
}

// RunCauseCompact là lý do của một lần chạy chỉ tóm gọn phiên làm việc của task: agent không làm thêm việc gì, và task
// trở về trạng thái cũ khi lần chạy đó kết thúc. Giao diện nhận ra các lần chạy này qua lý do (web/src/pages/TaskDetail.tsx).
const RunCauseCompact = "compact"

// StartSideRun tạo một lần chạy phụ (hiện chỉ có lượt tóm gọn phiên) cho task đang ở trạng thái from, và chuyển task
// sang đang chạy trong cùng một transaction. Task không còn ở trạng thái from (vừa được cho chạy, vừa bị đóng) thì
// không tạo gì và ok là false.
func (s *Store) StartSideRun(ctx context.Context, taskID int64, from, providerName, model, cause string, uptoCommentID int64) (run Run, ok bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, false, err
	}
	defer tx.Rollback()
	now := nowMs()
	moved, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, error = '', updated_at = ? WHERE id = ? AND status = ?`, StatusRunning, now, taskID, from)
	if err != nil {
		return Run{}, false, err
	}
	if n, _ := moved.RowsAffected(); n == 0 {
		return Run{}, false, nil
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO runs (task_id, provider_name, model, cause, status, upto_comment_id, started_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		taskID, providerName, model, cause, RunRunning, uptoCommentID, now)
	if err != nil {
		return Run{}, false, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Run{}, false, err
	}
	run, err = s.GetRun(ctx, id)
	return run, err == nil, err
}

func (s *Store) GetRun(ctx context.Context, id int64) (Run, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, runSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	return r, err
}

func (s *Store) ListRuns(ctx context.Context, taskID int64) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelect+` WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LastRunCommentID trả về id bình luận lớn nhất mà lần chạy gần nhất của task đã đọc (0 nếu chưa chạy lần nào).
func (s *Store) LastRunCommentID(ctx context.Context, taskID int64) (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(upto_comment_id) FROM runs WHERE task_id = ?`, taskID).Scan(&id)
	return id.Int64, err
}

func (s *Store) UpdateRunUsage(ctx context.Context, id, input, cached, output int64, cost float64, turns int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE runs SET input_tokens = ?, cached_tokens = ?, output_tokens = ?, cost = ?, turns = ? WHERE id = ?`,
		input, cached, output, cost, turns, id)
	return err
}

func (s *Store) FinishRun(ctx context.Context, id int64, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, error = ?, finished_at = ? WHERE id = ?`, status, errMsg, nowMs(), id)
	return err
}

// FailInterrupted đánh dấu lỗi cho các lần chạy và task còn ở trạng thái đang chạy từ lần mở workbench trước.
func (s *Store) FailInterrupted(ctx context.Context, msg string) (int64, error) {
	now := nowMs()
	if _, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, error = ?, finished_at = ? WHERE status = ?`, RunFailed, msg, now, RunRunning); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ?, error = ?, updated_at = ? WHERE status = ?`, StatusFailed, msg, now, StatusRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type RunEvent struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) AddRunEvent(ctx context.Context, runID int64, kind, content string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_events (run_id, kind, content, created_at) VALUES (?, ?, ?, ?)`, runID, kind, content, nowMs())
	return err
}

func (s *Store) ListRunEvents(ctx context.Context, runID, afterID int64, limit int) ([]RunEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, content, created_at FROM run_events WHERE run_id = ? AND id > ? ORDER BY id LIMIT ?`, runID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunEvent{}
	for rows.Next() {
		var e RunEvent
		var created int64
		if err := rows.Scan(&e.ID, &e.Kind, &e.Content, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = fromMs(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- Mức sử dụng ----------

// TokensSince trả về tổng token mới (vào + ra) của các lần chạy và các lượt chat bắt đầu từ thời điểm since.
func (s *Store) TokensSince(ctx context.Context, since time.Time) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT (SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM runs WHERE started_at >= ?1)
		      + (SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM chat_turns WHERE started_at >= ?1)
		      + (SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM rewrites WHERE started_at >= ?1)`, since.UnixMilli()).Scan(&n)
	return n, err
}

// AddRewrite ghi mức dùng của một lần viết lại nội dung (nút "Viết lại" ở các ô nhập). Nội dung không được lưu, chỉ
// lưu con số, để việc này cũng tính vào trần ngày và hiện ở trang Mức dùng.
func (s *Store) AddRewrite(ctx context.Context, providerName, model string, input, cached, output int64, cost float64, started time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO rewrites (provider_name, model, input_tokens, cached_tokens, output_tokens, cost, started_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		providerName, model, input, cached, output, cost, started.UnixMilli())
	return err
}

// TaskTokens trả về tổng token mới (vào + ra) của mọi lần chạy thuộc task.
func (s *Store) TaskTokens(ctx context.Context, taskID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM runs WHERE task_id = ?`, taskID).Scan(&n)
	return n, err
}

// RewriteUsageTitle là tên dòng gom mọi lần viết lại nội dung ở trang Mức dùng.
const RewriteUsageTitle = "Viết lại nội dung"

// UsageRow là mức dùng của một lần chạy của task (TaskID khác 0), một lượt trả lời trong phiên chat (ChatID khác 0),
// hoặc một lần viết lại nội dung (cả hai đều bằng 0).
type UsageRow struct {
	StartedAt    time.Time
	TaskID       int64
	ChatID       int64
	TaskTitle    string // tiêu đề task, hoặc tên phiên chat
	ProviderName string
	Model        string
	InputTokens  int64
	CachedTokens int64
	OutputTokens int64
	Cost         float64
}

func (s *Store) UsageRows(ctx context.Context, since time.Time) ([]UsageRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.started_at, r.task_id, 0, t.title, r.provider_name, r.model, r.input_tokens, r.cached_tokens, r.output_tokens, r.cost
		 FROM runs r JOIN tasks t ON t.id = r.task_id WHERE r.started_at >= ?1
		 UNION ALL
		 SELECT u.started_at, 0, u.chat_id, c.title, u.provider_name, u.model, u.input_tokens, u.cached_tokens, u.output_tokens, u.cost
		 FROM chat_turns u JOIN chats c ON c.id = u.chat_id WHERE u.started_at >= ?1
		 UNION ALL
		 SELECT w.started_at, 0, 0, ?2, w.provider_name, w.model, w.input_tokens, w.cached_tokens, w.output_tokens, w.cost
		 FROM rewrites w WHERE w.started_at >= ?1
		 ORDER BY 1`, since.UnixMilli(), RewriteUsageTitle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageRow
	for rows.Next() {
		var u UsageRow
		var started int64
		if err := rows.Scan(&started, &u.TaskID, &u.ChatID, &u.TaskTitle, &u.ProviderName, &u.Model, &u.InputTokens, &u.CachedTokens, &u.OutputTokens, &u.Cost); err != nil {
			return nil, err
		}
		u.StartedAt = fromMs(started)
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---------- Nhật ký hoạt động ----------

type Activity struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	TaskID    *int64    `json:"taskId"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) AddActivity(ctx context.Context, kind string, taskID *int64, message string) error {
	// Mọi dòng nhật ký cũng đi vào file log, để một chỗ đọc được cả việc người dùng thấy lẫn chi tiết bên trong.
	level, task := applog.Info, ""
	switch {
	case strings.HasSuffix(kind, ".failed") || kind == "run.interrupted":
		level = applog.Error
	case kind == "run.stalled" || kind == "run.looping" || strings.HasPrefix(kind, "cap."):
		level = applog.Warn
	}
	if taskID != nil {
		task = fmt.Sprintf(" task #%d", *taskID)
	}
	applog.Logf(level, "nhật ký", "%s%s: %s", kind, task, message)
	_, err := s.db.ExecContext(ctx, `INSERT INTO activity (kind, task_id, message, created_at) VALUES (?, ?, ?, ?)`, kind, taskID, message, nowMs())
	return err
}

// ListActivity trả về limit dòng nhật ký mới nhất, mới nhất trước.
func (s *Store) ListActivity(ctx context.Context, limit int) ([]Activity, error) {
	return s.ActivityPage(ctx, limit, 0)
}

// CountActivity đếm số dòng nhật ký đang có.
func (s *Store) CountActivity(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity`).Scan(&n)
	return n, err
}

// ActivityPage trả về limit dòng nhật ký sau khi bỏ qua offset dòng mới nhất, mới nhất trước.
func (s *Store) ActivityPage(ctx context.Context, limit, offset int) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, task_id, message, created_at FROM activity ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		var taskID sql.NullInt64
		var created int64
		if err := rows.Scan(&a.ID, &a.Kind, &taskID, &a.Message, &created); err != nil {
			return nil, err
		}
		a.TaskID, a.CreatedAt = optID(taskID), fromMs(created)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------- Lịch chạy định kỳ ----------

// Schedule là một lịch định kỳ. Task do lịch tạo giao cho một cụm agent (CrewID khác 0, khi đó ProviderID và Model để
// trống vì cụm có provider riêng), hoặc cho một agent đơn chạy bằng ProviderID và Model.
type Schedule struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Cron         string     `json:"cron"`
	ProjectID    int64      `json:"projectId"`
	ProjectName  string     `json:"projectName"`
	ProviderID   int64      `json:"providerId"`
	ProviderName string     `json:"providerName"`
	CrewID       int64      `json:"crewId"`
	CrewName     string     `json:"crewName"`
	Model        string     `json:"model"`
	Prompt       string     `json:"prompt"`
	Skills       []string   `json:"skills"`         // tên các skill mà task của lịch được dùng
	SkillsMust   bool       `json:"skillsRequired"` // bắt buộc dùng các skill đã chọn
	Enabled      bool       `json:"enabled"`
	NextRunAt    *time.Time `json:"nextRunAt"`
	LastRunAt    *time.Time `json:"lastRunAt"`
	CreatedAt    time.Time  `json:"createdAt"`
}

const scheduleSelect = `SELECT s.id, s.name, s.cron, s.project_id, COALESCE(p.name, ''), COALESCE(s.provider_id, 0), COALESCE(pr.name, ''),
	COALESCE(s.crew_id, 0), COALESCE(c.name, ''), s.model, s.prompt, s.skills, s.skills_required,
	s.enabled, s.next_run_at, s.last_run_at, s.created_at
	FROM schedules s LEFT JOIN projects p ON p.id = s.project_id LEFT JOIN providers pr ON pr.id = s.provider_id
	LEFT JOIN crews c ON c.id = s.crew_id`

func scanSchedule(row scanner) (Schedule, error) {
	var sc Schedule
	var skills string
	var next, last, created int64
	err := row.Scan(&sc.ID, &sc.Name, &sc.Cron, &sc.ProjectID, &sc.ProjectName, &sc.ProviderID, &sc.ProviderName,
		&sc.CrewID, &sc.CrewName, &sc.Model, &sc.Prompt, &skills, &sc.SkillsMust,
		&sc.Enabled, &next, &last, &created)
	if err != nil {
		return Schedule{}, err
	}
	sc.Skills = ParseNames(skills)
	sc.NextRunAt, sc.LastRunAt, sc.CreatedAt = optTime(next), optTime(last), fromMs(created)
	return sc, nil
}

func (s *Store) ListSchedules(ctx context.Context) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, scheduleSelect+` ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *Store) GetSchedule(ctx context.Context, id int64) (Schedule, error) {
	sc, err := scanSchedule(s.db.QueryRowContext(ctx, scheduleSelect+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	return sc, err
}

func msOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.UnixMilli()
}

func (s *Store) CreateSchedule(ctx context.Context, sc Schedule) (Schedule, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO schedules (name, cron, project_id, provider_id, crew_id, model, prompt, skills, skills_required, enabled, next_run_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sc.Name, sc.Cron, sc.ProjectID, nullID(sc.ProviderID), nullID(sc.CrewID), sc.Model, sc.Prompt, NameList(sc.Skills), sc.SkillsMust,
		sc.Enabled, msOrZero(sc.NextRunAt), nowMs())
	if err != nil {
		return Schedule{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetSchedule(ctx, id)
}

func (s *Store) UpdateSchedule(ctx context.Context, sc Schedule) (Schedule, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE schedules SET name = ?, cron = ?, project_id = ?, provider_id = ?, crew_id = ?, model = ?, prompt = ?,
		 skills = ?, skills_required = ?, enabled = ?, next_run_at = ? WHERE id = ?`,
		sc.Name, sc.Cron, sc.ProjectID, nullID(sc.ProviderID), nullID(sc.CrewID), sc.Model, sc.Prompt,
		NameList(sc.Skills), sc.SkillsMust, sc.Enabled, msOrZero(sc.NextRunAt), sc.ID)
	if err != nil {
		return Schedule{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Schedule{}, ErrNotFound
	}
	return s.GetSchedule(ctx, sc.ID)
}

// MarkScheduleRun ghi thời điểm vừa chạy (zero = giữ nguyên) và thời điểm chạy kế tiếp.
func (s *Store) MarkScheduleRun(ctx context.Context, id int64, last, next time.Time) error {
	lastMs := int64(0)
	if !last.IsZero() {
		lastMs = last.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE schedules SET last_run_at = CASE WHEN ? = 0 THEN last_run_at ELSE ? END, next_run_at = ? WHERE id = ?`,
		lastMs, lastMs, next.UnixMilli(), id)
	return err
}

// ScheduleBusy cho biết lịch còn task đang chờ hoặc đang chạy từ lần kích hoạt trước hay không.
func (s *Store) ScheduleBusy(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE schedule_id = ? AND status IN (?, ?)`, id, StatusQueued, StatusRunning).Scan(&n)
	return n > 0, err
}

func (s *Store) DeleteSchedule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Cài đặt ----------

type Settings struct {
	DailyTokenCap  int64 `json:"dailyTokenCap"`  // trần token mới mỗi ngày, 0 = không giới hạn
	TaskTokenCap   int64 `json:"taskTokenCap"`   // trần token mới cho một task, 0 = không giới hạn
	MaxConcurrency int   `json:"maxConcurrency"` // số agent chạy cùng lúc
	MaxTurns       int   `json:"maxTurns"`       // số lượt tối đa của một lần chạy
	AllowCommands  bool  `json:"allowCommands"`  // provider chuẩn OpenAI: cho agent chạy lệnh shell tùy ý
	ClaudeAllTools bool  `json:"claudeAllTools"` // Claude Code: cấp sẵn mọi tool (shell, web, agent con...)
	ClaudeChrome   bool  `json:"claudeChrome"`   // Claude Code: điều khiển Chrome của người dùng qua extension Claude in Chrome
	// Claude Code: tool cấp thêm (--allowedTools) và tool cấm (--disallowedTools), cách nhau bằng dấu phẩy,
	// ví dụ "Bash(git *)" hoặc "WebSearch".
	ClaudeExtraTools  string `json:"claudeExtraTools"`
	ClaudeDeniedTools string `json:"claudeDeniedTools"`
	// Các nhóm tool của cổng MCP đang bật, cách nhau bằng dấu phẩy (xem MCPGroups). Nhóm không có trong danh sách thì
	// agent không thấy và không gọi được tool của nhóm đó, dù là agent ngoài hay agent trong trang Chat.
	MCPGroups string `json:"mcpGroups"`
	// Cảnh báo khi một lần chạy có vẻ kẹt: không có động tĩnh nào trong StallMinutes phút, hoặc agent gọi y hệt một thao
	// tác LoopRepeats lần liên tiếp. 0 = không cảnh báo loại đó. Workbench chỉ báo, không tự dừng agent.
	StallMinutes int `json:"stallMinutes"`
	LoopRepeats  int `json:"loopRepeats"`
	// Nút "Viết lại" ở các ô nhập nội dung gửi chữ đang gõ cho provider và model này để viết lại cho rõ, gọn.
	// RewriteProviderID 0 = tự chọn: provider Claude Code đầu tiên với model haiku, vì việc này nhẹ, model rẻ là đủ.
	// RewriteModel chỉ có nghĩa khi đã chọn provider.
	RewriteProviderID int64  `json:"rewriteProviderId"`
	RewriteModel      string `json:"rewriteModel"`
}

// Nhóm tool của cổng MCP. Người dùng bật tắt từng nhóm ở Cài đặt.
const (
	MCPGroupView       = "view"       // chỉ xem
	MCPGroupTask       = "task"       // tạo, sửa, cho chạy, dừng task
	MCPGroupDecide     = "decide"     // duyệt plan, nhận kết quả, bỏ task, xóa task
	MCPGroupCrew       = "crew"       // tạo, sửa cụm agent
	MCPGroupSkill      = "skill"      // tạo, sửa skill
	MCPGroupSchedule   = "schedule"   // tạo lịch định kỳ
	MCPGroupProject    = "project"    // thêm project
	MCPGroupProvider   = "provider"   // thêm provider
	MCPGroupMCP        = "mcp"        // khai báo MCP server cho agent
	MCPGroupPermission = "permission" // mở, đóng quyền của agent
)

// MCPGroups là mọi nhóm tool của cổng MCP, theo thứ tự hiển thị.
var MCPGroups = []string{
	MCPGroupView, MCPGroupTask, MCPGroupDecide, MCPGroupCrew, MCPGroupSkill, MCPGroupSchedule,
	MCPGroupProject, MCPGroupProvider, MCPGroupMCP, MCPGroupPermission,
}

// defaultMCPGroups: các nhóm bật sẵn. Bốn nhóm còn lại (duyệt và xóa task, provider, MCP server, quyền) tắt cho tới
// khi người dùng tự bật: chúng xóa dữ liệu, hoặc mở đường cho agent chạy lệnh và gọi dịch vụ ngoài.
var defaultMCPGroups = []string{MCPGroupView, MCPGroupTask, MCPGroupCrew, MCPGroupSkill, MCPGroupSchedule, MCPGroupProject}

// JoinMCPGroups ghi một danh sách nhóm thành chuỗi lưu trong cài đặt: chỉ giữ nhóm có thật, theo thứ tự cố định.
func JoinMCPGroups(groups []string) string {
	on := []string{}
	for _, g := range MCPGroups {
		for _, want := range groups {
			if strings.TrimSpace(want) == g {
				on = append(on, g)
				break
			}
		}
	}
	return strings.Join(on, ",")
}

// MCPGroupOn cho biết một nhóm tool của cổng MCP có đang bật không.
func (s Settings) MCPGroupOn(group string) bool {
	for _, g := range strings.Split(s.MCPGroups, ",") {
		if g == group {
			return true
		}
	}
	return false
}

func DefaultSettings() Settings {
	return Settings{
		DailyTokenCap: 5_000_000, TaskTokenCap: 1_000_000, MaxConcurrency: 2, MaxTurns: 50, ClaudeAllTools: true,
		MCPGroups:    JoinMCPGroups(defaultMCPGroups),
		StallMinutes: 10, LoopRepeats: 5,
	}
}

func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	set := DefaultSettings()
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'settings'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return DefaultSettings(), nil
	}
	return set, nil
}

func (s *Store) SaveSettings(ctx context.Context, set Settings) error {
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES ('settings', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw))
	return err
}
