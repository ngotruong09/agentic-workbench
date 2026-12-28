package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BacklogItem là một mục trong backlog: một ý tưởng hay user story bạn ghi lại để sau này cùng agent phân tích thành
// task. Nó không phải task: không có người nhận, không chạy, không có trạng thái ngoài "đã xong". Một mục có thể sinh
// ra nhiều task, và nhiều mục có thể gộp thành một task; Tasks ghi lại các task đã tạo từ mục này.
type BacklogItem struct {
	ID          int64         `json:"id"`
	Content     string        `json:"content"`
	ProjectID   *int64        `json:"projectId"` // nil: không gắn project
	ProjectName string        `json:"projectName"`
	Done        bool          `json:"done"` // bạn đã đánh dấu ý tưởng này xử lý xong
	DoneAt      *time.Time    `json:"doneAt"`
	Tasks       []BacklogTask `json:"tasks"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
}

// BacklogTask là một task đã tạo từ một mục backlog.
type BacklogTask struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// BacklogRef là một mục backlog nhìn từ phía task: đủ để nhận ra mục đó.
type BacklogRef struct {
	ID      int64  `json:"id"`
	Content string `json:"content"`
	Done    bool   `json:"done"`
}

const backlogSelect = `SELECT b.id, b.content, b.project_id, COALESCE(p.name, ''), b.done_at, b.created_at, b.updated_at,
	COALESCE((SELECT group_concat(l.task_id) FROM backlog_tasks l WHERE l.item_id = b.id), '')
	FROM backlog_items b LEFT JOIN projects p ON p.id = b.project_id`

// backlogRow là một mục vừa đọc, kèm id các task của nó (chưa có tiêu đề và trạng thái).
type backlogRow struct {
	item    BacklogItem
	taskIDs []int64
}

func scanBacklog(row scanner) (backlogRow, error) {
	var b BacklogItem
	var projectID sql.NullInt64
	var done, created, updated int64
	var tasks string
	if err := row.Scan(&b.ID, &b.Content, &projectID, &b.ProjectName, &done, &created, &updated, &tasks); err != nil {
		return backlogRow{}, err
	}
	b.ProjectID, b.Done, b.DoneAt = optID(projectID), done > 0, optTime(done)
	b.CreatedAt, b.UpdatedAt = fromMs(created), fromMs(updated)
	b.Tasks = []BacklogTask{}
	ids := ParseIDs(tasks)
	slices.Sort(ids)
	return backlogRow{item: b, taskIDs: ids}, nil
}

// fillBacklogTasks điền tiêu đề và trạng thái cho các task của từng mục.
func (s *Store) fillBacklogTasks(ctx context.Context, rows []backlogRow) ([]BacklogItem, error) {
	seen := map[int64]BacklogTask{}
	var ids []string
	for _, r := range rows {
		for _, id := range r.taskIDs {
			if _, ok := seen[id]; !ok {
				seen[id] = BacklogTask{}
				ids = append(ids, strconv.FormatInt(id, 10))
			}
		}
	}
	if len(ids) > 0 {
		// Các id là số đọc từ chính database nên ghép thẳng vào câu lệnh được.
		found, err := s.db.QueryContext(ctx, `SELECT id, title, status FROM tasks WHERE id IN (`+strings.Join(ids, ",")+`)`)
		if err != nil {
			return nil, err
		}
		defer found.Close()
		for found.Next() {
			var t BacklogTask
			if err := found.Scan(&t.ID, &t.Title, &t.Status); err != nil {
				return nil, err
			}
			seen[t.ID] = t
		}
		if err := found.Err(); err != nil {
			return nil, err
		}
	}
	out := make([]BacklogItem, 0, len(rows))
	for _, r := range rows {
		for _, id := range r.taskIDs {
			if t := seen[id]; t.ID != 0 {
				r.item.Tasks = append(r.item.Tasks, t)
			}
		}
		out = append(out, r.item)
	}
	return out, nil
}

// ListBacklog trả về các mục backlog, mục mới ghi đứng trước. withDone = false thì bỏ các mục đã đánh dấu xong.
func (s *Store) ListBacklog(ctx context.Context, withDone bool) ([]BacklogItem, error) {
	query := backlogSelect
	if !withDone {
		query += ` WHERE b.done_at = 0`
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY b.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []backlogRow
	for rows.Next() {
		r, err := scanBacklog(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return s.fillBacklogTasks(ctx, list)
}

func (s *Store) GetBacklogItem(ctx context.Context, id int64) (BacklogItem, error) {
	r, err := scanBacklog(s.db.QueryRowContext(ctx, backlogSelect+` WHERE b.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return BacklogItem{}, ErrNotFound
	}
	if err != nil {
		return BacklogItem{}, err
	}
	items, err := s.fillBacklogTasks(ctx, []backlogRow{r})
	if err != nil {
		return BacklogItem{}, err
	}
	return items[0], nil
}

