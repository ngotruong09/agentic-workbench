package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"workbench/internal/applog"
	"workbench/internal/runner"
	"workbench/internal/skills"
	"workbench/internal/store"
)

// ---------- Giờ bắt đầu ----------

// startDue kích hoạt các task còn ở cột cần làm mà giờ bắt đầu đã tới: task giao cho agent hoặc cụm agent vào hàng
// chờ để chạy, task của người chuyển sang đang làm. Giờ đã lỡ trong lúc workbench tắt được kích hoạt bù ở vòng đầu.
func (e *Engine) startDue(ctx context.Context) {
	due, err := e.st.DueToStart(ctx, e.now())
	if err != nil {
		if ctx.Err() == nil {
			e.log(ctx, "start.failed", nil, "Không đọc được các task tới giờ bắt đầu: "+err.Error())
		}
		return
	}
	for _, t := range due {
		at := t.StartAt.In(e.now().Location()).Format("02/01 15:04")
		if store.Automated(t.Assignee) {
			e.st.MarkStartFired(ctx, t.ID)
			e.log(ctx, "task.start", &t.ID, "Tới giờ bắt đầu ("+at+"): task vào hàng chờ.")
			if err := e.Enqueue(ctx, t.ID, "start"); err != nil {
				e.fail(ctx, t, "Tới giờ bắt đầu nhưng không chạy được: "+err.Error())
			}
			continue
		}
		// Task của người cũng theo thứ tự: còn chờ task khác thì chưa bắt đầu, vòng sau xét lại.
		if blocked, err := e.Blocked(ctx, t); err != nil || len(blocked) > 0 {
			continue
		}
		e.st.MarkStartFired(ctx, t.ID)
		e.log(ctx, "task.start", &t.ID, "Tới giờ bắt đầu ("+at+").")
		if err := e.Move(ctx, t.ID, store.StatusDoing); err != nil {
			e.log(ctx, "start.failed", &t.ID, "Tới giờ bắt đầu nhưng không chuyển được sang đang làm: "+err.Error())
		}
	}
}

// ---------- Thứ tự giữa các task ----------

// SetDeps đổi danh sách task mà task này phải chờ xong trước. Không cho tạo vòng chờ lẫn nhau.
func (e *Engine) SetDeps(ctx context.Context, taskID int64, deps []int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	want := slices.Clone(deps)
	slices.Sort(want)
	want = slices.Compact(want)
	have := slices.Clone(t.DependsOn)
	slices.Sort(have)
	if slices.Equal(want, have) {
		return nil
	}
	switch t.Status {
	case store.StatusQueued, store.StatusRunning:
		return Error("Task đang trong hàng chờ hoặc đang chạy. Hãy rút khỏi hàng chờ hoặc dừng agent trước khi đổi thứ tự.")
	case store.StatusDone, store.StatusDiscarded:
		return Error("Task đã đóng nên không đổi được thứ tự.")
	}
	statuses, err := e.st.TaskStatuses(ctx, want)
	if err != nil {
		return err
	}
	all, err := e.st.AllDeps(ctx)
	if err != nil {
		return err
	}
	for _, dep := range want {
		if dep == taskID {
			return Error("Task không thể chờ chính nó.")
		}
		if _, ok := statuses[dep]; !ok {
			return errorf("Task #%d không tồn tại.", dep)
		}
		if reaches(all, dep, taskID) {
			return errorf("Task #%d đang chờ task này (trực tiếp hoặc qua task khác) nên task này không thể chờ ngược lại.", dep)
		}
	}
	if err := e.st.SetTaskDeps(ctx, taskID, want); err != nil {
		return err
	}
	e.log(ctx, "task.edited", &taskID, "Đổi thứ tự: "+depsText(want)+".")
	e.Wake()
	return nil
}

// reaches cho biết đi theo quan hệ "phải chờ" từ task from có tới được task to hay không.
func reaches(deps map[int64][]int64, from, to int64) bool {
	seen := map[int64]bool{}
	stack := []int64{from}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == to {
			return true
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		stack = append(stack, deps[id]...)
	}
	return false
}

func depsText(deps []int64) string {
	if len(deps) == 0 {
		return "không chờ task nào"
	}
	parts := make([]string, len(deps))
	for i, d := range deps {
		parts[i] = fmt.Sprintf("#%d", d)
	}
	return "chạy sau " + strings.Join(parts, ", ")
}

// ---------- Người duyệt giữa chừng ----------

