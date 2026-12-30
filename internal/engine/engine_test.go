package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"workbench/internal/gitx"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// fakeRunner đóng vai agent: mỗi lần chạy gọi fn, và ghi lại các request đã nhận.
type fakeRunner struct {
	mu       sync.Mutex
	requests []runner.Request
	fn       func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error)
}

func (f *fakeRunner) Run(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	fn := f.fn
	f.mu.Unlock()
	return fn(ctx, req, sink)
}

func (f *fakeRunner) request(i int) runner.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func (f *fakeRunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// writes trả về hành vi agent: ghi một file vào thư mục làm việc rồi báo đã dùng tokens token.
func writes(name, content string, tokens int64) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if err := writeFile(filepath.Join(req.Workdir, name), content); err != nil {
			return runner.Result{}, err
		}
		sink.Event(runner.EventText, "đang ghi "+name)
		u := runner.Usage{Input: tokens, Cached: 9_000_000, Output: 0, Cost: 0.25, Turns: 1}
		sink.Usage(u)
		return runner.Result{Text: "Đã ghi " + name, SessionID: "phiên-1", Usage: u}, nil
	}
}

// blocks trả về hành vi agent: báo mức dùng rồi treo cho tới khi bị dừng.
func blocks(tokens int64) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		u := runner.Usage{Input: tokens, Turns: 1}
		sink.Usage(u)
		<-ctx.Done()
		return runner.Result{Usage: u}, context.Cause(ctx)
	}
}

type fixture struct {
	t        *testing.T
	ctx      context.Context
	st       *store.Store
	e        *Engine
	fake     *fakeRunner
	repo     string
	project  store.Project
	provider store.Provider
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "workbench.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{fn: writes("out.txt", "kết quả\n", 100)}
	e, err := New(st, dataDir, map[string]runner.Runner{store.KindClaudeCLI: fake})
	if err != nil {
		t.Fatal(err)
	}
	// Dừng mọi lần chạy và chờ chúng ghi xong trước khi đóng database và xóa thư mục tạm.
	t.Cleanup(func() {
		cancel()
		e.Wait()
		st.Close()
	})
	repo := testutil.NewRepo(t)
	project, err := st.CreateProject(ctx, "demo", repo)
	if err != nil {
		t.Fatal(err)
	}
	providers, _ := st.ListProviders(ctx)
	return &fixture{t: t, ctx: ctx, st: st, e: e, fake: fake, repo: repo, project: project, provider: providers[0]}
}

func (f *fixture) task(title string, deps ...int64) store.Task {
	f.t.Helper()
	task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: title, Prompt: "đề bài", Assignee: store.AssigneeAgent, ProjectID: f.project.ID, ProviderID: f.provider.ID, Model: "haiku"}, DependsOn: deps})
	if err != nil {
		f.t.Fatal(err)
	}
	return task
}

// withWorktree biến task thành task tạo từ bản workbench cũ: đã có worktree và nhánh riêng tách từ HEAD của repo.
func (f *fixture) withWorktree(id int64) store.Task {
	f.t.Helper()
	branch := fmt.Sprintf("workbench/task-%d-old", id)
	path := filepath.Join(f.t.TempDir(), "wt")
	base, err := gitx.AddWorktree(f.ctx, f.repo, path, branch)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetTaskWorktree(f.ctx, id, branch, path, base); err != nil {
		f.t.Fatal(err)
	}
	return mustTask(f, id)
}

func (f *fixture) enqueue(id int64) {
	f.t.Helper()
	if err := f.e.Enqueue(f.ctx, id, "manual"); err != nil {
		f.t.Fatalf("Enqueue: %v", err)
	}
}

