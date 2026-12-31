// Package runner chạy một lượt làm việc của agent trong thư mục của task.
// Có ba cách chạy: gọi thẳng Claude Code (`claude -p`), tự chạy vòng lặp agent trên một endpoint chuẩn OpenAI,
// hoặc chạy một cụm agent CrewAI (cũng trên endpoint chuẩn OpenAI).
package runner

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Loại sự kiện ghi vào log của lần chạy.
const (
	EventText       = "text"        // lời của agent
	EventTool       = "tool"        // agent gọi tool
	EventToolResult = "tool_result" // kết quả tool
	EventSystem     = "system"      // thông tin từ workbench hoặc runner
	EventStep       = "step"        // cụm agent: bắt đầu một bước, dòng đầu là "Bước i/n · vai trò"
	EventCompact    = "compact"     // ngữ cảnh của phiên vừa được tóm gọn: dòng đầu là lời báo, sau một dòng trống là bản tóm tắt (nếu có)
	EventError      = "error"
)

// ErrMaxTurns trả về khi lần chạy vượt số lượt cho phép.
var ErrMaxTurns = errors.New("vượt số lượt tối đa của một lần chạy")

// Usage là mức dùng cộng dồn của một lần chạy.
type Usage struct {
	Input  int64 // token vào không tính phần đọc từ cache
	Cached int64 // token vào đọc từ cache
	Output int64
	Cost   float64
	Turns  int

	// Hai số dưới không cộng dồn: chúng tả ngữ cảnh của phiên ở lần gọi model gần nhất. 0 = chưa biết.
	Context      int64 // số token đang nằm trong ngữ cảnh
	ContextLimit int64 // sức chứa ngữ cảnh của model (Claude Code) hoặc giới hạn đặt cho provider (chuẩn OpenAI)
}

type Request struct {
	Workdir       string
	Prompt        string
	Model         string
	Effort        string // Claude Code: mức effort (low, medium, high, ...); rỗng = không gửi, Claude Code tự quyết
	MaxTurns      int
	AllowCommands bool // provider chuẩn OpenAI: có thêm tool run_command (lệnh shell tùy ý)
	AllTools      bool // Claude Code: cấp sẵn mọi tool (shell, web, agent con...) để không bị từ chối giữa chừng
	Chrome        bool // Claude Code: bật Claude in Chrome và cấp sẵn các tool trình duyệt

	ReadOnly bool // provider chuẩn OpenAI: chỉ có tool đọc và tìm kiếm (bước lập plan, phiên chat)

	// Extra là các tool workbench cấp thêm cho phiên chạy trên provider chuẩn OpenAI, ngoài bộ tool đọc và sửa file.
	Extra []ExtraTool

	// System là lời dặn riêng cho phiên, dùng cho phiên chat thay cho vai "agent làm việc một mình". Provider chuẩn
	// OpenAI: thay lời dặn hệ thống mặc định. Claude Code: đặt trước tin nhắn đầu của phiên mới. Phiên nối lại thì đã có.
	System string
	// OneShot: một lượt hỏi đáp ngắn không dùng tool và không nối phiên (ví dụ viết lại một đoạn chữ). System thay hẳn
	// lời dặn mặc định. Claude Code: không lưu phiên ra đĩa, không nạp skill và lệnh, để lượt gọi nhẹ và rẻ nhất có thể;
	// người gọi đặt Tools là danh sách rỗng. Provider chuẩn OpenAI: không gửi kèm tool nào.
	OneShot bool
	// AddDirs là các thư mục ngoài Workdir mà Claude Code được đọc thêm (--add-dir), ví dụ nơi lưu file đính kèm.
	AddDirs []string

	// Claude Code: giới hạn và mở rộng bộ tool của phiên.
	Tools       []string    // khác nil: phiên chỉ có đúng các tool dựng sẵn này (kể cả danh sách rỗng), thay cho AllTools
	ExtraTools  []string    // tool cấp sẵn thêm, đúng cú pháp --allowedTools, ví dụ "Bash(git *)"
	DeniedTools []string    // tool bị cấm (--disallowedTools)
	MCPConfig   string      // file cấu hình MCP nạp thêm cho phiên; rỗng = không có
	MCPTools    []string    // tên tool MCP của MCPConfig được cấp sẵn
	MCPServers  []MCPServer // MCP server của task: runner tự ghi file cấu hình tạm và cấp sẵn tool của chúng

	Crew          *CrewSpec // cụm agent: định nghĩa cụm cần chạy
	A2A           *A2ASpec  // cụm agent: token của lần chạy và các cụm khác mà cụm này được giao việc sang; nil = không có
	CrewClaudeURL string    // cụm agent chạy bằng Claude Code: nơi tiến trình của cụm gọi về để chạy một bước

	SessionID   string // Claude Code: id phiên để nối lại
	SessionData string // OpenAI: lịch sử tin nhắn (JSON) của các lần chạy trước
	// ForkSession (Claude Code): nối lại SessionID nhưng ghi tiếp sang một phiên mới (--fork-session). Phiên gốc giữ
	// nguyên, Result.SessionID là id của phiên mới. Dùng khi một task nối tiếp phiên của task khác.
	ForkSession bool

	// Compact: lượt này chỉ tóm gọn ngữ cảnh của phiên đang có (SessionID hoặc SessionData), không gửi Prompt. Dùng cho
	// nút "Tóm gọn" của phiên chat, và cho task tóm gọn bản sao phiên của task trước rồi mới làm (đi cùng ForkSession).
	Compact bool
	// CompactFocus (Claude Code): lời dặn giữ lại gì khi tóm gọn; rỗng = lời dặn dành cho phiên chat.
	CompactFocus string
	// ContextLimit là giới hạn ngữ cảnh (token) của provider chuẩn OpenAI; 0 = DefaultContextLimit. Lịch sử gửi đi vượt
	// khoảng 70% con số này thì runner tự tóm gọn phần cũ. Claude Code tự lo việc đó nên không dùng trường này.
	ContextLimit int64

	// Dùng cho endpoint chuẩn OpenAI và cụm agent.
	BaseURL  string
	APIKey   string
	PriceIn  float64 // giá mỗi 1 triệu token vào
	PriceOut float64 // giá mỗi 1 triệu token ra
}

