package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// talksThenBlocks là hành vi agent: nói lần lượt các lời lines, báo đã nói xong qua spoke rồi treo cho tới khi bị dừng.
func talksThenBlocks(spoke chan<- struct{}, lines ...string) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		for _, l := range lines {
			sink.Event(runner.EventText, l)
		}
		u := runner.Usage{Input: 5, Turns: 1}
		sink.Usage(u)
		spoke <- struct{}{}
		<-ctx.Done()
		return runner.Result{SessionID: "phiên-1", Usage: u}, context.Cause(ctx)
	}
}

// stopWhileRunning cho task chạy với hành vi fn, chờ agent báo qua spoke rồi bấm dừng. Trả về task sau khi dừng.
func (f *fixture) stopWhileRunning(id int64, spoke <-chan struct{}) store.Task {
	f.t.Helper()
	f.enqueue(id)
	f.e.Tick(f.ctx)
	f.waitFor(id, store.StatusRunning)
	<-spoke
	if err := f.e.Cancel(f.ctx, id); err != nil {
		f.t.Fatalf("Cancel: %v", err)
	}
	return f.waitFor(id, store.StatusReview)
}

// Dừng agent chỉ là ngắt lời: task về chờ duyệt, không mang lỗi, lời agent đã nói được giữ lại kèm dấu chỗ dừng, và
// bình luận tiếp thì agent làm tiếp trong phiên cũ.
func TestStopAgentReturnsTaskToReviewAndKeepsTalking(t *testing.T) {
	f := setup(t)
	task := f.task("Việc")
	spoke := make(chan struct{}, 1)
	f.fake.fn = talksThenBlocks(spoke, "Tôi đọc file trước.", "Giờ tôi sửa hàm A.")
	stopped := f.stopWhileRunning(task.ID, spoke)

	if stopped.Error != "" || stopped.WaitingFor != "" {
		t.Fatalf("task bị dừng không được mang lỗi: %+v", stopped)
	}
	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.RunCanceled || runs[0].Error != errUserCancel.Error() {
		t.Fatalf("lần chạy bị dừng: %+v", runs)
	}
	all, _ := f.st.ListComments(f.ctx, task.ID, 0, "")
	if len(all) != 2 || all[0].Author != store.AuthorAgent || all[0].Body != "Tôi đọc file trước.\n\nGiờ tôi sửa hàm A." ||
		all[1].Author != store.AuthorSystem || all[1].Body != store.StopNote {
		t.Fatalf("cuộc trao đổi sau khi dừng phải có lời agent đã nói rồi dấu chỗ dừng: %+v", all)
	}
	if all[0].RunID == nil || *all[0].RunID != runs[0].ID || all[1].RunID == nil || *all[1].RunID != runs[0].ID {
		t.Fatalf("hai lời đó phải gắn với lần chạy bị dừng: %+v", all)
	}
	if f.session(task.ID) != "phiên-1" {
		t.Fatalf("phiên của agent phải được giữ, được %q", f.session(task.ID))
	}
	// Dòng nhật ký được ghi ngay sau khi task đổi trạng thái, nên chờ nó một chút.
	seen := false
	var activity []store.Activity
	for deadline := time.Now().Add(10 * time.Second); !seen && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		activity, _ = f.st.ListActivity(f.ctx, 100)
		for _, a := range activity {
			seen = seen || (a.Kind == "run.canceled" && strings.Contains(a.Message, "Bạn đã dừng agent"))
		}
	}
	if !seen {
		t.Fatalf("nhật ký phải ghi việc dừng agent: %+v", activity)
	}
	// Không có gì đang chạy nữa: bấm dừng lần hai bị từ chối.
	if err := f.e.Cancel(f.ctx, task.ID); err == nil {
		t.Fatal("task đã dừng thì không còn gì để dừng")
	}

	// Bình luận tiếp: agent chạy tiếp trong phiên cũ, chỉ nhận bình luận mới; dấu chỗ dừng không phải lời gửi agent.
	f.say(task.ID, "làm tiếp phần B")
	f.fake.fn = writes("out.txt", "xong\n", 10)
	f.runToReview(task.ID)
	if again := f.fake.request(1); again.SessionID != "phiên-1" || again.Prompt != "làm tiếp phần B" {
		t.Fatalf("lần chạy sau khi dừng: %+v", again)
	}
}

