// Package engine điều phối việc chạy task: hàng chờ, phụ thuộc, trần token, worktree, duyệt kết quả và lịch định kỳ.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"workbench/internal/applog"
	"workbench/internal/gitx"
	"workbench/internal/runner"
	"workbench/internal/skills"
	"workbench/internal/store"
)

// Error là lỗi do thao tác không hợp lệ ở trạng thái hiện tại; thông điệp hiển thị thẳng cho người dùng.
type Error string

func (e Error) Error() string { return string(e) }

func errorf(format string, args ...any) error { return Error(fmt.Sprintf(format, args...)) }

var (
	errUserCancel = errors.New("Bạn đã dừng agent.")
	errTaskCap    = errors.New("Đã chạm trần token của task nên lần chạy bị dừng.")
	errDailyCap   = errors.New("Đã chạm trần token trong ngày nên lần chạy bị dừng.")
)

const (
	errAgentOnly = Error("Thao tác này chỉ dành cho task giao cho agent hoặc cụm agent. Task bạn tự làm thì chuyển trạng thái hoặc xóa.")
	errHumanOnly = Error("Task này giao cho agent hoặc cụm agent nên trạng thái đổi theo lần chạy. Hãy dùng Chạy, Hủy, Duyệt plan, Nhận kết quả, Mở lại hoặc Bỏ.")
)

const interruptedMsg = "Workbench bị tắt khi task đang chạy."

type Engine struct {
	st      *store.Store
	dataDir string
	runners map[string]runner.Runner
	now     func() time.Time
	tick    time.Duration
	wake    chan struct{}
	wg      sync.WaitGroup
	gitMu   sync.Mutex // mỗi lúc chỉ một thao tác merge hoặc gỡ worktree (task cũ còn worktree riêng)
	// queueMu giữ trong lúc vòng điều phối chọn task để cho chạy, và trong lúc đổi phiên nối tiếp của một task đang chờ
	// lượt. Nhờ đó task không bắt đầu chạy đúng lúc cấu hình nối phiên của nó mới ghi được một nửa.
	queueMu sync.Mutex

	mu     sync.Mutex
	active map[int64]context.CancelCauseFunc // task đang chạy → hàm dừng
	jobs   map[int64]*job                    // task đang chạy → lần chạy của nó, để xem tiến độ và canh lúc nó im lặng
	causes map[int64]string                  // lý do xếp hàng của task, dùng khi tạo lần chạy
	direct map[int64]int64                   // project đang có task chạy ngay trong thư mục của nó → task đó
	paused string
	a2aURL string // địa chỉ gốc các cụm trên server này; rỗng = cụm không gọi được nhau
	llmURL string // nơi tiến trình của cụm gọi về để chạy một bước bằng Claude Code
	mcpURL string // MCP server của workbench trên server này; rỗng = phiên chat Claude Code không có tool workbench
	// chatTools trả về các tool workbench cho phiên chat chạy trên provider chuẩn OpenAI; nil = không có.
	chatTools func(chatID int64) []runner.ExtraTool
	scopes    map[string]*callScope             // token của cụm đang chạy → quyền giao việc của nó
	chats     map[int64]context.CancelCauseFunc // phiên chat đang có agent trả lời → hàm dừng lượt đó
	root      context.Context                   // context của Start: lượt chat sống theo nó chứ không theo request HTTP

	skills *skills.Library         // thư viện skill, nằm cạnh database
	open   func(path string) error // mở một thư mục bằng trình quản lý file của máy
	vscode func(path string) error // mở một thư mục bằng VS Code
	// terminal mở một cửa sổ lệnh mới ở một thư mục và chạy một chương trình trong đó.
	terminal func(dir, program string, args ...string) error
	notify   atomic.Pointer[func(Event)] // nơi nhận mọi sự kiện ghi vào nhật ký, xem SetNotify
}

// New tạo engine. dataDir là nơi đặt thư viện skill (và worktree của các task cũ); runners ánh xạ loại provider sang cách chạy.
func New(st *store.Store, dataDir string, runners map[string]runner.Runner) (*Engine, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	return &Engine{
		st: st, dataDir: abs, runners: runners,
		now: time.Now, tick: 2 * time.Second,
		wake:   make(chan struct{}, 1),
		active: map[int64]context.CancelCauseFunc{},
		jobs:   map[int64]*job{},
		causes: map[int64]string{},
		direct: map[int64]int64{},
		scopes: map[string]*callScope{},
		chats:  map[int64]context.CancelCauseFunc{},
		skills: &skills.Library{Dir: filepath.Join(abs, "skills")},
		open:   openFolder,
		vscode: openInVSCode, terminal: openTerminal,
	}, nil
}

// Start dọn các lần chạy dang dở từ lần mở trước rồi chạy vòng điều phối cho tới khi ctx bị hủy.
func (e *Engine) Start(ctx context.Context) error {
	n, err := e.st.FailInterrupted(ctx, interruptedMsg)
	if err != nil {
		return err
	}
	if n > 0 {
		e.log(ctx, "run.interrupted", nil, fmt.Sprintf("%d task đang chạy dở khi workbench bị tắt đã được đánh dấu lỗi.", n))
	}
	if err := e.st.FailInterruptedChats(ctx, errChatShutdown.Error()); err != nil {
		return err
	}
	e.mu.Lock()
	e.root = ctx
	e.mu.Unlock()
	e.skipMissedSchedules(ctx)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		ticker := time.NewTicker(e.tick)
		defer ticker.Stop()
		for {
			e.Tick(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-e.wake:
			}
		}
	}()
	return nil
}

// Wait chờ vòng điều phối và mọi lần chạy kết thúc (sau khi ctx của Start bị hủy).
func (e *Engine) Wait() { e.wg.Wait() }

// Busy đếm việc đang chạy dở trong tiến trình này: số task có agent đang chạy và số phiên chat có agent đang trả lời.
// Tắt workbench lúc này thì các việc đó bị dừng giữa chừng.
func (e *Engine) Busy() (tasks, chats int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.active), len(e.chats)
}

// Tick chạy một vòng điều phối: kích hoạt lịch tới hạn và các task tới giờ bắt đầu, rồi khởi chạy các task trong hàng chờ.
func (e *Engine) Tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	e.fireSchedules(ctx)
	e.startDue(ctx)
	e.dispatch(ctx)
	e.watch(ctx)
}

func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Event là một sự kiện engine vừa ghi vào nhật ký hoạt động.
type Event struct {
	Kind    string
	TaskID  *int64
	Message string
}

// SetNotify đăng ký hàm nhận mọi sự kiện engine ghi vào nhật ký (ví dụ để báo ra kênh khác). Hàm được gọi ngay trong
// luồng đang xử lý task nên phải trả về ngay, không chờ mạng hay database.
func (e *Engine) SetNotify(fn func(Event)) { e.notify.Store(&fn) }

func (e *Engine) log(ctx context.Context, kind string, taskID *int64, msg string) {
	if err := e.st.AddActivity(context.WithoutCancel(ctx), kind, taskID, msg); err != nil {
		log.Printf("ghi nhật ký: %v", err)
	}
	if fn := e.notify.Load(); fn != nil {
		(*fn)(Event{Kind: kind, TaskID: taskID, Message: msg})
	}
}

func (e *Engine) dayStart() time.Time {
	now := e.now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func (e *Engine) setPaused(ctx context.Context, reason string) {
	e.mu.Lock()
	was := e.paused
	e.paused = reason
	e.mu.Unlock()
	if reason != "" && was == "" {
		e.log(ctx, "cap.daily", nil, reason)
	}
}

func (e *Engine) activeCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.active)
}

// ---------- Hàng chờ ----------

