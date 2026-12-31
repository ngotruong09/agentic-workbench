package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"workbench/internal/applog"
	"workbench/internal/runner"
	"workbench/internal/store"
)

// Tóm gọn phiên làm việc của task theo yêu cầu của người dùng (nút "Tóm gọn phiên" trên trang task). Task trao đổi lâu
// thì phiên của agent dài dần và mỗi lần chạy tiếp agent phải mang theo cả phiên. Lượt tóm gọn nhờ agent thay phần cũ
// của phiên bằng một bản tóm tắt: các lần chạy sau tốn ít token hơn, đổi lại tốn một lần gọi model và agent chỉ còn
// nhớ bản tóm tắt của phần cũ. Lời đã trao đổi hiện trên trang task vẫn còn đủ.
//
// Lượt tóm gọn là một lần chạy của task (tính token, dừng được, hiện trong bảng Lần chạy) nhưng agent không làm thêm
// việc gì: xong thì task về đúng trạng thái nó có trước đó, không tự nhận kết quả, không thả task đang chờ nó. Việc này
// không qua hàng chờ: nó không sửa file nào nên không phải chờ task khác trong cùng dự án.

// compactSink nhận log và mức dùng của lượt tóm gọn, và giữ lại lời báo của runner để ghi vào cuộc trao đổi.
type compactSink struct {
	job    *job
	mu     sync.Mutex
	notice string // sự kiện tóm gọn gần nhất: dòng đầu là lời báo, sau một dòng trống là bản tóm tắt (nếu có)
	note   string // lời báo gần nhất của runner, dùng khi nó không tóm gọn gì (phiên còn ngắn)
}

func (s *compactSink) Event(kind, content string) {
	s.job.Event(kind, content)
	s.mu.Lock()
	switch kind {
	case runner.EventCompact:
		s.notice = strings.TrimSpace(content)
	case runner.EventSystem:
		s.note = strings.TrimSpace(content)
	}
	s.mu.Unlock()
}

func (s *compactSink) Usage(u runner.Usage) { s.job.Usage(u) }

