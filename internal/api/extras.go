package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"workbench/internal/applog"
	"workbench/internal/mcpclient"
	"workbench/internal/runner"
	"workbench/internal/skills"
	"workbench/internal/store"
)

// ---------- Mở thư mục ----------

func (s *server) openProject(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	path, err := s.engine.OpenProjectFolder(r.Context(), id)
	return map[string]string{"path": path}, err
}

// openProjectInVSCode mở thư mục của project bằng VS Code trên máy. Chỉ giao diện dùng; cổng MCP và Telegram không có.
func (s *server) openProjectInVSCode(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	path, err := s.engine.OpenProjectInVSCode(r.Context(), id)
	return map[string]string{"path": path}, err
}

// openTask mở thư mục của task trên máy: worktree (nơi agent ghi file) hoặc repo của project.
func (s *server) openTask(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Worktree bool `json:"worktree"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	path, err := s.engine.OpenTaskFolder(r.Context(), id, req.Worktree)
	return map[string]string{"path": path}, err
}

// openTaskSessionInVSCode mở phiên làm việc Claude Code của task trong VS Code trên máy. Chỉ giao diện dùng; cổng MCP
// và Telegram không có.
func (s *server) openTaskSessionInVSCode(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	path, err := s.engine.OpenTaskSessionInVSCode(r.Context(), id)
	return map[string]string{"path": path}, err
}

// openChatSessionInVSCode mở phiên Claude Code của một phiên chat trong VS Code trên máy. Chỉ giao diện dùng.
func (s *server) openChatSessionInVSCode(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	path, err := s.engine.OpenChatSessionInVSCode(r.Context(), id)
	return map[string]string{"path": path}, err
}

// ---------- MCP server ----------

// Tên MCP server xuất hiện trong tên tool (mcp__<tên>__<tool>) nên chỉ gồm chữ, số, gạch ngang và gạch dưới.
var mcpNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

// Tên đã dành cho server MCP của chính workbench và của Claude in Chrome.
var mcpReserved = map[string]bool{runner.MCPServerName: true, "claude-in-chrome": true}

type mcpReq struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
	// Vars là biến môi trường (stdio) hoặc header (http, sse). Khi sửa, khóa có giá trị rỗng nghĩa là giữ giá trị đang lưu.
	Vars map[string]string `json:"vars"`
}

// clean kiểm tra request và trả về server để lưu; current là bản đang lưu khi sửa (nil khi tạo mới).
func (q mcpReq) clean(current *store.MCPServer) (store.MCPServer, error) {
	m := store.MCPServer{Name: strings.TrimSpace(q.Name), Kind: q.Kind, Args: []string{}, Vars: map[string]string{}}
	switch {
	case !mcpNameRe.MatchString(m.Name):
		return m, badRequest("Tên MCP server chỉ gồm chữ không dấu, số, gạch ngang và gạch dưới, dài tối đa 40 ký tự.")
	case mcpReserved[strings.ToLower(m.Name)]:
		return m, badRequest("Tên này đã dành cho workbench, hãy chọn tên khác.")
	}
	switch m.Kind {
	case store.MCPStdio:
		m.Command = strings.TrimSpace(q.Command)
		if m.Command == "" {
			return m, badRequest("Thiếu lệnh chạy MCP server.")
		}
		for _, a := range q.Args {
			if a = strings.TrimSpace(a); a != "" {
				m.Args = append(m.Args, a)
			}
		}
	case store.MCPHTTP, store.MCPSSE:
		m.URL = strings.TrimSpace(q.URL)
		u, err := url.Parse(m.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return m, badRequest("URL của MCP server phải có dạng http(s)://máy-chủ/đường-dẫn.")
		}
	default:
		return m, badRequest("Loại MCP server phải là stdio, http hoặc sse.")
	}
	for key, value := range q.Vars {
		key = strings.TrimSpace(key)
		switch {
		case key == "" || len(key) > 100 || strings.ContainsAny(key, " \t\r\n="):
			return m, badRequest("Tên biến hoặc header không hợp lệ: " + key)
		case len(value) > 8000 || strings.ContainsAny(value, "\r\n"):
			return m, badRequest("Giá trị của " + key + " quá dài hoặc có xuống dòng.")
		}
		if value == "" {
			if current == nil {
				continue
			}
			old, ok := current.Vars[key]
			if !ok {
				continue
			}
			value = old
		}
		m.Vars[key] = value
	}
	return m, nil
}

func (s *server) listMCP(r *http.Request) (any, error) {
	servers, err := s.store.ListMCPServers(r.Context())
	return map[string]any{"servers": servers}, err
}

func (s *server) createMCP(r *http.Request) (any, error) {
	var req mcpReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	m, err := req.clean(nil)
	if err != nil {
		return nil, err
	}
	m, err = s.store.CreateMCPServer(r.Context(), m)
	if err != nil {
		return nil, err
	}
	s.note(r.Context(), "mcp.created", nil, fmt.Sprintf("Thêm MCP server %q (%s).", m.Name, m.Kind))
	return created{m}, nil
}

func (s *server) updateMCP(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	current, err := s.store.GetMCPServer(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var req mcpReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	m, err := req.clean(&current)
	if err != nil {
		return nil, err
	}
	m.ID = id
	m, err = s.store.UpdateMCPServer(r.Context(), m)
	if err != nil {
		return nil, err
	}
	s.note(r.Context(), "mcp.updated", nil, fmt.Sprintf("Sửa MCP server %q.", m.Name))
	return m, nil
}

func (s *server) deleteMCP(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	m, err := s.store.GetMCPServer(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteMCPServer(r.Context(), id); err != nil {
		return nil, err
	}
	s.note(r.Context(), "mcp.deleted", nil, fmt.Sprintf("Xóa MCP server %q.", m.Name))
	return map[string]bool{"ok": true}, nil
}

// refreshMCPTools nối tới MCP server, hỏi nó có những tool nào và lưu lại danh sách, để bạn tick chọn tool cho từng
// task hay phiên chat. Chỉ chạy khi bạn bấm: với server stdio, việc này chạy lệnh của server trên máy.
func (s *server) refreshMCPTools(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	m, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, value := range m.Vars {
		applog.Secret(value) // biến của MCP server thường là token: không để lọt vào file log
	}
	found, err := mcpclient.ListTools(ctx, mcpclient.Server{Kind: m.Kind, Command: m.Command, Args: m.Args, URL: m.URL, Vars: m.Vars})
	if err != nil {
		applog.Warnf("mcp", "không lấy được danh sách tool của MCP server %s: %v", m.Name, err)
		return nil, badRequest("Chưa lấy được danh sách tool của " + m.Name + ": " + strings.TrimRight(err.Error(), ". ") + ".")
	}
	tools := make([]store.MCPTool, 0, len(found))
	for _, t := range found {
		if validToolName(t.Name) {
			tools = append(tools, store.MCPTool{Name: t.Name, Description: t.Description})
		}
	}
	if m, err = s.store.SetMCPTools(ctx, id, tools); err != nil {
		return nil, err
	}
	s.note(ctx, "mcp.tools", nil, fmt.Sprintf("Lấy danh sách tool của MCP server %q: %d tool.", m.Name, len(tools)))
	return m, nil
}

const (
	maxToolName  = 200
	maxToolsPick = 2000
)

// validToolName cho biết tên tool của MCP server có ghi được vào danh sách tool của Claude Code không: danh sách đó
// ngăn các tên bằng dấu phẩy hoặc khoảng trắng.
func validToolName(name string) bool {
	if name == "" || len(name) > maxToolName {
		return false
	}
	for _, r := range name {
		if r == ',' || r == '(' || r == ')' || r == '"' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// pickTools chuẩn hóa phần chọn tool của các MCP server ids: bỏ phần của server không được chọn, kiểm tra tên tool.
// Server được chọn tool mà danh sách chọn lại trống thì không còn gì để dùng, nên bị bỏ khỏi ids.
func pickTools(ids []int64, pick store.ToolPick) ([]int64, store.ToolPick, error) {
	pick = pick.Tidy(ids)
	var kept []int64
	for _, id := range ids {
		names, chosen := pick[id]
		switch {
		case chosen && len(names) == 0:
			delete(pick, id)
			continue
		case len(names) > maxToolsPick:
			return nil, nil, badRequest("Chọn quá nhiều tool cho một MCP server.")
		}
		for _, n := range names {
			if !validToolName(n) {
				return nil, nil, badRequest("Tên tool của MCP server không hợp lệ: " + truncateRunes(n, 60))
			}
		}
		kept = append(kept, id)
	}
	return kept, pick, nil
}

func truncateRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// ---------- Skill ----------

const maxSkillDescription = 1024

// skillErr đổi lỗi của thư viện skill thành lỗi mà API biết trả về.
func skillErr(err error) error {
	switch {
	case errors.Is(err, skills.ErrNotFound):
		return store.ErrNotFound
	case errors.Is(err, skills.ErrExists):
		return badRequest("Đã có skill cùng tên. Hãy sửa skill đó hoặc chọn tên khác.")
	case errors.Is(err, skills.ErrName):
		return badRequest("Tên skill chỉ gồm chữ thường không dấu, số và dấu gạch ngang, bắt đầu bằng chữ hoặc số, dài tối đa 64 ký tự.")
	}
	return err
}

type skillReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

func (q *skillReq) clean() error {
	q.Name = strings.TrimSpace(q.Name)
	q.Description = strings.Join(strings.Fields(q.Description), " ")
	switch {
	case q.Description == "":
		return badRequest("Thiếu mô tả: agent dựa vào mô tả để biết khi nào dùng skill.")
	case len(q.Description) > maxSkillDescription:
		return badRequest("Mô tả dài quá 1024 byte.")
	case strings.TrimSpace(q.Body) == "":
		return badRequest("Thiếu nội dung hướng dẫn của skill.")
	case len(q.Body) > maxPromptLen:
		return badRequest("Nội dung skill quá dài.")
	}
	return nil
}

func (s *server) listSkills(r *http.Request) (any, error) {
	list, err := s.engine.Skills().List()
	return map[string]any{"skills": list}, err
}

func (s *server) getSkill(r *http.Request) (any, error) {
	skill, err := s.engine.Skills().Get(r.PathValue("name"))
	return skill, skillErr(err)
}

func (s *server) createSkill(r *http.Request) (any, error) {
	var req skillReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := req.clean(); err != nil {
		return nil, err
	}
	skill, err := s.engine.Skills().Save(req.Name, req.Description, req.Body, true)
	if err != nil {
		return nil, skillErr(err)
	}
	s.note(r.Context(), "skill.created", nil, fmt.Sprintf("Thêm skill %q.", skill.Name))
	return created{skill}, nil
}

func (s *server) updateSkill(r *http.Request) (any, error) {
	var req skillReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := req.clean(); err != nil {
		return nil, err
	}
	skill, err := s.engine.Skills().Save(r.PathValue("name"), req.Description, req.Body, false)
	if err != nil {
		return nil, skillErr(err)
	}
	s.note(r.Context(), "skill.updated", nil, fmt.Sprintf("Sửa skill %q.", skill.Name))
	return skill, nil
}

func (s *server) deleteSkill(r *http.Request) (any, error) {
	name := r.PathValue("name")
	if err := s.engine.Skills().Delete(name); err != nil {
		return nil, skillErr(err)
	}
	s.note(r.Context(), "skill.deleted", nil, fmt.Sprintf("Xóa skill %q.", name))
	return map[string]bool{"ok": true}, nil
}

// listSkillImports liệt kê skill có thể nhập từ thư mục skill cá nhân của Claude Code trên máy này.
func (s *server) listSkillImports(r *http.Request) (any, error) {
	lib := s.engine.Skills()
	list, err := lib.Importable()
	return map[string]any{"skills": list, "source": lib.SourceDir()}, err
}

func (s *server) importSkills(r *http.Request) (any, error) {
	var req struct {
		Names []string `json:"names"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Names) == 0 {
		return nil, badRequest("Chưa chọn skill nào để nhập.")
	}
	imported := []skills.Skill{}
	for _, name := range req.Names {
		skill, err := s.engine.Skills().Import(name)
		if err != nil {
			return nil, skillErr(err)
		}
		imported = append(imported, skill)
		s.note(r.Context(), "skill.imported", nil, fmt.Sprintf("Nhập skill %q từ Claude Code.", skill.Name))
	}
	return map[string]any{"skills": imported}, nil
}