func (e *Engine) dispatch(ctx context.Context) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	queued, err := e.st.QueuedTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("đọc hàng chờ: %v", err)
		}
		return
	}
	if len(queued) == 0 {
		e.setPaused(ctx, "")
		return
	}
	set, err := e.st.GetSettings(ctx)
	if err != nil {
		log.Printf("đọc cài đặt: %v", err)
		return
	}
	if set.DailyTokenCap > 0 {
		used, err := e.st.TokensSince(ctx, e.dayStart())
		if err != nil {
			log.Printf("tính token trong ngày: %v", err)
			return
		}
		if used >= set.DailyTokenCap {
			e.setPaused(ctx, fmt.Sprintf("Đã dùng %s / %s token hôm nay. Hàng chờ tạm dừng cho tới ngày mai hoặc khi bạn nâng trần.",
				Num(used), Num(set.DailyTokenCap)))
			return
		}
	}
	e.setPaused(ctx, "")
	for _, t := range queued {
		if e.activeCount() >= max(set.MaxConcurrency, 1) {
			return
		}
		if blocked, err := e.Blocked(ctx, t); err != nil || len(blocked) > 0 {
			continue
		}
		if e.projectBusy(t) {
			continue // agent sửa ngay trong thư mục dự án, nên mỗi dự án chỉ chạy một task một lúc
		}
		if set.TaskTokenCap > 0 && t.Tokens >= set.TaskTokenCap {
			msg := fmt.Sprintf("Task đã dùng %s token, chạm trần %s token cho một task. Nâng trần trong Cài đặt nếu muốn chạy tiếp.", Num(t.Tokens), Num(set.TaskTokenCap))
			e.st.SetTaskStatus(ctx, t.ID, store.StatusFailed, msg)
			e.log(ctx, "cap.task", &t.ID, msg)
			continue
		}
		e.begin(ctx, t, set)
	}
}

// projectBusy cho biết dự án của t đang có một task khác chạy ngay trong thư mục dự án. Task cũ còn worktree riêng thì
// không vướng ai.
func (e *Engine) projectBusy(t store.Task) bool {
	if t.Worktree != "" || t.ProjectID == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, busy := e.direct[*t.ProjectID]
	return busy
}

// Blocked trả về id các task mà t phụ thuộc nhưng chưa hoàn tất.
func (e *Engine) Blocked(ctx context.Context, t store.Task) ([]int64, error) {
	blocked := []int64{}
	if len(t.DependsOn) == 0 {
		return blocked, nil
	}
	statuses, err := e.st.TaskStatuses(ctx, t.DependsOn)
	if err != nil {
		return nil, err
	}
	for _, dep := range t.DependsOn {
		if status, ok := statuses[dep]; ok && status != store.StatusDone {
			blocked = append(blocked, dep)
		}
	}
	return blocked, nil
}

func (e *Engine) fail(ctx context.Context, t store.Task, msg string) {
	e.st.SetTaskStatus(ctx, t.ID, store.StatusFailed, msg)
	e.log(ctx, "run.failed", &t.ID, msg)
}

// begin tạo lần chạy (task chuyển sang running ngay) rồi chạy agent ở goroutine riêng.
func (e *Engine) begin(ctx context.Context, t store.Task, set store.Settings) {
	if t.ProjectID == nil {
		e.fail(ctx, t, "Task chưa có project.")
		return
	}
	project, err := e.st.GetProject(ctx, *t.ProjectID)
	if err != nil {
		e.fail(ctx, t, "Không đọc được project của task: "+err.Error())
		return
	}
	// Task giao cho cụm lấy provider và model từ định nghĩa cụm, đọc lại ở mỗi lần chạy.
	providerID, model, effort, kind, runBy := t.ProviderID, t.Model, t.Effort, "", ""
	var crew *store.Crew
	if t.Assignee == store.AssigneeCrew {
		if t.CrewID == nil {
			e.fail(ctx, t, "Task chưa chọn cụm agent.")
			return
		}
		c, err := e.st.GetCrew(ctx, *t.CrewID)
		if err != nil {
			e.fail(ctx, t, "Không đọc được cụm agent của task: "+err.Error())
			return
		}
		crew, providerID, model, effort, kind, runBy = &c, &c.ProviderID, c.Model, c.Effort, store.KindCrew, "cụm "+c.Name
	}
	if providerID == nil {
		e.fail(ctx, t, "Task chưa có provider.")
		return
	}
	provider, err := e.st.GetProvider(ctx, *providerID)
	if err != nil {
		e.fail(ctx, t, "Không đọc được provider của task: "+err.Error())
		return
	}
	if crew == nil {
		kind, runBy = provider.Kind, provider.Name
	} else if provider.Kind != store.KindOpenAI && provider.Kind != store.KindClaudeCLI {
		e.fail(ctx, t, "Cụm agent cần provider Claude Code hoặc một provider chuẩn OpenAI. Hãy sửa provider của cụm "+crew.Name+".")
		return
	}
	run, ok := e.runners[kind]
	if !ok {
		e.fail(ctx, t, "Workbench chưa hỗ trợ cách chạy "+kind)
		return
	}
	if model == "" && len(provider.Models) > 0 {
		model = provider.Models[0]
	}
	// Mức effort chỉ có với Claude Code: không chọn thì lấy mức đứng đầu danh sách của provider.
	effort = provider.EffortFor(effort)
	with := runBy + " · " + model
	if effort != "" {
		with += " · effort " + effort
	}
	applog.Secret(provider.APIKey)
	comments, err := e.st.ListComments(ctx, t.ID, 0, store.AuthorUser)
	if err != nil {
		e.fail(ctx, t, err.Error())
		return
	}
	lastSeen, err := e.st.LastRunCommentID(ctx, t.ID)
	if err != nil {
		e.fail(ctx, t, err.Error())
		return
	}
	upto := lastSeen
	if n := len(comments); n > 0 {
		upto = max(upto, comments[n-1].ID)
	}
	e.mu.Lock()
	cause := e.causes[t.ID]
	delete(e.causes, t.ID)
	e.mu.Unlock()
	if cause == "" {
		cause = "manual"
	}
	// Task có bước duyệt plan: cho tới khi bạn duyệt, mỗi lần chạy chỉ lập plan. Cụm agent đã có quy trình riêng nên không qua bước này.
	opts := promptOpts{
		planning: crew == nil && t.PlanFirst && !t.PlanApproved,
		worktree: t.Worktree != "",
		noGit:    t.Worktree == "" && !gitx.IsRepo(ctx, project.RepoPath),
		approved: cause == "plan",
		skills:   e.skillNote(t, provider.Kind == store.KindClaudeCLI),
		// Hình và file bạn đính kèm: chỉ Claude Code (làm một mình hay làm từng bước của cụm) mở được.
		imageDir: e.TaskFilesDir(t.ID), textDir: e.TaskTextDir(t.ID), seesImages: provider.Kind == store.KindClaudeCLI,
	}
	// Bạn đổi skill sau khi agent đã bắt đầu: lần chạy nối tiếp phiên không đọc lại đề bài nên phải báo riêng.
	if told, terr := e.st.SessionSkills(ctx, t.ID); terr == nil && told != t.SkillsMark() {
		opts.skillChange = skillChange(told, opts.skills)
	}
	var addDirs []string
	if opts.seesImages && slices.ContainsFunc(comments, func(c store.Comment) bool { return len(c.Files) > 0 }) {
		addDirs = []string{opts.imageDir} // file đính kèm nằm ngoài thư mục dự án
		if exists(opts.textDir) {
			addDirs = append(addDirs, opts.textDir)
		}
	}
	if opts.approved {
		if opts.approvedPlan, err = e.st.LastAgentComment(ctx, t.ID); err != nil {
			e.fail(ctx, t, err.Error())
			return
		}
	}
	rec, err := e.st.StartRun(ctx, t.ID, runBy, model, cause, upto)
	if err != nil {
		e.fail(ctx, t, err.Error())
		return
	}
	if opts.planning {
		e.log(ctx, "run.started", &t.ID, fmt.Sprintf("Bắt đầu lần chạy #%d bằng %s (chỉ lập plan).", rec.ID, with))
	} else {
		e.log(ctx, "run.started", &t.ID, fmt.Sprintf("Bắt đầu lần chạy #%d bằng %s.", rec.ID, with))
	}

	runCtx, cancel := context.WithCancelCause(ctx)
	job := &job{
		e: e, bg: context.WithoutCancel(ctx), cancel: cancel,
		task: t, project: project, provider: provider, crew: crew, run: rec, set: set, runner: run, model: model, effort: effort,
		dayStart: e.dayStart(), planning: opts.planning, addDirs: addDirs,
	}
	job.prog.started = e.now()
	job.prog.lastEvent = job.prog.started
	e.mu.Lock()
	e.active[t.ID] = cancel
	e.jobs[t.ID] = job
	if t.Worktree == "" {
		e.direct[*t.ProjectID] = t.ID
	}
	e.mu.Unlock()
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		// execute tự gỡ task khỏi danh sách đang chạy (xem release ở đó); ở đây chỉ giải phóng context và gọi vòng điều phối.
		defer func() {
			cancel(nil)
			e.Wake()
		}()
		p := composePrompt(t, comments, lastSeen, opts)
		p.again = func(recap string, talk []store.Comment) string { return recapPrompt(t, comments, talk, opts, recap) }
		job.execute(runCtx, p)
	}()
}

