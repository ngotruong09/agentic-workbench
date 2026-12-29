package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"workbench/internal/engine"
	"workbench/internal/store"
)

// Dữ liệu của nút có dạng "t:<thao tác>:<id task>[:<id lần chạy>]". Nút duyệt plan và nhận kết quả mang id của lần
// chạy mà tin nhắn đang mô tả: nếu task đã chạy thêm lần nữa thì nút cũ bị từ chối, để bạn không duyệt một plan hay
// merge một kết quả mà bạn chưa đọc.
func taskData(act string, id int64) string { return fmt.Sprintf("t:%s:%d", act, id) }

func boundData(act string, id, run int64) string { return fmt.Sprintf("t:%s:%d:%d", act, id, run) }

// latestRun trả về id lần chạy gần nhất của task, 0 nếu chưa chạy.
func (s *session) latestRun(ctx context.Context, taskID int64) int64 {
	runs, err := s.b.st.ListRuns(ctx, taskID)
	if err != nil || len(runs) == 0 {
		return 0
	}
	return runs[len(runs)-1].ID
}

// sendCard gửi thẻ của task: tình trạng hiện tại, nội dung cần bạn đọc và các nút hợp với tình trạng đó.
func (s *session) sendCard(ctx context.Context, t store.Task, note string) {
	text, kb := s.card(ctx, t, note)
	s.sayTask(ctx, t.ID, text, kb)
}

func (s *session) card(ctx context.Context, t store.Task, note string) (string, keyboard) {
	b := s.b
	details := b.config().Details
	auto := store.Automated(t.Assignee)

	var sb strings.Builder
	sb.WriteString(head(t))
	line := statusLabel(t) + " · " + assigneeLabel(t)
	if t.ProjectName != "" {
		line += " · " + t.ProjectName
	}
	sb.WriteString("\n" + line)
	if note != "" {
		sb.WriteString("\n" + note)
	}
	if t.Error != "" {
		sb.WriteString("\n" + t.Error)
	}
	// Thứ tự giữa các task (ví dụ các bước của một chuỗi): task này chờ ai, và ai đang chờ nó. Viết dạng /t12 để bấm
	// vào là mở thẻ của task kia.
	if wait := s.waiting(ctx, t); len(wait) > 0 {
		sb.WriteString("\nCòn chờ task trước xong: " + refs(wait, "/t"))
	}
	if t.Status != store.StatusDone && t.Status != store.StatusDiscarded {
		if next, err := b.st.OpenDependents(ctx, t.ID); err == nil && len(next) > 0 {
			sb.WriteString("\nTask đang chờ task này xong: " + refs(next, "/t"))
		}
	}
	if t.Tokens > 0 {
		sb.WriteString("\nToken đã dùng: " + engine.Num(t.Tokens))
	}

	// Nội dung cần đọc trước khi quyết định: plan, câu hỏi hoặc trả lời của agent.
	needsReading := auto && (t.Status == store.StatusWaiting || t.Status == store.StatusReview)
	if needsReading {
		switch last, err := b.st.LastAgentComment(ctx, t.ID); {
		case !details:
			sb.WriteString("\n\nNội dung không được gửi qua Telegram (đang tắt trong Cài đặt). Mở workbench để đọc trước khi quyết định.")
		case err == nil && strings.TrimSpace(last) != "":
			sb.WriteString("\n\n" + clip(strings.TrimSpace(last), bodyLimit))
		}
	}

	run := s.latestRun(ctx, t.ID)
	var kb keyboard
	hint := ""
	switch {
	case !auto:
		switch t.Status {
		case store.StatusTodo:
			kb = keyboard{{{Text: "Bắt đầu làm", Data: taskData("start", t.ID)}, {Text: "Đánh dấu xong", Data: taskData("done", t.ID)}}}
		case store.StatusDoing:
			kb = keyboard{{{Text: "Đánh dấu xong", Data: taskData("done", t.ID)}, {Text: "Về cần làm", Data: taskData("todo", t.ID)}}}
		case store.StatusReview:
			kb = keyboard{{{Text: "Duyệt xong", Data: taskData("done", t.ID)}}}
		}
		if t.Status != store.StatusDone {
			hint = "Reply tin nhắn này để ghi chú vào task."
		}
	case t.Status == store.StatusWaiting && t.WaitingFor == store.WaitPlan:
		kb = keyboard{
			{{Text: "✅ Duyệt plan", Data: boundData("ap", t.ID, run)}},
			{{Text: "✏️ Góp ý", Data: taskData("cm", t.ID)}, {Text: "🗑 Bỏ task", Data: taskData("dis", t.ID)}},
		}
		hint = "Agent chưa sửa gì. Duyệt plan để agent bắt đầu làm, hoặc reply tin nhắn này để góp ý."
	case t.Status == store.StatusWaiting:
		kb = keyboard{{{Text: "💬 Trả lời", Data: taskData("cm", t.ID)}, {Text: "🗑 Bỏ task", Data: taskData("dis", t.ID)}}}
		hint = "Reply tin nhắn này để trả lời; agent sẽ chạy tiếp."
	case t.Status == store.StatusReview:
		row := []button{{Text: "✏️ Yêu cầu sửa", Data: taskData("cm", t.ID)}}
		if t.Worktree != "" || t.BaseSHA != "" {
			noGit := false
			if d, err := b.eng.Diff(ctx, t.ID); err == nil && (d.HasWorktree || d.Direct) {
				noGit = d.NoGit
				change := statLine(d.Stat)
				if change == "" {
					change = "không có file nào đổi"
				}
				switch {
				case d.NoGit:
					sb.WriteString("\n\nThư mục dự án không dùng git nên workbench không liệt kê được thay đổi: hãy xem tóm tắt của agent và mở thư mục để kiểm tra.")
				case d.Direct:
					sb.WriteString("\n\nThay đổi trong thư mục dự án: " + change + ". Workbench không commit.")
				default:
					sb.WriteString("\n\nThay đổi: " + change + ". Nhận kết quả sẽ merge vào nhánh " + d.TargetBranch + ".")
				}
			}
			if details && !noGit {
				row = append(row, button{Text: "📄 Xem diff", Data: taskData("diff", t.ID)})
			}
		}
		kb = keyboard{
			{{Text: "✅ Nhận kết quả", Data: boundData("acc", t.ID, run)}},
			row,
			{{Text: "🗑 Bỏ kết quả", Data: taskData("dis", t.ID)}},
		}
		hint = "Reply tin nhắn này để yêu cầu agent sửa thêm."
	case t.Status == store.StatusFailed || t.Status == store.StatusCanceled:
		kb = keyboard{
			{{Text: "▶️ Chạy tiếp", Data: taskData("run", t.ID)}},
			{{Text: "✏️ Dặn thêm", Data: taskData("cm", t.ID)}, {Text: "🗑 Bỏ task", Data: taskData("dis", t.ID)}},
		}
		hint = "Phần agent đã làm vẫn còn. Reply tin nhắn này để dặn thêm rồi chạy tiếp."
	case t.Status == store.StatusTodo:
		kb = keyboard{{{Text: "▶️ Chạy", Data: taskData("run", t.ID)}, {Text: "🗑 Bỏ task", Data: taskData("dis", t.ID)}}}
	case t.Status == store.StatusQueued:
		kb = keyboard{{{Text: "Rút khỏi hàng chờ", Data: taskData("stop", t.ID)}}}
	case t.Status == store.StatusRunning:
		kb = keyboard{{{Text: "⏹ Dừng agent", Data: taskData("stop", t.ID)}}}
	}
	if hint != "" {
		sb.WriteString("\n\n" + hint)
	}
	return sb.String(), kb
}

