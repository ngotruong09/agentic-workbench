package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"workbench/internal/store"
)

// notePrompt mở đầu tin nhắn hỏi nội dung ghi chú; reply vào tin đó là ghi vào backlog.
const notePrompt = "Ghi chú mới cho backlog."

// noteProjects là số project nhiều nhất hiện thành nút dưới một ghi chú; nhiều hơn thì chọn trên workbench.
const noteProjects = 8

func noteData(act string, itemID, arg int64) string {
	return fmt.Sprintf("b:%s:%d:%d", act, itemID, arg)
}

// addNote ghi nội dung bạn gõ thành một mục backlog chưa gắn project, rồi đưa các nút để gắn project hoặc xóa.
func (s *session) addNote(ctx context.Context, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		s.say(ctx, "Ghi chú đang trống. Gửi /note rồi viết nội dung.")
		return
	}
	item, err := s.b.st.CreateBacklogItem(ctx, text, 0)
	if err != nil {
		s.say(ctx, "Chưa ghi được vào backlog: "+err.Error())
		return
	}
	s.b.note(ctx, "telegram.action", nil, fmt.Sprintf("Qua Telegram: ghi một mục vào backlog (mục %d).", item.ID))
	body, kb := s.noteView(ctx, item)
	s.sayKB(ctx, body, kb)
}

// noteView dựng tin xác nhận của một mục backlog: nội dung, project đang gắn và các nút.
func (s *session) noteView(ctx context.Context, item store.BacklogItem) (string, keyboard) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Đã ghi vào backlog (mục %d):\n%s\n\n", item.ID, clip(item.Content, 600))
	var current int64
	if item.ProjectID != nil {
		current = *item.ProjectID
		sb.WriteString("Project: " + item.ProjectName)
	} else {
		sb.WriteString("Chưa gắn project.")
	}
	var kb keyboard
	projects, _ := s.b.st.ListProjects(ctx)
	if len(projects) > 0 {
		sb.WriteString(" Bấm để chọn:")
	}
	for i, p := range projects {
		if i == noteProjects {
			sb.WriteString("\n(Còn project khác: chọn trên workbench.)")
			break
		}
		label := p.Name
		if p.ID == current {
			label = "✓ " + label
		}
		kb = append(kb, []button{{Text: label, Data: noteData("p", item.ID, p.ID)}})
	}
	last := []button{{Text: "Xóa ghi chú", Data: noteData("x", item.ID, 0)}}
	if current != 0 {
		last = append([]button{{Text: "Bỏ project", Data: noteData("p", item.ID, 0)}}, last...)
	}
	return sb.String(), append(kb, last)
}

// noteAction xử lý nút dưới tin xác nhận của một ghi chú: gắn project (p) hoặc xóa (x).
func (s *session) noteAction(ctx context.Context, msgID int64, act string, args []string) result {
	if len(args) < 2 {
		return result{toast: "Nút này không còn dùng được."}
	}
	itemID, err1 := strconv.ParseInt(args[0], 10, 64)
	arg, err2 := strconv.ParseInt(args[1], 10, 64)
	if err1 != nil || err2 != nil {
		return result{toast: "Nút này không còn dùng được."}
	}
	st := s.b.st
	item, err := st.GetBacklogItem(ctx, itemID)
	if err != nil {
		return result{toast: "Mục này không còn trong backlog", strip: true}
	}
	switch act {
	case "p":
		if arg != 0 {
			if _, err := st.GetProject(ctx, arg); err != nil {
				return result{toast: "Project này không còn"}
			}
		}
		item, err = st.UpdateBacklogItem(ctx, itemID, item.Content, arg, item.Done)
		if err != nil {
			return result{toast: "Chưa đổi được project"}
		}
		body, kb := s.noteView(ctx, item)
		s.edit(ctx, msgID, body, kb)
		if arg == 0 {
			return result{toast: "Đã bỏ project"}
		}
		return result{toast: "Đã gắn project " + item.ProjectName}
	case "x":
		if err := st.DeleteBacklogItem(ctx, itemID); err != nil {
			return result{toast: "Chưa xóa được"}
		}
		s.b.note(ctx, "telegram.action", nil, fmt.Sprintf("Qua Telegram: xóa mục %d khỏi backlog.", itemID))
		s.edit(ctx, msgID, fmt.Sprintf("Đã xóa mục %d khỏi backlog.", itemID), nil)
		return result{toast: "Đã xóa"}
	}
	return result{toast: "Nút này không còn dùng được."}
}
