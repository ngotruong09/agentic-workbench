package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Cách nối tới một MCP server.
const (
	MCPStdio = "stdio" // chạy một lệnh trên máy này, nói chuyện qua stdin/stdout
	MCPHTTP  = "http"  // server từ xa, giao thức streamable HTTP
	MCPSSE   = "sse"   // server từ xa, giao thức SSE
)

// ErrDuplicate trả về khi tên đã có bản ghi khác dùng.
var ErrDuplicate = errors.New("tên đã được dùng")

// MCPServer là một MCP server mà agent Claude Code có thể được cấp cho từng task.
type MCPServer struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Command string   `json:"command"` // stdio
	Args    []string `json:"args"`    // stdio
	URL     string   `json:"url"`     // http, sse
	// Vars là biến môi trường (stdio) hoặc header (http, sse). Giá trị có thể là token nên không bao giờ trả về giao diện.
	Vars    map[string]string `json:"-"`
	VarKeys []string          `json:"varKeys"`
	// Tools là các tool của server ở lần hỏi gần nhất (ToolsAt), để bạn tick chọn và để workbench giấu tool không
	// chọn khỏi agent. ToolsAt nil: chưa hỏi lần nào, hoặc cách nối tới server vừa được sửa.
	Tools     []MCPTool  `json:"tools"`
	ToolsAt   *time.Time `json:"toolsAt"`
	CreatedAt time.Time  `json:"createdAt"`
}

// MCPTool là một tool của MCP server: tên và câu mô tả ngắn.
type MCPTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ToolPick ghi tool được chọn của từng MCP server: id server → tên các tool. Server không có trong ToolPick thì dùng
// mọi tool của nó.
type ToolPick map[int64][]string

// Tidy trả về bản gọn của p: chỉ giữ server có trong ids, tên tool bỏ khoảng trắng thừa, không trùng, xếp theo chữ cái.
// Kết quả không bao giờ là nil.
func (p ToolPick) Tidy(ids []int64) ToolPick {
	out := ToolPick{}
	for id, names := range p {
		if !slices.Contains(ids, id) {
			continue
		}
		list := []string{}
		for _, n := range names {
			if n = strings.TrimSpace(n); n != "" {
				list = append(list, n)
			}
		}
		slices.Sort(list)
		out[id] = slices.Compact(list)
	}
	return out
}

// String viết p thành chuỗi để lưu; hai ToolPick như nhau cho cùng một chuỗi, và không chọn gì thì là chuỗi rỗng.
func (p ToolPick) String() string {
	ids := make([]int64, 0, len(p))
	for id := range p {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return ""
	}
	p = p.Tidy(ids)
	slices.Sort(ids)
	var b strings.Builder
	b.WriteByte('{')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		names, _ := json.Marshal(p[id])
		b.WriteString(strconv.Quote(strconv.FormatInt(id, 10)) + ":" + string(names))
	}
	b.WriteByte('}')
	return b.String()
}

// ParseToolPick đọc lại chuỗi do String viết; kết quả không bao giờ là nil.
func ParseToolPick(s string) ToolPick {
	p := ToolPick{}
	if s != "" {
		json.Unmarshal([]byte(s), &p)
	}
	for id, names := range p {
		if names == nil {
			p[id] = []string{}
		}
	}
	return p
}

const mcpSelect = `SELECT id, name, kind, command, args, url, vars, tools, tools_at, created_at FROM mcp_servers`

func scanMCP(row scanner) (MCPServer, error) {
	var m MCPServer
	var args, vars, tools string
	var created, toolsAt int64
	if err := row.Scan(&m.ID, &m.Name, &m.Kind, &m.Command, &args, &m.URL, &vars, &tools, &toolsAt, &created); err != nil {
		return MCPServer{}, err
	}
	m.Args, m.Vars, m.VarKeys, m.Tools = []string{}, map[string]string{}, []string{}, []MCPTool{}
	json.Unmarshal([]byte(args), &m.Args)
	json.Unmarshal([]byte(vars), &m.Vars)
	json.Unmarshal([]byte(tools), &m.Tools)
	m.ToolsAt = optTime(toolsAt)
	for k := range m.Vars {
		m.VarKeys = append(m.VarKeys, k)
	}
	sort.Strings(m.VarKeys)
	m.CreatedAt = fromMs(created)
	return m, nil
}

func (s *Store) ListMCPServers(ctx context.Context) ([]MCPServer, error) {
	rows, err := s.db.QueryContext(ctx, mcpSelect+` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPServer{}
	for rows.Next() {
		m, err := scanMCP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetMCPServer(ctx context.Context, id int64) (MCPServer, error) {
	m, err := scanMCP(s.db.QueryRowContext(ctx, mcpSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return MCPServer{}, ErrNotFound
	}
	return m, err
}

func mcpColumns(m MCPServer) (args, vars string) {
	a, _ := json.Marshal(append([]string{}, m.Args...))
	v := m.Vars
	if v == nil {
		v = map[string]string{}
	}
	b, _ := json.Marshal(v)
	return string(a), string(b)
}

func duplicate(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrDuplicate
	}
	return err
}

func (s *Store) CreateMCPServer(ctx context.Context, m MCPServer) (MCPServer, error) {
	args, vars := mcpColumns(m)
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_servers (name, kind, command, args, url, vars, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		m.Name, m.Kind, m.Command, args, m.URL, vars, nowMs())
	if err != nil {
		return MCPServer{}, duplicate(err)
	}
	id, _ := res.LastInsertId()
	return s.GetMCPServer(ctx, id)
}

// UpdateMCPServer ghi lại mọi trường bạn khai báo của server, kể cả Vars (bên gọi tự giữ lại giá trị cũ nếu cần). Đổi
// cách nối tới server (loại, lệnh, tham số, URL) thì danh sách tool đã hỏi bị bỏ, vì đó có thể đã là một server khác.
func (s *Store) UpdateMCPServer(ctx context.Context, m MCPServer) (MCPServer, error) {
	args, vars := mcpColumns(m)
	const same = `kind = ? AND command = ? AND args = ? AND url = ?`
	res, err := s.db.ExecContext(ctx,
		`UPDATE mcp_servers SET tools = CASE WHEN `+same+` THEN tools ELSE '[]' END, tools_at = CASE WHEN `+same+` THEN tools_at ELSE 0 END,
			name = ?, kind = ?, command = ?, args = ?, url = ?, vars = ? WHERE id = ?`,
		m.Kind, m.Command, args, m.URL, m.Kind, m.Command, args, m.URL,
		m.Name, m.Kind, m.Command, args, m.URL, vars, m.ID)
	if err != nil {
		return MCPServer{}, duplicate(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return MCPServer{}, ErrNotFound
	}
	return s.GetMCPServer(ctx, m.ID)
}

// SetMCPTools ghi danh sách tool vừa hỏi được của server.
func (s *Store) SetMCPTools(ctx context.Context, id int64, tools []MCPTool) (MCPServer, error) {
	raw, _ := json.Marshal(append([]MCPTool{}, tools...))
	res, err := s.db.ExecContext(ctx, `UPDATE mcp_servers SET tools = ?, tools_at = ? WHERE id = ?`, string(raw), nowMs(), id)
	if err != nil {
		return MCPServer{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return MCPServer{}, ErrNotFound
	}
	return s.GetMCPServer(ctx, id)
}

func (s *Store) DeleteMCPServer(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
