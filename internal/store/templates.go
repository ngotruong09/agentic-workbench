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
	Effort     string    `json:"effort"` // mức effort của Claude Code; rỗng = mức mặc định của provider
	AutoAccept bool      `json:"autoAccept"`
	PlanFirst  bool      `json:"planFirst"`
	MCPIDs     []int64   `json:"mcpIds"`
	MCPTools   ToolPick  `json:"mcpTools"`
	Skills     []string  `json:"skills"`
	SkillsMust bool      `json:"skillsRequired"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Fields trả về các trường của task sẽ được tạo từ mẫu.
func (t TaskTemplate) Fields() TaskFields {
	return TaskFields{Title: t.Title, Prompt: t.Prompt, Assignee: t.Assignee, Priority: t.Priority,
		ProjectID: t.ProjectID, ProviderID: t.ProviderID, CrewID: t.CrewID, Model: t.Model, Effort: t.Effort,
		AutoAccept: t.AutoAccept, PlanFirst: t.PlanFirst, MCP: IDList(t.MCPIDs), MCPTools: t.MCPTools.String(),
		Skills: NameList(t.Skills), SkillsMust: t.SkillsMust}
}

const templateSelect = `SELECT id, name, title, prompt, assignee, priority, project_id, provider_id, crew_id, model, effort,
	auto_accept, plan_first, mcp_ids, mcp_tools, skills, skills_required, created_at, updated_at FROM task_templates`

func scanTemplate(row interface{ Scan(...any) error }) (TaskTemplate, error) {
	var t TaskTemplate
	var mcp, mcpTools, skills string
	var created, updated int64
	err := row.Scan(&t.ID, &t.Name, &t.Title, &t.Prompt, &t.Assignee, &t.Priority, &t.ProjectID, &t.ProviderID, &t.CrewID, &t.Model, &t.Effort,
		&t.AutoAccept, &t.PlanFirst, &mcp, &mcpTools, &skills, &t.SkillsMust, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskTemplate{}, ErrNotFound
	}
	t.MCPIDs, t.MCPTools, t.Skills = ParseIDs(mcp), ParseToolPick(mcpTools), ParseNames(skills)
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
		`INSERT INTO task_templates (name, title, prompt, assignee, priority, project_id, provider_id, crew_id, model, effort,
			auto_accept, plan_first, mcp_ids, mcp_tools, skills, skills_required, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name, f.Title, f.Prompt, f.Assignee, f.Priority, f.ProjectID, f.ProviderID, f.CrewID, f.Model, f.Effort,
		f.AutoAccept, f.PlanFirst, f.MCP, f.MCPTools, f.Skills, f.SkillsMust, now, now)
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
			crew_id = ?, model = ?, effort = ?, auto_accept = ?, plan_first = ?, mcp_ids = ?, mcp_tools = ?, skills = ?, skills_required = ?,
			updated_at = ?
		 WHERE id = ?`,
		name, f.Title, f.Prompt, f.Assignee, f.Priority, f.ProjectID, f.ProviderID, f.CrewID, f.Model, f.Effort,
		f.AutoAccept, f.PlanFirst, f.MCP, f.MCPTools, f.Skills, f.SkillsMust, nowMs(), id)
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

// TaskChoice là phần chọn lại khi dùng một mẫu task: project, người nhận và ưu tiên. Giá trị rỗng (0, "") nghĩa là
// không chọn, tức là giữ theo mẫu.
type TaskChoice struct {
	ProjectID  int64  `json:"projectId"`
	Assignee   string `json:"assignee"` // me, agent hoặc crew; rỗng là không chọn người nhận
	ProviderID int64  `json:"providerId"`
	CrewID     int64  `json:"crewId"`
	Model      string `json:"model"`
	Priority   string `json:"priority"`
}

// Empty cho biết lựa chọn không chọn gì.
func (c TaskChoice) Empty() bool { return c == TaskChoice{} }

// Tidy bỏ những phần không thuộc về người nhận đã chọn: provider và model chỉ đi với agent, cụm chỉ đi với crew.
func (c TaskChoice) Tidy() TaskChoice {
	if c.Assignee != AssigneeAgent {
		c.ProviderID, c.Model = 0, ""
	}
	if c.Assignee != AssigneeCrew {
		c.CrewID = 0
	}
	return c
}

// assign giao f cho người nhận của lựa chọn. Chọn đúng provider mẫu đang dùng mà không nói model thì giữ model của mẫu.
// Mức effort của mẫu chỉ đi theo khi vẫn là provider đó; sang người nhận khác thì dùng mức mặc định của người nhận mới.
func (c TaskChoice) assign(f *TaskFields) {
	model := c.Model
	same := c.Assignee == AssigneeAgent && f.Assignee == AssigneeAgent && f.ProviderID == c.ProviderID
	if model == "" && same {
		model = f.Model
	}
	if !same {
		f.Effort = ""
	}
	f.Assignee, f.ProviderID, f.CrewID, f.Model = c.Assignee, c.ProviderID, c.CrewID, model
}

// Over đè lựa chọn lên f: thứ nào đã chọn thì thay giá trị của mẫu, thứ không chọn thì giữ nguyên.
func (c TaskChoice) Over(f *TaskFields) {
	if c.ProjectID != 0 {
		f.ProjectID = c.ProjectID
	}
	if c.Assignee != "" {
		c.assign(f)
	}
	if c.Priority != "" {
		f.Priority = c.Priority
	}
}

// TaskChain là một chuỗi task tuần tự: dãy mẫu task nối đuôi nhau. Tạo task từ chuỗi là tạo mỗi bước một task, task
// sau chờ task trước xong.
type TaskChain struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Steps []int64 `json:"steps"` // id các mẫu task theo thứ tự chạy; một mẫu có thể lặp lại
	// AutoAccept: chạy liền mạch. Các bước trước bước cuối tự nhận kết quả khi agent chạy xong, để bước sau chạy tiếp
	// mà không chờ bạn duyệt.
	AutoAccept bool `json:"autoAccept"`
	// ShareSession: nối tiếp phiên. Task của mỗi bước chép phiên làm việc của bước gần nhất trước nó có cùng agent và
	// cùng project, nên agent bắt đầu với trí nhớ của các bước trước. Bước không có bước nào như vậy thì chạy phiên mới.
	ShareSession bool `json:"shareSession"`
	// CompactSession: bước nào nối tiếp phiên thì tóm gọn bản sao phiên của bước trước rồi mới làm. Chỉ true khi
	// ShareSession bật.
	CompactSession bool `json:"compactSession"`
	// Choice là project, người nhận và ưu tiên chọn chung cho cả chuỗi. Project và người nhận chỉ điền vào bước còn
	// trống thứ đó; ưu tiên áp cho mọi bước không chọn ưu tiên riêng.
	Choice TaskChoice `json:"choice"`
	// StepChoices là phần chọn riêng của từng bước, cùng thứ tự và cùng độ dài với Steps. Chọn riêng thì đè lên mẫu.
	StepChoices []TaskChoice `json:"stepChoices"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// StepFields trả về các trường của task sẽ tạo ở bước i từ mẫu t, khi cả chuỗi dùng lựa chọn chung wide (thường là
