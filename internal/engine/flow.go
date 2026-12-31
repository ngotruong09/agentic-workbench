package engine

import (
	"context"
	"errors"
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
	return e.setDeps(ctx, taskID, deps, false)
}

// setDeps là SetDeps; whileQueued cho đổi cả khi task đang chờ lượt trong hàng chờ, dùng khi nối phiên cho task đó
// (bên gọi đang giữ queueMu nên task không bắt đầu chạy giữa chừng).
func (e *Engine) setDeps(ctx context.Context, taskID int64, deps []int64, whileQueued bool) error {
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
	switch {
	case t.Status == store.StatusRunning || (t.Status == store.StatusQueued && !whileQueued):
		return Error("Task đang trong hàng chờ hoặc đang chạy. Hãy rút khỏi hàng chờ hoặc dừng agent trước khi đổi thứ tự.")
	case t.Status == store.StatusDone || t.Status == store.StatusDiscarded:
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
	// Nối tiếp phiên của task nào thì phải chờ task đó: thôi chờ là thôi nối. Task đã bắt đầu thì phiên đã chép xong,
	// giữ lại để còn biết nó bắt đầu từ đâu.
	if from := t.ContinueFrom; from != nil && !started(t) && !slices.Contains(want, *from) {
		if err := e.st.SetTaskContinue(ctx, taskID, 0); err != nil {
			return err
		}
		e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Thôi nối tiếp phiên của task #%d vì task này không còn chờ nó: task sẽ chạy bằng phiên mới.", *from))
	}
	e.Wake()
	return nil
}

// ---------- Nối tiếp phiên giữa các task ----------

// started cho biết agent đã bắt đầu làm task (đã có lần chạy đầu): từ đó task có phiên của riêng nó.
func started(t store.Task) bool { return t.Worktree != "" || t.BaseSHA != "" }

// sessionFixed trả về lý do không đổi được phiên nối tiếp của task nữa, nil nếu còn đổi được. Phiên nối tiếp chỉ được
// đọc lúc task bắt đầu lần chạy đầu, nên task chưa chạy lần nào thì đổi được, kể cả khi nó đang chờ lượt trong hàng chờ.
func sessionFixed(t store.Task) error {
	switch {
	case t.Status == store.StatusRunning:
		return Error("Task đang chạy nên phiên làm việc của nó không đổi được nữa.")
	case t.Closed():
		return Error("Task đã đóng nên không đổi được phiên làm việc.")
	case started(t):
		return Error("Agent đã bắt đầu làm task này nên phiên làm việc của nó không đổi được nữa.")
	}
	return nil
}

// CheckContinue kiểm tra một task có các trường f (id taskID, 0 nếu chưa tạo) có nối tiếp được phiên của task from hay
// không. Nối tiếp phiên là chép cuộc trò chuyện của agent, nên hai task phải cùng giao cho một agent và cùng project
// (phiên của Claude Code gắn với thư mục làm việc). Task giao cho cụm agent hoặc cho người thì không có phiên để chép.
func (e *Engine) CheckContinue(ctx context.Context, f store.TaskFields, taskID, from int64) error {
	if from == taskID {
		return Error("Task không thể nối tiếp phiên của chính nó.")
	}
	src, err := e.st.GetTask(ctx, from)
	if errors.Is(err, store.ErrNotFound) {
		return errorf("Task #%d không tồn tại.", from)
	}
	if err != nil {
		return err
	}
	switch {
	case f.Assignee != store.AssigneeAgent:
		return Error("Chỉ task giao cho một agent mới nối tiếp phiên được. Task giao cho cụm agent hoặc do người làm thì không.")
	case src.Assignee != store.AssigneeAgent:
		return errorf("Task #%d không giao cho agent nên không có phiên làm việc để nối tiếp.", from)
	case src.Status == store.StatusDiscarded:
		return errorf("Task #%d đã bị bỏ nên không nối tiếp phiên của nó được.", from)
	case src.ProviderID == nil || *src.ProviderID != f.ProviderID:
		return errorf("Task #%d do agent %s làm, khác agent của task này. Hai task phải cùng một agent mới nối tiếp phiên được.", from, src.ProviderName)
	case src.ProjectID == nil || *src.ProjectID != f.ProjectID:
		return errorf("Task #%d thuộc project %s, khác project của task này. Hai task phải cùng project mới nối tiếp phiên được.", from, src.ProjectName)
	}
	return nil
}

// SetContinue chọn task mà task này nối tiếp phiên làm việc: ở lần chạy đầu, agent bắt đầu bằng một bản sao phiên của
// task đó thay vì phiên trống. from bằng 0 là bỏ, task chạy bằng phiên mới. Nối tiếp phiên của task nào thì cũng chờ
// task đó xong, nên task đó được thêm vào danh sách chờ nếu chưa có.
//
// Task đang chờ lượt trong hàng chờ mà chưa chạy lần nào vẫn đổi được: phiên nối tiếp chỉ được đọc lúc task bắt đầu
// chạy. Nối xong task vẫn ở trong hàng chờ và chờ thêm task kia.
func (e *Engine) SetContinue(ctx context.Context, taskID, from int64) error {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	var cur int64
	if t.ContinueFrom != nil {
		cur = *t.ContinueFrom
	}
	if cur == from {
		return nil
	}
	if err := sessionFixed(t); err != nil {
		return err
	}
	if from == 0 {
		if err := e.st.SetTaskContinue(ctx, taskID, 0); err != nil {
			return err
		}
		e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Thôi nối tiếp phiên của task #%d: task sẽ chạy bằng phiên mới.", cur))
		return nil
	}
	if err := e.CheckContinue(ctx, t.Fields(), taskID, from); err != nil {
		return err
	}
	if !slices.Contains(t.DependsOn, from) {
		if err := e.setDeps(ctx, taskID, append(slices.Clone(t.DependsOn), from), true); err != nil {
			return err
		}
	}
	if err := e.st.SetTaskContinue(ctx, taskID, from); err != nil {
		return err
	}
	e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Nối tiếp phiên của task #%d: agent sẽ bắt đầu với những gì đã làm ở task đó.", from))
	return nil
}

// SetContinueCompact bật hoặc tắt việc tóm gọn trước khi làm cho task đang nối tiếp phiên của task khác: ở lần chạy
// đầu, bản sao phiên của task kia được tóm gọn rồi agent mới nhận việc. Phiên của task kia không bị đụng tới.
func (e *Engine) SetContinueCompact(ctx context.Context, taskID int64, on bool) error {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.ContinueCompact == on {
		return nil
	}
	if t.ContinueFrom == nil {
		return Error("Task này không nối tiếp phiên của task nào nên không có gì để tóm gọn. Hãy chọn task để nối tiếp phiên trước.")
	}
	if err := sessionFixed(t); err != nil {
		return err
	}
	if err := e.st.SetTaskContinueCompact(ctx, taskID, on); err != nil {
		return err
	}
	if on {
		e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Tóm gọn phiên của task #%d trước khi làm: agent bắt đầu với bản tóm tắt thay vì toàn bộ phiên đó.", *t.ContinueFrom))
	} else {
		e.log(ctx, "task.edited", &taskID, fmt.Sprintf("Thôi tóm gọn trước khi làm: agent bắt đầu với toàn bộ phiên của task #%d.", *t.ContinueFrom))
	}
	return nil
}

// taskCompactFocus dặn Claude Code giữ lại gì khi tóm gọn bản sao phiên của task trước cho task sau.
const taskCompactFocus = "Giữ nguyên các yêu cầu và quyết định đã chốt, những gì đã tìm hiểu được về mã nguồn, các file đã sửa và lý do sửa, tên file và đường dẫn, và việc còn dang dở."

// compactCopy chép phiên của task from sang một phiên mới rồi tóm gọn bản chép đó, cho task nối tiếp phiên có chọn
// "tóm gọn trước khi làm". Trả về phiên đã tóm gọn; không tóm gọn được thì ok là false, lý do được ghi lại, và task
// chạy với bản sao đầy đủ như khi không chọn. Phiên của task from không bị đụng tới trong cả hai trường hợp.
func (j *job) compactCopy(ctx context.Context, workdir string, from int64, sessionID, sessionData string) (newID, newData string, ok bool) {
	j.Event(runner.EventSystem, fmt.Sprintf("Tóm gọn bản sao phiên của task #%d trước khi làm. Phiên của task #%d giữ nguyên.", from, from))
	sink := &partSink{job: j, part: j.newPart()}
	res, err := j.runner.Run(ctx, runner.Request{
		Workdir: workdir, Model: j.model, Effort: j.effort, MaxTurns: j.set.MaxTurns, ReadOnly: true,
		Compact: true, CompactFocus: taskCompactFocus,
		SessionID: sessionID, SessionData: sessionData, ForkSession: true,
		BaseURL: j.provider.BaseURL, APIKey: j.provider.APIKey,
		PriceIn: j.provider.PriceIn, PriceOut: j.provider.PriceOut, ContextLimit: j.provider.ContextLimit,
	}, sink)
	sink.Usage(res.Usage)
	switch {
	case ctx.Err() != nil:
		return "", "", false // lần chạy bị dừng: không có gì để báo thêm
	case err != nil:
		j.sessionNote(fmt.Sprintf("Không tóm gọn được bản sao phiên của task #%d: %v. Task chạy với bản sao đầy đủ của phiên đó.", from, err))
		return "", "", false
	case res.SessionID == "" && res.SessionData == "":
		j.sessionNote(fmt.Sprintf("Không tóm gọn được bản sao phiên của task #%d: agent không trả về phiên nào. Task chạy với bản sao đầy đủ của phiên đó.", from))
		return "", "", false
	}
	return res.SessionID, res.SessionData, true
}

// inherit tìm phiên của task mà task đang chạy nối tiếp, dùng cho lần chạy đầu của nó. Không lấy được (task kia chưa
// chạy, phiên đã mất, hai task không còn cùng agent và cùng thư mục) thì ok là false và lý do được ghi vào log của lần
// chạy và nhật ký hoạt động: task vẫn chạy, bằng phiên mới.
func (j *job) inherit(ctx context.Context) (from int64, sessionID, sessionData string, ok bool) {
	if j.task.ContinueFrom == nil {
		return 0, "", "", false
	}
	from = *j.task.ContinueFrom
	skip := func(why string) (int64, string, string, bool) {
		j.sessionNote(fmt.Sprintf("Không nối tiếp được phiên của task #%d: %s Task chạy bằng phiên mới.", from, why))
		return from, "", "", false
	}
	src, err := j.e.st.GetTask(ctx, from)
	switch {
	case err != nil:
		return skip("không đọc được task đó.")
	case j.crew != nil || src.Assignee != store.AssigneeAgent || src.ProviderID == nil || *src.ProviderID != j.provider.ID:
		return skip("hai task không cùng một agent.")
	case src.ProjectID == nil || *src.ProjectID != j.project.ID || src.Worktree != "" || j.task.Worktree != "":
		return skip("hai task không cùng thư mục làm việc.")
	}
	sessionID, sessionData, err = j.e.st.TaskSession(ctx, from)
	if err != nil || (sessionID == "" && sessionData == "") {
		return skip("task đó chưa có phiên làm việc nào (chưa chạy, hoặc phiên đã mất).")
	}
	j.Event(runner.EventSystem, fmt.Sprintf("Nối tiếp phiên của task #%d: agent bắt đầu với một bản sao những gì đã làm ở task đó. Phiên của task #%d giữ nguyên.", from, from))
	return from, sessionID, sessionData, true
}

// sessionNote ghi một điều về phiên làm việc vào cả log của lần chạy và nhật ký hoạt động.
func (j *job) sessionNote(msg string) {
	j.Event(runner.EventSystem, msg)
	j.e.log(j.bg, "run.session", &j.task.ID, msg)
}

// continueNote mở đầu lời giao của task nối tiếp phiên: agent đang ở giữa cuộc trò chuyện của task trước, cần biết đây
// là một việc mới chứ không phải ghi chú thêm cho việc cũ.
func continueNote(t store.Task, from int64) string {
	return fmt.Sprintf("(Đây là một task mới, #%d, nối tiếp phiên làm việc của task #%d: những gì bạn đã tìm hiểu và đã làm ở trên vẫn dùng được, không cần làm lại. Task #%d đã kết thúc; việc cần làm bây giờ là task dưới đây.)\n\n", t.ID, from, from)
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
	skillChange  string // lời báo skill của task vừa đổi, ghép vào lời mở khi nối tiếp phiên cũ; rỗng = không đổi
	worktree     bool   // task cũ còn worktree riêng, workbench tự commit cho nó
	noGit        bool   // thư mục dự án không dùng git
	imageDir     string // nơi lưu hình và file đính kèm của các lời trao đổi
	textDir      string // nơi lưu bản chữ dựng sẵn của file đính kèm agent không tự đọc được (file Word)
	seesImages   bool   // agent mở được file hình (Claude Code)
}

// footer là đoạn cuối lời giao của một phiên mới: bối cảnh làm việc của agent, hoặc lời dặn của bước lập plan.
func (o promptOpts) footer() string {
	switch {
	case o.planning:
		return planFooter
	case o.worktree:
		return worktreeFooter
	case o.noGit:
		return noGitFooter
	}
	return promptFooter
}

// composePrompt dựng nội dung gửi agent khi bắt đầu phiên mới: đề bài kèm mọi ghi chú của người giao việc.
func composePrompt(t store.Task, comments []store.Comment, lastSeen int64, o promptOpts) prompts {
	footer := promptOpts{worktree: o.worktree, noGit: o.noGit}.footer()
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
		unread := c.ID > lastSeen
		full.WriteString("\n- " + commentText(c, o, unread))
		if unread {
			fresh = append(fresh, commentText(c, o, true))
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
	return prompts{fresh: full.String(), resume: resume + o.skillChange}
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

// skillChange dựng lời báo cho agent đang nối tiếp phiên cũ rằng skill của task vừa đổi. told là các skill phiên đó đã
// được báo, note là đoạn giới thiệu các skill hiện có (rỗng = task không còn skill nào).
func skillChange(told, note string) string {
	switch {
	case note != "" && told != "":
		return "\n\nNgười giao việc vừa đổi skill của task này. Skill đã nhắc trước đây mà không có tên dưới đây thì đừng dùng nữa." + note
	case note != "":
		return "\n\nNgười giao việc vừa thêm skill cho task này." + note
	case told != "":
		return "\n\nNgười giao việc đã bỏ hết skill của task này: đừng dùng các skill đã nhắc trước đây nữa."
	}
	return ""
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
