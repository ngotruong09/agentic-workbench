package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Nhóm quyền của một agent trong cụm.
const (
	CrewToolRead     = "read"     // liệt kê, đọc và tìm trong file của worktree
	CrewToolWrite    = "write"    // tạo và sửa file
	CrewToolCommands = "commands" // chạy lệnh shell; chỉ có hiệu lực khi cài đặt cho phép
)

// CrewAgent là một agent trong cụm.
type CrewAgent struct {
	Key       string `json:"key"` // mã ngắn để các bước trỏ tới, duy nhất trong cụm
	Role      string `json:"role"`
	Goal      string `json:"goal"`
	Backstory string `json:"backstory"`
	Model     string `json:"model"` // rỗng = model mặc định của cụm
	// Mức effort khi cụm chạy bằng Claude Code; rỗng = mức mặc định của cụm. Bản cũ không có trường này nên bỏ qua khi rỗng.
	Effort string   `json:"effort,omitempty"`
	Tools  []string `json:"tools"`
}

// CrewStep là một bước việc của cụm. Các bước chạy nối tiếp theo thứ tự, bước sau nhận kết quả bước trước.
type CrewStep struct {
	Agent          string `json:"agent"`       // Key của agent phụ trách
	Description    string `json:"description"` // {yeu_cau} được thay bằng nội dung task
	ExpectedOutput string `json:"expectedOutput"`
	// Fresh: bước chạy bằng một phiên Claude Code riêng, không nối vào phiên chung của cụm. Agent của bước chỉ nhận đề bài
	// và kết quả các bước trước, không thấy các agent khác đã lập luận ra sao; hợp với bước soát cần cái nhìn độc lập.
	// Chỉ có nghĩa với cụm chạy bằng Claude Code.
	Fresh bool `json:"fresh,omitempty"`
	// Rounds > 0: đây là bước chấm của cụm, với số vòng sửa tối đa. Câu trả lời của bước mở đầu bằng ĐẠT thì cụm dừng;
	// chưa đạt thì các bước đứng sau nó chạy (phần sửa) rồi bước chấm chạy lại, tối đa Rounds vòng. Một cụm có nhiều
	// nhất một bước chấm.
	Rounds int `json:"rounds,omitempty"`
}

// Crew là một cụm agent có tên riêng. Mọi agent trong cụm dùng chung một provider chuẩn OpenAI.
type Crew struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	ProviderID   int64  `json:"providerId"`
	ProviderName string `json:"providerName"`
	Model        string `json:"model"`
	Effort       string `json:"effort"` // mức effort mặc định của cụm khi chạy bằng Claude Code; rỗng = mức mặc định của provider
	// Project chung của cả cụm: task giao cho cụm tự lấy project này. 0 = cụm tạo từ bản cũ, task tự chọn project.
	ProjectID   int64       `json:"projectId"`
	ProjectName string      `json:"projectName"`
	Agents      []CrewAgent `json:"agents"`
	Steps       []CrewStep  `json:"steps"`
	Calls       []int64     `json:"calls"` // id các cụm mà cụm này được giao việc sang (qua A2A)
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

type crewDefinition struct {
	Agents []CrewAgent `json:"agents"`
	Steps  []CrewStep  `json:"steps"`
}

const crewSelect = `SELECT c.id, c.name, c.description, c.provider_id, COALESCE(pr.name, ''), c.model, c.effort, c.definition,
	COALESCE((SELECT group_concat(k.callee_id) FROM crew_calls k WHERE k.crew_id = c.id), ''),
	c.created_at, c.updated_at, COALESCE(c.project_id, 0), COALESCE(pj.name, '')
	FROM crews c LEFT JOIN providers pr ON pr.id = c.provider_id LEFT JOIN projects pj ON pj.id = c.project_id`

func scanCrew(row scanner) (Crew, error) {
	var c Crew
	var definition, calls string
	var created, updated int64
	if err := row.Scan(&c.ID, &c.Name, &c.Description, &c.ProviderID, &c.ProviderName, &c.Model, &c.Effort, &definition, &calls, &created, &updated,
		&c.ProjectID, &c.ProjectName); err != nil {
		return Crew{}, err
	}
	var def crewDefinition
	if err := json.Unmarshal([]byte(definition), &def); err != nil {
		return Crew{}, err
	}
	c.Agents, c.Steps, c.Calls = def.Agents, def.Steps, []int64{}
	if c.Agents == nil {
		c.Agents = []CrewAgent{}
	}
	if c.Steps == nil {
		c.Steps = []CrewStep{}
	}
	for i := range c.Agents {
		if c.Agents[i].Tools == nil {
			c.Agents[i].Tools = []string{}
		}
	}
	for _, part := range strings.Split(calls, ",") {
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			c.Calls = append(c.Calls, id)
		}
	}
	c.CreatedAt, c.UpdatedAt = fromMs(created), fromMs(updated)
	return c, nil
}

