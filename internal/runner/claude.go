package runner

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrSessionGone: Claude Code không còn giữ phiên được yêu cầu nối lại (file phiên đã bị dọn hoặc bị xóa). Kết quả trả
// về kèm lỗi này có SessionID rỗng, để nơi gọi bỏ phiên cũ thay vì nối lại mãi một phiên không còn.
var ErrSessionGone = errors.New("Claude Code không tìm thấy phiên đó")

// sessionGone cho biết Claude Code vừa từ chối nối lại phiên vì không tìm thấy nó. Bản 2.1.358 phát một sự kiện result
// lỗi có startup_failure_reason "resume_target_not_found" và danh sách errors; câu báo cũng có ở stderr.
func sessionGone(final *claudeEvent, stderr string) bool {
	const notFound = "No conversation found with session ID"
	if final == nil {
		return strings.Contains(stderr, notFound)
	}
	if final.StartupFailureReason == "resume_target_not_found" {
		return true
	}
	return final.IsError && final.NumTurns == 0 && strings.Contains(final.Result+"\n"+strings.Join(final.Errors, "\n")+"\n"+stderr, notFound)
}

// Claude chạy task bằng Claude Code ở chế độ headless (`claude -p`), dùng phiên đăng nhập sẵn có trên máy.
type Claude struct {
	Bin string // mặc định "claude"
}

// claudeTools là mọi tool được cấp sẵn khi Request.AllTools bật. Danh sách lấy từ trường "tools" của sự kiện
// system/init do Claude Code 2.1.333 phát ra, thêm WebFetch và Agent (tên có ở bản khác; tên CLI không biết thì
// nó bỏ qua). Khi nâng cấp CLI mà log lại báo "requested permissions to use X" thì thêm X vào đây.
var claudeTools = []string{
	// Đọc, sửa file và tìm kiếm trong worktree.
	"Read", "Edit", "Write", "NotebookEdit", "Glob", "Grep",
	// Lệnh shell: chạy với quyền của người dùng, không bị giới hạn trong worktree.
	"Bash", "PowerShell", "Monitor",
	// Internet.
	"WebSearch", "WebFetch",
	// Agent con, skill và điều phối trong phiên.
	"Task", "Agent", "TaskStop", "ListAgents", "SendMessage", "Skill", "ToolSearch", "Workflow",
	"EnterWorktree", "ExitWorktree", "ReportFindings", "McpTaskCheck",
	// Hẹn giờ và thông báo.
	"CronCreate", "CronDelete", "CronList", "ScheduleWakeup", "RemoteTrigger", "PushNotification",
	// Đưa nội dung ra dịch vụ bên ngoài bằng tài khoản Claude của người dùng.
	"Artifact", "ArtifactComments", "ArtifactData", "DesignSync", "PublishPlugin", "ShareOnboardingGuide",
}

// CrewTools trả về các tool dựng sẵn của Claude Code cho một agent trong cụm, theo nhóm quyền của agent đó
// (read, write, commands). allTools là cài đặt "cho agent Claude Code dùng mọi tool": tắt thì agent chỉ đọc và sửa
// file; bật thì có thêm web, lệnh shell cho agent có quyền commands, và agent đủ cả ba quyền được mọi tool.
// Kết quả không bao giờ là nil, để Request.Tools luôn có hiệu lực.
func CrewTools(groups []string, allTools bool) []string {
	has := map[string]bool{}
	for _, g := range groups {
		has[g] = true
	}
	if allTools && has["read"] && has["write"] && has["commands"] {
		return append([]string{}, claudeTools...)
	}
	out := []string{}
	if has["read"] {
		out = append(out, "Read", "Glob", "Grep")
	}
	if has["write"] {
		out = append(out, "Edit", "Write", "NotebookEdit")
	}
	if allTools {
		if has["commands"] {
			out = append(out, "Bash", "PowerShell", "Monitor")
		}
		out = append(out, "WebSearch", "WebFetch")
	}
	return out
}