// ApprovePlan ghi nhận bạn đã duyệt plan của task rồi cho agent chạy tiếp để làm thật.
func (e *Engine) ApprovePlan(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status != store.StatusWaiting || t.WaitingFor != store.WaitPlan {
		return Error("Task không có plan nào đang chờ duyệt.")
	}
	if err := e.st.SetPlanApproved(ctx, taskID, true); err != nil {
		return err
	}
	e.log(ctx, "plan.approved", &taskID, "Bạn đã duyệt plan của task.")
	return e.Enqueue(ctx, taskID, "plan")
}

// questionRe khớp dòng agent dùng để hỏi người giao việc, kể cả khi dòng đó được in đậm hoặc nằm trong danh sách.
var questionRe = regexp.MustCompile(`(?mi)^[\s>*_#-]*CẦN HỎI\s*:`)

// asksUser cho biết câu trả lời cuối của agent có dừng lại để hỏi người giao việc hay không.
func asksUser(text string) bool { return questionRe.MatchString(text) }

const (
	// promptFooter cho agent biết bối cảnh làm việc: nó sửa ngay trong thư mục dự án và không tự commit.
	promptFooter = "\n\n(Bạn đang làm việc ngay trong thư mục dự án của người giao việc, trên nhánh đang checkout. Đừng commit hay push, trừ khi đề bài yêu cầu rõ: người giao việc tự xem thay đổi rồi commit. Thư mục có thể đang có thay đổi dang dở của người khác: đừng hoàn tác hay sửa những phần không thuộc việc của bạn. Khi xong, hãy tóm tắt ngắn gọn việc đã làm bằng ngôn ngữ của đề bài. " + askNote + ")"
	// worktreeFooter dùng cho task cũ còn worktree riêng: workbench tự commit sau mỗi lần chạy.
	worktreeFooter = "\n\n(Bạn đang làm việc trong một git worktree riêng của task này. Không cần commit hay push: workbench tự commit sau mỗi lần chạy, rồi người giao việc duyệt diff trước khi merge. Khi xong, hãy tóm tắt ngắn gọn việc đã làm bằng ngôn ngữ của đề bài. " + askNote + ")"
	// noGitFooter dùng khi thư mục dự án không dùng git: không có diff để duyệt và không có cách quay lui, nên agent phải
	// dè dặt hơn và kể rõ đã đụng tới file nào.
	noGitFooter = "\n\n(Bạn đang làm việc ngay trong thư mục dự án của người giao việc. Thư mục này không dùng git nên không có cách quay lui: chỉ tạo và sửa những gì đề bài cần, đừng xóa hay ghi đè file không thuộc việc của bạn, và đừng tự tạo repo git. Khi xong, hãy tóm tắt ngắn gọn việc đã làm bằng ngôn ngữ của đề bài, kể rõ những file đã tạo, sửa hoặc xóa. " + askNote + ")"
	askNote     = "Nếu thiếu thông tin mà bạn không thể tự quyết định hợp lý thì đừng đoán: dừng lại và kết thúc câu trả lời bằng một dòng bắt đầu bằng \"CẦN HỎI:\" kèm câu hỏi cho người giao việc."
	// planFooter dùng cho bước lập plan của task có "duyệt plan trước".
	planFooter     = "\n\n(Đây là bước lập kế hoạch. Bạn đang ở trong thư mục dự án của người giao việc và chỉ có tool đọc, tìm kiếm. Hãy tìm hiểu rồi trình bày kế hoạch thực hiện cụ thể bằng ngôn ngữ của đề bài: các bước, những file sẽ sửa và cách kiểm tra kết quả. Chưa sửa gì cả: người giao việc duyệt kế hoạch xong bạn mới bắt tay vào làm. Điều gì cần người giao việc quyết định thì nêu rõ trong kế hoạch.)"
	planResumeNote = "\n\n(Vẫn là bước lập kế hoạch: hãy trình bày lại toàn bộ kế hoạch đã cập nhật, chưa sửa file nào.)"
	planApproved   = "Người giao việc đã duyệt kế hoạch. Hãy thực hiện đúng kế hoạch đó."
)

// promptOpts là những gì ngoài đề bài và bình luận ảnh hưởng tới lời mở đầu của một lần chạy.
type promptOpts struct {
	planning     bool   // lần chạy này chỉ lập plan
	approved     bool   // lần chạy ngay sau khi bạn duyệt plan
	approvedPlan string // nội dung plan vừa duyệt, dùng khi không nối lại được phiên đã lập plan
	skills       string // đoạn giới thiệu skill của task; rỗng = không có
	worktree     bool   // task cũ còn worktree riêng, workbench tự commit cho nó
	noGit        bool   // thư mục dự án không dùng git
}