// c.Choice, hoặc thứ bạn chọn lại lúc tạo task). Thứ tự ưu tiên: chọn riêng của bước, rồi mẫu, rồi lựa chọn chung.
func (c TaskChain) StepFields(i int, t TaskTemplate, wide TaskChoice) TaskFields {
	f := t.Fields()
	var own TaskChoice
	if i < len(c.StepChoices) {
		own = c.StepChoices[i]
	}
	own.Over(&f)
	if f.ProjectID == 0 {
		f.ProjectID = wide.ProjectID
	}
	if f.Assignee == AssigneeNone && wide.Assignee != "" {
		wide.assign(&f)
	}
	// Mẫu nào cũng có sẵn ưu tiên, nên ưu tiên chung áp cho mọi bước, trừ bước đã chọn riêng.
	if own.Priority == "" && wide.Priority != "" {
		f.Priority = wide.Priority
	}
	return f
}

const chainSelect = `SELECT id, name, steps, auto_accept, share_session, compact_session, choice, step_choices, created_at, updated_at FROM task_chains`

func scanChain(row interface{ Scan(...any) error }) (TaskChain, error) {
	var c TaskChain
	var steps, choice, stepChoices string
	var created, updated int64
	err := row.Scan(&c.ID, &c.Name, &steps, &c.AutoAccept, &c.ShareSession, &c.CompactSession, &choice, &stepChoices, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskChain{}, ErrNotFound
	}
	c.CompactSession = c.CompactSession && c.ShareSession
	if json.Unmarshal([]byte(steps), &c.Steps) != nil || c.Steps == nil {
		c.Steps = []int64{}
	}
	if json.Unmarshal([]byte(choice), &c.Choice) != nil {
		c.Choice = TaskChoice{}
	}
	if json.Unmarshal([]byte(stepChoices), &c.StepChoices) != nil {
		c.StepChoices = nil
	}
	c.StepChoices = fitChoices(c.StepChoices, len(c.Steps))
	c.CreatedAt, c.UpdatedAt = fromMs(created), fromMs(updated)
	return c, err
}

// fitChoices trả về đúng n lựa chọn: thiếu thì thêm lựa chọn rỗng, thừa thì bỏ.
func fitChoices(list []TaskChoice, n int) []TaskChoice {
	out := make([]TaskChoice, n)
	copy(out, list)
	return out
}

func chainSteps(steps []int64) string {
	if steps == nil {
		steps = []int64{}
	}
	b, _ := json.Marshal(steps)
	return string(b)
}

func chainChoices(c TaskChain) (choice, steps string) {
	a, _ := json.Marshal(c.Choice)
	b, _ := json.Marshal(fitChoices(c.StepChoices, len(c.Steps)))
	return string(a), string(b)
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
	choice, stepChoices := chainChoices(c)
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO task_chains (name, steps, auto_accept, share_session, compact_session, choice, step_choices, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Name, chainSteps(c.Steps), c.AutoAccept, c.ShareSession, c.CompactSession && c.ShareSession, choice, stepChoices, now, now)
	if err != nil {
		return TaskChain{}, duplicate(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return TaskChain{}, err
	}
	return s.GetTaskChain(ctx, id)
}

// UpdateTaskChain ghi lại tên, các bước, các lựa chọn và cách chạy của chuỗi.
func (s *Store) UpdateTaskChain(ctx context.Context, c TaskChain) (TaskChain, error) {
	choice, stepChoices := chainChoices(c)
	res, err := s.db.ExecContext(ctx,
		`UPDATE task_chains SET name = ?, steps = ?, auto_accept = ?, share_session = ?, compact_session = ?, choice = ?, step_choices = ?, updated_at = ? WHERE id = ?`,
		c.Name, chainSteps(c.Steps), c.AutoAccept, c.ShareSession, c.CompactSession && c.ShareSession, choice, stepChoices, nowMs(), c.ID)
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
