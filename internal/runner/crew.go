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
	"path/filepath"
	"runtime"
	"sync"
)

// Crew chạy task bằng một cụm agent CrewAI: mỗi lần chạy là một tiến trình Python riêng (crew/run_crew.py),
// nhận đặc tả qua stdin và báo sự kiện qua stdout, mỗi dòng một JSON.
type Crew struct {
	Dir    string // thư mục crew của workbench, chứa run_crew.py và .venv
	Python string // rỗng = python trong .venv của Dir
}

// CrewSpec là định nghĩa cụm gửi cho tiến trình Python.
type CrewSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Agents      []CrewAgentSpec `json:"agents"`
	Steps       []CrewStepSpec  `json:"steps"`
}

type CrewAgentSpec struct {
	Key       string   `json:"key"`
	Role      string   `json:"role"`
	Goal      string   `json:"goal"`
	Backstory string   `json:"backstory"`
	Model     string   `json:"model"` // rỗng = Request.Model
	Tools     []string `json:"tools"` // nhóm quyền: read, write, commands
}

type CrewStepSpec struct {
	Agent          string `json:"agent"`
	Description    string `json:"description"`
	ExpectedOutput string `json:"expectedOutput"`
	Rounds         int    `json:"rounds,omitempty"` // > 0: bước chấm, với số vòng sửa tối đa
}

// A2ASpec cho tiến trình của cụm biết nó được giao việc sang những cụm nào và gọi chúng ở đâu (giao thức A2A).
type A2ASpec struct {
	URL   string    `json:"url"`   // địa chỉ gốc; cụm có id N nằm ở URL/N
	Token string    `json:"token"` // chỉ dùng được trong lần chạy này
	Peers []A2APeer `json:"peers"`
}

type A2APeer struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// crewInput là đặc tả một lần chạy, đúng các trường run_crew.py đọc.
type crewInput struct {
	Workdir       string    `json:"workdir"`
	Prompt        string    `json:"prompt"`
	BaseURL       string    `json:"baseUrl"`
	APIKey        string    `json:"apiKey"`
	Model         string    `json:"model"`
	MaxTurns      int       `json:"maxTurns"` // số lượt tối đa của mỗi agent
	AllowCommands bool      `json:"allowCommands"`
	Crew          *CrewSpec `json:"crew"`
	A2A           *A2ASpec  `json:"a2a,omitempty"`
	Claude        *crewLLM  `json:"claude,omitempty"` // khác nil: mỗi bước chạy bằng Claude Code qua workbench
}

