package engine

import (
	"errors"
	"strings"
	"testing"

	"workbench/internal/store"
)

func (f *fixture) own(title, assignee string, deps ...int64) store.Task {
	f.t.Helper()
	task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: title, Assignee: assignee}, DependsOn: deps})
	if err != nil {
		f.t.Fatal(err)
	}
	return task
}

// refused kiểm tra err là lỗi thao tác không hợp lệ (hiển thị cho người dùng) và có chứa đoạn văn bản mong muốn.
func refused(t *testing.T, err error, want string) {
	t.Helper()
	var userErr Error
	if !errors.As(err, &userErr) || !strings.Contains(err.Error(), want) {
		t.Fatalf("muốn bị từ chối với thông báo chứa %q, nhận: %v", want, err)
	}
}

// Task không giao cho agent: bạn tự chuyển trạng thái, agent không bao giờ chạy nó, và task phụ thuộc chờ nó xong.
func TestOwnTaskMovesByHand(t *testing.T) {
	f := setup(t)
	mine := f.own("Gọi cho khách", store.AssigneeNone)
	next := f.task("Việc của agent sau đó", mine.ID)
	f.enqueue(next.ID)

	refused(t, f.e.Enqueue(f.ctx, mine.ID, "manual"), "chưa được giao cho agent")
	refused(t, f.e.Cancel(f.ctx, mine.ID), "chỉ dành cho task giao cho agent")
	refused(t, f.e.Discard(f.ctx, mine.ID), "chỉ dành cho task giao cho agent")
	refused(t, f.e.Move(f.ctx, mine.ID, store.StatusReview), "Không chuyển được")
	refused(t, f.e.Move(f.ctx, next.ID, store.StatusDone), "giao cho agent")

	// Bắt đầu làm một task chưa gán thì bạn là người nhận.
	if err := f.e.Move(f.ctx, mine.ID, store.StatusDoing); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetTask(f.ctx, mine.ID); got.Status != store.StatusDoing || got.Assignee != store.AssigneeMe {
		t.Fatalf("sau khi bắt đầu làm: %+v", got)
	}
	f.e.Tick(f.ctx)
	if f.status(next.ID) != store.StatusQueued || f.fake.count() != 0 {
		t.Fatal("task phụ thuộc đã chạy khi task của bạn chưa xong")
	}

	if err := f.e.Move(f.ctx, mine.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(next.ID, store.StatusReview)

	// Mở lại task đã xong.
	if err := f.e.Move(f.ctx, mine.ID, store.StatusTodo); err != nil || f.status(mine.ID) != store.StatusTodo {
		t.Fatalf("mở lại: %v, trạng thái %s", err, f.status(mine.ID))
	}
}

func TestEditAndDeleteRules(t *testing.T) {
	f := setup(t)
	task := f.task("Viết file")

	// Chưa chạy: sửa gì cũng được. Đổi người nhận thì task quay về cần làm, đổi lại agent vẫn chạy được.
	edit := task.Fields()
	edit.Title, edit.Prompt, edit.Priority, edit.DueDate = "Viết file mới", "đề bài mới", store.PriorityHigh, "2027-02-01"
	if err := f.e.Edit(f.ctx, task.ID, edit); err != nil {
		t.Fatal(err)
	}
	asMine := edit
	asMine.Assignee, asMine.ProviderID, asMine.Model = store.AssigneeMe, 0, ""
	if err := f.e.Edit(f.ctx, task.ID, asMine); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetTask(f.ctx, task.ID); got.Assignee != store.AssigneeMe || got.ProviderID != nil || got.Status != store.StatusTodo {
		t.Fatalf("sau khi nhận về tự làm: %+v", got)
	}
	if err := f.e.Edit(f.ctx, task.ID, edit); err != nil {
		t.Fatal(err)
	}

	// Trong hàng chờ: không sửa, không xóa.
	f.enqueue(task.ID)
	refused(t, f.e.Edit(f.ctx, task.ID, edit), "hàng chờ")
	refused(t, f.e.Delete(f.ctx, task.ID), "hàng chờ")

	f.e.Tick(f.ctx)
	done := f.waitFor(task.ID, store.StatusReview)
	if req := f.fake.request(0); !strings.HasPrefix(req.Prompt, "Viết file mới\n\nđề bài mới") {
		t.Fatalf("agent phải nhận đề bài đã sửa: %q", req.Prompt)
	}

	// Agent đã làm: chỉ còn sửa được tiêu đề, độ ưu tiên, hạn chót; và không xóa được vì đã tốn token.
	locked := done.Fields()
	locked.Prompt = "đổi đề bài sau khi agent đã làm"
	refused(t, f.e.Edit(f.ctx, task.ID, locked), "Agent đã bắt đầu làm")
	locked = done.Fields()
	locked.Assignee, locked.ProviderID, locked.Model = store.AssigneeMe, 0, ""
	refused(t, f.e.Edit(f.ctx, task.ID, locked), "Agent đã bắt đầu làm")
	rename := done.Fields()
	rename.Title, rename.Priority, rename.DueDate = "Tên khác", store.PriorityLow, ""
	if err := f.e.Edit(f.ctx, task.ID, rename); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetTask(f.ctx, task.ID); got.Title != "Tên khác" || got.Priority != store.PriorityLow || got.Status != store.StatusReview || got.Worktree == "" {
		t.Fatalf("sửa tiêu đề khi chờ duyệt: %+v", got)
	}
	refused(t, f.e.Delete(f.ctx, task.ID), "đã có lần chạy")

	// Task chưa chạy: xóa được, trừ khi còn task khác đang chờ nó.
	base := f.own("Nền", store.AssigneeMe)
	waiting := f.own("Chờ nền", store.AssigneeNone, base.ID)
	refused(t, f.e.Delete(f.ctx, base.ID), "đang chờ task này")
	if err := f.e.Delete(f.ctx, waiting.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Delete(f.ctx, base.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.GetTask(f.ctx, base.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("task đã xóa vẫn còn: %v", err)
	}
	if err := f.e.Delete(f.ctx, base.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("xóa task không tồn tại: %v", err)
	}
}

// Hàng chờ chạy task ưu tiên cao trước, dù nó vào hàng sau.
func TestQueueRunsHighPriorityFirst(t *testing.T) {
	f := setup(t)
	set := store.DefaultSettings()
	set.MaxConcurrency = 1
	if err := f.st.SaveSettings(f.ctx, set); err != nil {
		t.Fatal(err)
	}
	normal := f.task("Việc thường")
	urgent := f.task("Việc gấp")
	edit := urgent.Fields()
	edit.Priority = store.PriorityHigh
	if err := f.e.Edit(f.ctx, urgent.ID, edit); err != nil {
		t.Fatal(err)
	}
	f.enqueue(normal.ID)
	f.enqueue(urgent.ID)

	f.e.Tick(f.ctx)
	f.waitFor(urgent.ID, store.StatusReview)
	if req := f.fake.request(0); !strings.HasPrefix(req.Prompt, "Việc gấp") {
		t.Fatalf("task chạy đầu tiên phải là task ưu tiên cao: %q", req.Prompt)
	}
	f.e.Tick(f.ctx)
	f.waitFor(normal.ID, store.StatusReview)
}