// release gỡ task khỏi danh sách đang chạy.
func (e *Engine) release(taskID int64) {
	e.mu.Lock()
	delete(e.active, taskID)
	delete(e.jobs, taskID)
	for project, id := range e.direct {
		if id == taskID {
			delete(e.direct, project)
		}
	}
	e.mu.Unlock()
}

// prompts gồm các cách mở lời: fresh cho phiên mới, resume khi nối tiếp phiên cũ (chỉ gồm bình luận agent chưa đọc), và
// again cho phiên mới thay phiên cũ đã mất, khi đã có bản tóm tắt phần đã trao đổi (xem recap.go).
type prompts struct {
	fresh, resume string
	again         func(recap string, talk []store.Comment) string
}

// ---------- Một lần chạy ----------

type job struct {
	e        *Engine
	bg       context.Context // còn dùng được sau khi lần chạy bị hủy, để ghi kết quả
	cancel   context.CancelCauseFunc
	task     store.Task
	project  store.Project
	provider store.Provider
	crew     *store.Crew // khác nil khi task giao cho một cụm agent
	run      store.Run
	set      store.Settings
	runner   runner.Runner
	model    string
	effort   string // mức effort gửi cho Claude Code; rỗng = không gửi
	dayStart time.Time
	planning bool     // lần chạy này chỉ lập plan để bạn duyệt
	addDirs  []string // thư mục ngoài dự án mà phiên Claude Code của lần chạy được đọc thêm (hình đính kèm của task)

	mu          sync.Mutex
	mcp         []runner.MCPServer   // MCP server của task, cấp cho mọi phiên Claude Code của lần chạy
	skillTool   bool                 // task có skill: phiên Claude Code được dùng tool Skill
	parts       map[int]runner.Usage // mức dùng cộng dồn của runner chính (khóa 0), của từng bước chạy bằng Claude Code và từng cụm được giao việc
	lastPart    int
	delegations int      // số lần đã giao việc sang cụm khác trong lần chạy này
	prog        progress // tiến độ của lần chạy, xem progress.go
	said        []string // các lời agent đã nói trong lượt chính của lần chạy, để giữ lại khi bạn dừng agent giữa chừng
	saidBytes   int
	saidCut     bool // đã bỏ bớt các lời đầu vì quá dài
	// Mức đầy ngữ cảnh đã ghi vào task, để không ghi lại con số không đổi.
	contextTokens, contextLimit int64
}

// saidMaxBytes là độ dài tối đa của phần lời agent được giữ lại khi bạn dừng agent; dài hơn thì bỏ bớt các lời đầu.
const saidMaxBytes = 20000

// remember ghi lại một lời agent vừa nói trong lần chạy.
func (j *job) remember(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.said = append(j.said, text)
	j.saidBytes += len(text)
	for j.saidBytes > saidMaxBytes && len(j.said) > 1 {
		j.saidBytes -= len(j.said[0])
		j.said, j.saidCut = j.said[1:], true
	}
}

// forgetSaid bỏ các lời đã ghi: gọi trước lượt chính, để lời của lượt tóm tắt hay tóm gọn trước đó không bị coi là
// lời agent trả lời bạn.
func (j *job) forgetSaid() {
	j.mu.Lock()
	j.said, j.saidBytes, j.saidCut = nil, 0, false
	j.mu.Unlock()
}

// saidSoFar là những gì agent đã nói trong lần chạy tới lúc này, theo thứ tự.
func (j *job) saidSoFar() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	text := strings.Join(j.said, "\n\n")
	if j.saidCut && text != "" {
		text = "(… phần đầu được lược bớt vì dài, xem đủ trong log của lần chạy …)\n\n" + text
	}
	return text
}

// newPart cấp khóa cho một phần mức dùng mới của lần chạy.
func (j *job) newPart() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lastPart++
	return j.lastPart
}

func (j *job) Event(kind, content string) {
	if err := j.e.st.AddRunEvent(j.bg, j.run.ID, kind, content); err != nil {
		log.Printf("ghi log lần chạy #%d: %v", j.run.ID, err)
	}
	if kind == runner.EventText {
		j.remember(content)
	}
	level := applog.Debug
	if kind == runner.EventError {
		level = applog.Error
	}
	applog.Logf(level, "lần chạy", "task #%d lần chạy #%d %s: %s", j.task.ID, j.run.ID, kind, applog.Clip(content, 300))
	if warning := j.track(kind, content); warning != "" {
		j.e.log(j.bg, "run.looping", &j.task.ID, warning)
	}
}

// Usage nhận mức dùng cộng dồn của runner chính.
func (j *job) Usage(u runner.Usage) { j.setUsage(0, u) }

// total là mức dùng của cả lần chạy: runner chính cộng mọi cụm được giao việc.
func (j *job) total() runner.Usage {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.totalLocked()
}

func (j *job) totalLocked() runner.Usage {
	var sum runner.Usage
	for _, p := range j.parts {
		sum.Input += p.Input
		sum.Cached += p.Cached
		sum.Output += p.Output
		sum.Cost += p.Cost
		sum.Turns += p.Turns
	}
	return sum
}

// setUsage ghi mức dùng cộng dồn của một phần (0 = runner chính), lưu tổng của lần chạy và dừng agent ngay khi chạm trần.
func (j *job) setUsage(part int, pu runner.Usage) {
	j.mu.Lock()
	if j.parts == nil {
		j.parts = map[int]runner.Usage{}
	}
	j.parts[part] = pu
	j.prog.lastEvent = j.e.now() // runner báo mức dùng cũng là một dấu hiệu nó còn chạy
	u := j.totalLocked()
	err := j.e.st.UpdateRunUsage(j.bg, j.run.ID, u.Input, u.Cached, u.Output, u.Cost, u.Turns)
	// Mức đầy ngữ cảnh của phiên làm việc của task: chỉ runner chính nối vào phiên đó. Với cụm agent chạy bằng Claude
	// Code, phiên của task do từng bước nối tiếp nhau nên con số được ghi ở đó (xem partSink).
	if err == nil && part == 0 && j.crew == nil && pu.Context > 0 && (pu.Context != j.contextTokens || pu.ContextLimit != j.contextLimit) {
		if err = j.e.st.SetTaskContext(j.bg, j.task.ID, pu.Context, pu.ContextLimit); err == nil {
			j.contextTokens, j.contextLimit = pu.Context, pu.ContextLimit
		}
	}
	j.mu.Unlock()
	if err != nil {
		log.Printf("ghi mức dùng lần chạy #%d: %v", j.run.ID, err)
		return
	}
	if limit := j.set.TaskTokenCap; limit > 0 && j.task.Tokens+u.Input+u.Output >= limit {
		j.cancel(errTaskCap)
		return
	}
	if limit := j.set.DailyTokenCap; limit > 0 {
		if used, err := j.e.st.TokensSince(j.bg, j.dayStart); err == nil && used >= limit {
			j.cancel(errDailyCap)
		}
	}
}