// Summary là mô tả ngắn của cụm cho bên gọi: mô tả do người dùng viết, nếu trống thì là chuỗi vai trò theo thứ tự các bước.
func (c Crew) Summary() string {
	if c.Description != "" {
		return c.Description
	}
	roles := map[string]string{}
	for _, a := range c.Agents {
		roles[a.Key] = a.Role
	}
	var flow []string
	for _, s := range c.Steps {
		if role := roles[s.Agent]; role != "" {
			flow = append(flow, role)
		}
	}
	return strings.Join(flow, " → ")
}

// ListCrews trả về mọi cụm theo tên.
func (s *Store) ListCrews(ctx context.Context) ([]Crew, error) {
	rows, err := s.db.QueryContext(ctx, crewSelect+` ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Crew{}
	for rows.Next() {
		c, err := scanCrew(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCrew(ctx context.Context, id int64) (Crew, error) {
	c, err := scanCrew(s.db.QueryRowContext(ctx, crewSelect+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Crew{}, ErrNotFound
	}
	return c, err
}

// CrewNameTaken cho biết đã có cụm khác (không tính exceptID) mang tên này, không phân biệt hoa thường.
func (s *Store) CrewNameTaken(ctx context.Context, name string, exceptID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM crews WHERE name = ? COLLATE NOCASE AND id <> ?`, name, exceptID).Scan(&n)
	return n > 0, err
}

// SaveCrew tạo cụm mới (c.ID bằng 0) hoặc ghi đè cụm đã có, kể cả danh sách cụm được gọi.
func (s *Store) SaveCrew(ctx context.Context, c Crew) (Crew, error) {
	definition, err := json.Marshal(crewDefinition{Agents: c.Agents, Steps: c.Steps})
	if err != nil {
		return Crew{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Crew{}, err
	}
	defer tx.Rollback()
	now := nowMs()
	id := c.ID
	if id == 0 {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO crews (name, description, provider_id, model, effort, definition, project_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.Name, c.Description, c.ProviderID, c.Model, c.Effort, string(definition), nullID(c.ProjectID), now, now)
		if err != nil {
			return Crew{}, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return Crew{}, err
		}
	} else {
		res, err := tx.ExecContext(ctx,
			`UPDATE crews SET name = ?, description = ?, provider_id = ?, model = ?, effort = ?, definition = ?, project_id = ?, updated_at = ? WHERE id = ?`,
			c.Name, c.Description, c.ProviderID, c.Model, c.Effort, string(definition), nullID(c.ProjectID), now, id)
		if err != nil {
			return Crew{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Crew{}, ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM crew_calls WHERE crew_id = ?`, id); err != nil {
			return Crew{}, err
		}
	}
	for _, callee := range c.Calls {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO crew_calls (crew_id, callee_id) VALUES (?, ?)`, id, callee); err != nil {
			return Crew{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Crew{}, err
	}
	return s.GetCrew(ctx, id)
}

// MoveCrewTasks chuyển các task của cụm mà agent chưa bắt đầu làm sang project projectID, và trả về số task đã chuyển.
// Dùng khi cụm đổi project: task chưa chạy đi theo cụm, còn task đã chạy thì ở lại project cũ vì phiên làm việc và
// thay đổi của nó nằm trong thư mục đó.
func (s *Store) MoveCrewTasks(ctx context.Context, crewID, projectID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET project_id = ?, updated_at = ? WHERE crew_id = ? AND assignee = ? AND worktree = '' AND base_sha = ''
			AND status NOT IN (?, ?, ?) AND COALESCE(project_id, 0) <> ?`,
		projectID, nowMs(), crewID, AssigneeCrew, StatusRunning, StatusDone, StatusDiscarded, projectID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteCrew xóa cụm; trả về ErrInUse nếu còn task giao cho cụm này.
func (s *Store) DeleteCrew(ctx context.Context, id int64) error {
	return s.deleteReferenced(ctx, "crews", id)
}
