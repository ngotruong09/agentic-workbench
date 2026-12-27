package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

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
	// Trường của sự kiện "result".
	IsError      bool        `json:"is_error"`
	Result       string      `json:"result"`
	NumTurns     int         `json:"num_turns"`
	TotalCostUSD float64     `json:"total_cost_usd"`
	Usage        claudeUsage `json:"usage"`
}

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
			allowed = append(allowed, "mcp__"+s.Name) // tên server đứng một mình là cấp mọi tool của server đó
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
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}
	for _, dir := range req.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	prompt := req.Prompt
	if req.System != "" && req.SessionID == "" {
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
	perMessage := map[string]claudeUsage{} // usage theo id tin nhắn, để không cộng trùng khi một tin nhắn phát nhiều sự kiện
	// Số token ra trong sự kiện assistant được chụp lúc tin nhắn mới bắt đầu nên thấp hơn thực tế; con số đúng chỉ có
	// ở sự kiện result cuối cùng. Trong lúc chạy (và khi bị dừng giữa chừng) thì ước lượng thêm từ độ dài nội dung
	// đã sinh ra, khoảng 4 byte mỗi token, để trần token không bị tính thiếu.
	written := map[string]int{}
	var final *claudeEvent
	progress := func() Usage {
		var u Usage
		for id, m := range perMessage {
			u.Input += m.InputTokens + m.CacheCreationInputTokens
			u.Cached += m.CacheReadInputTokens
			u.Output += max(m.OutputTokens, int64(written[id]/4))
		}
		u.Turns = len(perMessage)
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
					if ev.Subtype == "init" {
						res.SessionID = ev.SessionID
						sink.Event(EventSystem, "Claude Code bắt đầu · model "+ev.Model)
					}
				case "assistant":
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
					res.Usage = progress()
					sink.Usage(res.Usage)
					if req.MaxTurns > 0 && res.Usage.Turns > req.MaxTurns {
						stop(ErrMaxTurns)
					}
				case "user":
					if ev.Message == nil {
						break
					}
					for _, b := range parseBlocks(ev.Message.Content) {
						if b.Type == "tool_result" {
							sink.Event(EventToolResult, truncate(blockText(b.Content), 2000))
						}
					}
				case "result":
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

	if final != nil {
		// Số liệu ở sự kiện result là số chính thức của cả lần gọi.
		res.Usage = Usage{
			Input:  final.Usage.InputTokens + final.Usage.CacheCreationInputTokens,
			Cached: final.Usage.CacheReadInputTokens,
			Output: final.Usage.OutputTokens,
			Cost:   final.TotalCostUSD,
			Turns:  max(final.NumTurns, len(perMessage)),
		}
		sink.Usage(res.Usage)
		res.Text = final.Result
		if final.SessionID != "" {
			res.SessionID = final.SessionID
		}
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
		return res, fmt.Errorf("claude không trả kết quả: %s", truncate(msg, 2000))
	}
	if final.IsError {
		msg := final.Result
		if msg == "" {
			msg = final.Subtype
		}
		res.Text = ""
		return res, fmt.Errorf("claude báo lỗi: %s", truncate(msg, 2000))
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