// CompactTask cho agent tóm gọn phiên làm việc của task ở nền. Lỗi kiểu Error là lỗi để báo thẳng cho người dùng.
func (e *Engine) CompactTask(ctx context.Context, taskID int64) error {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	// Task giao cho cụm: phiên là của cụm (các agent nối tiếp nhau trong một phiên Claude Code), nên người tóm gọn là
	// Claude Code với model và mức effort mặc định của cụm.
	providerID, model, effort, runBy := t.ProviderID, t.Model, t.Effort, ""
	switch {
	case !store.Automated(t.Assignee):
		return Error("Task này bạn tự làm nên không có phiên làm việc nào của agent để tóm gọn.")
	case t.Status == store.StatusRunning || t.Status == store.StatusQueued:
		return Error("Agent đang chạy hoặc task đang chờ tới lượt chạy. Hãy chờ agent chạy xong rồi tóm gọn.")
	case t.Closed():
		return Error("Task đã đóng. Hãy mở lại task rồi tóm gọn.")
	case t.Assignee == store.AssigneeCrew:
		if t.CrewID == nil {
			return Error("Task chưa chọn cụm agent nên không tóm gọn được.")
		}
		c, err := e.st.GetCrew(ctx, *t.CrewID)
		if err != nil {
			return err
		}
		if p, err := e.st.GetProvider(ctx, c.ProviderID); err != nil {
			return err
		} else if p.Kind != store.KindClaudeCLI {
			return Error("Task giao cho cụm agent chạy bằng provider chuẩn OpenAI không giữ phiên làm việc nào nên không có gì để tóm gọn.")
		}
		providerID, model, effort, runBy = &c.ProviderID, c.Model, c.Effort, "cụm "+c.Name
	}
	if t.ProjectID == nil || providerID == nil {
		return Error("Task chưa có project hoặc provider nên không tóm gọn được.")
	}
	sessionID, sessionData, err := e.st.TaskSession(ctx, taskID)
	if err != nil {
		return err
	}
	if sessionID == "" && sessionData == "" {
		return Error("Task chưa có phiên làm việc nào để tóm gọn. Agent chạy ít nhất một lần thì mới có.")
	}
	project, err := e.st.GetProject(ctx, *t.ProjectID)
	if err != nil {
		return err
	}
	provider, err := e.st.GetProvider(ctx, *providerID)
	if err != nil {
		return err
	}
	if runBy == "" {
		runBy = provider.Name
	}
	run, ok := e.runners[provider.Kind]
	if !ok || (provider.Kind != store.KindClaudeCLI && provider.Kind != store.KindOpenAI) {
		return errorf("Provider %s không tóm gọn được phiên.", provider.Name)
	}
	workdir, _, err := e.workdir(ctx, t, project)
	if err != nil {
		return Error(err.Error())
	}
	set, err := e.st.GetSettings(ctx)
	if err != nil {
		return err
	}
	dayStart := e.dayStart()
	if set.DailyTokenCap > 0 {
		used, err := e.st.TokensSince(ctx, dayStart)
		if err != nil {
			return err
		}
		if used >= set.DailyTokenCap {
			return errorf("Đã dùng %s / %s token hôm nay, chạm trần ngày. Nâng trần trong Cài đặt nếu muốn tóm gọn.", Num(used), Num(set.DailyTokenCap))
		}
	}
	if set.TaskTokenCap > 0 && t.Tokens >= set.TaskTokenCap {
		return errorf("Task đã dùng %s token, chạm trần %s token cho một task. Nâng trần trong Cài đặt nếu muốn tóm gọn.", Num(t.Tokens), Num(set.TaskTokenCap))
	}
	if model == "" && len(provider.Models) > 0 {
		model = provider.Models[0]
	}
	effort = provider.EffortFor(effort)
	lastSeen, err := e.st.LastRunCommentID(ctx, taskID)
	if err != nil {
		return err
	}
	applog.Secret(provider.APIKey)

	// Giữ chỗ của task trong danh sách đang chạy trước khi đổi trạng thái, để hai lần bấm sát nhau không cùng chạy.
	e.mu.Lock()
	root := e.root
	if root == nil {
		root = context.Background() // engine chưa Start (chỉ có trong bài thử)
	}
	if _, busy := e.active[taskID]; busy {
		e.mu.Unlock()
		return Error("Agent đang chạy task này. Hãy chờ agent chạy xong rồi tóm gọn.")
	}
	runCtx, cancel := context.WithCancelCause(root)
	e.active[taskID] = cancel
	e.mu.Unlock()
	giveUp := func(err error) error {
		e.release(taskID)
		cancel(nil)
		return err
	}
	// Lượt tóm gọn không đọc bình luận mới nào: mốc bình luận đã đọc giữ nguyên, lần chạy sau vẫn nhận đủ.
	rec, ok, err := e.st.StartSideRun(ctx, taskID, t.Status, runBy, model, store.RunCauseCompact, lastSeen)
	if err != nil {
		return giveUp(err)
	}
	if !ok {
		return giveUp(Error("Task vừa đổi trạng thái nên chưa tóm gọn được. Hãy thử lại."))
	}
	e.log(ctx, "compact.started", &taskID, fmt.Sprintf("Bắt đầu tóm gọn phiên làm việc của task ở lần chạy #%d bằng %s · %s.", rec.ID, runBy, model))

	j := &job{
		e: e, bg: context.WithoutCancel(root), cancel: cancel,
		task: t, project: project, provider: provider, run: rec, set: set, runner: run, model: model, effort: effort,
		dayStart: dayStart,
	}
	j.prog.started = e.now()
	j.prog.lastEvent = j.prog.started
	e.mu.Lock()
	e.jobs[taskID] = j
	e.mu.Unlock()
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			cancel(nil)
			e.Wake()
		}()
		j.compact(runCtx, workdir, sessionID, sessionData)
	}()
	return nil
}

