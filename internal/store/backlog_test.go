package store

import (
	"context"
	"errors"
	"testing"
)

// Backlog: mục là chữ tự do có thể gắn project; mối liên hệ với task là nhiều - nhiều và tự mất khi một bên bị xóa.
func TestBacklog(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	projectID, _ := seed(t, st)

	if items, err := st.ListBacklog(ctx, true); err != nil || len(items) != 0 {
		t.Fatalf("backlog mới phải trống: %v %v", items, err)
	}
	a, err := st.CreateBacklogItem(ctx, "Cho khách tự đổi mật khẩu", 0)
	if err != nil || a.ID == 0 || a.ProjectID != nil || a.ProjectName != "" || a.Done || a.DoneAt != nil || a.Tasks == nil || len(a.Tasks) != 0 {
		t.Fatalf("mục không project: %+v %v", a, err)
	}
	b, err := st.CreateBacklogItem(ctx, "Báo cáo theo quý\ndòng hai", projectID)
	if err != nil || b.ProjectID == nil || *b.ProjectID != projectID || b.ProjectName != "demo" {
		t.Fatalf("mục có project: %+v %v", b, err)
	}
	items, _ := st.ListBacklog(ctx, false)
	if len(items) != 2 || items[0].ID != b.ID {
		t.Fatalf("mục mới phải đứng trước: %+v", items)
	}

	// Một mục sinh hai task, một task gom hai mục.
	t1, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "Việc 1"}})
	t2, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "Việc 2"}})
	if missing, err := st.MissingBacklog(ctx, []int64{a.ID, 99, b.ID}); err != nil || len(missing) != 1 || missing[0] != 99 {
		t.Fatalf("MissingBacklog: %v %v", missing, err)
	}
	if err := st.LinkBacklog(ctx, t1.ID, []int64{a.ID, b.ID, 99, a.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkBacklog(ctx, t2.ID, []int64{a.ID}); err != nil {
		t.Fatal(err)
	}
	a, _ = st.GetBacklogItem(ctx, a.ID)
	if len(a.Tasks) != 2 || a.Tasks[0].ID != t1.ID || a.Tasks[0].Title != "Việc 1" || a.Tasks[0].Status != StatusTodo || a.Tasks[1].ID != t2.ID {
		t.Fatalf("task của mục: %+v", a.Tasks)
	}
	refs, err := st.TaskBacklog(ctx, t1.ID)
	if err != nil || len(refs) != 2 || refs[0].ID != a.ID || refs[0].Content != a.Content || refs[1].ID != b.ID {
		t.Fatalf("TaskBacklog: %+v %v", refs, err)
	}
	if refs, _ := st.TaskBacklog(ctx, 12345); refs == nil || len(refs) != 0 {
		t.Fatalf("task không từ backlog phải trả danh sách rỗng: %v", refs)
	}

	// Sửa nội dung, bỏ project, đánh dấu xong: mục xong không còn trong danh sách đang mở; giờ đánh dấu được giữ.
	b, err = st.UpdateBacklogItem(ctx, b.ID, "Báo cáo theo quý", 0, true)
	if err != nil || b.Content != "Báo cáo theo quý" || b.ProjectID != nil || !b.Done || b.DoneAt == nil {
		t.Fatalf("sửa mục: %+v %v", b, err)
	}
	doneAt := *b.DoneAt
	if b, _ = st.UpdateBacklogItem(ctx, b.ID, "Báo cáo theo quý, bản 2", projectID, true); b.DoneAt == nil || !b.DoneAt.Equal(doneAt) || b.ProjectName != "demo" {
		t.Fatalf("mục đang xong mà vẫn xong phải giữ giờ cũ: %+v", b)
	}
	if items, _ = st.ListBacklog(ctx, false); len(items) != 1 || items[0].ID != a.ID {
		t.Fatalf("danh sách đang mở: %+v", items)
	}
	if items, _ = st.ListBacklog(ctx, true); len(items) != 2 {
		t.Fatalf("danh sách kể cả mục xong: %+v", items)
	}
	if b, _ = st.UpdateBacklogItem(ctx, b.ID, b.Content, projectID, false); b.Done || b.DoneAt != nil {
		t.Fatalf("mở lại mục: %+v", b)
	}

	// Xóa task thì mục còn nguyên, chỉ mất mối liên hệ; xóa project thì mục thành không gắn project.
	if err := st.DeleteTask(ctx, t2.ID); err != nil {
		t.Fatal(err)
	}
	if a, _ = st.GetBacklogItem(ctx, a.ID); len(a.Tasks) != 1 || a.Tasks[0].ID != t1.ID {
		t.Fatalf("sau khi xóa task: %+v", a.Tasks)
	}
	if err := st.DeleteProject(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	if b, err = st.GetBacklogItem(ctx, b.ID); err != nil || b.ProjectID != nil || b.ProjectName != "" {
		t.Fatalf("sau khi xóa project: %+v %v", b, err)
	}

	// Xóa mục thì task còn nguyên.
	if err := st.DeleteBacklogItem(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetTask(ctx, t1.ID); err != nil {
		t.Fatalf("xóa mục không được xóa task: %v", err)
	}
	if refs, _ := st.TaskBacklog(ctx, t1.ID); len(refs) != 1 || refs[0].ID != b.ID {
		t.Fatalf("sau khi xóa mục: %+v", refs)
	}
	if err := st.DeleteBacklogItem(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa mục không còn: %v", err)
	}
	if _, err := st.UpdateBacklogItem(ctx, a.ID, "x", 0, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sửa mục không còn: %v", err)
	}
	if _, err := st.GetBacklogItem(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("đọc mục không còn: %v", err)
	}
}
