package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// TaskTemplate là một task mẫu: phần đề bài và cách giao việc của một task hay lặp lại, để tạo task mới bằng một lần bấm.
// Mẫu không giữ thời gian (giờ bắt đầu, hạn chót) và thứ tự giữa các task, vì mỗi lần tạo mỗi khác. Project, provider,
// cụm agent và MCP server được nhớ bằng id; cái nào bị xóa sau đó thì mẫu phải được sửa lại trước khi dùng tiếp.
type TaskTemplate struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"` // tên để bạn nhận ra mẫu; task tạo ra mang Title
	Title      string    `json:"title"`
	Prompt     string    `json:"prompt"`
	Assignee   string    `json:"assignee"`
	Priority   string    `json:"priority"`
	ProjectID  int64     `json:"projectId"`  // 0 = không có
	ProviderID int64     `json:"providerId"` // 0 = không có
	CrewID     int64     `json:"crewId"`     // 0 = không có
	Model      string    `json:"model"`
	AutoAccept bool      `json:"autoAccept"`
	PlanFirst  bool      `json:"planFirst"`
	MCPIDs     []int64   `json:"mcpIds"`
	Skills     []string  `json:"skills"`
	SkillsMust bool      `json:"skillsRequired"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Fields trả về các trường của task sẽ được tạo từ mẫu.
func (t TaskTemplate) Fields() TaskFields {
	return TaskFields{Title: t.Title, Prompt: t.Prompt, Assignee: t.Assignee, Priority: t.Priority,
		ProjectID: t.ProjectID, ProviderID: t.ProviderID, CrewID: t.CrewID, Model: t.Model,
		AutoAccept: t.AutoAccept, PlanFirst: t.PlanFirst, MCP: IDList(t.MCPIDs), Skills: NameList(t.Skills), SkillsMust: t.SkillsMust}
}

const templateSelect = `SELECT id, name, title, prompt, assignee, priority, project_id, provider_id, crew_id, model,
	auto_accept, plan_first, mcp_ids, skills, skills_required, created_at, updated_at FROM task_templates`

func scanTemplate(row interface{ Scan(...any) error }) (TaskTemplate, error) {
	var t TaskTemplate
	var mcp, skills string
	var created, updated int64
	err := row.Scan(&t.ID, &t.Name, &t.Title, &t.Prompt, &t.Assignee, &t.Priority, &t.ProjectID, &t.ProviderID, &t.CrewID, &t.Model,
		&t.AutoAccept, &t.PlanFirst, &mcp, &skills, &t.SkillsMust, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskTemplate{}, ErrNotFound
	}
	t.MCPIDs, t.Skills = ParseIDs(mcp), ParseNames(skills)
	t.CreatedAt, t.UpdatedAt = fromMs(created), fromMs(updated)
	return t, err
}

// ListTaskTemplates trả về các mẫu theo tên.
func (s *Store) ListTaskTemplates(ctx context.Context) ([]TaskTemplate, error) {
	rows, err := s.db.QueryContext(ctx, templateSelect+` ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskTemplate{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTaskTemplate(ctx context.Context, id int64) (TaskTemplate, error) {
	return scanTemplate(s.db.QueryRowContext(ctx, templateSelect+` WHERE id = ?`, id))
}

// CreateTaskTemplate lưu một mẫu mới với các trường f đã được kiểm tra như một task. Tên trùng thì trả ErrDuplicate.
func (s *Store) CreateTaskTemplate(ctx context.Context, name string, f TaskFields) (TaskTemplate, error) {
	now := nowMs()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO task_templates (name, title, prompt, assignee, priority, project_id, provider_id, crew_id, model,
			auto_accept, plan_first, mcp_ids, skills, skills_required, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name, f.Title, f.Prompt, f.Assignee, f.Priority, f.ProjectID, f.ProviderID, f.CrewID, f.Model,
		f.AutoAccept, f.PlanFirst, f.MCP, f.Skills, f.SkillsMust, now, now)
	if err != nil {
		return TaskTemplate{}, duplicate(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return TaskTemplate{}, err
	}
	return s.GetTaskTemplate(ctx, id)
}

// UpdateTaskTemplate ghi lại tên và mọi trường của mẫu.
func (s *Store) UpdateTaskTemplate(ctx context.Context, id int64, name string, f TaskFields) (TaskTemplate, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE task_templates SET name = ?, title = ?, prompt = ?, assignee = ?, priority = ?, project_id = ?, provider_id = ?,
			crew_id = ?, model = ?, auto_accept = ?, plan_first = ?, mcp_ids = ?, skills = ?, skills_required = ?, updated_at = ?
		 WHERE id = ?`,
		name, f.Title, f.Prompt, f.Assignee, f.Priority, f.ProjectID, f.ProviderID, f.CrewID, f.Model,
		f.AutoAccept, f.PlanFirst, f.MCP, f.Skills, f.SkillsMust, nowMs(), id)
	if err != nil {
		return TaskTemplate{}, duplicate(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return TaskTemplate{}, ErrNotFound
	}
	return s.GetTaskTemplate(ctx, id)
}

func (s *Store) DeleteTaskTemplate(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM task_templates WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TaskChain là một chuỗi task tuần tự: dãy mẫu task nối đuôi nhau. Tạo task từ chuỗi là tạo mỗi bước một task, task
// sau chờ task trước xong.
type TaskChain struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Steps []int64 `json:"steps"` // id các mẫu task theo thứ tự chạy; một mẫu có thể lặp lại
	// AutoAccept: chạy liền mạch. Các bước trước bước cuối tự nhận kết quả khi agent chạy xong, để bước sau chạy tiếp
	// mà không chờ bạn duyệt.
	AutoAccept bool      `json:"autoAccept"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

const chainSelect = `SELECT id, name, steps, auto_accept, created_at, updated_at FROM task_chains`

func scanChain(row interface{ Scan(...any) error }) (TaskChain, error) {
	var c TaskChain
	var steps string
	var created, updated int64
	err := row.Scan(&c.ID, &c.Name, &steps, &c.AutoAccept, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskChain{}, ErrNotFound
	}
	if json.Unmarshal([]byte(steps), &c.Steps) != nil || c.Steps == nil {
		c.Steps = []int64{}
	}
	c.CreatedAt, c.UpdatedAt = fromMs(created), fromMs(updated)
	return c, err
}

func chainSteps(steps []int64) string {
	if steps == nil {
		steps = []int64{}
	}
	b, _ := json.Marshal(steps)
	return string(b)
}

// ListTaskChains trả về các chuỗi theo tên.
func (s *Store) ListTaskChains(ctx context.Context) ([]TaskChain, error) {
	rows, err := s.db.QueryContext(ctx, chainSelect+` ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskChain{}
	for rows.Next() {
		c, err := scanChain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetTaskChain(ctx context.Context, id int64) (TaskChain, error) {
	return scanChain(s.db.QueryRowContext(ctx, chainSelect+` WHERE id = ?`, id))
}

// CreateTaskChain lưu một chuỗi mới. Tên trùng thì trả ErrDuplicate.
func (s *Store) CreateTaskChain(ctx context.Context, c TaskChain) (TaskChain, error) {
	now := nowMs()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO task_chains (name, steps, auto_accept, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		c.Name, chainSteps(c.Steps), c.AutoAccept, now, now)
	if err != nil {
		return TaskChain{}, duplicate(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return TaskChain{}, err
	}
	return s.GetTaskChain(ctx, id)
}

// UpdateTaskChain ghi lại tên, các bước và lựa chọn chạy liền mạch của chuỗi.
func (s *Store) UpdateTaskChain(ctx context.Context, c TaskChain) (TaskChain, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE task_chains SET name = ?, steps = ?, auto_accept = ?, updated_at = ? WHERE id = ?`,
		c.Name, chainSteps(c.Steps), c.AutoAccept, nowMs(), c.ID)
	if err != nil {
		return TaskChain{}, duplicate(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return TaskChain{}, ErrNotFound
	}
	return s.GetTaskChain(ctx, c.ID)
}

func (s *Store) DeleteTaskChain(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM task_chains WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