// Agent chưa kịp nói gì đã bị dừng: cuộc trao đổi chỉ có dấu chỗ dừng. Chạy tiếp không kèm bình luận thì nhắc agent làm tiếp.
func TestStopAgentBeforeItSaysAnything(t *testing.T) {
	f := setup(t)
	task := f.task("Việc")
	spoke := make(chan struct{}, 1)
	f.fake.fn = talksThenBlocks(spoke)
	f.stopWhileRunning(task.ID, spoke)

	all, _ := f.st.ListComments(f.ctx, task.ID, 0, "")
	if len(all) != 1 || all[0].Author != store.AuthorSystem || all[0].Body != store.StopNote {
		t.Fatalf("chỉ được có dấu chỗ dừng: %+v", all)
	}
	f.fake.fn = writes("out.txt", "xong\n", 10)
	f.runToReview(task.ID)
	if again := f.fake.request(1); again.SessionID != "phiên-1" || again.Prompt != "Hãy tiếp tục công việc còn dang dở của task này." {
		t.Fatalf("chạy tiếp không kèm bình luận: %+v", again)
	}
}

// Task tự nhận kết quả mà bị dừng thì không tự xong, và task chờ nó vẫn chờ. Chạy tiếp tới khi xong thì mới tự nhận.
func TestStopAgentDoesNotAcceptOrReleaseWaitingTasks(t *testing.T) {
	f := setup(t)
	first := f.create(store.TaskFields{Title: "Bước một", Assignee: store.AssigneeAgent, AutoAccept: true})
	second := f.create(store.TaskFields{Title: "Bước hai", Assignee: store.AssigneeAgent}, first.ID)
	f.enqueue(second.ID)
	spoke := make(chan struct{}, 1)
	f.fake.fn = talksThenBlocks(spoke, "Đang làm dở.")
	f.stopWhileRunning(first.ID, spoke)

	f.e.Tick(f.ctx)
	if f.status(first.ID) != store.StatusReview || f.status(second.ID) != store.StatusQueued || f.fake.count() != 1 {
		t.Fatalf("sau khi dừng: bước một %s, bước hai %s, %d lần gọi agent", f.status(first.ID), f.status(second.ID), f.fake.count())
	}

	f.fake.fn = writes("một.txt", "1\n", 10)
	f.enqueue(first.ID)
	f.e.Tick(f.ctx)
	f.waitFor(first.ID, store.StatusDone)
	f.e.Tick(f.ctx)
	f.waitFor(second.ID, store.StatusReview)
}

// Lời agent nói quá dài thì phần giữ lại khi dừng bỏ bớt các lời đầu và ghi rõ là đã lược.
func TestSaidSoFarDropsOldestWordsWhenTooLong(t *testing.T) {
	j := &job{}
	j.remember("   ")
	if j.saidSoFar() != "" {
		t.Fatalf("lời rỗng không được ghi: %q", j.saidSoFar())
	}
	j.remember("lời đầu " + strings.Repeat("a", saidMaxBytes))
	j.remember("lời giữa")
	j.remember("lời cuối")
	got := j.saidSoFar()
	if strings.Contains(got, "lời đầu") || !strings.HasSuffix(got, "lời giữa\n\nlời cuối") || !strings.HasPrefix(got, "(… phần đầu được lược bớt") {
		t.Fatalf("phần giữ lại: %.120q", got)
	}
	j.forgetSaid()
	j.remember("lời mới")
	if j.saidSoFar() != "lời mới" {
		t.Fatalf("sau khi bỏ các lời cũ: %q", j.saidSoFar())
	}
}