// noteContext ghi mức đầy ngữ cảnh của phiên làm việc của task khi con số đổi.
func (j *job) noteContext(pu runner.Usage) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if pu.Context <= 0 || (pu.Context == j.contextTokens && pu.ContextLimit == j.contextLimit) {
		return
	}
	if err := j.e.st.SetTaskContext(j.bg, j.task.ID, pu.Context, pu.ContextLimit); err != nil {
		log.Printf("ghi mức ngữ cảnh của task #%d: %v", j.task.ID, err)
		return
	}
	j.contextTokens, j.contextLimit = pu.Context, pu.ContextLimit
}

func (j *job) execute(ctx context.Context, p prompts) {
	e, st := j.e, j.e.st
	res, err := j.work(ctx, p)

	status, taskStatus, msg := store.RunSucceeded, store.StatusReview, ""
	waiting := ""    // agent chạy xong nhưng dừng lại chờ bạn: duyệt plan hoặc trả lời câu hỏi
	stopped := false // bạn bấm dừng agent giữa chừng
	cause := context.Cause(ctx)
	switch {
	case err == nil && j.planning:
		waiting = store.WaitPlan
	case err == nil && asksUser(res.Text):
		waiting = store.WaitQuestion
	case err == nil:
	case errors.Is(cause, errUserCancel):
		// Bạn bấm dừng: chỉ là ngắt lời agent, không phải lỗi. Task về chờ duyệt như sau một lượt trả lời; bạn bình luận
		// tiếp thì agent làm tiếp trong phiên cũ.
		status, taskStatus, stopped = store.RunCanceled, store.StatusReview, true
	case errors.Is(cause, errTaskCap), errors.Is(cause, errDailyCap):
		status, taskStatus, msg = store.RunFailed, store.StatusFailed, cause.Error()
	case ctx.Err() != nil:
		status, taskStatus, msg = store.RunFailed, store.StatusFailed, interruptedMsg
	default:
		status, taskStatus, msg = store.RunFailed, store.StatusFailed, err.Error()
	}
	runNote := msg // ghi chú của lần chạy; với lần bạn dừng thì task không mang lỗi nhưng lần chạy vẫn ghi lý do
	switch {
	case stopped:
		runNote = errUserCancel.Error()
		j.Event(runner.EventSystem, runNote)
	case msg != "":
		j.Event(runner.EventError, msg)
	}
	if err == nil && strings.TrimSpace(res.Text) != "" {
		st.AddComment(j.bg, j.task.ID, store.AuthorAgent, res.Text, &j.run.ID)
	}
	if stopped {
		// Giữ lại những gì agent đã nói tới lúc bị dừng, rồi đánh dấu chỗ dừng trong cuộc trao đổi.
		if said := j.saidSoFar(); said != "" {
			st.AddComment(j.bg, j.task.ID, store.AuthorAgent, said, &j.run.ID)
		}
		st.AddComment(j.bg, j.task.ID, store.AuthorSystem, store.StopNote, &j.run.ID)
	}
	if err := st.FinishRun(j.bg, j.run.ID, status, runNote); err != nil {
		log.Printf("kết thúc lần chạy #%d: %v", j.run.ID, err)
	}
	applog.Infof("lần chạy", "task #%d lần chạy #%d kết thúc: %s sau %s · %d lượt · %d token vào (%d từ cache) · %d token ra",
		j.task.ID, j.run.ID, status, e.now().Sub(j.prog.started).Round(time.Second), res.Usage.Turns, res.Usage.Input, res.Usage.Cached, res.Usage.Output)
	// Gỡ khỏi danh sách đang chạy trước khi đổi trạng thái task: ngay khi task rời trạng thái running, người dùng có thể
	// bấm chạy lại, và lần chạy mới phải đăng ký được hàm dừng của riêng nó mà không bị lần chạy cũ xóa mất.
	e.release(j.task.ID)
	if waiting != "" {
		err = st.SetTaskWaiting(j.bg, j.task.ID, waiting)
	} else {
		err = st.SetTaskStatus(j.bg, j.task.ID, taskStatus, msg)
	}
	if err != nil {
		log.Printf("cập nhật task #%d: %v", j.task.ID, err)
	}
	used := Num(res.Usage.Input+res.Usage.Output) + " token"
	switch {
	case waiting == store.WaitPlan:
		e.log(j.bg, "run.plan", &j.task.ID, fmt.Sprintf("Lần chạy #%d đã lập plan (%s), chờ bạn duyệt plan.", j.run.ID, used))
	case waiting == store.WaitQuestion:
		e.log(j.bg, "run.question", &j.task.ID, fmt.Sprintf("Lần chạy #%d dừng lại để hỏi bạn (%s).", j.run.ID, used))
	case status == store.RunSucceeded && j.task.AutoAccept && res.Unmet:
		// Bước chấm của cụm chưa ghi ĐẠT: kết quả cần người xem, nên không tự nhận dù task đặt "tự nhận kết quả".
		e.log(j.bg, "run.succeeded", &j.task.ID, fmt.Sprintf("Lần chạy #%d xong (%s) nhưng bước chấm của cụm chưa ghi ĐẠT nên không tự nhận kết quả, chờ bạn duyệt.", j.run.ID, used))
	case status == store.RunSucceeded && j.task.AutoAccept:
		e.log(j.bg, "run.succeeded", &j.task.ID, fmt.Sprintf("Lần chạy #%d xong (%s), tự nhận kết quả.", j.run.ID, used))
		// Task đặt "tự nhận kết quả": merge luôn để task chờ nó chạy tiếp được. Không merge được thì để lại cho bạn duyệt.
		if aerr := e.Accept(j.bg, j.task.ID); aerr != nil {
			note := "Không tự nhận được kết quả, bạn hãy xem và nhận bằng tay: " + aerr.Error()
			st.SetTaskStatus(j.bg, j.task.ID, store.StatusReview, note)
			e.log(j.bg, "accept.failed", &j.task.ID, note)
		}
	case status == store.RunSucceeded:
		e.log(j.bg, "run.succeeded", &j.task.ID, fmt.Sprintf("Lần chạy #%d xong (%s), chờ bạn duyệt.", j.run.ID, used))
	case status == store.RunCanceled:
		e.log(j.bg, "run.canceled", &j.task.ID, fmt.Sprintf("Bạn đã dừng agent ở lần chạy #%d (%s). Task về chờ duyệt.", j.run.ID, used))
	default:
		e.log(j.bg, "run.failed", &j.task.ID, fmt.Sprintf("Lần chạy #%d lỗi (%s): %s", j.run.ID, used, msg))
	}
}