// composePrompt dựng nội dung gửi agent khi bắt đầu phiên mới: đề bài kèm mọi ghi chú của người giao việc.
func composePrompt(t store.Task, comments []store.Comment, lastSeen int64, o promptOpts) prompts {
	footer := promptFooter
	switch {
	case o.worktree:
		footer = worktreeFooter
	case o.noGit:
		footer = noGitFooter
	}
	var full strings.Builder
	full.WriteString(t.Title)
	if strings.TrimSpace(t.Prompt) != "" {
		full.WriteString("\n\n" + t.Prompt)
	}
	var fresh []string
	for i, c := range comments {
		if i == 0 {
			full.WriteString("\n\nGhi chú bổ sung của người giao việc:")
		}
		full.WriteString("\n- " + c.Body)
		if c.ID > lastSeen {
			fresh = append(fresh, c.Body)
		}
	}
	full.WriteString(o.skills)
	if o.approved && strings.TrimSpace(o.approvedPlan) != "" {
		full.WriteString("\n\nKế hoạch dưới đây đã được người giao việc duyệt, hãy làm theo:\n" + o.approvedPlan)
	}
	if o.planning {
		full.WriteString(planFooter)
	} else {
		full.WriteString(footer)
	}

	notes := strings.Join(fresh, "\n\n")
	var resume string
	switch {
	case o.planning && notes != "":
		resume = notes + planResumeNote
	case o.planning:
		resume = "Hãy rà lại kế hoạch." + planResumeNote
	case o.approved && notes != "":
		resume = planApproved + "\n\nGhi chú thêm của người giao việc:\n" + notes + footer
	case o.approved:
		resume = planApproved + footer
	case notes != "":
		resume = notes
	default:
		resume = "Hãy tiếp tục công việc còn dang dở của task này."
	}
	return prompts{fresh: full.String(), resume: resume}
}

// ---------- Skill và MCP server của task ----------

// Skills trả về thư viện skill của workbench.
func (e *Engine) Skills() *skills.Library { return e.skills }

// skillNote dựng đoạn giới thiệu các skill của task để ghép vào đề bài. Với Claude Code, skill được chép vào thư mục
// làm việc nên chỉ cần nhắc tên; provider chuẩn OpenAI không có cơ chế skill nên nhận thẳng nội dung hướng dẫn.
func (e *Engine) skillNote(t store.Task, claude bool) string {
	if len(t.Skills) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, name := range t.Skills {
		s, err := e.skills.Get(name)
		if err != nil {
			continue
		}
		if claude {
			sb.WriteString("\n- " + s.Name)
			if s.Description != "" {
				sb.WriteString(": " + s.Description)
			}
		} else {
			sb.WriteString("\n\n### " + s.Name + "\n" + s.Body)
		}
	}
	if sb.Len() == 0 {
		return ""
	}
	if !claude {
		head := "\n\nHướng dẫn kèm theo task, dùng phần nào phù hợp với việc đang làm:"
		if t.SkillsMust {
			head = "\n\nHướng dẫn kèm theo task, bắt buộc làm theo:"
		}
		return head + sb.String()
	}
	tail := "\nHãy dùng skill nào phù hợp với việc đang làm."
	if t.SkillsMust {
		tail = "\nBắt buộc dùng các skill trên để làm task này."
	}
	return "\n\nSkill có sẵn cho task này (gọi bằng tool Skill):" + sb.String() + tail
}

// mcpServers đổi các MCP server mà task chọn thành cấu hình nạp vào phiên Claude Code. Server đã bị xóa thì bỏ qua và
// ghi vào log của lần chạy.
func (e *Engine) mcpServers(ctx context.Context, ids []int64, pick store.ToolPick, sink runner.Sink) []runner.MCPServer {
	var out []runner.MCPServer
	var names []string
	for _, id := range ids {
		m, err := e.st.GetMCPServer(ctx, id)
		if err != nil {
			sink.Event(runner.EventSystem, fmt.Sprintf("MCP server #%d mà task chọn không còn nữa, bỏ qua.", id))
			continue
		}
		server, label := mcpConfig(m, pick)
		out = append(out, server)
		names = append(names, label)
	}
	if len(names) > 0 {
		sink.Event(runner.EventSystem, "MCP server được cấp cho lần chạy: "+strings.Join(names, ", ")+".")
	}
	return out
}

