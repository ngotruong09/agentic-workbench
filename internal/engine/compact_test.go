package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
)

const (
	compactNotice  = "Đã tóm gọn phần cũ của phiên (khoảng 150.000 → 20.000 token)."
	compactSummary = "- Đã sửa hàm A\n- Còn dở: viết test"
)

// talksOrCompacts là hành vi agent có phiên dài: lần chạy thường trả lời và báo phiên đã đầy 150.000 / 200.000 token;
// lượt tóm gọn thì làm theo onCompact.
func talksOrCompacts(onCompact func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error)) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if req.Compact {
			return onCompact(ctx, req, sink)
		}
		u := runner.Usage{Input: 100, Turns: 1, Context: 150_000, ContextLimit: 200_000}
		sink.Usage(u)
		session := req.SessionID
		if session == "" {
			session = "phiên-1"
		}
		return runner.Result{Text: "Đã làm xong phần được giao", SessionID: session, Usage: u}, nil
	}
}

// compactsFine là lượt tóm gọn thành công: báo lời tóm gọn kèm bản tóm tắt, phiên còn 20.000 token.
func compactsFine(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	sink.Event(runner.EventCompact, compactNotice+"\n\n"+compactSummary)
	u := runner.Usage{Input: 40, Output: 10, Turns: 1, Context: 20_000, ContextLimit: 200_000}
	sink.Usage(u)
	return runner.Result{SessionID: req.SessionID + "-gọn", Usage: u}, nil
}

// compactAndWait bấm tóm gọn phiên của task rồi chờ lượt tóm gọn kết thúc và task rời trạng thái đang chạy. Trả về
// task và lần chạy tóm gọn.
func (f *fixture) compactAndWait(id int64) (store.Task, store.Run) {
	f.t.Helper()
	before, _ := f.st.ListRuns(f.ctx, id)
	if err := f.e.CompactTask(f.ctx, id); err != nil {
		f.t.Fatalf("CompactTask: %v", err)
	}
	return f.compactEnded(id, len(before)+1)
}

// compactEnded chờ lần chạy thứ n của task (lượt tóm gọn) kết thúc và task rời trạng thái đang chạy.
func (f *fixture) compactEnded(id int64, n int) (store.Task, store.Run) {
	f.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		runs, err := f.st.ListRuns(f.ctx, id)
		if err != nil {
			f.t.Fatal(err)
		}
		task := mustTask(f, id)
		if len(runs) == n && runs[n-1].Status != store.RunRunning && task.Status != store.StatusRunning {
			return task, runs[n-1]
		}
	}
	f.t.Fatalf("task #%d: lượt tóm gọn không kết thúc", id)
	return store.Task{}, store.Run{}
}

// logged chờ nhật ký có một dòng loại kind.
func (f *fixture) logged(kind string) bool {
	f.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		items, _ := f.st.ListActivity(f.ctx, 200)
		for _, a := range items {
			if a.Kind == kind {
				return true
			}
		}
	}
	return false
}