func (j *job) work(ctx context.Context, p prompts) (runner.Result, error) {
	st := j.e.st
	workdir, direct, err := j.e.workdir(j.bg, j.task, j.project)
	if err != nil {
		return runner.Result{}, err
	}
	sessionID, sessionData, err := st.TaskSession(j.bg, j.task.ID)
	if err != nil {
		return runner.Result{}, err
	}
	byClaude := j.provider.Kind == store.KindClaudeCLI
	if j.crew != nil && !byClaude {
		// Cụm chạy bằng provider chuẩn OpenAI không giữ phiên nào giữa các bước và các lần chạy. Phiên còn lưu (cụm vừa
		// đổi từ Claude Code sang) thì bỏ qua: mỗi lần chạy nhận đủ đề bài như trước.
		sessionID, sessionData = "", ""
	}
	resumed := sessionID != "" || sessionData != ""
	prompt := p.fresh
	// Task nối tiếp phiên của task khác: lần chạy đầu bắt đầu bằng một bản sao phiên của task đó.
	var inherited bool
	var inheritedFrom int64
	if resumed {
		prompt = p.resume
		j.Event(runner.EventSystem, "Nối tiếp phiên làm việc trước của task.")
	} else if inheritedFrom, sessionID, sessionData, inherited = j.inherit(j.bg); inherited {
		prompt = continueNote(j.task, inheritedFrom) + p.fresh
	} else if j.task.LostSession == store.LostRecap {
		// Phiên cũ không còn và bạn chọn tóm tắt rồi chạy. Lựa chọn chỉ dùng cho lần chạy này: lần chạy hỏng giữa chừng
		// thì câu hỏi hiện lại.
		st.SetLostSession(j.bg, j.task.ID, store.LostAsk)
		if (j.crew == nil || byClaude) && p.again != nil {
			if text, talk, ok := j.recap(ctx, workdir); ok {
				prompt = p.again(text, talk)
			}
		}
	}
	var a2a *runner.A2ASpec
	closeScope, claudeURL := func() {}, ""
	if j.crew != nil {
		// Cụm chạy bằng Claude Code: bước đầu nối vào phiên task giữ từ lần chạy trước, các bước sau nối tiếp nhau.
		// Bước chạy phiên riêng không có phiên chung để dựa vào nên luôn cần đủ đề bài, kể cả khi lần chạy này chỉ gửi
		// cho cụm ghi chú mới.
		brief := prompt
		if resumed {
			brief = p.fresh
		}
		a2a, closeScope = j.e.openScope(ctx, j, *j.crew, []int64{j.crew.ID}, workdir, byClaude, j.model, j.effort, sessionID, brief)
		if byClaude {
			if claudeURL = j.e.crewClaudeURL(); claudeURL == "" || a2a == nil {
				closeScope()
				return runner.Result{}, errors.New("Workbench chưa có địa chỉ để cụm agent gọi Claude Code.")
			}
		}
	}
	// Phiên vừa lấy của task kia còn phải chép sang phiên mới (fork). Chọn "tóm gọn trước khi làm" thì việc chép và tóm
	// gọn làm ở một lượt riêng, và lượt chính nối thẳng vào bản đã tóm gọn.
	fork := inherited
	if inherited && j.task.ContinueCompact {
		if id, data, ok := j.compactCopy(ctx, workdir, inheritedFrom, sessionID, sessionData); ok {
			sessionID, sessionData, fork = id, data, false
		}
	}
	req := runner.Request{
		Workdir: workdir, Prompt: prompt, Model: j.model, Effort: j.effort,
		MaxTurns: j.set.MaxTurns, AllowCommands: j.set.AllowCommands, AllTools: j.set.ClaudeAllTools, Chrome: j.set.ClaudeChrome,
		Crew: crewSpec(j.crew), A2A: a2a, CrewClaudeURL: claudeURL,
		SessionID: sessionID, SessionData: sessionData, ForkSession: fork,
		BaseURL: j.provider.BaseURL, APIKey: j.provider.APIKey,
		PriceIn: j.provider.PriceIn, PriceOut: j.provider.PriceOut, ContextLimit: j.provider.ContextLimit,
		ReadOnly: j.planning, AddDirs: j.addDirs,
	}
	if j.provider.Kind == store.KindClaudeCLI {
		// MCP server và skill của task dùng cho mọi phiên Claude Code của lần chạy, kể cả từng bước của cụm.
		var mcp []runner.MCPServer
		if !j.planning {
			mcp = j.e.mcpServers(j.bg, j.task.MCPIDs, j.task.MCPTools, j)
		}
		j.mu.Lock()
		j.mcp, j.skillTool = mcp, len(j.task.Skills) > 0
		j.mu.Unlock()
		req.DeniedTools = runner.SplitTools(j.set.ClaudeDeniedTools)
		switch {
		case j.planning:
			// Bước lập plan: agent chỉ có tool đọc, nên không thể sửa file hay chạy lệnh trước khi bạn duyệt.
			req.Tools, req.Chrome = runner.PlanTools(j.set.ClaudeAllTools, len(j.task.Skills) > 0), false
			j.Event(runner.EventSystem, "Bước lập plan: agent chỉ đọc và tìm hiểu, chưa sửa gì. Bạn duyệt plan xong agent mới làm.")
		case j.crew == nil:
			req.ExtraTools, req.MCPServers = runner.SplitTools(j.set.ClaudeExtraTools), mcp
			if len(j.task.Skills) > 0 {
				req.ExtraTools = append(req.ExtraTools, "Skill")
			}
		}
	}
	removeSkills := j.installSkills(workdir)
	j.forgetSaid()
	res, err := j.runner.Run(ctx, req, j)
	if inherited && err != nil && res.Usage.Turns == 0 && res.SessionID == "" && res.SessionData == "" && ctx.Err() == nil {
		// Không mở được bản sao phiên của task kia (thường là phiên đã bị xóa): chạy lại ngay bằng phiên mới từ đề bài,
		// để task không hỏng chỉ vì thiếu trí nhớ của task trước.
		j.sessionNote(fmt.Sprintf("Không nối tiếp được phiên của task #%d (phiên đó có thể đã bị xóa): %v. Task chạy bằng phiên mới.", inheritedFrom, err))
		req.SessionID, req.SessionData, req.ForkSession, req.Prompt = "", "", false, p.fresh
		j.forgetSaid()
		res, err = j.runner.Run(ctx, req, j)
	}
	removeSkills() // ngay khi chạy xong, để skill không nằm lại trong dự án hay lọt vào kết quả của task
	if j.crew != nil && byClaude {
		// Phiên của cụm do engine giữ qua từng bước, tiến trình của cụm không biết tới: lấy phiên của bước cuối để lưu
		// vào task. Rỗng khi phiên cũ của task không mở lại được.
		res.SessionID, res.SessionData = j.e.scopeSession(a2a), ""
	}
	closeScope()
	j.Usage(res.Usage)
	res.Usage = j.total() // gồm cả phần của các cụm được giao việc

	switch {
	case res.SessionID != "" || res.SessionData != "":
		if serr := st.SetTaskSession(j.bg, j.task.ID, res.SessionID, res.SessionData); serr != nil {
			log.Printf("lưu phiên của task #%d: %v", j.task.ID, serr)
		}
		// Phiên này đã được báo các skill hiện có của task (trong đề bài, hoặc trong lời báo đổi skill).
		if serr := st.SetSessionSkills(j.bg, j.task.ID, j.task.SkillsMark()); serr != nil {
			log.Printf("ghi skill đã báo của task #%d: %v", j.task.ID, serr)
		}
		// Task đã có phiên mới: chuyện mất phiên cũ coi như xong.
		if j.task.LostSession != "" {
			st.SetLostSession(j.bg, j.task.ID, "")
		}
	case err != nil && resumed && res.Usage.Turns == 0 && ctx.Err() == nil:
		// Nối phiên cũ thất bại ngay từ đầu (phiên đã mất): bỏ phiên để lần chạy sau bắt đầu phiên mới. Agent đã từng
		// trả lời thì có thứ đáng tóm tắt: task chờ bạn chọn tóm tắt cuộc trao đổi rồi chạy, hay chạy không tóm tắt.
		st.SetTaskSession(j.bg, j.task.ID, "", "")
		if j.talked() {
			st.SetLostSession(j.bg, j.task.ID, store.LostAsk)
			j.Event(runner.EventSystem, "Không nối lại được phiên cũ của agent nên agent đã quên phần trao đổi trước. Trên trang task, hãy chọn tóm tắt cuộc trao đổi rồi chạy tiếp, hoặc chạy tiếp không tóm tắt.")
		} else {
			j.Event(runner.EventSystem, "Không nối lại được phiên cũ. Lần chạy sau sẽ bắt đầu phiên mới từ đề bài.")
		}
		err = fmt.Errorf("Không nối lại được phiên làm việc cũ của agent (phiên có thể đã bị dọn): %v", err)
	}

	if direct {
		// Agent làm ngay trong thư mục dự án: workbench không commit, bạn tự xem thay đổi và commit.
		if !j.planning {
			j.Event(runner.EventSystem, "Thay đổi của lần chạy nằm ngay trong thư mục dự án, workbench không commit.")
		}
		return res, err
	}
	committed, cerr := gitx.CommitAll(j.bg, workdir, fmt.Sprintf("workbench: task #%d, lần chạy #%d", j.task.ID, j.run.ID))
	switch {
	case cerr != nil:
		j.Event(runner.EventError, "Không commit được thay đổi trong worktree: "+cerr.Error())
		if err == nil {
			err = cerr
		}
	case committed:
		j.Event(runner.EventSystem, "Đã commit thay đổi của lần chạy vào nhánh riêng của task.")
	default:
		j.Event(runner.EventSystem, "Lần chạy không thay đổi file nào.")
	}
	return res, err
}