// mcpConfig đổi một MCP server đã khai báo thành cấu hình nạp vào phiên Claude Code, theo phần chọn tool pick: server
// có trong pick thì agent chỉ được dùng các tool đã chọn, và các tool còn lại mà workbench biết tên (từ lần hỏi danh
// sách tool gần nhất) bị giấu khỏi phiên. label là tên server kèm số tool được dùng, để ghi vào nhật ký.
func mcpConfig(m store.MCPServer, pick store.ToolPick) (server runner.MCPServer, label string) {
	server = mcpServer(m)
	chosen, ok := pick[m.ID]
	if !ok {
		return server, m.Name
	}
	server.Tools = append([]string{}, chosen...)
	for _, t := range m.Tools {
		if !slices.Contains(chosen, t.Name) {
			server.Hidden = append(server.Hidden, t.Name)
		}
	}
	switch {
	case len(m.Tools) == 0:
		// Chưa hỏi danh sách tool (hoặc server vừa được sửa): vẫn chỉ các tool đã chọn gọi được, nhưng không biết tên
		// các tool còn lại để giấu.
		label = fmt.Sprintf("%s (%d tool được chọn; chưa có danh sách tool của server nên các tool khác chưa được giấu khỏi agent)", m.Name, len(chosen))
	default:
		label = fmt.Sprintf("%s (%d/%d tool)", m.Name, len(chosen), max(len(m.Tools), len(chosen)))
	}
	return server, label
}

// mcpServer viết cách nối tới một MCP server đã khai báo theo dạng cấu hình MCP của Claude Code.
func mcpServer(m store.MCPServer) runner.MCPServer {
	for _, value := range m.Vars {
		applog.Secret(value) // biến của MCP server thường là token: không để lọt vào file log
	}
	config := map[string]any{}
	if m.Kind == store.MCPStdio {
		config["command"], config["args"] = m.Command, m.Args
		if len(m.Vars) > 0 {
			config["env"] = m.Vars
		}
	} else {
		config["type"], config["url"] = m.Kind, m.URL
		if len(m.Vars) > 0 {
			config["headers"] = m.Vars
		}
	}
	return runner.MCPServer{Name: m.Name, Config: config}
}

// installSkills chép skill của task vào thư mục làm việc cho Claude Code và trả về hàm dọn, phải gọi ngay khi chạy xong.
func (j *job) installSkills(workdir string) func() {
	if len(j.task.Skills) == 0 || j.provider.Kind != store.KindClaudeCLI {
		return func() {}
	}
	installed, skipped, cleanup := j.e.skills.Install(workdir, j.task.Skills)
	if len(installed) > 0 {
		names := make([]string, len(installed))
		for i, s := range installed {
			names[i] = s.Name
		}
		j.Event(runner.EventSystem, "Skill được nạp cho lần chạy: "+strings.Join(names, ", ")+".")
	}
	for _, s := range skipped {
		j.Event(runner.EventSystem, "Skill "+s+".")
	}
	return cleanup
}

// extras trả về những thứ task cấp thêm cho mọi phiên Claude Code của lần chạy: MCP server và quyền dùng tool Skill.
func (j *job) extras() (mcp []runner.MCPServer, skillTool bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.mcp, j.skillTool
}

// ---------- Mở thư mục ----------

// SetOpener thay cách mở thư mục trên máy (dùng trong test).
func (e *Engine) SetOpener(open func(path string) error) { e.open = open }

// OpenProjectFolder mở thư mục repo của project bằng trình quản lý file của máy và trả về đường dẫn đã mở.
func (e *Engine) OpenProjectFolder(ctx context.Context, projectID int64) (string, error) {
	p, err := e.st.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	return p.RepoPath, e.openDir(p.RepoPath)
}

// OpenTaskFolder mở thư mục của task: thư mục dự án, nơi agent làm việc. worktree là true thì mở worktree riêng mà task
// cũ còn giữ.
func (e *Engine) OpenTaskFolder(ctx context.Context, taskID int64, worktree bool) (string, error) {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	if worktree {
		if t.Worktree == "" {
			return "", Error("Task không có thư mục làm việc riêng: agent làm việc ngay trong thư mục dự án.")
		}
		return t.Worktree, e.openDir(t.Worktree)
	}
	if t.ProjectID == nil {
		return "", Error("Task chưa gắn với project nào.")
	}
	return e.OpenProjectFolder(ctx, *t.ProjectID)
}

func (e *Engine) openDir(path string) error {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return errorf("Thư mục %s không còn trên máy.", path)
	}
	if err := e.open(path); err != nil {
		return errorf("Không mở được thư mục %s: %v", path, err)
	}
	return nil
}

// OpenFolder mở một thư mục của workbench (ví dụ thư mục log) bằng trình quản lý file của máy.
func (e *Engine) OpenFolder(path string) error { return e.openDir(path) }

// openFolder mở một thư mục bằng trình quản lý file mặc định của hệ điều hành.
func openFolder(path string) error {
	switch runtime.GOOS {
	case "windows":
		// explorer.exe trả mã thoát khác 0 cả khi mở được, nên chỉ khởi chạy mà không chờ kết quả.
		return exec.Command("explorer.exe", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}