// ExtraTool là một tool do workbench tự chạy cho agent trên provider chuẩn OpenAI (ví dụ các tool xem và quản lý task
// của phiên chat). Call nhận tham số dạng JSON và trả về chữ để đưa lại cho model, kể cả khi lỗi.
type ExtraTool struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON Schema của tham số
	Call        func(ctx context.Context, args string) string
}

// MCPServer là một MCP server nạp vào phiên Claude Code. Config đúng dạng một mục trong "mcpServers" của file
// cấu hình MCP: {"command", "args", "env"} hoặc {"type", "url", "headers"}.
type MCPServer struct {
	Name   string
	Config map[string]any
	// Tools khác nil: phiên chỉ được dùng các tool này của server (tên như server tự đặt); nil: mọi tool của server.
	Tools []string
	// Hidden là các tool còn lại của server mà workbench biết tên. Chúng bị cấm đích danh, nhờ đó Claude Code bỏ hẳn
	// khỏi phiên và không tốn token cho phần mô tả. Tool không được chọn mà cũng không nằm ở đây thì agent vẫn thấy,
	// nhưng gọi sẽ bị từ chối.
	Hidden []string
}

// SplitTools tách danh sách tool do người dùng nhập, cách nhau bằng dấu phẩy hoặc xuống dòng. Dấu phẩy trong ngoặc
// đơn thuộc về quy tắc của tool, ví dụ "Bash(git log, git diff)".
func SplitTools(s string) []string {
	out := []string{}
	depth, start := 0, 0
	flush := func(end int) {
		if part := strings.TrimSpace(s[start:end]); part != "" {
			out = append(out, part)
		}
	}
	for i, r := range s {
		switch {
		case r == '(':
			depth++
		case r == ')' && depth > 0:
			depth--
		case (r == ',' && depth == 0) || r == '\n':
			flush(i)
			start = i + 1
		}
	}
	flush(len(s))
	return out
}

// Sink nhận log và mức dùng trong lúc chạy. Usage luôn là số cộng dồn từ đầu lần chạy.
type Sink interface {
	Event(kind, content string)
	Usage(u Usage)
}

// Result được trả về kể cả khi có lỗi, để phiên và mức dùng đã phát sinh không bị mất.
type Result struct {
	Text        string
	SessionID   string
	SessionData string
	Usage       Usage
	// Unmet: cụm agent có bước chấm, và bước đó vẫn ghi CHƯA ĐẠT khi cụm dừng vì hết số vòng sửa.
	Unmet bool
}

type Runner interface {
	Run(ctx context.Context, req Request, sink Sink) (Result, error)
}

// command tạo tiến trình con bị dừng cả cây tiến trình khi ctx bị hủy.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error {
		if runtime.GOOS == "windows" {
			// Process.Kill trên Windows chỉ dừng tiến trình cha; agent hay sinh tiến trình con (shell, test).
			if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() == nil {
				return nil
			}
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && cut < len(s) && s[cut]&0xC0 == 0x80 { // không cắt giữa một ký tự UTF-8
		cut--
	}
	return s[:cut] + "\n… (đã cắt bớt, còn " + strconv.Itoa(len(s)-cut) + " byte)"
}