// crewSpec đổi định nghĩa cụm đã lưu thành đặc tả gửi cho runner; nil nếu task không giao cho cụm.
func crewSpec(c *store.Crew) *runner.CrewSpec {
	if c == nil {
		return nil
	}
	spec := &runner.CrewSpec{Name: c.Name, Description: c.Description}
	for _, a := range c.Agents {
		spec.Agents = append(spec.Agents, runner.CrewAgentSpec{Key: a.Key, Role: a.Role, Goal: a.Goal, Backstory: a.Backstory, Model: a.Model, Tools: a.Tools})
	}
	for _, s := range c.Steps {
		spec.Steps = append(spec.Steps, runner.CrewStepSpec{Agent: s.Agent, Description: s.Description, ExpectedOutput: s.ExpectedOutput, Rounds: s.Rounds})
	}
	return spec
}

// workdir trả về thư mục agent làm việc cho task và cho biết đó có phải chính thư mục dự án hay không. Mọi task chạy
// ngay trong thư mục dự án, trên nhánh đang checkout; lần chạy đầu ghi lại commit lúc đó làm mốc xem thay đổi. Task tạo
// từ bản workbench cũ đã có worktree riêng thì làm tiếp trong worktree đó cho tới khi được nhận hoặc bỏ.
func (e *Engine) workdir(ctx context.Context, t store.Task, project store.Project) (string, bool, error) {
	if t.Worktree != "" {
		if info, err := os.Stat(t.Worktree); err == nil && info.IsDir() {
			return t.Worktree, false, nil
		}
		return "", false, errors.New("Thư mục làm việc của task không còn nữa. Hãy bỏ task này và tạo task mới.")
	}
	if info, err := os.Stat(project.RepoPath); err != nil || !info.IsDir() {
		return "", false, fmt.Errorf("Thư mục dự án %s không còn trên máy.", project.RepoPath)
	}
	if t.BaseSHA == "" {
		base := noGitBase
		if gitx.IsRepo(ctx, project.RepoPath) {
			base = gitx.Head(ctx, project.RepoPath)
		}
		if err := e.st.SetTaskWorktree(ctx, t.ID, "", "", base); err != nil {
			return "", false, err
		}
	}
	return project.RepoPath, true, nil
}

// ---------- Thao tác của người dùng ----------

// Enqueue đưa task vào hàng chờ. cause ghi lại lý do: manual, comment hoặc schedule.
func (e *Engine) Enqueue(ctx context.Context, taskID int64, cause string) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	switch t.Status {
	case store.StatusTodo, store.StatusReview, store.StatusWaiting, store.StatusFailed, store.StatusCanceled:
	default:
		return errorf("Task đang ở trạng thái %q nên không xếp hàng chạy được.", t.Status)
	}
	switch {
	case t.Assignee == store.AssigneeAgent && t.ProjectID != nil && t.ProviderID != nil:
	case t.Assignee == store.AssigneeCrew && t.ProjectID != nil && t.CrewID != nil:
	default:
		return Error("Task chưa được giao cho agent hoặc cụm agent. Hãy sửa task: chọn người nhận là agent hoặc một cụm agent, và chọn project.")
	}
	if err := e.st.QueueTask(ctx, taskID); err != nil {
		return err
	}
	e.mu.Lock()
	e.causes[taskID] = cause
	e.mu.Unlock()
	e.log(ctx, "task.queued", &taskID, "Task được đưa vào hàng chờ.")
	e.Wake()
	return nil
}

// Cancel dừng lần chạy đang diễn ra, hoặc rút task khỏi hàng chờ. Dừng agent đang chạy chỉ là ngắt lời agent: task về
// chờ duyệt (xem execute). Rút task chưa chạy khỏi hàng chờ thì task về trạng thái đã hủy.
func (e *Engine) Cancel(ctx context.Context, taskID int64) error {
	e.mu.Lock()
	cancel, running := e.active[taskID]
	e.mu.Unlock()
	if running {
		cancel(errUserCancel)
		return nil
	}
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !store.Automated(t.Assignee) {
		return errAgentOnly
	}
	if t.Status != store.StatusQueued && t.Status != store.StatusTodo {
		return errorf("Task đang ở trạng thái %q nên không có gì để hủy.", t.Status)
	}
	if err := e.st.SetTaskStatus(ctx, taskID, store.StatusCanceled, ""); err != nil {
		return err
	}
	e.log(ctx, "task.canceled", &taskID, "Task bị hủy trước khi chạy.")
	return nil
}

// Edit sửa thông tin của task. Đổi người nhận thì task quay về trạng thái cần làm.
func (e *Engine) Edit(ctx context.Context, taskID int64, f store.TaskFields) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status == store.StatusQueued || t.Status == store.StatusRunning {
		return Error("Task đang trong hàng chờ hoặc đang chạy. Hãy rút khỏi hàng chờ hoặc dừng agent trước khi sửa.")
	}
	cur := t.Fields()
	// Model và mức effort không nằm trong phần cốt lõi: đổi được cả khi agent đã bắt đầu, lần chạy sau nối tiếp phiên cũ
	// bằng model và mức mới. Model ở đây là model khác của cùng agent: đổi agent (provider) thì vẫn là đổi phần cốt lõi.
	coreChanged := f.Prompt != cur.Prompt || f.Assignee != cur.Assignee || f.ProjectID != cur.ProjectID || f.ProviderID != cur.ProviderID ||
		f.CrewID != cur.CrewID
	switch closed := t.Status == store.StatusDone || t.Status == store.StatusDiscarded; {
	case closed && (coreChanged || f.Model != cur.Model):
		return Error("Task đã đóng nên không đổi được nội dung giao việc, người nhận, model và project.")
	case coreChanged && (t.Worktree != "" || t.BaseSHA != "" || (store.Automated(cur.Assignee) && (t.Status == store.StatusReview || t.Status == store.StatusWaiting))):
		// Agent nối tiếp phiên cũ nên không đọc lại đề bài, và phiên đó gắn với thư mục của project cũ.
		return Error("Agent đã bắt đầu làm task này nên không đổi được nội dung giao việc, người nhận và project. Muốn đổi yêu cầu thì viết bình luận; muốn đổi người nhận thì nhận hoặc bỏ kết quả trước.")
	}
	status := t.Status
	if f.Assignee != cur.Assignee {
		status = store.StatusTodo
	}
	if err := e.st.UpdateTask(ctx, taskID, f, status); err != nil {
		return err
	}
	if f != cur {
		e.log(ctx, "task.edited", &taskID, "Sửa thông tin task.")
	}
	// Đổi người nhận hoặc project làm task không còn cùng agent, cùng thư mục với task mà nó nối tiếp phiên: bỏ nối.
	if from := t.ContinueFrom; from != nil && !started(t) && !t.Closed() {
		if cerr := e.CheckContinue(ctx, f, taskID, *from); cerr != nil {
			if err := e.st.SetTaskContinue(ctx, taskID, 0); err != nil {
				return err
			}
			e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Thôi nối tiếp phiên của task #%d: %s Task sẽ chạy bằng phiên mới.", *from, cerr.Error()))
		}
	}
	return nil
}