// crewLLM là nơi tiến trình của cụm gọi về workbench để chạy một bước bằng Claude Code.
type crewLLM struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type crewLine struct {
	Type    string `json:"type"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
	Input   int64  `json:"input"`
	Cached  int64  `json:"cached"`
	Output  int64  `json:"output"`
	Turns   int    `json:"turns"`
	OK      bool   `json:"ok"`
	Text    string `json:"text"`
	Error   string `json:"error"`
	Unmet   bool   `json:"unmet"`
}

var crewEventKinds = map[string]bool{
	EventText: true, EventTool: true, EventToolResult: true, EventSystem: true, EventStep: true, EventError: true,
}

func (c Crew) paths() (python, script string, err error) {
	script = filepath.Join(c.Dir, "run_crew.py")
	python = c.Python
	if python == "" {
		python = filepath.Join(c.Dir, ".venv", "bin", "python")
		if runtime.GOOS == "windows" {
			python = filepath.Join(c.Dir, ".venv", "Scripts", "python.exe")
		}
	}
	for _, path := range []string{script, python} {
		if _, serr := os.Stat(path); serr != nil {
			return "", "", fmt.Errorf("Chưa cài môi trường chạy cụm agent (không thấy %s). Vào trang Cụm agent bấm Cài môi trường, hoặc mở terminal tại thư mục %s rồi chạy: uv sync", path, c.Dir)
		}
	}
	return python, script, nil
}

// MCPServerName là tên server MCP mà workbench nạp vào phiên Claude Code của một agent trong cụm.
const MCPServerName = "workbench"

// CallCrewTool là tên tool giao việc sang cụm khác, như Claude Code nhìn thấy.
const CallCrewTool = "mcp__" + MCPServerName + "__call_crew"

// MCPConfig ghi file cấu hình MCP để phiên Claude Code của một agent trong cụm có tool call_crew (giao việc sang các
// cụm trong a2a). File chứa token của lần chạy nên nằm trong thư mục tạm của người dùng và phải được xóa bằng hàm
// trả về khi phiên kết thúc.
func (c Crew) MCPConfig(a2a A2ASpec) (path string, remove func(), err error) {
	python, _, err := c.paths()
	if err != nil {
		return "", nil, err
	}
	spec, err := json.Marshal(a2a)
	if err != nil {
		return "", nil, err
	}
	config, err := json.Marshal(map[string]any{"mcpServers": map[string]any{MCPServerName: map[string]any{
		"command": python,
		"args":    []string{"-I", "-X", "utf8", filepath.Join(c.Dir, "call_crew_mcp.py")},
		"env":     map[string]string{"WORKBENCH_A2A": string(spec)},
	}}})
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

// Check báo lỗi (kèm cách khắc phục) khi môi trường chạy cụm agent chưa được cài.
func (c Crew) Check() error {
	_, _, err := c.paths()
	return err
}

func (c Crew) Run(ctx context.Context, req Request, sink Sink) (Result, error) {
	if req.Crew == nil {
		return Result{}, errors.New("task không có định nghĩa cụm agent")
	}
	python, script, err := c.paths()
	if err != nil {
		return Result{}, err
	}
	in := crewInput{
		Workdir: req.Workdir, Prompt: req.Prompt, BaseURL: req.BaseURL, APIKey: req.APIKey, Model: req.Model,
		MaxTurns: req.MaxTurns, AllowCommands: req.AllowCommands, Crew: req.Crew, A2A: req.A2A,
	}
	if req.CrewClaudeURL != "" {
		if req.A2A == nil || req.A2A.Token == "" {
			return Result{}, errors.New("cụm chạy bằng Claude Code cần token của lần chạy")
		}
		in.Claude = &crewLLM{URL: req.CrewClaudeURL, Token: req.A2A.Token}
		if len(req.A2A.Peers) == 0 {
			in.A2A = nil
		}
	}
	input, err := json.Marshal(in)
	if err != nil {
		return Result{}, err
	}

	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	// -I: Python không thêm thư mục hiện tại (worktree, nơi agent ghi file) vào đường nạp mô-đun và bỏ qua biến PYTHON*.
	cmd := command(runCtx, python, "-I", "-X", "utf8", script)
	cmd.Dir = req.Workdir
	cmd.Env = os.Environ()
	cmd.Stdin = bytes.NewReader(input)
	stderr := &tailBuffer{max: 8000}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("không chạy được %s: %w", python, err)
	}

	var res Result
	var final *crewLine
	rd := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, rerr := rd.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var ev crewLine
			if json.Unmarshal(line, &ev) == nil {
				switch ev.Type {
				case "event":
					if crewEventKinds[ev.Kind] {
						sink.Event(ev.Kind, ev.Content)
					}
				case "usage":
					res.Usage = Usage{
						Input: ev.Input, Cached: ev.Cached, Output: ev.Output, Turns: ev.Turns,
						Cost: float64(ev.Input+ev.Cached)*req.PriceIn/1e6 + float64(ev.Output)*req.PriceOut/1e6,
					}
					sink.Usage(res.Usage)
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

	if final == nil {
		// Không có dòng result: tiến trình bị dừng giữa chừng (hủy, chạm trần) hoặc tự lỗi trước khi kịp báo.
		if cause := context.Cause(runCtx); cause != nil {
			return res, cause
		}
		msg := stderr.String()
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		return res, fmt.Errorf("cụm agent không trả kết quả: %s", truncate(msg, 2000))
	}
	if !final.OK {
		return res, fmt.Errorf("cụm agent báo lỗi: %s", truncate(final.Error, 2000))
	}
	res.Text, res.Unmet = final.Text, final.Unmet
	return res, nil
}

// tailBuffer giữ lại phần cuối của những gì được ghi vào, để thông báo lỗi không phình theo log của thư viện.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if extra := len(b.buf) - b.max; extra > 0 {
		b.buf = b.buf[extra:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(bytes.TrimSpace(bytes.ToValidUTF8(b.buf, []byte("?"))))
}