// PlanTools trả về các tool dựng sẵn của Claude Code cho bước lập plan: chỉ đọc và tìm hiểu, không sửa file hay
// chạy lệnh. allTools thêm tra cứu web; skills thêm tool Skill để agent đọc skill của task.
func PlanTools(allTools, skills bool) []string {
	out := []string{"Read", "Glob", "Grep"}
	if allTools {
		out = append(out, "WebSearch", "WebFetch")
	}
	if skills {
		out = append(out, "Skill")
	}
	return out
}

// writeMCPConfig ghi cấu hình các MCP server của task ra một file tạm. File có thể chứa token nên nằm trong thư mục
// tạm của người dùng và phải được xóa bằng hàm trả về khi phiên kết thúc.
func writeMCPConfig(servers []MCPServer) (path string, remove func(), err error) {
	entries := map[string]any{}
	for _, s := range servers {
		entries[s.Name] = s.Config
	}
	config, err := json.Marshal(map[string]any{"mcpServers": entries})
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp("", "workbench-mcp-*.json")
	if err != nil {
		return "", nil, err
	}
	remove = func() { os.Remove(f.Name()) }
	if _, err := f.Write(config); err != nil {
		f.Close()
		remove()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		remove()
		return "", nil, err
	}
	return f.Name(), remove, nil
}

// mcpToolRule trả về tên Claude Code gọi một tool của MCP server: mcp__<server>__<tool>, ký tự ngoài chữ, số, gạch
// ngang và gạch dưới trong tên tool được đổi thành gạch dưới (đo trên Claude Code 2.1.333: "delta.one" → "delta_one").
func mcpToolRule(server, tool string) string {
	name := []byte(tool)
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			name[i] = '_'
		}
	}
	return "mcp__" + server + "__" + string(name)
}

// mcpToolRules trả về quy tắc cấp và cấm cho những MCP server được chọn riêng từng tool.
func mcpToolRules(servers []MCPServer) (allow, deny []string) {
	for _, s := range servers {
		if s.Tools == nil {
			continue
		}
		for _, t := range s.Tools {
			allow = append(allow, mcpToolRule(s.Name, t))
		}
		for _, t := range s.Hidden {
			deny = append(deny, mcpToolRule(s.Name, t))
		}
	}
	return allow, deny
}

// writeSystemPrompt ghi lời dặn hệ thống ra một file tạm để nạp bằng --system-prompt-file.
func writeSystemPrompt(text string) (path string, remove func(), err error) {
	f, err := os.CreateTemp("", "workbench-system-*.txt")
	if err != nil {
		return "", nil, err
	}
	_, werr := f.WriteString(text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(f.Name())
		return "", nil, werr
	}
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}

// writeToolSettings ghi quy tắc cấp và cấm tool ra một file cài đặt tạm để nạp bằng --settings. Một MCP server có thể
// có vài trăm tool: đưa hết tên lên dòng lệnh thì vượt giới hạn độ dài dòng lệnh của Windows. Quy tắc cấm trong file
// này làm Claude Code bỏ tool khỏi phiên y như --disallowedTools (đo trên Claude Code 2.1.333).
func writeToolSettings(allow, deny []string) (path string, remove func(), err error) {
	rules := map[string][]string{}
	if len(allow) > 0 {
		rules["allow"] = allow
	}
	if len(deny) > 0 {
		rules["deny"] = deny
	}
	settings, err := json.Marshal(map[string]any{"permissions": rules})
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp("", "workbench-tools-*.json")
	if err != nil {
		return "", nil, err
	}
	remove = func() { os.Remove(f.Name()) }
	if _, err := f.Write(settings); err != nil {
		f.Close()
		remove()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		remove()
		return "", nil, err
	}
	return f.Name(), remove, nil
}

// chromeTools cấp sẵn mọi tool của server claude-in-chrome (tên server đứng một mình là cấp cả server).
const chromeTools = "mcp__claude-in-chrome"

type claudeUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

type claudeEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Model     string `json:"model"`
	Message   *struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
		Usage   claudeUsage     `json:"usage"`
	} `json:"message"`
	// Khác rỗng: sự kiện thuộc về một agent con (tool Task), ngữ cảnh của nó không phải ngữ cảnh của phiên.
	ParentToolUseID string `json:"parent_tool_use_id"`
	// Trường của sự kiện system/compact_boundary: Claude Code vừa tóm gọn ngữ cảnh của phiên.
	CompactMetadata *struct {
		Trigger    string `json:"trigger"` // "auto" hoặc "manual"
		PreTokens  int64  `json:"pre_tokens"`
		PostTokens int64  `json:"post_tokens"`
	} `json:"compact_metadata"`
	// Trường của sự kiện "result".
	IsError      bool        `json:"is_error"`
	Result       string      `json:"result"`
	NumTurns     int         `json:"num_turns"`
	TotalCostUSD float64     `json:"total_cost_usd"`
	Usage        claudeUsage `json:"usage"`
	// Lỗi lúc khởi động (ví dụ không tìm thấy phiên cần nối lại): result để trống, lời báo nằm ở errors.
	Errors               []string `json:"errors"`
	StartupFailureReason string   `json:"startup_failure_reason"`
	// Mức dùng theo từng model, kèm sức chứa ngữ cảnh của model. Với phiên nối lại (--resume), modelUsage và
	// total_cost_usd là số cộng dồn của cả phiên từ trước tới giờ; phần của riêng lần gọi này nằm ở
	// model_usage_since_last_result (đo trên Claude Code 2.1.333).
	ModelUsage      map[string]claudeModelUsage `json:"modelUsage"`
	ModelUsageSince map[string]claudeModelUsage `json:"model_usage_since_last_result"`
}

type claudeModelUsage struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	CostUSD                  float64 `json:"costUSD"`
	ContextWindow            int64   `json:"contextWindow"`
}

// compactFocus đi kèm lệnh /compact khi người dùng bấm Tóm gọn: dặn Claude Code giữ lại những thứ phiên chat cần nhất.
const compactFocus = "Giữ nguyên các yêu cầu và quyết định đã chốt, danh sách task đang bàn (đủ từng trường của từng task), tên file và đường dẫn."

type claudeBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

