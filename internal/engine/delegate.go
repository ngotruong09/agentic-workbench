package engine

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"workbench/internal/runner"
	"workbench/internal/store"
)

const (
	maxCrewDepth   = 3  // số cụm tối đa trên một chuỗi gọi nhau, tính cả cụm nhận task
	maxDelegations = 10 // số lần giao việc sang cụm khác trong một lần chạy
	maxMessageLen  = 100_000
)

// ErrNoScope trả về khi token không thuộc cụm nào đang chạy: chỉ một cụm đang chạy task mới giao việc được cho cụm khác.
var ErrNoScope = errors.New("token không thuộc cụm agent nào đang chạy")

// callScope là quyền giao việc của một cụm đang chạy. Khóa của nó là một token ngẫu nhiên chỉ tiến trình của cụm đó biết.
type callScope struct {
	job     *job
	ctx     context.Context // bị hủy khi lần chạy của cụm này dừng
	crew    store.Crew
	chain   []int64 // id các cụm từ cụm nhận task tới cụm này
	workdir string
	claude  bool            // cụm chạy bằng Claude Code: token còn dùng để chạy từng bước
	model   string          // model mặc định của cụm
	effort  string          // mức effort mặc định của cụm khi chạy bằng Claude Code; rỗng = không gửi mức nào
	a2a     *runner.A2ASpec // token và các cụm được giao việc sang
	mu      sync.Mutex      // mỗi lúc một cụm chỉ giao một việc: các cụm dùng chung thư mục làm việc của task
}

// SetA2AURL đặt địa chỉ gốc của các cụm trên chính server này (cụm id N nằm ở url/N). Gọi trước Start.
func (e *Engine) SetA2AURL(url string) {
	e.mu.Lock()
	e.a2aURL = strings.TrimRight(url, "/")
	e.mu.Unlock()
}

// SetCrewClaudeURL đặt địa chỉ trên chính server này mà tiến trình của cụm gọi về để chạy một bước bằng Claude Code.
func (e *Engine) SetCrewClaudeURL(url string) {
	e.mu.Lock()
	e.llmURL = url
	e.mu.Unlock()
}

func (e *Engine) crewClaudeURL() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.llmURL
}

// openScope cấp cho một cụm sắp chạy một token: để giao việc sang các cụm nó được phép gọi, và (cụm chạy bằng Claude
// Code, byClaude) để chạy từng bước. Trả về đặc tả gửi cho runner (nil nếu cụm không cần token) và hàm thu hồi,
// phải gọi khi cụm chạy xong.
func (e *Engine) openScope(ctx context.Context, j *job, crew store.Crew, chain []int64, workdir string, byClaude bool, model, effort string) (*runner.A2ASpec, func()) {
	none := func() {}
	e.mu.Lock()
	url := e.a2aURL
	e.mu.Unlock()
	if url == "" {
		return nil, none
	}
	var peers []runner.A2APeer
	if len(chain) < maxCrewDepth {
		for _, id := range crew.Calls {
			if slices.Contains(chain, id) {
				continue // không gọi ngược lại cụm đang chờ mình
			}
			peer, err := e.st.GetCrew(j.bg, id)
			if err != nil {
				continue
			}
			peers = append(peers, runner.A2APeer{ID: peer.ID, Name: peer.Name, Description: peer.Summary()})
		}
	}
	if len(peers) == 0 && !byClaude {
		return nil, none
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, none
	}
	token := hex.EncodeToString(raw)
	spec := &runner.A2ASpec{URL: url, Token: token, Peers: peers}
	e.mu.Lock()
	e.scopes[token] = &callScope{job: j, ctx: ctx, crew: crew, chain: chain, workdir: workdir, claude: byClaude, model: model, effort: effort, a2a: spec}
	e.mu.Unlock()
	return spec, func() {
		e.mu.Lock()
		delete(e.scopes, token)
		e.mu.Unlock()
	}
}

