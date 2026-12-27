package store

import (
	"context"
	"database/sql"
	"time"
)

// Các truy vấn theo khoảng thời gian cho trang Báo cáo. Khoảng luôn là [from, to): tính from, không tính to.

// RunsBetween trả về các lần chạy của task bắt đầu trong khoảng [from, to), cũ trước.
func (s *Store) RunsBetween(ctx context.Context, from, to time.Time) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelect+` WHERE started_at >= ? AND started_at < ? ORDER BY id`, from.UnixMilli(), to.UnixMilli())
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

// ChatTurn là một lượt trả lời của agent trong phiên chat, kèm project của phiên (0 nếu phiên không gắn project).
type ChatTurn struct {
	ChatID       int64
	Title        string
	ProjectID    int64
	ProjectName  string
	ProviderName string
	Model        string
	InputTokens  int64
	CachedTokens int64
	OutputTokens int64
	Cost         float64
	StartedAt    time.Time
	FinishedAt   *time.Time
}

// ChatTurnsBetween trả về các lượt trả lời trong phiên chat bắt đầu trong khoảng [from, to), cũ trước.
func (s *Store) ChatTurnsBetween(ctx context.Context, from, to time.Time) ([]ChatTurn, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT u.chat_id, c.title, COALESCE(c.project_id, 0), c.project_name, u.provider_name, u.model,
		 u.input_tokens, u.cached_tokens, u.output_tokens, u.cost, u.started_at, u.finished_at
		 FROM chat_turns u JOIN chats c ON c.id = u.chat_id
		 WHERE u.started_at >= ? AND u.started_at < ? ORDER BY u.id`, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatTurn{}
	for rows.Next() {
		var u ChatTurn
		var started, finished int64
		if err := rows.Scan(&u.ChatID, &u.Title, &u.ProjectID, &u.ProjectName, &u.ProviderName, &u.Model,
			&u.InputTokens, &u.CachedTokens, &u.OutputTokens, &u.Cost, &started, &finished); err != nil {
			return nil, err
		}
		u.StartedAt, u.FinishedAt = fromMs(started), optTime(finished)
		out = append(out, u)
	}
	return out, rows.Err()
}

// ActivityBetween trả về các dòng nhật ký ghi trong khoảng [from, to), cũ trước.
func (s *Store) ActivityBetween(ctx context.Context, from, to time.Time) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, task_id, message, created_at FROM activity WHERE created_at >= ? AND created_at < ? ORDER BY id`,
		from.UnixMilli(), to.UnixMilli())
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