func (c Claude) Run(ctx context.Context, req Request, sink Sink) (Result, error) {
	bin := c.Bin
	if bin == "" {
		bin = "claude"
	}
	// --strict-mcp-config: agent chạy không người canh không được chạm vào các MCP server cá nhân của người dùng.
	// Claude in Chrome là tích hợp có sẵn của CLI, bật riêng bằng --chrome và không bị cờ này chặn.
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--strict-mcp-config"}
	// acceptEdits: được đọc và sửa file; tool nào không được cấp sẵn qua --allowedTools sẽ bị từ chối,
	// vì ở chế độ headless không có ai để hỏi.
	args = append(args, "--permission-mode", "acceptEdits")
	var allowed []string
	switch {
	case req.Tools != nil:
		// --tools quyết định tool dựng sẵn nào tồn tại trong phiên; tool ngoài danh sách thì agent không thấy.
		args = append(args, "--tools", strings.Join(req.Tools, ","))
		allowed = append(allowed, req.Tools...)
	case req.AllTools:
		allowed = append(allowed, claudeTools...)
	}
	allowed = append(allowed, req.ExtraTools...)
	var configs []string
	if req.MCPConfig != "" {
		configs = append(configs, req.MCPConfig)
		allowed = append(allowed, req.MCPTools...)
	}
	if len(req.MCPServers) > 0 {
		path, remove, err := writeMCPConfig(req.MCPServers)
		if err != nil {
			return Result{}, fmt.Errorf("không ghi được cấu hình MCP: %w", err)
		}
		defer remove()
		configs = append(configs, path)
		for _, s := range req.MCPServers {
			if s.Tools == nil {
				allowed = append(allowed, "mcp__"+s.Name) // tên server đứng một mình là cấp mọi tool của server đó
			}
		}
		// Server được chọn riêng từng tool: chỉ cấp các tool đó, và cấm đích danh các tool còn lại để chúng không
		// nằm trong phiên.
		if allow, deny := mcpToolRules(req.MCPServers); len(allow)+len(deny) > 0 {
			path, remove, err := writeToolSettings(allow, deny)
			if err != nil {
				return Result{}, fmt.Errorf("không ghi được danh sách tool của MCP server: %w", err)
			}
			defer remove()
			args = append(args, "--settings", path)
		}
	}
	if len(configs) > 0 {
		args = append(args, "--mcp-config")
		args = append(args, configs...)
	}
	if req.Chrome {
		args = append(args, "--chrome")
		allowed = append(allowed, chromeTools)
	}
	if len(allowed) > 0 {
		args = append(args, "--allowedTools", strings.Join(allowed, ","))
	}
	if len(req.DeniedTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(req.DeniedTools, ","))
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
		if req.ForkSession {
			args = append(args, "--fork-session")
		}
	}
	for _, dir := range req.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	prompt := req.Prompt
	if req.OneShot {
		// Lượt hỏi đáp một lần: không lưu phiên, không nạp skill và lệnh, và lời dặn của workbench thay hẳn lời dặn mặc
		// định của Claude Code (vốn dài cả chục nghìn token). Lời dặn đi qua file vì chữ nhiều dòng không an toàn trên
		// dòng lệnh của Windows.
		args = append(args, "--disable-slash-commands", "--no-session-persistence")
		if req.System != "" {
			path, remove, err := writeSystemPrompt(req.System)
			if err != nil {
				return Result{}, fmt.Errorf("không ghi được lời dặn cho Claude Code: %w", err)
			}
			defer remove()
			args = append(args, "--system-prompt-file", path)
		}
	}
	switch {
	case req.OneShot: // lời dặn đã đi qua --system-prompt-file
	case req.Compact:
		// Lượt tóm gọn bấm tay: lệnh /compact của Claude Code chạy được ở chế độ headless trên phiên nối lại.
		if req.SessionID == "" {
			return Result{}, errors.New("Phiên chưa có gì để tóm gọn.")
		}
		prompt = "/compact " + cmp.Or(req.CompactFocus, compactFocus)
	case req.System != "" && req.SessionID == "":
		// Lời dặn đi cùng tin nhắn đầu qua stdin thay vì qua tham số dòng lệnh: chữ nhiều dòng, có dấu nháy không an toàn
		// khi `claude` trên Windows là một file .cmd.
		prompt = req.System + "\n\n---\n\n" + prompt
	}

	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	cmd := command(runCtx, bin, args...)
	cmd.Dir = req.Workdir
	cmd.Env = os.Environ()
	if req.MCPConfig != "" {
		// Tool call_crew chờ cả một cụm khác chạy xong, có thể nhiều phút.
		cmd.Env = append(cmd.Env, "MCP_TOOL_TIMEOUT=3600000")
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("không chạy được %s: %w", bin, err)
	}

	res := Result{SessionID: req.SessionID}
	if req.ForkSession {
		// Phiên gốc là của task khác: chỉ nhận id của phiên mới do Claude Code báo về, không bao giờ trả lại id phiên gốc.
		res.SessionID = ""
	}
	perMessage := map[string]claudeUsage{} // usage theo id tin nhắn, để không cộng trùng khi một tin nhắn phát nhiều sự kiện
	// Số token ra trong sự kiện assistant được chụp lúc tin nhắn mới bắt đầu nên thấp hơn thực tế; con số đúng chỉ có
	// ở sự kiện result cuối cùng. Trong lúc chạy (và khi bị dừng giữa chừng) thì ước lượng thêm từ độ dài nội dung
	// đã sinh ra, khoảng 4 byte mỗi token, để trần token không bị tính thiếu.
	written := map[string]int{}
	var final *claudeEvent
	// Ngữ cảnh của phiên = mọi token vào của lần gọi model gần nhất cộng phần model vừa viết ra.
	var contextTokens int64
	model, started, compacted := "", false, false
	// Lời báo tóm gọn chờ bản tóm tắt: Claude Code phát bản tóm tắt thành một sự kiện user ngay sau compact_boundary.
	pendingCompact := ""
	flushCompact := func(summary string) {
		if pendingCompact == "" {
			return
		}
		content := pendingCompact
		if summary = strings.TrimSpace(summary); summary != "" {
			content += "\n\n" + truncate(summary, 20000)
		}
		pendingCompact = ""
		sink.Event(EventCompact, content)
	}
	progress := func() Usage {
		var u Usage
		for id, m := range perMessage {
			u.Input += m.InputTokens + m.CacheCreationInputTokens
			u.Cached += m.CacheReadInputTokens
			u.Output += max(m.OutputTokens, int64(written[id]/4))
		}
		u.Turns = len(perMessage)
		u.Context = contextTokens
		return u
	}

	rd := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, rerr := rd.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var ev claudeEvent
			if json.Unmarshal(line, &ev) == nil {
				switch ev.Type {
				case "system":
					switch ev.Subtype {
					case "init":
						// Sau mỗi lần tóm gọn Claude Code phát lại sự kiện init; chỉ báo bắt đầu một lần.
						res.SessionID, model = ev.SessionID, ev.Model
						if !started && !req.Compact {
							sink.Event(EventSystem, "Claude Code bắt đầu · model "+ev.Model)
						}
						started = true
					case "compact_boundary":
						flushCompact("")
						compacted = true
						notice := "Ngữ cảnh gần đầy nên Claude Code đã tự tóm gọn phần cũ của phiên"
						if req.Compact || (ev.CompactMetadata != nil && ev.CompactMetadata.Trigger == "manual") {
							notice = "Đã tóm gọn phần cũ của phiên"
						}
						if m := ev.CompactMetadata; m != nil && m.PreTokens > 0 {
							notice += fmt.Sprintf(" (khoảng %s → %s token)", dots(m.PreTokens), dots(m.PostTokens))
							contextTokens = m.PostTokens
						}
						pendingCompact = notice + "."
					}
				case "assistant":
					flushCompact("")
					if ev.Message == nil {
						break
					}
					for _, b := range parseBlocks(ev.Message.Content) {
						written[ev.Message.ID] += len(b.Text) + len(b.Input)
						switch b.Type {
						case "text":
							if strings.TrimSpace(b.Text) != "" {
								sink.Event(EventText, b.Text)
							}
						case "tool_use":
							sink.Event(EventTool, b.Name+" "+truncate(string(b.Input), 2000))
						}
					}
					perMessage[ev.Message.ID] = ev.Message.Usage
					if u := ev.Message.Usage; ev.ParentToolUseID == "" {
						contextTokens = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens + u.OutputTokens
					}
					res.Usage = progress()
					sink.Usage(res.Usage)
					if req.MaxTurns > 0 && res.Usage.Turns > req.MaxTurns {
						stop(ErrMaxTurns)
					}
				case "user":
					if ev.Message == nil {
						break
					}
					if pendingCompact != "" {
						// Bản tóm tắt là một tin nhắn chữ trần; dòng <local-command-stdout> là lời báo của lệnh /compact.
						var text string
						if json.Unmarshal(ev.Message.Content, &text) == nil && !strings.HasPrefix(strings.TrimSpace(text), "<local-command") {
							flushCompact(text)
							break
						}
					}
					for _, b := range parseBlocks(ev.Message.Content) {
						if b.Type == "tool_result" {
							sink.Event(EventToolResult, truncate(blockText(b.Content), 2000))
						}
					}
				case "result":
					flushCompact("")
					e := ev
					final = &e
				}
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				stop(rerr)
			}
			break
		}
	}
	waitErr := cmd.Wait()
	flushCompact("")

	if final != nil {
		// Số liệu ở sự kiện result là số chính thức của cả lần gọi.
		res.Usage = Usage{
			Input:   final.Usage.InputTokens + final.Usage.CacheCreationInputTokens,
			Cached:  final.Usage.CacheReadInputTokens,
			Output:  final.Usage.OutputTokens,
			Cost:    final.TotalCostUSD,
			Turns:   max(final.NumTurns, len(perMessage)),
			Context: contextTokens,
		}
		// Phần của riêng lần gọi này; bản CLI không có trường đó thì đành lấy modelUsage.
		own := final.ModelUsageSince
		if len(own) == 0 {
			own = final.ModelUsage
		}
		if len(final.ModelUsageSince) > 0 {
			// total_cost_usd của phiên nối lại gồm cả các lượt trước, đã được tính ở những lần chạy đó.
			res.Usage.Cost = 0
			for _, m := range own {
				res.Usage.Cost += m.CostUSD
			}
		}
		if final.Usage == (claudeUsage{}) {
			// Lượt chỉ tóm gọn (lệnh /compact) báo usage toàn số 0 dù có gọi model.
			for _, m := range own {
				res.Usage.Input += m.InputTokens + m.CacheCreationInputTokens
				res.Usage.Cached += m.CacheReadInputTokens
				res.Usage.Output += m.OutputTokens
			}
		}
		// Sức chứa ngữ cảnh: của model chính của phiên; không rõ model nào thì lấy số lớn nhất.
		if m, ok := final.ModelUsage[model]; ok && m.ContextWindow > 0 {
			res.Usage.ContextLimit = m.ContextWindow
		} else {
			for _, m := range final.ModelUsage {
				res.Usage.ContextLimit = max(res.Usage.ContextLimit, m.ContextWindow)
			}
		}
		sink.Usage(res.Usage)
		res.Text = final.Result
		if final.SessionID != "" {
			res.SessionID = final.SessionID
		}
	}
	// Phiên cần nối lại không còn: không trả lại id của nó, và báo bằng ErrSessionGone để nơi gọi biết đây là mất phiên
	// chứ không phải một lỗi tạm thời. Sự kiện result lỗi mang lại chính id được yêu cầu nên phải xóa ở đây.
	if req.SessionID != "" && context.Cause(runCtx) == nil && sessionGone(final, stderr.String()) {
		res.SessionID, res.Text = "", ""
		return res, fmt.Errorf("%w (mã phiên %s)", ErrSessionGone, req.SessionID)
	}
	if final == nil {
		// Không có sự kiện result: tiến trình bị dừng giữa chừng (hủy, chạm trần, quá số lượt) hoặc tự lỗi.
		if cause := context.Cause(runCtx); cause != nil {
			return res, cause
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		if req.Effort != "" && strings.Contains(msg, "--effort") {
			// Bản Claude Code cũ chưa có tùy chọn --effort, hoặc không nhận mức đã chọn.
			return res, fmt.Errorf("Claude Code trên máy này không nhận mức effort %q. Hãy cập nhật Claude Code, hoặc vào Cài đặt, sửa provider Claude Code và sửa lại ô Effort (để trống ô đó thì workbench không gửi mức nào). Claude Code báo: %s", req.Effort, truncate(msg, 500))
		}
		return res, fmt.Errorf("claude không trả kết quả: %s", truncate(msg, 2000))
	}
	if final.IsError {
		msg := final.Result
		if msg == "" {
			msg = strings.Join(final.Errors, "; ")
		}
		if msg == "" {
			msg = final.Subtype
		}
		res.Text = ""
		return res, fmt.Errorf("claude báo lỗi: %s", truncate(msg, 2000))
	}
	if req.Compact && !compacted {
		msg := strings.TrimSpace(final.Result)
		if msg == "" {
			msg = "phiên có thể còn quá ngắn"
		}
		return res, fmt.Errorf("Claude Code không tóm gọn phiên này: %s", truncate(msg, 500))
	}
	return res, nil
}

func parseBlocks(raw json.RawMessage) []claudeBlock {
	var blocks []claudeBlock
	if json.Unmarshal(raw, &blocks) == nil {
		return blocks
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return []claudeBlock{{Type: "text", Text: text}}
	}
	return nil
}

// blockText lấy phần văn bản của một tool_result: nội dung có thể là chuỗi hoặc danh sách block.
func blockText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []claudeBlock
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			if p.Type == "text" {
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	return string(raw)
}