// CreateBacklogItem ghi một mục mới; projectID bằng 0 là không gắn project.
func (s *Store) CreateBacklogItem(ctx context.Context, content string, projectID int64) (BacklogItem, error) {
	now := nowMs()
	res, err := s.db.ExecContext(ctx, `INSERT INTO backlog_items (content, project_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		content, nullID(projectID), now, now)
	if err != nil {
		return BacklogItem{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return BacklogItem{}, err
	}
	return s.GetBacklogItem(ctx, id)
}

// UpdateBacklogItem ghi lại nội dung, project (0 = không gắn) và việc mục đã xong hay chưa.
func (s *Store) UpdateBacklogItem(ctx context.Context, id int64, content string, projectID int64, done bool) (BacklogItem, error) {
	now := nowMs()
	// Mục đang xong mà vẫn xong thì giữ giờ đánh dấu cũ.
	res, err := s.db.ExecContext(ctx,
		`UPDATE backlog_items SET content = ?, project_id = ?, updated_at = ?,
			done_at = CASE WHEN ? = 0 THEN 0 WHEN done_at > 0 THEN done_at ELSE ? END WHERE id = ?`,
		content, nullID(projectID), now, done, now, id)
	if err != nil {
		return BacklogItem{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return BacklogItem{}, ErrNotFound
	}
	return s.GetBacklogItem(ctx, id)
}

// DeleteBacklogItem xóa mục; các task đã tạo từ nó vẫn còn, chỉ mất mối liên hệ.
func (s *Store) DeleteBacklogItem(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM backlog_items WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MissingBacklog trả về những id trong ids không phải mục backlog nào.
func (s *Store) MissingBacklog(ctx context.Context, ids []int64) ([]int64, error) {
	var missing []int64
	for _, id := range ids {
		var found int64
		err := s.db.QueryRowContext(ctx, `SELECT id FROM backlog_items WHERE id = ?`, id).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			missing = append(missing, id)
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	return missing, nil
}

// LinkBacklog ghi rằng task được tạo từ các mục backlog itemIDs. Mục không tồn tại và mối liên hệ đã có thì bỏ qua.
func (s *Store) LinkBacklog(ctx context.Context, taskID int64, itemIDs []int64) error {
	for _, id := range itemIDs {
		if _, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO backlog_tasks (item_id, task_id) SELECT ?, ? WHERE EXISTS (SELECT 1 FROM backlog_items WHERE id = ?)`,
			id, taskID, id); err != nil {
			return err
		}
	}
	return nil
}

// TaskBacklog trả về các mục backlog mà task được tạo từ đó, mục ghi trước đứng trước; không bao giờ là nil.
func (s *Store) TaskBacklog(ctx context.Context, taskID int64) ([]BacklogRef, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT b.id, b.content, b.done_at > 0 FROM backlog_tasks l JOIN backlog_items b ON b.id = l.item_id WHERE l.task_id = ? ORDER BY b.id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BacklogRef{}
	for rows.Next() {
		var r BacklogRef
		if err := rows.Scan(&r.ID, &r.Content, &r.Done); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
