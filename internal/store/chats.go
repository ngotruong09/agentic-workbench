package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Trạng thái của một phiên chat.
const (
	ChatIdle    = "idle"    // chờ bạn nhắn
	ChatRunning = "running" // agent đang trả lời
)

// Loại tin nhắn trong phiên chat. Các loại từ text tới compact trùng với loại sự kiện của runner.
const (
	ChatUser         = "user"          // bạn nhắn
	ChatText         = "text"          // lời của agent
	ChatTool         = "tool"          // agent gọi tool
	ChatToolResult   = "tool_result"   // kết quả tool
	ChatSystem       = "system"        // thông tin từ workbench hoặc runner
	ChatError        = "error"         // lượt trả lời bị lỗi hoặc bị dừng
	ChatCompact      = "compact"       // ngữ cảnh của agent vừa được tóm gọn tại đây: dòng đầu là lời báo, sau một dòng trống là bản tóm tắt
	ChatTasksCreated = "tasks_created" // workbench đã tạo task từ một danh sách đề xuất; content là JSON, xem api
)

// Chat là một phiên trò chuyện với agent: một provider cố định, model đổi được, project (tùy chọn) là thư mục agent đọc.
type Chat struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	ProviderID   *int64 `json:"providerId"` // nil: provider đã bị xóa
	ProviderName string `json:"providerName"`
	ProviderKind string `json:"providerKind"` // rỗng nếu provider đã bị xóa
	Model        string `json:"model"`
	Effort       string `json:"effort"` // mức effort của Claude Code; rỗng = mức mặc định của provider
	ProjectID    *int64 `json:"projectId"`
	ProjectName  string `json:"projectName"` // khác rỗng mà ProjectID nil: project của phiên đã bị xóa
	// WorkbenchMCP: phiên được dùng tool của chính workbench (xem và làm việc với task, project, lịch…), trong phạm vi
	// các nhóm tool đang bật ở Cài đặt. Tắt thì agent của phiên không thấy gì trong workbench.
	WorkbenchMCP bool `json:"workbenchMcp"`
	// MCPIDs là các MCP server bạn chọn cho phiên, dùng bên cạnh tool của chính workbench. Id của server đã bị xóa có
	// thể còn nằm lại; lượt trả lời bỏ qua chúng.
	MCPIDs []int64 `json:"mcpIds"`
	// MCPTools là tool được chọn của từng MCP server trong MCPIDs; server không có ở đây thì phiên dùng mọi tool của nó.
	MCPTools ToolPick `json:"mcpTools"`
	Status   string   `json:"status"`
	Error    string   `json:"error"`
	// Mức dùng cộng dồn của mọi lượt trả lời trong phiên.
	Tokens int64   `json:"tokens"`
	Cost   float64 `json:"cost"`
	// Mức đầy ngữ cảnh của agent ở lần gọi model gần nhất: số token đang nằm trong ngữ cảnh và sức chứa. 0 = chưa biết.
	ContextTokens int64 `json:"contextTokens"`
	ContextLimit  int64 `json:"contextLimit"`
	// HasSession: agent đang giữ một phiên làm việc để nối tiếp, tức là có thứ để tóm gọn.
	HasSession bool      `json:"hasSession"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type ChatMessage struct {
	ID        int64     `json:"id"`
	ChatID    int64     `json:"chatId"`
	Kind      string    `json:"kind"`
	Content   string    `json:"content"`
	Files     []string  `json:"files"` // tên các file đính kèm của tin nhắn (chỉ tin nhắn của bạn)
	CreatedAt time.Time `json:"createdAt"`
}

const chatSelect = `SELECT c.id, c.title, c.provider_id, COALESCE(p.name, c.provider_name), COALESCE(p.kind, ''), c.model, c.effort,
	c.project_id, COALESCE(j.name, c.project_name), c.workbench_mcp, c.mcp_ids, c.mcp_tools, c.status, c.error,
	(SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM chat_turns WHERE chat_id = c.id),
	(SELECT COALESCE(SUM(cost), 0) FROM chat_turns WHERE chat_id = c.id),
	c.context_tokens, c.context_limit, c.session_id <> '' OR c.session_data <> '',
	c.created_at, c.updated_at
	FROM chats c LEFT JOIN providers p ON p.id = c.provider_id LEFT JOIN projects j ON j.id = c.project_id`

func scanChat(row interface{ Scan(...any) error }) (Chat, error) {
	var c Chat
	var providerID, projectID sql.NullInt64
	var created, updated int64
	var mcp, mcpTools string
	err := row.Scan(&c.ID, &c.Title, &providerID, &c.ProviderName, &c.ProviderKind, &c.Model, &c.Effort, &projectID, &c.ProjectName,
		&c.WorkbenchMCP, &mcp, &mcpTools, &c.Status, &c.Error, &c.Tokens, &c.Cost, &c.ContextTokens, &c.ContextLimit, &c.HasSession, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Chat{}, ErrNotFound
	}
	c.ProviderID, c.ProjectID, c.MCPIDs, c.MCPTools = optID(providerID), optID(projectID), ParseIDs(mcp), ParseToolPick(mcpTools)
	c.CreatedAt, c.UpdatedAt = fromMs(created), fromMs(updated)
	return c, err
}

// CreateChat tạo phiên chat với provider và project (nil = không có) đã được kiểm tra là tồn tại. workbench: phiên
// được dùng tool của chính workbench; mcpIDs là các MCP server bạn chọn thêm cho phiên, tools là tool được chọn của chúng.
func (s *Store) CreateChat(ctx context.Context, title string, provider Provider, model, effort string, project *Project, workbench bool, mcpIDs []int64, tools ToolPick) (Chat, error) {
	now := nowMs()
	var projectID int64
	projectName := ""
	if project != nil {
		projectID, projectName = project.ID, project.Name
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO chats (title, provider_id, provider_name, model, effort, project_id, project_name, workbench_mcp, mcp_ids, mcp_tools, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		title, provider.ID, provider.Name, model, effort, nullID(projectID), projectName, workbench, IDList(mcpIDs), tools.String(), now, now)
	if err != nil {
		return Chat{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Chat{}, err
	}
	return s.GetChat(ctx, id)
}

func (s *Store) GetChat(ctx context.Context, id int64) (Chat, error) {
	return scanChat(s.db.QueryRowContext(ctx, chatSelect+` WHERE c.id = ?`, id))
}

// ListChats trả về các phiên chat, phiên vừa có hoạt động đứng trước. limit từ 1 trở lên thì chỉ lấy chừng đó phiên
// đầu; limit bằng 0 là lấy hết.
func (s *Store) ListChats(ctx context.Context, limit int) ([]Chat, error) {
	if limit <= 0 {
		limit = -1 // SQLite: LIMIT âm là không giới hạn
	}
	rows, err := s.db.QueryContext(ctx, chatSelect+` ORDER BY c.updated_at DESC, c.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Chat{}
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountChats đếm số phiên chat đang có.
func (s *Store) CountChats(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats`).Scan(&n)
	return n, err
}

// UpdateChat đổi tên, model và mức effort của phiên.
func (s *Store) UpdateChat(ctx context.Context, id int64, title, model, effort string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE chats SET title = ?, model = ?, effort = ? WHERE id = ?`, title, model, effort, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetChatMCP đổi các MCP server của phiên và tool được chọn của chúng; lượt trả lời sau dùng danh sách mới.
func (s *Store) SetChatMCP(ctx context.Context, id int64, mcpIDs []int64, tools ToolPick) error {
	res, err := s.db.ExecContext(ctx, `UPDATE chats SET mcp_ids = ?, mcp_tools = ? WHERE id = ?`, IDList(mcpIDs), tools.String(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetChatWorkbench bật hoặc tắt tool của chính workbench cho phiên; lượt trả lời sau theo lựa chọn mới.
func (s *Store) SetChatWorkbench(ctx context.Context, id int64, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE chats SET workbench_mcp = ? WHERE id = ?`, on, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteChat(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chats WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimChat chuyển phiên đang rảnh sang đang trả lời. Trả về false nếu phiên đang trả lời sẵn (hoặc không tồn tại),
// để hai lần gửi sát nhau không cùng chạy.
func (s *Store) ClaimChat(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE chats SET status = ?, error = '', updated_at = ? WHERE id = ? AND status <> ?`,
		ChatRunning, nowMs(), id, ChatRunning)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleaseChat đưa phiên về trạng thái rảnh; errMsg khác rỗng là lượt vừa rồi lỗi hoặc bị dừng.
func (s *Store) ReleaseChat(ctx context.Context, id int64, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET status = ?, error = ?, updated_at = ? WHERE id = ?`, ChatIdle, errMsg, nowMs(), id)
	return err
}

// ChatSession trả về phiên làm việc của agent để nối lại: id phiên của Claude Code, hoặc lịch sử tin nhắn của
// provider chuẩn OpenAI.
func (s *Store) ChatSession(ctx context.Context, id int64) (sessionID, sessionData string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT session_id, session_data FROM chats WHERE id = ?`, id).Scan(&sessionID, &sessionData)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return sessionID, sessionData, err
}

// ChatWorkbenchTold cho biết agent của phiên đang hiểu là nó có tool của workbench hay không: điều nó được dặn ở lượt
// gần nhất mà phiên làm việc được lưu lại.
func (s *Store) ChatWorkbenchTold(ctx context.Context, id int64) (bool, error) {
	var told bool
	err := s.db.QueryRowContext(ctx, `SELECT workbench_told FROM chats WHERE id = ?`, id).Scan(&told)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return told, err
}

func (s *Store) SetChatWorkbenchTold(ctx context.Context, id int64, told bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET workbench_told = ? WHERE id = ?`, told, id)
	return err
}

// SetChatSession lưu phiên làm việc của agent. Bỏ phiên (cả hai rỗng) thì mức đầy ngữ cảnh cũng về 0.
func (s *Store) SetChatSession(ctx context.Context, id int64, sessionID, sessionData string) error {
	query := `UPDATE chats SET session_id = ?, session_data = ? WHERE id = ?`
	if sessionID == "" && sessionData == "" {
		query = `UPDATE chats SET session_id = ?, session_data = ?, context_tokens = 0, context_limit = 0 WHERE id = ?`
	}
	_, err := s.db.ExecContext(ctx, query, sessionID, sessionData, id)
	return err
}

// SetChatContext ghi mức đầy ngữ cảnh của phiên. limit bằng 0 nghĩa là chưa biết sức chứa: giữ con số đang có.
func (s *Store) SetChatContext(ctx context.Context, id, tokens, limit int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE chats SET context_tokens = ?, context_limit = CASE WHEN ? > 0 THEN ? ELSE context_limit END WHERE id = ?`, tokens, limit, limit, id)
	return err
}

// FailInterruptedChats đưa các phiên còn ở trạng thái đang trả lời từ lần mở workbench trước về rảnh, kèm một tin báo lỗi.
func (s *Store) FailInterruptedChats(ctx context.Context, msg string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM chats WHERE status = ?`, ChatRunning)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.AddChatMessage(ctx, id, ChatError, msg, nil); err != nil {
			return err
		}
		if err := s.ReleaseChat(ctx, id, msg); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE chat_turns SET finished_at = ? WHERE finished_at = 0`, nowMs())
	return err
}

// AddChatMessage thêm một tin nhắn vào phiên và đánh dấu phiên vừa có hoạt động.
func (s *Store) AddChatMessage(ctx context.Context, chatID int64, kind, content string, files []string) (ChatMessage, error) {
	now := nowMs()
	list := ""
	if len(files) > 0 {
		raw, err := json.Marshal(files)
		if err != nil {
			return ChatMessage{}, err
		}
		list = string(raw)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_messages (chat_id, kind, content, files, created_at) VALUES (?, ?, ?, ?, ?)`,
		chatID, kind, content, list, now)
	if err != nil {
		return ChatMessage{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ChatMessage{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE chats SET updated_at = ? WHERE id = ?`, now, chatID); err != nil {
		return ChatMessage{}, err
	}
	if files == nil {
		files = []string{}
	}
	return ChatMessage{ID: id, ChatID: chatID, Kind: kind, Content: content, Files: files, CreatedAt: fromMs(now)}, nil
}

func scanChatMessage(row interface{ Scan(...any) error }) (ChatMessage, error) {
	var m ChatMessage
	var files string
	var created int64
	err := row.Scan(&m.ID, &m.ChatID, &m.Kind, &m.Content, &files, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatMessage{}, ErrNotFound
	}
	if err != nil {
		return ChatMessage{}, err
	}
	m.Files = []string{}
	if files != "" {
		json.Unmarshal([]byte(files), &m.Files) // danh sách hỏng thì coi như không có file
	}
	m.CreatedAt = fromMs(created)
	return m, nil
}

// ListChatMessages trả về các tin nhắn của phiên có id lớn hơn afterID, theo thứ tự thời gian.
func (s *Store) ListChatMessages(ctx context.Context, chatID, afterID int64) ([]ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, chat_id, kind, content, files, created_at FROM chat_messages WHERE chat_id = ? AND id > ? ORDER BY id`, chatID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		m, err := scanChatMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetChatMessage(ctx context.Context, id int64) (ChatMessage, error) {
	return scanChatMessage(s.db.QueryRowContext(ctx, `SELECT id, chat_id, kind, content, files, created_at FROM chat_messages WHERE id = ?`, id))
}

// StartChatTurn mở bản ghi mức dùng cho một lượt trả lời của agent.
func (s *Store) StartChatTurn(ctx context.Context, chatID int64, providerName, model string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_turns (chat_id, provider_name, model, started_at) VALUES (?, ?, ?, ?)`,
		chatID, providerName, model, nowMs())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateChatTurnUsage ghi mức dùng cộng dồn của lượt trả lời.
func (s *Store) UpdateChatTurnUsage(ctx context.Context, id, input, cached, output int64, cost float64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chat_turns SET input_tokens = ?, cached_tokens = ?, output_tokens = ?, cost = ? WHERE id = ?`,
		input, cached, output, cost, id)
	return err
}

func (s *Store) FinishChatTurn(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chat_turns SET finished_at = ? WHERE id = ?`, nowMs(), id)
	return err
}
