package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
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
	Vars      map[string]string `json:"-"`
	VarKeys   []string          `json:"varKeys"`
	CreatedAt time.Time         `json:"createdAt"`
}

const mcpSelect = `SELECT id, name, kind, command, args, url, vars, created_at FROM mcp_servers`

func scanMCP(row scanner) (MCPServer, error) {
	var m MCPServer
	var args, vars string
	var created int64
	if err := row.Scan(&m.ID, &m.Name, &m.Kind, &m.Command, &args, &m.URL, &vars, &created); err != nil {
		return MCPServer{}, err
	}
	m.Args, m.Vars, m.VarKeys = []string{}, map[string]string{}, []string{}
	json.Unmarshal([]byte(args), &m.Args)
	json.Unmarshal([]byte(vars), &m.Vars)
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

// UpdateMCPServer ghi lại mọi trường của server, kể cả Vars (bên gọi tự giữ lại giá trị cũ nếu cần).
func (s *Store) UpdateMCPServer(ctx context.Context, m MCPServer) (MCPServer, error) {
	args, vars := mcpColumns(m)
	res, err := s.db.ExecContext(ctx,
		`UPDATE mcp_servers SET name = ?, kind = ?, command = ?, args = ?, url = ?, vars = ? WHERE id = ?`,
		m.Name, m.Kind, m.Command, args, m.URL, vars, m.ID)
	if err != nil {
		return MCPServer{}, duplicate(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return MCPServer{}, ErrNotFound
	}
	return s.GetMCPServer(ctx, m.ID)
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