// Delegate chạy cụm crewID theo yêu cầu của cụm đang giữ token, trong cùng thư mục làm việc và cùng lần chạy với bên gọi:
// log và mức dùng token của cụm được gọi tính vào lần chạy đó, nên trần token vẫn có hiệu lực.
func (e *Engine) Delegate(ctx context.Context, token string, crewID int64, message string) (string, error) {
	e.mu.Lock()
	scope := e.scopes[token]
	e.mu.Unlock()
	if scope == nil {
		return "", ErrNoScope
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return "", Error("Nội dung giao việc đang trống.")
	}
	if len(message) > maxMessageLen {
		return "", Error("Nội dung giao việc quá dài.")
	}
	j, caller := scope.job, scope.crew
	if !slices.Contains(caller.Calls, crewID) {
		return "", errorf("Cụm %s không được phép giao việc cho cụm này.", caller.Name)
	}
	if slices.Contains(scope.chain, crewID) {
		return "", Error("Cụm này đang chờ kết quả của chính chuỗi giao việc hiện tại nên không nhận thêm việc từ chuỗi đó.")
	}
	if len(scope.chain) >= maxCrewDepth {
		return "", errorf("Chuỗi giao việc đã dài %d cụm, không giao tiếp được nữa.", maxCrewDepth)
	}

	scope.mu.Lock()
	defer scope.mu.Unlock()
	if err := scope.ctx.Err(); err != nil {
		return "", ErrNoScope
	}
	j.mu.Lock()
	j.delegations++
	count := j.delegations
	j.mu.Unlock()
	if count > maxDelegations {
		return "", errorf("Lần chạy này đã giao việc sang cụm khác %d lần, không giao thêm được nữa.", maxDelegations)
	}

	callee, err := e.st.GetCrew(j.bg, crewID)
	if err != nil {
		return "", errorf("Không đọc được cụm được giao việc: %v", err)
	}
	provider, err := e.st.GetProvider(j.bg, callee.ProviderID)
	if err != nil {
		return "", errorf("Không đọc được provider của cụm %s: %v", callee.Name, err)
	}
	byClaude := provider.Kind == store.KindClaudeCLI
	claudeURL := ""
	if byClaude {
		if claudeURL = e.crewClaudeURL(); claudeURL == "" {
			return "", Error("Workbench chưa có địa chỉ để cụm agent gọi Claude Code.")
		}
	} else if provider.Kind != store.KindOpenAI {
		return "", errorf("Cụm %s cần provider Claude Code hoặc một provider chuẩn OpenAI.", callee.Name)
	}
	run, ok := e.runners[store.KindCrew]
	if !ok {
		return "", Error("Workbench chưa hỗ trợ chạy cụm agent.")
	}
	model := callee.Model
	if model == "" && len(provider.Models) > 0 {
		model = provider.Models[0]
	}

	// Dừng khi lần chạy của bên gọi dừng, hoặc khi bên gọi bỏ request giữa chừng.
	runCtx, cancel := context.WithCancel(scope.ctx)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()

	j.Event(runner.EventSystem, fmt.Sprintf("Cụm %s giao việc cho cụm %s (A2A):\n%s", caller.Name, callee.Name, clip(message, 2000)))
	a2a, closeScope := e.openScope(runCtx, j, callee, append(slices.Clone(scope.chain), callee.ID), scope.workdir, byClaude, model, provider.EffortFor(callee.Effort))
	sink := &delegateSink{job: j, part: j.newPart(), label: "Cụm " + callee.Name}
	// Mức dùng của việc được giao = phần lần chạy tăng thêm trong lúc bên gọi chờ: gồm các phiên Claude Code của cụm
	// được giao và cả những cụm mà nó giao tiếp.
	before := j.total()
	res, err := run.Run(runCtx, runner.Request{
		Workdir: scope.workdir, Prompt: message, Model: model,
		MaxTurns: j.set.MaxTurns, AllowCommands: j.set.AllowCommands,
		Crew: crewSpec(&callee), A2A: a2a, CrewClaudeURL: claudeURL,
		BaseURL: provider.BaseURL, APIKey: provider.APIKey,
		PriceIn: provider.PriceIn, PriceOut: provider.PriceOut,
	}, sink)
	closeScope()
	sink.Usage(res.Usage)
	after := j.total()
	used := Num(after.Input+after.Output-before.Input-before.Output) + " token"
	if err != nil {
		j.Event(runner.EventSystem, fmt.Sprintf("Cụm %s không hoàn thành việc được giao (%s): %v", callee.Name, used, err))
		return "", errorf("Cụm %s không hoàn thành việc được giao: %v", callee.Name, err)
	}
	j.Event(runner.EventSystem, fmt.Sprintf("Cụm %s đã trả kết quả cho cụm %s · %s", callee.Name, caller.Name, used))
	return res.Text, nil
}

// delegateSink đưa log và mức dùng của cụm được giao việc vào lần chạy của bên gọi.
type delegateSink struct {
	job   *job
	part  int
	label string
}

func (s *delegateSink) Event(kind, content string) {
	// Bước và thông báo của cụm được gọi mang tên cụm, để không lẫn với các bước của cụm nhận task.
	if kind == runner.EventStep || (kind == runner.EventSystem && !strings.HasPrefix(content, "Cụm ")) {
		content = s.label + " · " + content
	}
	s.job.Event(kind, content)
}