// waiting trả về các task mà t còn phải chờ xong trước khi tới lượt nó; rỗng nếu t không chờ ai hoặc đã qua bước chờ.
func (s *session) waiting(ctx context.Context, t store.Task) []int64 {
	if len(t.DependsOn) == 0 || (t.Status != store.StatusTodo && t.Status != store.StatusQueued) {
		return nil
	}
	blocked, err := s.b.eng.Blocked(ctx, t)
	if err != nil {
		return nil
	}
	return blocked
}

// refs viết một dãy số task, mỗi số có prefix đứng trước: "#" để đọc, "/t" để bấm mở thẻ.
func refs(ids []int64, prefix string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = prefix + strconv.FormatInt(id, 10)
	}
	return strings.Join(out, ", ")
}

// listLine là dòng của task trong một danh sách, ghi thêm task nó còn chờ nếu có.
func (s *session) listLine(ctx context.Context, t store.Task) string {
	line := taskLine(t)
	if wait := s.waiting(ctx, t); len(wait) > 0 {
		line += " (chờ " + refs(wait, "#") + ")"
	}
	return line
}

// taskLine là một dòng trong danh sách task; "/t12" bấm được trên Telegram để mở thẻ của task.
func taskLine(t store.Task) string {
	title := []rune(t.Title)
	if len(title) > 60 {
		title = append(title[:59], '…')
	}
	return fmt.Sprintf("/t%d %s — %s", t.ID, string(title), statusLabel(t))
}