// Move đổi trạng thái của task không giao cho agent: cần làm, đang làm, chờ duyệt hoặc xong.
func (e *Engine) Move(ctx context.Context, taskID int64, status string) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if store.Automated(t.Assignee) {
		return errHumanOnly
	}
	manual := func(s string) bool {
		return s == store.StatusTodo || s == store.StatusDoing || s == store.StatusReview || s == store.StatusDone
	}
	if !manual(status) || !manual(t.Status) {
		return errorf("Không chuyển được task từ trạng thái %q sang %q.", t.Status, status)
	}
	if t.Status == status {
		return nil
	}
	f := t.Fields()
	if status == store.StatusDoing && f.Assignee == store.AssigneeNone {
		f.Assignee = store.AssigneeMe // bắt đầu làm một task chưa gán nghĩa là bạn nhận nó
	}
	if err := e.st.UpdateTask(ctx, taskID, f, status); err != nil {
		return err
	}
	e.log(ctx, "task.moved", &taskID, map[string]string{
		store.StatusTodo: "Chuyển task về cần làm.", store.StatusDoing: "Bắt đầu làm task.",
		store.StatusReview: "Chuyển task sang chờ duyệt.", store.StatusDone: "Đánh dấu task đã xong.",
	}[status])
	if status == store.StatusDone {
		e.Wake() // task phụ thuộc có thể chạy được rồi
	}
	return nil
}

// Delete xóa hẳn một task chưa từng chạy. Task đã chạy thì giữ lại (dùng Discard) để số liệu token không bị mất.
func (e *Engine) Delete(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status == store.StatusQueued || t.Status == store.StatusRunning {
		return Error("Task đang trong hàng chờ hoặc đang chạy. Hãy rút khỏi hàng chờ hoặc dừng agent trước khi xóa.")
	}
	runs, err := e.st.ListRuns(ctx, taskID)
	if err != nil {
		return err
	}
	if len(runs) > 0 || t.Worktree != "" || t.BaseSHA != "" {
		return Error("Task đã có lần chạy nên không xóa được: số token nó đã dùng vẫn phải tính vào mức dùng. Hãy dùng Bỏ task.")
	}
	dependents, err := e.st.OpenDependents(ctx, taskID)
	if err != nil {
		return err
	}
	if len(dependents) > 0 {
		return errorf("Task #%d đang chờ task này xong. Hãy xóa hoặc xử lý task đó trước.", dependents[0])
	}
	if err := e.st.DeleteTask(ctx, taskID); err != nil {
		return err
	}
	if err := os.RemoveAll(e.TaskDir(taskID)); err != nil {
		log.Printf("xóa thư mục của task #%d: %v", taskID, err)
	}
	e.log(ctx, "task.deleted", nil, fmt.Sprintf("Xóa task #%d %q.", t.ID, t.Title))
	return nil
}

// noGitBase là mốc ghi cho task chạy lần đầu trong thư mục dự án không dùng git: task đã bắt đầu, nhưng không có commit
// nào để so thay đổi.
const noGitBase = "no-git"

// Diff là thay đổi của task. Task chạy ngay trong thư mục dự án (Direct): mọi thay đổi trong thư mục đó kể từ lần chạy
// đầu của task, gồm cả phần chưa commit và phần người khác sửa trong lúc đó. Task cũ còn worktree riêng (HasWorktree):
// phần đã commit trên nhánh của task so với lúc tách nhánh. Thư mục dự án không dùng git (NoGit) thì workbench không
// liệt kê được thay đổi.
type Diff struct {
	gitx.Diff
	Direct       bool   `json:"direct"`
	NoGit        bool   `json:"noGit"`
	HasWorktree  bool   `json:"hasWorktree"`
	Branch       string `json:"branch"`
	TargetBranch string `json:"targetBranch"` // nhánh đang checkout ở thư mục dự án
}

func (e *Engine) Diff(ctx context.Context, taskID int64) (Diff, error) {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return Diff{}, err
	}
	if (t.Worktree == "" && t.BaseSHA == "") || t.ProjectID == nil {
		return Diff{}, nil
	}
	project, err := e.st.GetProject(ctx, *t.ProjectID)
	if err != nil {
		return Diff{}, err
	}
	if t.Worktree == "" {
		// Không có mốc git (task bắt đầu khi thư mục chưa dùng git) hoặc thư mục giờ không còn là repo git.
		if t.BaseSHA == noGitBase || !gitx.IsRepo(ctx, project.RepoPath) {
			return Diff{Direct: true, NoGit: true}, nil
		}
		d, err := gitx.DiffWorking(ctx, project.RepoPath, t.BaseSHA, 400_000)
		if err != nil {
			return Diff{}, Error("Không đọc được thay đổi trong thư mục dự án: " + err.Error())
		}
		return Diff{Diff: d, Direct: true, TargetBranch: gitx.CurrentBranch(ctx, project.RepoPath)}, nil
	}
	d, err := gitx.DiffSince(ctx, t.Worktree, t.BaseSHA, 400_000)
	if err != nil {
		return Diff{}, Error("Không đọc được diff: " + err.Error())
	}
	return Diff{Diff: d, HasWorktree: true, Branch: t.Branch, TargetBranch: gitx.CurrentBranch(ctx, project.RepoPath)}, nil
}

// Accept nhận kết quả của task. Agent làm ngay trong thư mục dự án nên thay đổi đã nằm sẵn ở đó: nhận kết quả chỉ đánh
// dấu task xong, workbench không commit. Task cũ còn worktree riêng thì merge nhánh của task vào nhánh đang checkout ở
// repo gốc rồi dọn worktree.
func (e *Engine) Accept(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status != store.StatusReview {
		return Error("Chỉ nhận được kết quả khi task đang chờ duyệt.")
	}
	if t.Worktree != "" {
		project, err := e.st.GetProject(ctx, *t.ProjectID)
		if err != nil {
			return err
		}
		e.gitMu.Lock()
		defer e.gitMu.Unlock()
		// Gom cả phần bạn tự sửa tay trong worktree (nếu có) trước khi merge.
		if _, err := gitx.CommitAll(ctx, t.Worktree, fmt.Sprintf("workbench: task #%d, chỉnh sửa trước khi nhận", t.ID)); err != nil {
			return Error("Không commit được thay đổi còn lại trong worktree: " + err.Error())
		}
		target := gitx.CurrentBranch(ctx, project.RepoPath)
		if err := gitx.Merge(ctx, project.RepoPath, t.Branch, fmt.Sprintf("Merge workbench task #%d: %s", t.ID, t.Title)); err != nil {
			return errorf("Không merge được vào nhánh %s, repo được giữ nguyên. Chi tiết: %v", target, err)
		}
		e.cleanup(ctx, t, project)
		e.log(ctx, "task.accepted", &taskID, fmt.Sprintf("Đã nhận kết quả: merge %s vào %s.", t.Branch, target))
	} else {
		e.log(ctx, "task.accepted", &taskID, "Đã nhận kết quả. Thay đổi của agent (nếu có) nằm sẵn trong thư mục dự án, workbench không commit.")
	}
	if err := e.st.SetTaskStatus(ctx, taskID, store.StatusDone, ""); err != nil {
		return err
	}
	e.Wake() // task phụ thuộc có thể chạy được rồi
	return nil
}