func (s *delegateSink) Usage(u runner.Usage) { s.job.setUsage(s.part, u) }

// clip cắt bớt văn bản dài khi ghi vào log, không cắt giữa một ký tự.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

// ClaudeTurn là kết quả một bước của cụm chạy bằng Claude Code.
type ClaudeTurn struct {
	Text  string
	Usage runner.Usage
}

// mcpConfigurer là runner của cụm biết ghi cấu hình MCP cho tool call_crew.
type mcpConfigurer interface {
	MCPConfig(a2a runner.A2ASpec) (path string, remove func(), err error)
}

// CrewClaude chạy một bước của cụm đang giữ token bằng Claude Code, trong thư mục làm việc của task. Quyền và model lấy từ
// định nghĩa của agent agentKey trong cụm, không lấy từ bên gọi. Log và mức dùng tính vào lần chạy của task.
func (e *Engine) CrewClaude(ctx context.Context, token, agentKey, prompt string) (ClaudeTurn, error) {
	e.mu.Lock()
	scope := e.scopes[token]
	e.mu.Unlock()
	if scope == nil || scope.ctx.Err() != nil {
		return ClaudeTurn{}, ErrNoScope
	}
	if !scope.claude {
		return ClaudeTurn{}, errorf("Cụm %s không chạy bằng Claude Code.", scope.crew.Name)
	}
	if strings.TrimSpace(prompt) == "" {
		return ClaudeTurn{}, Error("Nội dung của bước đang trống.")
	}
	var agent *store.CrewAgent
	for i := range scope.crew.Agents {
		if scope.crew.Agents[i].Key == agentKey {
			agent = &scope.crew.Agents[i]
		}
	}
	if agent == nil {
		return ClaudeTurn{}, errorf("Cụm %s không có agent %q.", scope.crew.Name, agentKey)
	}
	run, ok := e.runners[store.KindClaudeCLI]
	if !ok {
		return ClaudeTurn{}, Error("Workbench chưa hỗ trợ chạy Claude Code.")
	}
	j := scope.job
	mcp, skillTool := j.extras()
	req := runner.Request{
		Workdir: scope.workdir, Prompt: prompt, Model: agent.Model,
		MaxTurns: j.set.MaxTurns, Chrome: j.set.ClaudeChrome,
		Tools:       runner.CrewTools(agent.Tools, j.set.ClaudeAllTools),
		DeniedTools: runner.SplitTools(j.set.ClaudeDeniedTools),
		MCPServers:  mcp,
		AddDirs:     j.addDirs,
	}
	if skillTool {
		req.Tools = append(req.Tools, "Skill")
	}
	if req.Model == "" {
		req.Model = scope.model
	}
	// Agent chọn mức riêng thì dùng mức đó, không thì theo mức của cụm. Cụm không có mức nào (provider để trống danh
	// sách effort) thì không gửi gì.
	if scope.effort != "" {
		req.Effort = cmp.Or(agent.Effort, scope.effort)
	}
	// Cụm được giao việc sang cụm khác: phiên Claude Code có thêm tool call_crew qua một server MCP của workbench.
	if scope.a2a != nil && len(scope.a2a.Peers) > 0 {
		if cfg, ok := e.runners[store.KindCrew].(mcpConfigurer); ok {
			path, remove, err := cfg.MCPConfig(*scope.a2a)
			if err != nil {
				return ClaudeTurn{}, errorf("Không chuẩn bị được tool giao việc sang cụm khác: %v", err)
			}
			defer remove()
			req.MCPConfig, req.MCPTools = path, []string{runner.CallCrewTool}
		}
	}

	runCtx, cancel := context.WithCancel(scope.ctx)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	sink := &partSink{job: j, part: j.newPart()}
	res, err := run.Run(runCtx, req, sink)
	sink.Usage(res.Usage)
	if err != nil {
		return ClaudeTurn{Usage: res.Usage}, errorf("Claude Code không hoàn thành bước của agent %s: %v", agent.Role, err)
	}
	return ClaudeTurn{Text: res.Text, Usage: res.Usage}, nil
}

// partSink đưa log và mức dùng của một phiên Claude Code vào lần chạy của task.
type partSink struct {
	job  *job
	part int
}

func (s *partSink) Event(kind, content string) { s.job.Event(kind, content) }
func (s *partSink) Usage(u runner.Usage)       { s.job.setUsage(s.part, u) }
