package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"workbench/internal/runner"
)

// Tiến độ của một lần chạy: agent đang ở bước nào, đang làm gì, lần cuối có động tĩnh là khi nào. Người dùng nhìn vào
// đây để biết một lần chạy lâu là đang làm thật hay đã kẹt, và workbench dựa vào đây để cảnh báo:
//   - im lặng: không có sự kiện nào trong StallMinutes phút (run.stalled);
//   - lặp: agent gọi y hệt một thao tác LoopRepeats lần liên tiếp (run.looping).
//
// Mỗi loại chỉ cảnh báo một lần cho một lần chạy, và workbench không tự dừng agent: một lệnh build hay test dài cũng
// im lặng như một agent bị treo, nên quyết định dừng là của người dùng.

// progress là tiến độ engine ghi nhận cho một lần chạy; được bảo vệ bằng job.mu.
type progress struct {
	started   time.Time
	lastEvent time.Time
	step      int    // bước đang chạy của cụm agent, 0 nếu chưa có bước nào hoặc task giao cho một agent
	steps     int    // tổng số bước của cụm
	role      string // vai trò của agent đang chạy bước đó
	doing     string // việc gần nhất, đã viết thành chữ cho người đọc
	lastTool  string // lời gọi tool gần nhất, để đếm số lần lặp liên tiếp
	repeats   int

	warnedStall, warnedLoop bool
}

// Progress là tiến độ của task đang chạy, trả cho giao diện, Telegram và cổng MCP.
type Progress struct {
	RunID       int64     `json:"runId"`
	StartedAt   time.Time `json:"startedAt"`
	LastEventAt time.Time `json:"lastEventAt"`
	Step        int       `json:"step"`  // 0: task giao cho một agent, hoặc cụm chưa vào bước nào
	Steps       int       `json:"steps"` // 0: task giao cho một agent
	Role        string    `json:"role"`
	Doing       string    `json:"doing"`
	Turns       int       `json:"turns"`
	Tokens      int64     `json:"tokens"`  // token mới của lần chạy này (vào không tính cache, cộng ra)
	Stalled     bool      `json:"stalled"` // đang im lặng quá ngưỡng
	Looping     bool      `json:"looping"` // đang lặp một thao tác quá ngưỡng
	Repeats     int       `json:"repeats"` // số lần liên tiếp của thao tác gần nhất
	// Ngưỡng im lặng (phút) của lần chạy này; 0 = không canh.
	StallMinutes int `json:"stallMinutes"`
}

// stepRe khớp dòng mở đầu một bước của cụm nhận task: "Bước i/n · vai trò". Bước của cụm được gọi sang mang tên cụm đó
// ở đầu dòng nên không khớp, và không làm lệch số bước của cụm chính.
var stepRe = regexp.MustCompile(`^Bước (\d+)/(\d+) · (.+)$`)

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return s
}

// toolKey rút một lời gọi tool ("Tên {tham số}") về dạng để so hai lời gọi có giống nhau không. Lời mô tả agent viết
// kèm lệnh ("description") đổi theo từng lần gọi dù lệnh y hệt, nên được bỏ ra trước khi so.
func toolKey(content string) string {
	name, args, ok := strings.Cut(strings.TrimSpace(content), " ")
	if !ok {
		return content
	}
	var m map[string]any
	if json.Unmarshal([]byte(args), &m) != nil {
		return content
	}
	if _, has := m["description"]; !has {
		return content
	}
	delete(m, "description")
	b, err := json.Marshal(m)
	if err != nil {
		return content
	}
	return name + " " + string(b)
}

// track ghi nhận một sự kiện của lần chạy vào tiến độ. Trả về lời cảnh báo nếu sự kiện này làm agent chạm ngưỡng lặp.
func (j *job) track(kind, content string) (warning string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := &j.prog
	p.lastEvent = j.e.now()
	line := clip(firstLine(content), 120)
	switch kind {
	case runner.EventStep:
		if m := stepRe.FindStringSubmatch(firstLine(content)); m != nil {
			p.step, _ = strconv.Atoi(m[1])
			p.steps, _ = strconv.Atoi(m[2])
			p.role = m[3]
			p.doing = "bắt đầu bước"
		} else {
			p.doing = line
		}
	case runner.EventTool:
		p.doing = "gọi " + line
		if key := toolKey(content); key == p.lastTool {
			p.repeats++
		} else {
			p.lastTool, p.repeats = key, 1
		}
		if n := j.set.LoopRepeats; n > 0 && p.repeats >= n && !p.warnedLoop {
			p.warnedLoop = true
			return fmt.Sprintf("Lần chạy #%d có thể đang lặp: agent gọi cùng một thao tác %d lần liên tiếp (%s). Workbench không tự dừng: bạn xem log rồi quyết định dừng hay để chạy tiếp.",
				j.run.ID, p.repeats, line)
		}
	case runner.EventToolResult:
		p.doing = "chờ model sau khi tool trả kết quả"
	case runner.EventText:
		p.doing = "viết trả lời"
	case runner.EventError:
	default:
		if line != "" {
			p.doing = line
		}
	}
	return ""
}

// Progress trả về tiến độ của task đang chạy; nil nếu task không có lần chạy nào đang diễn ra.
func (e *Engine) Progress(taskID int64) *Progress {
	e.mu.Lock()
	j := e.jobs[taskID]
	e.mu.Unlock()
	if j == nil {
		return nil
	}
	now := e.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	p, u := j.prog, j.totalLocked()
	out := &Progress{
		RunID: j.run.ID, StartedAt: p.started, LastEventAt: p.lastEvent, Step: p.step, Steps: p.steps, Role: p.role, Doing: p.doing,
		Turns: u.Turns, Tokens: u.Input + u.Output, Repeats: p.repeats, StallMinutes: j.set.StallMinutes,
	}
	if j.crew != nil && out.Steps == 0 {
		out.Steps = len(j.crew.Steps)
	}
	if out.Doing == "" {
		out.Doing = "đang khởi động"
	}
	out.Stalled = j.stalledLocked(now)
	out.Looping = j.set.LoopRepeats > 0 && p.repeats >= j.set.LoopRepeats
	return out
}

// stalledLocked cho biết lần chạy có đang im lặng quá ngưỡng không.
func (j *job) stalledLocked(now time.Time) bool {
	limit := time.Duration(j.set.StallMinutes) * time.Minute
	return limit > 0 && now.Sub(j.prog.lastEvent) >= limit
}

// watch canh các lần chạy đang diễn ra và cảnh báo, mỗi lần chạy một lần, khi nó im lặng quá ngưỡng.
func (e *Engine) watch(ctx context.Context) {
	now := e.now()
	e.mu.Lock()
	jobs := make([]*job, 0, len(e.jobs))
	for _, j := range e.jobs {
		jobs = append(jobs, j)
	}
	e.mu.Unlock()
	for _, j := range jobs {
		j.mu.Lock()
		warn := j.stalledLocked(now) && !j.prog.warnedStall
		doing := j.prog.doing
		if warn {
			j.prog.warnedStall = true
		}
		j.mu.Unlock()
		if !warn {
			continue
		}
		if doing == "" {
			doing = "chưa có sự kiện nào"
		}
		e.log(ctx, "run.stalled", &j.task.ID, fmt.Sprintf(
			"Lần chạy #%d không có động tĩnh nào trong %d phút (việc gần nhất: %s). Agent có thể đang kẹt, hoặc đang chạy một lệnh dài như build hay test. Workbench không tự dừng: bạn xem log rồi quyết định dừng hay để chạy tiếp.",
			j.run.ID, j.set.StallMinutes, doing))
	}
}