// Reopen mở lại một task của agent hoặc cụm agent đã xong: đưa task từ Xong về Chờ duyệt để bạn xem lại, viết bình luận
// cho agent sửa thêm, rồi nhận kết quả lần nữa. Mở lại không tự chạy gì và không đụng tới thư mục dự án. Task đang chờ
// task này mà chưa chạy sẽ chờ lại cho tới khi bạn nhận kết quả; task đã chạy rồi thì không bị ảnh hưởng.
//
// Task đã bỏ cũng mở lại được, cho lúc bạn bỏ nhầm hoặc đổi ý: task về Chờ duyệt với cuộc trao đổi và phiên của agent
// như lúc bỏ. Lần mở lại này không có hoàn tác: đổi ý thì bỏ task lần nữa.
func (e *Engine) Reopen(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !store.Automated(t.Assignee) {
		return errAgentOnly
	}
	switch t.Status {
	case store.StatusDone:
	case store.StatusDiscarded:
		if ok, err := e.st.ReopenDiscarded(ctx, taskID); err != nil {
			return err
		} else if !ok {
			return Error("Chỉ mở lại được task đã xong hoặc đã bỏ.")
		}
		e.log(ctx, "task.reopened", &taskID, "Mở lại task đã bỏ: đưa về Chờ duyệt.")
		return nil
	default:
		return Error("Chỉ mở lại được task đã xong hoặc đã bỏ.")
	}
	if ok, err := e.st.ReopenTask(ctx, taskID); err != nil {
		return err
	} else if !ok {
		return Error("Chỉ mở lại được task đã xong hoặc đã bỏ.")
	}
	e.log(ctx, "task.reopened", &taskID, "Mở lại task: đưa từ Xong về Chờ duyệt.")
	return nil
}

// UndoReopen hoàn tác việc mở lại khi bạn lỡ tay: task về Xong với giờ xong cũ, như chưa từng mở lại. Chỉ làm được khi
// task vừa mở lại và chưa có gì xảy ra sau đó; agent đã chạy thêm thì kết quả mới phải được bạn xem và nhận như thường.
func (e *Engine) UndoReopen(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !store.Automated(t.Assignee) {
		return errAgentOnly
	}
	ok := t.Status == store.StatusReview && t.Reopened
	if ok {
		if ok, err = e.st.UndoReopen(ctx, taskID); err != nil {
			return err
		}
	}
	if !ok {
		return Error("Chỉ hoàn tác được khi task vừa mở lại và agent chưa chạy thêm lần nào. Muốn đóng task thì mở task, xem thay đổi rồi bấm Nhận kết quả.")
	}
	e.log(ctx, "task.reopen_undone", &taskID, "Hoàn tác mở lại: task về Xong như trước.")
	e.Wake() // task chờ nó lại chạy được
	return nil
}

// Discard bỏ task. Workbench không hoàn tác gì trong thư mục dự án: phần agent đã sửa ở đó nằm lẫn với việc của bạn, nên
// bạn tự bỏ bằng git nếu muốn. Task cũ còn worktree riêng thì xóa worktree và nhánh của nó, repo gốc không bị đụng tới.
func (e *Engine) Discard(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !store.Automated(t.Assignee) {
		return errAgentOnly
	}
	switch t.Status {
	case store.StatusTodo, store.StatusQueued, store.StatusReview, store.StatusWaiting, store.StatusFailed, store.StatusCanceled:
	default:
		return errorf("Task đang ở trạng thái %q nên không bỏ được.", t.Status)
	}
	e.mu.Lock()
	_, running := e.active[taskID]
	e.mu.Unlock()
	if running {
		return Error("Task đang chạy. Hãy hủy lần chạy trước khi bỏ.")
	}
	if t.Worktree != "" {
		project, err := e.st.GetProject(ctx, *t.ProjectID)
		if err != nil {
			return err
		}
		e.gitMu.Lock()
		defer e.gitMu.Unlock()
		if err := gitx.RemoveWorktree(ctx, project.RepoPath, t.Worktree); err != nil {
			return Error("Không gỡ được worktree: " + err.Error())
		}
		e.cleanup(ctx, t, project)
	}
	if err := e.st.SetTaskStatus(ctx, taskID, store.StatusDiscarded, ""); err != nil {
		return err
	}
	switch {
	case t.Worktree != "":
		e.log(ctx, "task.discarded", &taskID, "Đã bỏ kết quả của task, repo gốc không thay đổi.")
	case t.BaseSHA != "":
		e.log(ctx, "task.discarded", &taskID, "Đã bỏ task. Phần agent đã sửa (nếu có) vẫn nằm trong thư mục dự án, workbench không hoàn tác.")
	default:
		e.log(ctx, "task.discarded", &taskID, "Đã bỏ task.")
	}
	return nil
}

// cleanup gỡ worktree và nhánh của task. Lỗi ở đây chỉ để lại rác, không ảnh hưởng kết quả, nên chỉ ghi nhật ký.
func (e *Engine) cleanup(ctx context.Context, t store.Task, project store.Project) {
	if err := gitx.RemoveWorktree(ctx, project.RepoPath, t.Worktree); err != nil {
		e.log(ctx, "cleanup.failed", &t.ID, "Chưa gỡ được worktree "+t.Worktree+": "+err.Error())
	}
	if err := gitx.DeleteBranch(ctx, project.RepoPath, t.Branch); err != nil {
		e.log(ctx, "cleanup.failed", &t.ID, "Chưa xóa được nhánh "+t.Branch+": "+err.Error())
	}
	e.st.SetTaskWorktree(ctx, t.ID, "", "", "")
	e.st.SetTaskSession(ctx, t.ID, "", "")
}

// Status là tình trạng chung để hiển thị trên thanh trạng thái.
type Status struct {
	Running       int    `json:"running"`
	Queued        int    `json:"queued"`
	Review        int    `json:"review"` // task đang chờ bạn: duyệt kết quả, duyệt plan hoặc trả lời agent
	Paused        string `json:"paused"` // lý do hàng chờ đang tạm dừng, rỗng nếu đang chạy bình thường
	TokensToday   int64  `json:"tokensToday"`
	DailyTokenCap int64  `json:"dailyTokenCap"`
}

func (e *Engine) Status(ctx context.Context) (Status, error) {
	counts, err := e.st.TaskCounts(ctx)
	if err != nil {
		return Status{}, err
	}
	set, err := e.st.GetSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	used, err := e.st.TokensSince(ctx, e.dayStart())
	if err != nil {
		return Status{}, err
	}
	e.mu.Lock()
	paused := e.paused
	e.mu.Unlock()
	return Status{
		Running: counts[store.StatusRunning], Queued: counts[store.StatusQueued], Review: counts[store.StatusReview] + counts[store.StatusWaiting],
		Paused: paused, TokensToday: used, DailyTokenCap: set.DailyTokenCap,
	}, nil
}

// Num viết số nguyên với dấu chấm phân cách hàng nghìn.
func Num(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}