// waitFor chờ task đạt trạng thái mong muốn rồi trả về task.
func (f *fixture) waitFor(id int64, status string) store.Task {
	f.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		task, err := f.st.GetTask(f.ctx, id)
		if err != nil {
			f.t.Fatal(err)
		}
		if task.Status == status {
			return task
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("task #%d: chờ trạng thái %s nhưng vẫn là %s (lỗi: %s)", id, status, task.Status, task.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// runToReview xếp hàng task, chạy một vòng điều phối và chờ agent xong.
func (f *fixture) runToReview(id int64) store.Task {
	f.t.Helper()
	f.enqueue(id)
	f.e.Tick(f.ctx)
	return f.waitFor(id, store.StatusReview)
}

func (f *fixture) status(id int64) string {
	f.t.Helper()
	task, err := f.st.GetTask(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return task.Status
}

func TestRunReviewAcceptLifecycle(t *testing.T) {
	f := setup(t)
	task := f.task("Viết file")
	if _, err := f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "nhớ dùng tiếng Việt", nil); err != nil {
		t.Fatal(err)
	}
	head := testutil.Git(t, f.repo, "rev-parse", "HEAD")
	done := f.runToReview(task.ID)

	// Agent làm việc ngay trong thư mục dự án: không worktree, không nhánh riêng; mốc so sánh là commit lúc bắt đầu.
	req := f.fake.request(0)
	if req.Workdir != f.project.RepoPath || done.Worktree != "" || done.Branch != "" || done.BaseSHA != head || req.Model != "haiku" {
		t.Fatalf("request: %+v, task: %+v", req, done)
	}
	if req.Prompt != "Viết file\n\nđề bài\n\nGhi chú bổ sung của người giao việc:\n- nhớ dùng tiếng Việt"+promptFooter {
		t.Fatalf("prompt lần đầu: %q", req.Prompt)
	}
	if req.AllowCommands || !req.AllTools || req.Chrome || req.MaxTurns != store.DefaultSettings().MaxTurns {
		t.Fatalf("cài đặt mặc định: Claude Code được cấp mọi tool nhưng không điều khiển Chrome, provider chuẩn OpenAI không có tool chạy lệnh: %+v", req)
	}
	// File agent ghi nằm ngay trong dự án và workbench không commit.
	if got := testutil.Read(t, filepath.Join(f.repo, "out.txt")); got != "kết quả\n" {
		t.Fatalf("file trong thư mục dự án: %q", got)
	}
	if testutil.Git(t, f.repo, "rev-parse", "HEAD") != head || !strings.Contains(testutil.Git(t, f.repo, "status", "--porcelain"), "?? out.txt") {
		t.Fatal("workbench không được commit thay đổi của agent")
	}

	// Trần chỉ tính token mới (100), không tính 9 triệu token đọc từ cache.
	if done.Tokens != 100 || done.Cost != 0.25 {
		t.Fatalf("tổng mức dùng trên task: tokens=%d cost=%v", done.Tokens, done.Cost)
	}
	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.RunSucceeded || runs[0].CachedTokens != 9_000_000 || runs[0].FinishedAt == nil {
		t.Fatalf("runs: %+v", runs)
	}
	comments, _ := f.st.ListComments(f.ctx, task.ID, 0, store.AuthorAgent)
	if len(comments) != 1 || comments[0].Body != "Đã ghi out.txt" {
		t.Fatalf("bình luận của agent: %+v", comments)
	}
	events, _ := f.st.ListRunEvents(f.ctx, runs[0].ID, 0, 100)
	if len(events) < 2 || events[0].Content != "đang ghi out.txt" {
		t.Fatalf("log lần chạy: %+v", events)
	}

	diff, err := f.e.Diff(f.ctx, task.ID)
	if err != nil || !diff.Direct || diff.HasWorktree || !strings.Contains(diff.Patch, "+kết quả") || !strings.Contains(diff.Stat, "out.txt | file mới") || diff.TargetBranch != "main" {
		t.Fatalf("diff: %+v %v", diff, err)
	}

	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	// Nhận kết quả chỉ đánh dấu task xong: file vẫn ở đó, vẫn chưa commit.
	if got := testutil.Read(t, filepath.Join(f.repo, "out.txt")); got != "kết quả\n" {
		t.Fatalf("file trong thư mục dự án sau khi nhận: %q", got)
	}
	if f.status(task.ID) != store.StatusDone || testutil.Git(t, f.repo, "rev-parse", "HEAD") != head {
		t.Fatalf("sau Accept: %s", f.status(task.ID))
	}
	if err := f.e.Accept(f.ctx, task.ID); err == nil {
		t.Fatal("Accept lần hai phải bị từ chối")
	}
}

func TestCommentResumesSameSessionWithOnlyNewComments(t *testing.T) {
	f := setup(t)
	task := f.task("Việc")
	f.runToReview(task.ID)

	if _, err := f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "sửa thêm phần A", nil); err != nil {
		t.Fatal(err)
	}
	f.fake.fn = writes("out.txt", "bản hai\n", 50)
	if err := f.e.Enqueue(f.ctx, task.ID, "comment"); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	for f.fake.count() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	second := f.waitFor(task.ID, store.StatusReview)

	first, resumed := f.fake.request(0), f.fake.request(1)
	if resumed.SessionID != "phiên-1" || resumed.Prompt != "sửa thêm phần A" || resumed.Workdir != first.Workdir {
		t.Fatalf("lần chạy nối tiếp: %+v", resumed)
	}
	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 2 || runs[1].Cause != "comment" || second.Tokens != 150 {
		t.Fatalf("runs: %+v, tokens=%d", runs, second.Tokens)
	}
	diff, _ := f.e.Diff(f.ctx, task.ID)
	if !strings.Contains(diff.Patch, "+bản hai") || strings.Contains(diff.Patch, "+kết quả") {
		t.Fatalf("diff phải là tổng thay đổi so với lúc task bắt đầu: %s", diff.Patch)
	}

	// Chạy lại mà không có bình luận mới: nhắc agent làm tiếp.
	f.runToReview(task.ID)
	if got := f.fake.request(2).Prompt; got != "Hãy tiếp tục công việc còn dang dở của task này." {
		t.Fatalf("prompt khi không có bình luận mới: %q", got)
	}
}

func TestDependentTaskWaitsUntilDependencyIsAccepted(t *testing.T) {
	f := setup(t)
	a := f.task("A")
	b := f.task("B", a.ID)
	f.fake.fn = writes("a.txt", "A\n", 10)
	f.enqueue(b.ID)
	f.enqueue(a.ID)
	f.e.Tick(f.ctx)
	f.waitFor(a.ID, store.StatusReview)
	f.e.Tick(f.ctx)
	if f.status(b.ID) != store.StatusQueued || f.fake.count() != 1 {
		t.Fatalf("B phải chờ A được nhận: status=%s, số lần chạy=%d", f.status(b.ID), f.fake.count())
	}
	bTask, _ := f.st.GetTask(f.ctx, b.ID)
	if blocked, _ := f.e.Blocked(f.ctx, bTask); len(blocked) != 1 || blocked[0] != a.ID {
		t.Fatalf("Blocked: %v", blocked)
	}

	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		// B chạy sau khi A được nhận, trong cùng thư mục dự án, nên phải thấy file của A.
		if !testutil.Exists(filepath.Join(req.Workdir, "a.txt")) {
			return runner.Result{}, errors.New("thư mục làm việc của B không có file của A")
		}
		return writes("b.txt", "B\n", 10)(ctx, req, sink)
	}
	f.e.Tick(f.ctx)
	f.waitFor(b.ID, store.StatusReview)
}

func TestDailyCapPausesQueue(t *testing.T) {
	f := setup(t)
	set := store.DefaultSettings()
	set.DailyTokenCap = 150
	f.st.SaveSettings(f.ctx, set)
	first, second := f.task("một"), f.task("hai")

	f.fake.fn = writes("x.txt", "x", 200) // một lần chạy đã vượt trần ngày
	f.runToReview(first.ID)
	f.enqueue(second.ID)
	f.e.Tick(f.ctx)
	f.e.Tick(f.ctx)
	if f.status(second.ID) != store.StatusQueued || f.fake.count() != 1 {
		t.Fatalf("task thứ hai phải nằm chờ: %s, số lần chạy=%d", f.status(second.ID), f.fake.count())
	}
	status, err := f.e.Status(f.ctx)
	if err != nil || !strings.Contains(status.Paused, "200 / 150") || status.TokensToday != 200 || status.Queued != 1 || status.Review != 1 {
		t.Fatalf("Status: %+v %v", status, err)
	}
	activity, _ := f.st.ListActivity(f.ctx, 100)
	capNotes := 0
	for _, a := range activity {
		if a.Kind == "cap.daily" {
			capNotes++
		}
	}
	if capNotes != 1 {
		t.Fatalf("nhật ký phải ghi việc tạm dừng đúng một lần, nhận %d", capNotes)
	}

	// Sang ngày mới thì hàng chờ chạy lại.
	f.e.now = func() time.Time { return time.Now().AddDate(0, 0, 1) }
	f.e.Tick(f.ctx)
	f.waitFor(second.ID, store.StatusReview)
	if status, _ := f.e.Status(f.ctx); status.Paused != "" {
		t.Fatalf("hết tạm dừng: %+v", status)
	}
}

func TestCapsStopARunInProgress(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*store.Settings)
		want string
	}{
		"trần task": {func(s *store.Settings) { s.TaskTokenCap = 500 }, errTaskCap.Error()},
		"trần ngày": {func(s *store.Settings) { s.DailyTokenCap = 500 }, errDailyCap.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			set := store.DefaultSettings()
			tc.set(&set)
			f.st.SaveSettings(f.ctx, set)
			task := f.task("tốn token")
			f.fake.fn = blocks(600)
			f.enqueue(task.ID)
			f.e.Tick(f.ctx)
			failed := f.waitFor(task.ID, store.StatusFailed)
			runs, _ := f.st.ListRuns(f.ctx, task.ID)
			if failed.Error != tc.want || len(runs) != 1 || runs[0].Status != store.RunFailed || runs[0].InputTokens != 600 {
				t.Fatalf("task=%+v runs=%+v", failed, runs)
			}
		})
	}
}

