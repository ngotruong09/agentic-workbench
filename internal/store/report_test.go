package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// status_at là lúc task vào trạng thái hiện tại: đặt khi tạo, đổi khi status đổi, giữ nguyên khi chỉ sửa nội dung.
func TestStatusAtFollowsStatusChanges(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "việc", Assignee: AssigneeMe}})
	if err != nil {
		t.Fatal(err)
	}
	if task.StatusAt.IsZero() || !task.StatusAt.Equal(task.CreatedAt) {
		t.Fatalf("task mới: status_at %v, created_at %v", task.StatusAt, task.CreatedAt)
	}
	// Đẩy status_at về quá khứ để thấy rõ nó đổi hay không.
	if _, err := st.db.Exec(`UPDATE tasks SET status_at = 1000 WHERE id = ?`, task.ID); err != nil {
		t.Fatal(err)
	}

	f := task.Fields()
	f.Title = "việc đã sửa"
	if err := st.UpdateTask(ctx, task.ID, f, StatusTodo); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, task.ID); got.StatusAt.UnixMilli() != 1000 {
		t.Fatalf("sửa nội dung không đổi trạng thái mà status_at đổi thành %v", got.StatusAt)
	}

	before := time.Now().Add(-time.Second)
	if err := st.SetTaskStatus(ctx, task.ID, StatusDone, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetTask(ctx, task.ID)
	if got.StatusAt.Before(before) || got.StatusAt.After(time.Now().Add(time.Second)) {
		t.Fatalf("status_at sau khi xong: %v, muốn khoảng bây giờ", got.StatusAt)
	}
	if !got.Closed() {
		t.Fatal("task đã xong phải được coi là đã đóng")
	}

	// Đặt lại đúng trạng thái đang có thì không coi là đổi.
	if _, err := st.db.Exec(`UPDATE tasks SET status_at = 2000 WHERE id = ?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTaskStatus(ctx, task.ID, StatusDone, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, task.ID); got.StatusAt.UnixMilli() != 2000 {
		t.Fatalf("đặt lại cùng trạng thái mà status_at đổi thành %v", got.StatusAt)
	}
}

// Database của bản trước khi có status_at: task đã xong lấy giờ của dòng nhật ký nhận kết quả, không có thì lấy lần sửa cuối.
// Phiên chat có từ trước thì chưa chọn MCP server nào.
func TestUpgradeFillsStatusAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workbench.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	const old = 8 // schema ngay trước khi có tasks.status_at
	for _, q := range migrations[:old] {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO tasks (id, title, status, created_at, updated_at) VALUES (1, 'xong, có nhật ký', 'done', 100, 900)`,
		`INSERT INTO tasks (id, title, status, created_at, updated_at) VALUES (2, 'xong, không nhật ký', 'done', 100, 700)`,
		`INSERT INTO tasks (id, title, status, created_at, updated_at) VALUES (3, 'đã bỏ', 'discarded', 100, 800)`,
		`INSERT INTO tasks (id, title, status, created_at, updated_at) VALUES (4, 'còn mở', 'todo', 100, 600)`,
		`INSERT INTO activity (kind, task_id, message, created_at) VALUES ('task.accepted', 1, 'x', 400)`,
		`INSERT INTO activity (kind, task_id, message, created_at) VALUES ('task.edited', 1, 'x', 850)`,
		`INSERT INTO activity (kind, task_id, message, created_at) VALUES ('task.discarded', 3, 'x', 500)`,
		`INSERT INTO chats (id, title, created_at, updated_at) VALUES (1, 'phiên cũ', 100, 100)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, old),
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for id, want := range map[int64]int64{1: 400, 2: 700, 3: 500, 4: 600} {
		got, err := st.GetTask(context.Background(), id)
		if err != nil || got.StatusAt.UnixMilli() != want {
			t.Errorf("task %d: status_at %d, muốn %d (%v)", id, got.StatusAt.UnixMilli(), want, err)
		}
	}
	if chat, err := st.GetChat(context.Background(), 1); err != nil || chat.Title != "phiên cũ" || !chat.WorkbenchMCP || chat.MCPIDs == nil || len(chat.MCPIDs) != 0 {
		t.Errorf("phiên chat cũ: %+v (%v)", chat, err)
	}
}

// Ba truy vấn theo khoảng lấy đúng [from, to): tính đầu, không tính cuối.
func TestBetweenQueries(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	projectID, providerID := seed(t, st)
	task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "việc", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID, Model: "haiku"}})
	if err != nil {
		t.Fatal(err)
	}
	at := func(ms int64) time.Time { return time.UnixMilli(ms) }
	for _, started := range []int64{999, 1000, 1500, 2000} {
		run, err := st.StartRun(ctx, task.ID, "Claude Code (CLI)", "haiku", "manual", 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE runs SET started_at = ? WHERE id = ?`, started, run.ID); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := st.RunsBetween(ctx, at(1000), at(2000))
	if err != nil || len(runs) != 2 || runs[0].StartedAt.UnixMilli() != 1000 || runs[1].StartedAt.UnixMilli() != 1500 {
		t.Fatalf("RunsBetween: %+v %v", runs, err)
	}

	provider, _ := st.GetProvider(ctx, providerID)
	project, _ := st.GetProject(ctx, projectID)
	chat, err := st.CreateChat(ctx, "hỏi đáp", provider, "haiku", "", &project, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, started := range []int64{500, 1200, 2000} {
		id, err := st.StartChatTurn(ctx, chat.ID, provider.Name, "haiku")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.UpdateChatTurnUsage(ctx, id, 10, 5, 3, 0.5); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE chat_turns SET started_at = ? WHERE id = ?`, started, id); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := st.ChatTurnsBetween(ctx, at(1000), at(2000))
	if err != nil || len(turns) != 1 {
		t.Fatalf("ChatTurnsBetween: %+v %v", turns, err)
	}
	if u := turns[0]; u.ChatID != chat.ID || u.Title != "hỏi đáp" || u.ProjectID != projectID || u.ProjectName != "demo" || u.InputTokens != 10 || u.OutputTokens != 3 || u.Cost != 0.5 {
		t.Fatalf("lượt chat: %+v", u)
	}

	if _, err := st.db.Exec(`DELETE FROM activity`); err != nil {
		t.Fatal(err)
	}
	for _, created := range []int64{999, 1000, 1999, 2000} {
		if _, err := st.db.Exec(`INSERT INTO activity (kind, task_id, message, created_at) VALUES ('run.failed', ?, 'lỗi', ?)`, task.ID, created); err != nil {
			t.Fatal(err)
		}
	}
	acts, err := st.ActivityBetween(ctx, at(1000), at(2000))
	if err != nil || len(acts) != 2 || acts[0].CreatedAt.UnixMilli() != 1000 || acts[1].CreatedAt.UnixMilli() != 1999 || *acts[0].TaskID != task.ID {
		t.Fatalf("ActivityBetween: %+v %v", acts, err)
	}
}