// Tóm gọn phiên: agent chỉ tóm gọn, task về đúng trạng thái cũ, phiên mới và mức đầy ngữ cảnh mới được lưu, bản tóm
// tắt nằm trong cuộc trao đổi, và lần chạy sau nối vào phiên đã gọn với đúng các bình luận chưa đọc.
func TestCompactTaskShrinksSessionAndPutsTaskBack(t *testing.T) {
	f := setup(t)
	f.fake.fn = talksOrCompacts(compactsFine)
	task := f.task("Việc")
	waiting := f.task("Việc chờ việc trên", task.ID)
	f.enqueue(waiting.ID)
	ran := f.runToReview(task.ID)
	if !ran.HasSession || ran.ContextTokens != 150_000 || ran.ContextLimit != 200_000 {
		t.Fatalf("sau lần chạy, task phải ghi mức đầy ngữ cảnh: %+v", ran)
	}
	f.say(task.ID, "ghi chú agent chưa đọc")

	after, run := f.compactAndWait(task.ID)
	if after.Status != store.StatusReview || after.Error != "" || !after.StatusAt.Equal(ran.StatusAt) {
		t.Fatalf("task phải về đúng trạng thái cũ: %s lỗi %q, vào trạng thái lúc %v (trước đó %v)", after.Status, after.Error, after.StatusAt, ran.StatusAt)
	}
	if after.ContextTokens != 20_000 || after.ContextLimit != 200_000 || f.session(task.ID) != "phiên-1-gọn" {
		t.Fatalf("phiên đã gọn và mức đầy mới phải được lưu: %d/%d, phiên %q", after.ContextTokens, after.ContextLimit, f.session(task.ID))
	}
	if run.Cause != store.RunCauseCompact || run.Status != store.RunSucceeded || run.InputTokens != 40 || run.OutputTokens != 10 {
		t.Fatalf("lượt tóm gọn là một lần chạy tính token: %+v", run)
	}
	req := f.fake.request(f.fake.count() - 1)
	if !req.Compact || req.SessionID != "phiên-1" || req.Prompt != "" || req.CompactFocus == "" || !req.ReadOnly {
		t.Fatalf("lượt tóm gọn chỉ tóm gọn phiên đang có: %+v", req)
	}
	notes := f.systemNotes(task.ID)
	if len(notes) != 1 || notes[0].Body != compactNotice+"\n\n"+compactSummary || notes[0].RunID == nil || *notes[0].RunID != run.ID {
		t.Fatalf("cuộc trao đổi phải có lời báo kèm bản tóm tắt, gắn với lượt tóm gọn: %+v", notes)
	}
	if !f.logged("compact.done") {
		t.Fatal("nhật ký phải ghi việc tóm gọn")
	}
	// Không tự nhận kết quả, không thả task đang chờ nó, không cho agent làm thêm gì.
	f.e.Tick(f.ctx)
	if f.status(task.ID) != store.StatusReview || f.status(waiting.ID) != store.StatusQueued || f.fake.count() != 2 {
		t.Fatalf("tóm gọn không được làm gì khác: task %s, task chờ %s, %d lần gọi agent", f.status(task.ID), f.status(waiting.ID), f.fake.count())
	}

	// Lần chạy sau nối vào phiên đã gọn và vẫn nhận ghi chú viết trước khi tóm gọn.
	f.runToReview(task.ID)
	next := f.fake.request(f.fake.count() - 1)
	if next.Compact || next.SessionID != "phiên-1-gọn" || !strings.Contains(next.Prompt, "ghi chú agent chưa đọc") {
		t.Fatalf("lần chạy sau phải nối vào phiên đã gọn và đọc ghi chú chưa đọc: %+v", next)
	}
}

// Task đang chờ bạn trả lời, hay đang mang lỗi của lần chạy trước, tóm gọn xong vẫn y như cũ.
func TestCompactTaskKeepsWaitingAndFailedStates(t *testing.T) {
	f := setup(t)
	f.fake.fn = talksOrCompacts(compactsFine)
	asking := f.task("Việc đang hỏi")
	f.runToReview(asking.ID)
	if err := f.st.SetTaskWaiting(f.ctx, asking.ID, store.WaitQuestion); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.compactAndWait(asking.ID); after.Status != store.StatusWaiting || after.WaitingFor != store.WaitQuestion {
		t.Fatalf("task đang chờ trả lời phải vẫn chờ trả lời: %s / %q", after.Status, after.WaitingFor)
	}

	broken := f.task("Việc đang lỗi")
	f.runToReview(broken.ID)
	if err := f.st.SetTaskStatus(f.ctx, broken.ID, store.StatusFailed, "lỗi của lần chạy trước"); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.compactAndWait(broken.ID); after.Status != store.StatusFailed || after.Error != "lỗi của lần chạy trước" {
		t.Fatalf("task đang lỗi phải giữ nguyên lỗi cũ: %s / %q", after.Status, after.Error)
	}
}

// Những lúc không tóm gọn được: chưa có phiên, agent đang chạy, task đã đóng, task của cụm, task tự làm.
func TestCompactTaskRefusals(t *testing.T) {
	f, _, crew := crewFixture(t)
	fresh := f.task("Chưa chạy")
	refused(t, f.e.CompactTask(f.ctx, fresh.ID), "chưa có phiên làm việc")
	refused(t, f.e.CompactTask(f.ctx, f.crewTask("Của cụm", crew.ID).ID), "cụm agent")
	refused(t, f.e.CompactTask(f.ctx, f.own("Tự làm", store.AssigneeMe).ID), "bạn tự làm")

	done := f.task("Đã xong")
	f.runToReview(done.ID)
	if err := f.e.Accept(f.ctx, done.ID); err != nil {
		t.Fatal(err)
	}
	refused(t, f.e.CompactTask(f.ctx, done.ID), "đã đóng")

	// Agent đang chạy, kể cả đang tóm gọn: không tóm gọn chồng lên.
	started := make(chan struct{}, 1)
	f.fake.fn = talksOrCompacts(func(ctx context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		started <- struct{}{}
		<-ctx.Done()
		return runner.Result{SessionID: req.SessionID}, context.Cause(ctx)
	})
	busy := f.task("Đang tóm gọn")
	f.runToReview(busy.ID)
	if err := f.e.CompactTask(f.ctx, busy.ID); err != nil {
		t.Fatal(err)
	}
	<-started
	if f.status(busy.ID) != store.StatusRunning {
		t.Fatalf("đang tóm gọn thì task phải ở trạng thái đang chạy, được %s", f.status(busy.ID))
	}
	refused(t, f.e.CompactTask(f.ctx, busy.ID), "đang chạy")
	if err := f.e.Cancel(f.ctx, busy.ID); err != nil {
		t.Fatal(err)
	}
	f.compactEnded(busy.ID, 2)
	if n := f.fake.count(); n != 3 {
		t.Fatalf("các lần bị từ chối không được gọi agent: %d lần gọi", n)
	}
}