func TestTaskOverItsCapIsNotStartedAgain(t *testing.T) {
	f := setup(t)
	task := f.task("đã tốn nhiều")
	f.fake.fn = writes("x.txt", "x", 300)
	f.runToReview(task.ID)

	set := store.DefaultSettings()
	set.TaskTokenCap = 300
	f.st.SaveSettings(f.ctx, set)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	failed := f.waitFor(task.ID, store.StatusFailed)
	if f.fake.count() != 1 || !strings.Contains(failed.Error, "chạm trần") {
		t.Fatalf("không được chạy thêm: số lần chạy=%d, lỗi=%q", f.fake.count(), failed.Error)
	}
}

func TestCancelRunningAndQueued(t *testing.T) {
	f := setup(t)
	set := store.DefaultSettings()
	set.MaxConcurrency = 1
	f.st.SaveSettings(f.ctx, set)
	running, waiting := f.task("đang chạy"), f.task("đang chờ")
	f.fake.fn = blocks(10)
	f.enqueue(running.ID)
	f.enqueue(waiting.ID)
	f.e.Tick(f.ctx)
	f.waitFor(running.ID, store.StatusRunning)
	if f.status(waiting.ID) != store.StatusQueued {
		t.Fatalf("giới hạn chạy cùng lúc = 1 nên task thứ hai phải chờ, nhận %s", f.status(waiting.ID))
	}
	if err := f.e.Discard(f.ctx, running.ID); err == nil {
		t.Fatal("không được bỏ task đang chạy")
	}

	if err := f.e.Cancel(f.ctx, waiting.ID); err != nil || f.status(waiting.ID) != store.StatusCanceled {
		t.Fatalf("hủy task đang chờ: %v, %s", err, f.status(waiting.ID))
	}
	if err := f.e.Cancel(f.ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	// Dừng agent đang chạy: task về chờ duyệt, không mang lỗi; lần chạy ghi là bị dừng.
	stopped := f.waitFor(running.ID, store.StatusReview)
	runs, _ := f.st.ListRuns(f.ctx, running.ID)
	if runs[0].Status != store.RunCanceled || runs[0].Error != errUserCancel.Error() || stopped.Error != "" {
		t.Fatalf("sau khi dừng: %+v %+v", stopped, runs)
	}
	if err := f.e.Cancel(f.ctx, running.ID); err == nil {
		t.Fatal("dừng task đã dừng phải bị từ chối")
	}
}

// Chạy lại ngay khi lần chạy trước vừa xong: lần chạy mới vẫn phải dừng được.
func TestRerunRightAfterFinishCanStillBeCanceled(t *testing.T) {
	f := setup(t)
	task := f.task("chạy lại ngay")
	for i := 0; i < 3; i++ {
		f.fake.fn = writes("out.txt", "x\n", 1)
		f.runToReview(task.ID)
		f.fake.fn = blocks(1)
		f.enqueue(task.ID)
		f.e.Tick(f.ctx)
		f.waitFor(task.ID, store.StatusRunning)
		if err := f.e.Cancel(f.ctx, task.ID); err != nil {
			t.Fatalf("vòng %d: Cancel: %v", i, err)
		}
		// Trước khi bấm dừng task đang ở trạng thái đang chạy, nên chờ về chờ duyệt là chờ đúng lần dừng này.
		f.waitFor(task.ID, store.StatusReview)
		if n := f.e.activeCount(); n != 0 {
			t.Fatalf("vòng %d: còn %d lần chạy trong danh sách đang chạy", i, n)
		}
	}
}

// Bỏ task: workbench không hoàn tác gì trong thư mục dự án.
func TestDiscardLeavesProjectFolderAlone(t *testing.T) {
	f := setup(t)
	task := f.task("bỏ đi")
	f.runToReview(task.ID)
	head := testutil.Git(t, f.repo, "rev-parse", "HEAD")

	if err := f.e.Discard(f.ctx, task.ID); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if f.status(task.ID) != store.StatusDiscarded {
		t.Fatalf("sau Discard: %s", f.status(task.ID))
	}
	if got := testutil.Git(t, f.repo, "rev-parse", "HEAD"); got != head || testutil.Read(t, filepath.Join(f.repo, "out.txt")) != "kết quả\n" {
		t.Fatal("bỏ task không được đụng vào thư mục dự án")
	}
	if err := f.e.Enqueue(f.ctx, task.ID, "manual"); err == nil {
		t.Fatal("task đã bỏ không được chạy lại")
	}
}

// Thư mục dự án không dùng git: task vẫn chạy, duyệt, nhận như thường; agent được dặn riêng vì không có cách quay lui;
// phần thay đổi không liệt kê được gì thay vì báo lỗi. Thư mục về sau có git thì chỉ task mới mới có mốc để so.
func TestProjectFolderWithoutGit(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(t.TempDir(), "tai-lieu")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain, err := f.st.CreateProject(f.ctx, "tài liệu", dir)
	if err != nil {
		t.Fatal(err)
	}
	f.project = plain
	task := f.task("Viết ghi chú")
	done := f.runToReview(task.ID)

	req := f.fake.request(0)
	if req.Workdir != dir || done.BaseSHA != noGitBase || !strings.HasSuffix(req.Prompt, noGitFooter) || strings.Contains(req.Prompt, "nhánh") {
		t.Fatalf("request: %+v, task: %+v", req, done)
	}
	if got := testutil.Read(t, filepath.Join(dir, "out.txt")); got != "kết quả\n" || testutil.Exists(filepath.Join(dir, ".git")) {
		t.Fatalf("agent ghi vào thư mục dự án, workbench không tự tạo repo git: %q", got)
	}
	diff, err := f.e.Diff(f.ctx, task.ID)
	if err != nil || !diff.NoGit || !diff.Direct || diff.Patch != "" || diff.Stat != "" {
		t.Fatalf("diff: %+v %v", diff, err)
	}
	// Task đã chạy thì theo đúng quy tắc của task đã chạy: không sửa được đề bài, không xóa được.
	changed := done.Fields()
	changed.Prompt = "đề bài khác"
	refused(t, f.e.Edit(f.ctx, task.ID, changed), "Agent đã bắt đầu làm task này")
	refused(t, f.e.Delete(f.ctx, task.ID), "đã có lần chạy")
	if err := f.e.Accept(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusDone {
		t.Fatalf("Accept: %v, status=%s", err, f.status(task.ID))
	}

	// Sau này thư mục dùng git: task cũ không có mốc nên vẫn không liệt kê được; task mới thì xem được thay đổi.
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	if old, err := f.e.Diff(f.ctx, task.ID); err != nil || !old.NoGit {
		t.Fatalf("task bắt đầu trước khi có git: %+v %v", old, err)
	}
	next := f.task("Việc sau khi có git")
	f.fake.fn = writes("moi.txt", "mới\n", 10)
	after := f.runToReview(next.ID)
	fresh, err := f.e.Diff(f.ctx, next.ID)
	if err != nil || fresh.NoGit || after.BaseSHA == noGitBase || !strings.Contains(fresh.Patch, "+mới") || !strings.HasSuffix(f.fake.request(1).Prompt, promptFooter) {
		t.Fatalf("task tạo sau khi có git: base=%s diff=%+v %v", after.BaseSHA, fresh, err)
	}
}

// Mở lại task đã xong: task về chờ duyệt, không có gì tự chạy, thư mục dự án giữ nguyên; bình luận rồi chạy tiếp thì agent
// nối đúng phiên cũ, và nhận kết quả lần nữa được như thường.
func TestReopenBringsDoneTaskBackToReview(t *testing.T) {
	f := setup(t)
	task := f.task("Việc cần sửa thêm")
	f.runToReview(task.ID)
	refused(t, f.e.Reopen(f.ctx, task.ID), "Chỉ mở lại được task đã xong")
	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}

	if err := f.e.Reopen(f.ctx, task.ID); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	f.e.Tick(f.ctx)
	if f.status(task.ID) != store.StatusReview || f.fake.count() != 1 || f.kinds(task.ID)["task.reopened"] != 1 {
		t.Fatalf("sau khi mở lại: status=%s, số lần chạy=%d, nhật ký=%v", f.status(task.ID), f.fake.count(), f.kinds(task.ID))
	}
	if got := testutil.Read(t, filepath.Join(f.repo, "out.txt")); got != "kết quả\n" {
		t.Fatalf("mở lại không được đụng vào thư mục dự án: %q", got)
	}
	refused(t, f.e.Reopen(f.ctx, task.ID), "Chỉ mở lại được task đã xong")

	if _, err := f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "sửa thêm phần B", nil); err != nil {
		t.Fatal(err)
	}
	f.fake.fn = writes("out.txt", "bản hai\n", 50)
	if err := f.e.Enqueue(f.ctx, task.ID, "comment"); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	for f.fake.count() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	f.waitFor(task.ID, store.StatusReview)
	if again := f.fake.request(1); again.SessionID != "phiên-1" || again.Prompt != "sửa thêm phần B" {
		t.Fatalf("lần chạy sau khi mở lại phải nối phiên cũ và chỉ gửi bình luận mới: %+v", again)
	}
	if err := f.e.Accept(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusDone {
		t.Fatalf("nhận kết quả lần hai: %v, status=%s", err, f.status(task.ID))
	}
}

// Lỡ tay mở lại thì hoàn tác được: task về xong với đúng giờ xong cũ, task chờ nó chạy tiếp. Agent đã chạy thêm thì hết
// hoàn tác, vì kết quả mới phải được xem rồi mới nhận.
func TestUndoReopenPutsTaskBackAsItWas(t *testing.T) {
	f := setup(t)
	a := f.task("A")
	b := f.task("B", a.ID)
	f.runToReview(a.ID)
	refused(t, f.e.UndoReopen(f.ctx, a.ID), "Chỉ hoàn tác được khi task vừa mở lại")
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	doneAt := mustTask(f, a.ID).StatusAt
	time.Sleep(20 * time.Millisecond) // để giờ mở lại chắc chắn khác giờ xong

	if err := f.e.Reopen(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := mustTask(f, a.ID); !got.Reopened || got.Status != store.StatusReview || !got.StatusAt.After(doneAt) {
		t.Fatalf("sau khi mở lại: %+v", got)
	}
	f.enqueue(b.ID)
	f.e.Tick(f.ctx)
	if f.status(b.ID) != store.StatusQueued {
		t.Fatalf("B phải chờ A: %s", f.status(b.ID))
	}

	if err := f.e.UndoReopen(f.ctx, a.ID); err != nil {
		t.Fatalf("UndoReopen: %v", err)
	}
	got := mustTask(f, a.ID)
	if got.Status != store.StatusDone || got.Reopened || !got.StatusAt.Equal(doneAt) {
		t.Fatalf("hoàn tác phải trả task về xong với giờ xong cũ %v: %+v", doneAt, got)
	}
	if kinds := f.kinds(a.ID); kinds["task.reopen_undone"] != 1 || kinds["task.accepted"] != 1 || f.fake.count() != 1 {
		t.Fatalf("nhật ký: %v, số lần chạy=%d", kinds, f.fake.count())
	}
	refused(t, f.e.UndoReopen(f.ctx, a.ID), "Chỉ hoàn tác được khi task vừa mở lại")
	f.e.Tick(f.ctx)
	f.waitFor(b.ID, store.StatusReview)

	// Mở lại rồi cho agent chạy thêm: không còn hoàn tác được nữa.
	if err := f.e.Reopen(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.runToReview(a.ID)
	if mustTask(f, a.ID).Reopened {
		t.Fatal("agent đã chạy thêm thì task không còn là vừa mở lại")
	}
	refused(t, f.e.UndoReopen(f.ctx, a.ID), "Chỉ hoàn tác được khi task vừa mở lại")
	if f.status(a.ID) != store.StatusReview {
		t.Fatalf("task phải ở lại chờ duyệt: %s", f.status(a.ID))
	}

	// Mở lại rồi nhận kết quả bằng nút: lần mở lại sau đó là một lần mới, hoàn tác về đúng giờ xong của lần nhận này.
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	second := mustTask(f, a.ID)
	if second.Reopened || !second.StatusAt.After(doneAt) {
		t.Fatalf("sau lần nhận thứ hai: %+v", second)
	}
	mine := f.own("Việc của tôi", store.AssigneeMe)
	refused(t, f.e.UndoReopen(f.ctx, mine.ID), "chỉ dành cho task giao cho agent")
}

// Task đang chờ một task bị mở lại thì chờ lại cho tới khi task đó được nhận kết quả lần nữa.
func TestReopenedTaskHoldsBackTasksWaitingOnIt(t *testing.T) {
	f := setup(t)
	a := f.task("A")
	b := f.task("B", a.ID)
	f.runToReview(a.ID)
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Reopen(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.enqueue(b.ID)
	f.e.Tick(f.ctx)
	if f.status(b.ID) != store.StatusQueued || f.fake.count() != 1 {
		t.Fatalf("B phải chờ A được nhận lại: status=%s, số lần chạy=%d", f.status(b.ID), f.fake.count())
	}
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(b.ID, store.StatusReview)
}

// Chỉ task của agent đã xong hoặc đã bỏ mới mở lại được: task bạn tự làm thì tự chuyển trạng thái.
func TestReopenRefusesOwnAndOpenTasks(t *testing.T) {
	f := setup(t)
	mine := f.own("Gọi cho khách", store.AssigneeMe)
	if err := f.e.Move(f.ctx, mine.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	refused(t, f.e.Reopen(f.ctx, mine.ID), "chỉ dành cho task giao cho agent")

	fresh := f.task("Chưa chạy")
	refused(t, f.e.Reopen(f.ctx, fresh.ID), "Chỉ mở lại được task đã xong hoặc đã bỏ")
}

// Task đã bỏ mở lại được: về chờ duyệt, không tự chạy gì, cuộc trao đổi và phiên của agent còn nguyên nên bình luận tiếp
// là agent làm tiếp. Lần mở lại này không có hoàn tác; đổi ý thì bỏ lần nữa.
func TestReopenDiscardedTaskBringsItBackToReview(t *testing.T) {
	f := setup(t)
	task := f.task("Bỏ nhầm")
	f.runToReview(task.ID)
	waiting := f.task("Chờ task kia", task.ID)
	f.enqueue(waiting.ID)
	if err := f.e.Discard(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}

	if err := f.e.Reopen(f.ctx, task.ID); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	back := mustTask(f, task.ID)
	if back.Status != store.StatusReview || back.Reopened || back.Error != "" || f.kinds(task.ID)["task.reopened"] != 1 {
		t.Fatalf("task đã bỏ sau khi mở lại: %+v", back)
	}
	refused(t, f.e.UndoReopen(f.ctx, task.ID), "Chỉ hoàn tác được khi task vừa mở lại")
	f.e.Tick(f.ctx)
	if f.fake.count() != 1 || f.status(waiting.ID) != store.StatusQueued {
		t.Fatalf("mở lại không được tự chạy gì: %d lần gọi agent, task chờ nó %s", f.fake.count(), f.status(waiting.ID))
	}

	f.say(task.ID, "làm tiếp phần B")
	f.runToReview(task.ID)
	if again := f.fake.request(1); again.SessionID != "phiên-1" || again.Prompt != "làm tiếp phần B" {
		t.Fatalf("lần chạy sau khi mở lại task đã bỏ: %+v", again)
	}
	// Đổi ý thì bỏ lần nữa, rồi vẫn mở lại được.
	if err := f.e.Discard(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusDiscarded {
		t.Fatalf("bỏ lần nữa: %v, %s", err, f.status(task.ID))
	}
	if err := f.e.Reopen(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusReview {
		t.Fatalf("mở lại lần nữa: %v, %s", err, f.status(task.ID))
	}

	// Task chưa chạy lần nào mà bị bỏ cũng về chờ duyệt, và cho chạy được từ đó.
	never := f.task("Chưa chạy đã bỏ")
	if err := f.e.Discard(f.ctx, never.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Reopen(f.ctx, never.ID); err != nil || f.status(never.ID) != store.StatusReview {
		t.Fatalf("mở lại task chưa chạy: %v, %s", err, f.status(never.ID))
	}
	f.runToReview(never.ID)
}

// Agent sửa ngay trong thư mục dự án nên mỗi dự án chỉ chạy một task một lúc; dự án khác vẫn chạy song song.
func TestOneTaskPerProjectAtATime(t *testing.T) {
	f := setup(t)
	set := store.DefaultSettings()
	set.MaxConcurrency = 3
	f.st.SaveSettings(f.ctx, set)
	other, err := f.st.CreateProject(f.ctx, "khác", testutil.NewRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	first, second := f.task("một"), f.task("hai")
	elsewhere, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: "dự án khác", Assignee: store.AssigneeAgent, ProjectID: other.ID, ProviderID: f.provider.ID, Model: "haiku"}})
	if err != nil {
		t.Fatal(err)
	}
	old := f.withWorktree(f.task("còn worktree riêng").ID)
	f.fake.fn = blocks(1)
	for _, id := range []int64{first.ID, second.ID, elsewhere.ID} {
		f.enqueue(id)
	}
	f.e.Tick(f.ctx)
	f.waitFor(first.ID, store.StatusRunning)
	f.waitFor(elsewhere.ID, store.StatusRunning)
	f.e.Tick(f.ctx)
	if f.status(second.ID) != store.StatusQueued {
		t.Fatalf("task thứ hai của cùng dự án phải chờ, nhận %s", f.status(second.ID))
	}
	// Task cũ làm trong worktree riêng nên không vướng task đang chạy trong thư mục dự án.
	f.enqueue(old.ID)
	f.e.Tick(f.ctx)
	f.waitFor(old.ID, store.StatusRunning)

	if err := f.e.Cancel(f.ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	f.waitFor(first.ID, store.StatusReview)
	f.e.Tick(f.ctx)
	f.waitFor(second.ID, store.StatusRunning)
}

// Task tạo từ bản workbench cũ đã có worktree riêng: vẫn chạy trong worktree đó, được commit, merge khi nhận, dọn khi bỏ.
func TestTaskWithOldWorktreeKeepsItsFlow(t *testing.T) {
	f := setup(t)
	task := f.task("Việc cũ")
	old := f.withWorktree(task.ID)
	f.runToReview(task.ID)
	req := f.fake.request(0)
	if req.Workdir != old.Worktree || !strings.HasSuffix(req.Prompt, worktreeFooter) || testutil.Exists(filepath.Join(f.repo, "out.txt")) {
		t.Fatalf("task cũ phải làm trong worktree của nó, repo gốc chưa đổi: %+v", req)
	}
	diff, err := f.e.Diff(f.ctx, task.ID)
	if err != nil || !diff.HasWorktree || diff.Direct || !strings.Contains(diff.Patch, "+kết quả") || diff.TargetBranch != "main" {
		t.Fatalf("diff: %+v %v", diff, err)
	}
	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if got := testutil.Read(t, filepath.Join(f.repo, "out.txt")); got != "kết quả\n" {
		t.Fatalf("file trong repo gốc sau khi nhận: %q", got)
	}
	after := mustTask(f, task.ID)
	if after.Status != store.StatusDone || after.Worktree != "" || testutil.Exists(old.Worktree) {
		t.Fatalf("sau Accept: %+v", after)
	}

	// Mở lại task cũ đã merge: nhánh và worktree riêng không còn, nên lần chạy sau làm ngay trong thư mục dự án, phiên mới.
	if err := f.e.Reopen(f.ctx, task.ID); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	f.runToReview(task.ID)
	if again := f.fake.request(1); again.Workdir != f.project.RepoPath || again.SessionID != "" || !strings.HasSuffix(again.Prompt, promptFooter) {
		t.Fatalf("task cũ mở lại phải chạy trong thư mục dự án với phiên mới: %+v", again)
	}
	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatalf("Accept sau khi mở lại: %v", err)
	}

	dropped := f.task("Việc cũ bị bỏ")
	gone := f.withWorktree(dropped.ID)
	f.fake.fn = writes("khac.txt", "x\n", 1)
	f.runToReview(dropped.ID)
	head := testutil.Git(t, f.repo, "rev-parse", "HEAD")
	if err := f.e.Discard(f.ctx, dropped.ID); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if f.status(dropped.ID) != store.StatusDiscarded || testutil.Exists(gone.Worktree) {
		t.Fatalf("sau Discard: %s, worktree còn=%v", f.status(dropped.ID), testutil.Exists(gone.Worktree))
	}
	if got := testutil.Git(t, f.repo, "rev-parse", "HEAD"); got != head || testutil.Exists(filepath.Join(f.repo, "khac.txt")) {
		t.Fatal("repo gốc bị đổi sau khi bỏ kết quả")
	}
	if out := testutil.Git(t, f.repo, "branch", "--list", "workbench/*"); out != "" {
		t.Fatalf("nhánh của task chưa được dọn: %s", out)
	}
}

func TestAcceptConflictKeepsTaskInReview(t *testing.T) {
	f := setup(t)
	task := f.task("đụng README")
	f.withWorktree(task.ID) // chỉ task cũ còn worktree riêng mới có bước merge
	f.fake.fn = writes("README.md", "# agent\n", 10)
	f.runToReview(task.ID)
	testutil.Write(t, filepath.Join(f.repo, "README.md"), "# người\n")
	testutil.Git(t, f.repo, "commit", "-qam", "người sửa")

	err := f.e.Accept(f.ctx, task.ID)
	var userErr Error
	if !errors.As(err, &userErr) || !strings.Contains(err.Error(), "main") {
		t.Fatalf("Accept khi xung đột phải trả lỗi dễ hiểu, nhận %v", err)
	}
	if f.status(task.ID) != store.StatusReview || testutil.Git(t, f.repo, "status", "--porcelain") != "" {
		t.Fatalf("task phải còn chờ duyệt và repo phải sạch: %s", f.status(task.ID))
	}
}

func TestFailedRunKeepsWorkAndCanRetry(t *testing.T) {
	f := setup(t)
	task := f.task("lỗi giữa chừng")
	f.fake.fn = func(_ context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		writeFile(filepath.Join(req.Workdir, "nửa chừng.txt"), "dở")
		return runner.Result{SessionID: "phiên-lỗi"}, runner.ErrMaxTurns
	}
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	failed := f.waitFor(task.ID, store.StatusFailed)
	if failed.Error != runner.ErrMaxTurns.Error() {
		t.Fatalf("lỗi của task: %q", failed.Error)
	}
	if diff, _ := f.e.Diff(f.ctx, task.ID); !strings.Contains(diff.Patch, "+dở") {
		t.Fatalf("phần đã làm phải còn trong thư mục dự án: %+v", diff)
	}
	f.fake.fn = writes("out.txt", "xong\n", 10)
	f.runToReview(task.ID)
	if got := f.fake.request(1); got.SessionID != "phiên-lỗi" || got.Workdir != f.project.RepoPath || failed.BaseSHA == "" {
		t.Fatalf("chạy lại phải nối phiên trong cùng thư mục dự án: %+v", got)
	}
}

func TestStartMarksInterruptedRunsFailed(t *testing.T) {
	f := setup(t)
	task := f.task("dở dang")
	if _, err := f.st.StartRun(f.ctx, task.ID, "p", "m", "manual", 0); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(f.ctx); err != nil {
		t.Fatal(err)
	}
	failed := f.waitFor(task.ID, store.StatusFailed)
	if failed.Error != interruptedMsg || f.fake.count() != 0 {
		t.Fatalf("task dở dang: %+v", failed)
	}
}

func TestScheduleFiresOnceWhenDueAndSkipsWhileBusy(t *testing.T) {
	f := setup(t)
	now := time.Date(2026, 12, 22, 8, 0, 30, 0, time.Local)
	f.e.now = func() time.Time { return now }
	due := now.Add(-30 * time.Second)
	sc, err := f.st.CreateSchedule(f.ctx, store.Schedule{
		Name: "báo cáo sáng", Cron: "0 8 * * *", ProjectID: f.project.ID, ProviderID: f.provider.ID,
		Model: "haiku", Prompt: "tổng hợp", Enabled: true, NextRunAt: &due,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.fake.fn = blocks(10)
	f.e.Tick(f.ctx)
	f.e.Tick(f.ctx)

	tasks, _ := f.st.ListTasks(f.ctx)
	if len(tasks) != 1 || tasks[0].Title != "báo cáo sáng · 22/12 08:00" || tasks[0].Prompt != "tổng hợp" || tasks[0].ScheduleID == nil {
		t.Fatalf("lịch phải tạo đúng một task: %+v", tasks)
	}
	f.waitFor(tasks[0].ID, store.StatusRunning)
	got, _ := f.st.GetSchedule(f.ctx, sc.ID)
	wantNext := time.Date(2026, 12, 23, 8, 0, 0, 0, time.Local)
	if got.LastRunAt == nil || !got.LastRunAt.Equal(now) || !got.NextRunAt.Equal(wantNext) {
		t.Fatalf("giờ chạy của lịch: last=%v next=%v", got.LastRunAt, got.NextRunAt)
	}

	// Hôm sau tới giờ mà task hôm trước vẫn đang chạy: bỏ lượt, không dồn thêm task.
	now = wantNext.Add(time.Second)
	f.e.Tick(f.ctx)
	if tasks, _ := f.st.ListTasks(f.ctx); len(tasks) != 1 {
		t.Fatalf("không được tạo thêm task khi lần trước chưa xong: %d task", len(tasks))
	}
	if got, _ := f.st.GetSchedule(f.ctx, sc.ID); !got.NextRunAt.Equal(wantNext.AddDate(0, 0, 1)) {
		t.Fatalf("giờ kế tiếp sau khi bỏ lượt: %v", got.NextRunAt)
	}

	// Lịch đã tắt thì không chạy dù quá giờ.
	got.Enabled = false
	f.st.UpdateSchedule(f.ctx, got)
	now = now.AddDate(0, 0, 5)
	f.e.Tick(f.ctx)
	if tasks, _ := f.st.ListTasks(f.ctx); len(tasks) != 1 {
		t.Fatal("lịch đã tắt vẫn tạo task")
	}
}

func TestMissedSchedulesAreNotCaughtUpOnStart(t *testing.T) {
	f := setup(t)
	missed := time.Now().Add(-3 * time.Hour)
	sc, err := f.st.CreateSchedule(f.ctx, store.Schedule{
		Name: "mỗi giờ", Cron: "@every 1h", ProjectID: f.project.ID, ProviderID: f.provider.ID, Prompt: "p", Enabled: true, NextRunAt: &missed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(f.ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if tasks, _ := f.st.ListTasks(f.ctx); len(tasks) != 0 {
		t.Fatalf("lịch bị lỡ không được chạy bù: %+v", tasks)
	}
	if got, _ := f.st.GetSchedule(f.ctx, sc.ID); !got.NextRunAt.After(time.Now()) {
		t.Fatalf("giờ kế tiếp phải ở tương lai: %v", got.NextRunAt)
	}
	if _, err := f.e.NextRun("không phải cron"); err == nil {
		t.Fatal("cron sai phải báo lỗi")
	}
}

func TestNum(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1.000", 1234567: "1.234.567", -1234: "-1.234"} {
		if got := Num(n); got != want {
			t.Errorf("Num(%d) = %q, muốn %q", n, got, want)
		}
	}
}