// compact chạy lượt tóm gọn phiên của task rồi đưa task về trạng thái cũ (j.task là task trước khi tóm gọn).
func (j *job) compact(ctx context.Context, workdir, sessionID, sessionData string) {
	e, st := j.e, j.e.st
	j.Event(runner.EventSystem, "Tóm gọn phiên làm việc của task theo yêu cầu của bạn. Agent không làm thêm việc gì ở lần chạy này.")
	sink := &compactSink{job: j}
	res, err := j.runner.Run(ctx, runner.Request{
		Workdir: workdir, Model: j.model, Effort: j.effort, MaxTurns: j.set.MaxTurns, ReadOnly: true,
		Compact: true, CompactFocus: taskCompactFocus,
		SessionID: sessionID, SessionData: sessionData,
		BaseURL: j.provider.BaseURL, APIKey: j.provider.APIKey,
		PriceIn: j.provider.PriceIn, PriceOut: j.provider.PriceOut, ContextLimit: j.provider.ContextLimit,
	}, sink)
	j.Usage(res.Usage)
	res.Usage = j.total()

	status, problem := store.RunSucceeded, ""
	stopped := false
	cause := context.Cause(ctx)
	switch {
	case err == nil:
	case errors.Is(cause, errUserCancel):
		status, stopped = store.RunCanceled, true
	case errors.Is(cause, errTaskCap), errors.Is(cause, errDailyCap):
		status, problem = store.RunFailed, cause.Error()
	case ctx.Err() != nil:
		status, problem = store.RunFailed, interruptedMsg
	case errors.Is(err, runner.ErrSessionGone):
		// Phiên đã bị dọn: bỏ phiên để lần chạy sau bắt đầu phiên mới. Agent đã từng trả lời thì trang task hỏi bạn có
		// tóm tắt cuộc trao đổi đã lưu trước khi chạy tiếp không, như khi một lần chạy thường gặp chuyện này.
		status = store.RunFailed
		st.SetTaskSession(j.bg, j.task.ID, "", "")
		if j.talked() {
			st.SetLostSession(j.bg, j.task.ID, store.LostAsk)
			problem = "Phiên làm việc cũ của agent không còn nên không có gì để tóm gọn, và agent đã quên phần trao đổi trước. Trên trang task, hãy chọn tóm tắt cuộc trao đổi rồi chạy tiếp, hoặc chạy tiếp không tóm tắt."
		} else {
			problem = "Phiên làm việc cũ của agent không còn nên không có gì để tóm gọn. Lần chạy sau sẽ bắt đầu phiên mới từ đề bài."
		}
	default:
		status, problem = store.RunFailed, err.Error()
	}
	if res.SessionID != "" || res.SessionData != "" {
		if serr := st.SetTaskSession(j.bg, j.task.ID, res.SessionID, res.SessionData); serr != nil {
			log.Printf("lưu phiên của task #%d: %v", j.task.ID, serr)
		}
	}

	// Lời ghi vào cuộc trao đổi: lời báo kèm bản tóm tắt khi tóm gọn được, lý do khi không. Bạn tự dừng thì không ghi gì.
	sink.mu.Lock()
	notice, note := sink.notice, sink.note
	sink.mu.Unlock()
	runNote, said := problem, ""
	switch {
	case stopped:
		runNote = errUserCancel.Error()
		j.Event(runner.EventSystem, runNote)
	case problem != "":
		j.Event(runner.EventError, problem)
		said = "Không tóm gọn được phiên. " + problem
	case notice != "":
		said = notice
	default:
		// Runner chạy xong mà không tóm gọn gì: phiên còn ngắn.
		if said = note; said == "" || !strings.Contains(said, "tóm gọn") {
			said = "Phiên còn ngắn, chưa có phần cũ nào để tóm gọn."
		}
	}
	if said != "" {
		if _, cerr := st.AddComment(j.bg, j.task.ID, store.AuthorSystem, said, &j.run.ID); cerr != nil {
			log.Printf("ghi kết quả tóm gọn của task #%d: %v", j.task.ID, cerr)
		}
	}
	if ferr := st.FinishRun(j.bg, j.run.ID, status, runNote); ferr != nil {
		log.Printf("kết thúc lần chạy #%d: %v", j.run.ID, ferr)
	}
	applog.Infof("lần chạy", "task #%d lần chạy #%d (tóm gọn phiên) kết thúc: %s · %d token vào (%d từ cache) · %d token ra",
		j.task.ID, j.run.ID, status, res.Usage.Input, res.Usage.Cached, res.Usage.Output)
	// Gỡ khỏi danh sách đang chạy trước khi trả task về trạng thái cũ, như execute.
	e.release(j.task.ID)
	if rerr := st.RestoreTask(j.bg, j.task); rerr != nil {
		log.Printf("trả task #%d về trạng thái cũ sau khi tóm gọn: %v", j.task.ID, rerr)
	}
	used := Num(res.Usage.Input+res.Usage.Output) + " token"
	switch {
	case stopped:
		e.log(j.bg, "compact.canceled", &j.task.ID, fmt.Sprintf("Bạn đã dừng lượt tóm gọn phiên ở lần chạy #%d (%s). Phiên của agent giữ nguyên.", j.run.ID, used))
	case problem != "":
		e.log(j.bg, "compact.failed", &j.task.ID, fmt.Sprintf("Không tóm gọn được phiên ở lần chạy #%d (%s): %s", j.run.ID, used, problem))
	default:
		first, _, _ := strings.Cut(said, "\n")
		e.log(j.bg, "compact.done", &j.task.ID, fmt.Sprintf("Lần chạy #%d (tốn %s): %s", j.run.ID, used, first))
	}
}