// Agent không tóm gọn được (phiên còn quá ngắn): task, phiên và mức đầy ngữ cảnh giữ nguyên, lý do nằm trong cuộc trao đổi.
func TestCompactTaskFailureLeavesEverythingAsItWas(t *testing.T) {
	f := setup(t)
	f.fake.fn = talksOrCompacts(func(_ context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		return runner.Result{SessionID: req.SessionID}, errors.New("Claude Code không tóm gọn phiên này: phiên có thể còn quá ngắn")
	})
	task := f.task("Việc")
	f.runToReview(task.ID)

	after, run := f.compactAndWait(task.ID)
	if after.Status != store.StatusReview || after.Error != "" || after.ContextTokens != 150_000 || f.session(task.ID) != "phiên-1" || after.LostSession != "" {
		t.Fatalf("không tóm gọn được thì mọi thứ giữ nguyên: %+v, phiên %q", after, f.session(task.ID))
	}
	if run.Status != store.RunFailed || !strings.Contains(run.Error, "còn quá ngắn") {
		t.Fatalf("lượt tóm gọn hỏng phải ghi lý do: %+v", run)
	}
	notes := f.systemNotes(task.ID)
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Body, "Không tóm gọn được phiên. ") || !strings.Contains(notes[0].Body, "còn quá ngắn") {
		t.Fatalf("cuộc trao đổi phải nói vì sao không tóm gọn được: %+v", notes)
	}
	if !f.logged("compact.failed") {
		t.Fatal("nhật ký phải ghi việc không tóm gọn được")
	}
}

// Bạn dừng lượt tóm gọn giữa chừng: task về trạng thái cũ, phiên giữ nguyên, cuộc trao đổi không có thêm lời nào.
func TestCompactTaskStoppedKeepsSession(t *testing.T) {
	f := setup(t)
	started := make(chan struct{}, 1)
	f.fake.fn = talksOrCompacts(func(ctx context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		started <- struct{}{}
		<-ctx.Done()
		return runner.Result{SessionID: req.SessionID}, context.Cause(ctx)
	})
	task := f.task("Việc")
	f.runToReview(task.ID)
	if err := f.e.CompactTask(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := f.e.Cancel(f.ctx, task.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	after, run := f.compactEnded(task.ID, 2)
	if after.Status != store.StatusReview || after.Error != "" || f.session(task.ID) != "phiên-1" {
		t.Fatalf("dừng lượt tóm gọn thì task và phiên giữ nguyên: %s lỗi %q, phiên %q", after.Status, after.Error, f.session(task.ID))
	}
	if run.Status != store.RunCanceled || run.Error != errUserCancel.Error() {
		t.Fatalf("lượt tóm gọn bị dừng: %+v", run)
	}
	if all, _ := f.st.ListComments(f.ctx, task.ID, 0, ""); len(all) != 1 {
		t.Fatalf("dừng lượt tóm gọn không ghi thêm gì vào cuộc trao đổi: %+v", all)
	}
}

// Phiên đã bị dọn mất: không có gì để tóm gọn, phiên được bỏ và trang task hỏi cách chạy tiếp như khi một lần chạy
// thường gặp chuyện này.
func TestCompactTaskOnLostSessionAsksHowToGoOn(t *testing.T) {
	f := setup(t)
	f.fake.fn = talksOrCompacts(func(_ context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		return runner.Result{}, fmt.Errorf("%w (mã phiên %s)", runner.ErrSessionGone, req.SessionID)
	})
	task := f.task("Việc")
	f.runToReview(task.ID)

	after, run := f.compactAndWait(task.ID)
	if after.Status != store.StatusReview || after.LostSession != store.LostAsk || after.HasSession || after.ContextTokens != 0 {
		t.Fatalf("mất phiên khi tóm gọn: %+v", after)
	}
	if run.Status != store.RunFailed || !strings.Contains(run.Error, "không còn") {
		t.Fatalf("lượt tóm gọn phải ghi lý do: %+v", run)
	}
}
