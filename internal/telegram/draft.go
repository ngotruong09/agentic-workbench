package telegram

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"workbench/internal/store"
)

const draftTTL = 15 * time.Minute

// Các bước chọn khi tạo task qua Telegram.
const (
	stepWho     = "who"
	stepProject = "project"
	stepModel   = "model"
	stepConfirm = "confirm"
)

// draft là một task đang tạo dở qua Telegram: bạn đã gõ nội dung, còn chọn người nhận, project và model bằng nút.
// Mỗi lúc chỉ có một bản nháp; id của nó nằm trong dữ liệu của các nút để nút của bản nháp cũ không dùng được nữa.
type draft struct {
	id      string
	msgID   int64 // tin nhắn chứa các nút, được sửa tại chỗ qua từng bước
	expires time.Time
	step    string

	title, prompt string
	choice        store.TelegramChoice
	planFirst     bool
}

func (b *Bot) setDraft(d *draft) {
	b.mu.Lock()
	b.draft = d
	b.mu.Unlock()
}

// takeDraft lấy bản nháp đang có và xóa nó.
func (b *Bot) takeDraft() *draft {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.draft
	b.draft = nil
	return d
}

func (b *Bot) currentDraft(id string) *draft {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.draft
	if d == nil || d.id != id || time.Now().After(d.expires) {
		return nil
	}
	return d
}

func draftData(d *draft, parts ...string) string { return "n:" + d.id + ":" + strings.Join(parts, ":") }

// startDraft mở một bản nháp từ nội dung bạn gõ và hỏi người nhận.
func (s *session) startDraft(ctx context.Context, text string) {
	if s.b.create == nil {
		s.say(ctx, "Bản workbench này chưa bật tạo task qua Telegram.")
		return
	}
	title, prompt := titleAndPrompt(text)
	if title == "" {
		s.say(ctx, "Task cần có tiêu đề. Gửi /new rồi viết tiêu đề ở dòng đầu.")
		return
	}
	raw := make([]byte, 3)
	rand.Read(raw)
	d := &draft{id: hex.EncodeToString(raw), expires: time.Now().Add(draftTTL), step: stepWho, title: title, prompt: prompt}
	s.b.setDraft(d)
	body, kb := s.draftView(ctx, d)
	d.msgID = s.sayKB(ctx, body, kb)
}

// lastLabel mô tả lựa chọn của lần tạo task trước, hoặc rỗng nếu lựa chọn đó không còn dùng được.
func (s *session) lastLabel(ctx context.Context, c store.TelegramChoice) string {
	st := s.b.st
	project, err := st.GetProject(ctx, c.ProjectID)
	if err != nil {
		return ""
	}
	switch c.Assignee {
	case store.AssigneeAgent:
		p, err := st.GetProvider(ctx, c.ProviderID)
		if err != nil {
			return ""
		}
		label := p.Name
		if c.Model != "" {
			label += " · " + c.Model
		}
		return label + " · " + project.Name
	case store.AssigneeCrew:
		crew, err := st.GetCrew(ctx, c.CrewID)
		if err != nil {
			return ""
		}
		return "Cụm " + crew.Name + " · " + project.Name
	}
	return ""
}

// draftView dựng nội dung và các nút của bản nháp ở bước hiện tại.
func (s *session) draftView(ctx context.Context, d *draft) (string, keyboard) {
	st := s.b.st
	var sb strings.Builder
	sb.WriteString("Task mới: " + d.title)
	if d.prompt != "" {
		sb.WriteString("\n" + clip(d.prompt, 600))
	}
	cancel := []button{{Text: "Hủy", Data: draftData(d, "x")}}
	var kb keyboard

	switch d.step {
	case stepWho:
		sb.WriteString("\n\nAi làm task này?")
		if label := s.lastLabel(ctx, s.b.config().Last); label != "" {
			kb = append(kb, []button{{Text: "Như lần trước: " + label, Data: draftData(d, "w", "last")}})
		}
		providers, _ := st.ListProviders(ctx)
		for _, p := range providers {
			kb = append(kb, []button{{Text: "Agent: " + p.Name, Data: draftData(d, "w", "a"+strconv.FormatInt(p.ID, 10))}})
		}
		crews, _ := st.ListCrews(ctx)
		for _, c := range crews {
			kb = append(kb, []button{{Text: "Cụm: " + c.Name, Data: draftData(d, "w", "c"+strconv.FormatInt(c.ID, 10))}})
		}
		kb = append(kb, []button{{Text: "Tôi tự làm", Data: draftData(d, "w", "me")}, {Text: "Chưa gán", Data: draftData(d, "w", "none")}})

	case stepProject:
		sb.WriteString("\n" + s.whoLabel(ctx, d.choice) + "\n\nLàm trong project (repo) nào?")
		projects, _ := st.ListProjects(ctx)
		for _, p := range projects {
			kb = append(kb, []button{{Text: p.Name, Data: draftData(d, "p", strconv.FormatInt(p.ID, 10))}})
		}

	case stepModel:
		sb.WriteString("\n" + s.whoLabel(ctx, d.choice) + "\n\nDùng model nào?")
		if p, err := st.GetProvider(ctx, d.choice.ProviderID); err == nil {
			var row []button
			for i, m := range p.Models {
				row = append(row, button{Text: m, Data: draftData(d, "m", strconv.Itoa(i))})
				if len(row) == 3 {
					kb, row = append(kb, row), nil
				}
			}
			if len(row) > 0 {
				kb = append(kb, row)
			}
		}

	case stepConfirm:
		sb.WriteString("\n" + s.whoLabel(ctx, d.choice))
		if p, err := st.GetProject(ctx, d.choice.ProjectID); err == nil {
			sb.WriteString(" · " + p.Name)
		}
		sb.WriteString("\n\nTạo task?")
		kb = append(kb, []button{{Text: "▶️ Tạo và chạy ngay", Data: draftData(d, "go")}})
		if d.choice.Assignee == store.AssigneeAgent {
			mark := "☐"
			if d.planFirst {
				mark = "☑"
			}
			kb = append(kb, []button{{Text: mark + " Duyệt plan trước khi làm", Data: draftData(d, "plan")}})
		}
		kb = append(kb, []button{{Text: "Tạo, chưa chạy", Data: draftData(d, "todo")}})
	}
	return sb.String(), append(kb, cancel)
}

func (s *session) whoLabel(ctx context.Context, c store.TelegramChoice) string {
	switch c.Assignee {
	case store.AssigneeAgent:
		label := "Agent"
		if p, err := s.b.st.GetProvider(ctx, c.ProviderID); err == nil {
			label = p.Name
		}
		if c.Model != "" {
			label += " · " + c.Model
		}
		return "Người nhận: " + label
	case store.AssigneeCrew:
		if crew, err := s.b.st.GetCrew(ctx, c.CrewID); err == nil {
			return "Người nhận: cụm " + crew.Name
		}
		return "Người nhận: cụm agent"
	case store.AssigneeMe:
		return "Người nhận: tôi"
	}
	return "Chưa gán người nhận"
}

// afterWho chọn bước kế tiếp sau khi đã biết người nhận; bước chỉ có một lựa chọn thì chọn luôn.
func (s *session) afterWho(ctx context.Context, d *draft) error {
	st := s.b.st
	if d.choice.ProjectID == 0 {
		projects, err := st.ListProjects(ctx)
		if err != nil {
			return err
		}
		switch len(projects) {
		case 0:
			return Error("Chưa có project nào. Hãy thêm project (repo) trong Cài đặt của workbench rồi tạo lại task.")
		case 1:
			d.choice.ProjectID = projects[0].ID
		default:
			d.step = stepProject
			return nil
		}
	}
	if d.choice.Assignee == store.AssigneeAgent && d.choice.Model == "" {
		p, err := st.GetProvider(ctx, d.choice.ProviderID)
		if err != nil {
			return Error("Provider vừa chọn không còn nữa.")
		}
		if len(p.Models) > 1 {
			d.step = stepModel
			return nil
		}
		if len(p.Models) == 1 {
			d.choice.Model = p.Models[0]
		}
	}
	d.step = stepConfirm
	return nil
}

// draftAction xử lý một nút của bản nháp. args là phần sau id bản nháp trong dữ liệu của nút.
func (s *session) draftAction(ctx context.Context, msgID int64, draftID string, args []string) result {
	b := s.b
	d := b.currentDraft(draftID)
	if d == nil {
		return result{toast: "Bản nháp này đã hết hạn. Gửi /new để tạo lại.", strip: true}
	}
	d.msgID = msgID
	arg := ""
	if len(args) > 1 {
		arg = args[1]
	}
	stop := func(text string) result {
		b.setDraft(nil)
		s.edit(ctx, msgID, text, nil)
		return result{}
	}
	var err error
	switch args[0] {
	case "x":
		return stop("Đã hủy tạo task: " + d.title)

	case "w":
		d.choice, d.planFirst = store.TelegramChoice{}, false
		switch {
		case arg == "last":
			if d.choice = b.config().Last; s.lastLabel(ctx, d.choice) == "" {
				d.choice = store.TelegramChoice{}
				return result{toast: "Lựa chọn lần trước không còn dùng được."}
			}
		case arg == "me":
			return s.createDraft(ctx, d, store.AssigneeMe, false)
		case arg == "none":
			return s.createDraft(ctx, d, store.AssigneeNone, false)
		case strings.HasPrefix(arg, "a"):
			d.choice.Assignee = store.AssigneeAgent
			d.choice.ProviderID, err = strconv.ParseInt(arg[1:], 10, 64)
		case strings.HasPrefix(arg, "c"):
			d.choice.Assignee = store.AssigneeCrew
			d.choice.CrewID, err = strconv.ParseInt(arg[1:], 10, 64)
		default:
			return result{toast: "Nút này không còn dùng được."}
		}
		if err == nil {
			err = s.afterWho(ctx, d)
		}

	case "p":
		if d.choice.ProjectID, err = strconv.ParseInt(arg, 10, 64); err == nil {
			err = s.afterWho(ctx, d)
		}

	case "m":
		p, perr := b.st.GetProvider(ctx, d.choice.ProviderID)
		i, ierr := strconv.Atoi(arg)
		if perr != nil || ierr != nil || i < 0 || i >= len(p.Models) {
			return result{toast: "Model này không còn trong danh sách."}
		}
		d.choice.Model = p.Models[i]
		err = s.afterWho(ctx, d)

	case "plan":
		d.planFirst = !d.planFirst

	case "go":
		return s.createDraft(ctx, d, d.choice.Assignee, true)

	case "todo":
		return s.createDraft(ctx, d, d.choice.Assignee, false)

	default:
		return result{toast: "Nút này không còn dùng được."}
	}
	if err != nil {
		return stop("Chưa tạo được task: " + err.Error())
	}
	body, kb := s.draftView(ctx, d)
	s.edit(ctx, msgID, body, kb)
	return result{}
}

// createDraft tạo task từ bản nháp rồi thay tin nhắn chứa các nút bằng kết quả.
func (s *session) createDraft(ctx context.Context, d *draft, assignee string, run bool) result {
	b := s.b
	f := store.TaskFields{Title: d.title, Prompt: d.prompt, Assignee: assignee}
	auto := store.Automated(assignee)
	if auto {
		f.ProjectID, f.ProviderID, f.CrewID, f.Model = d.choice.ProjectID, d.choice.ProviderID, d.choice.CrewID, d.choice.Model
		f.PlanFirst = d.planFirst && assignee == store.AssigneeAgent
	}
	t, err := b.create(ctx, f, run)
	b.setDraft(nil)
	if err != nil {
		s.edit(ctx, d.msgID, "Chưa tạo được task: "+err.Error(), nil)
		return result{toast: "Chưa tạo được task"}
	}
	b.note(ctx, "telegram.action", &t.ID, "Qua Telegram: tạo task.")
	if auto {
		b.rememberChoice(ctx, d.choice)
	}
	text := fmt.Sprintf("Đã tạo %s\n%s", head(t), assigneeLabel(t))
	switch {
	case run && f.PlanFirst:
		text += "\nAgent vào hàng chờ để lập plan; workbench sẽ gửi plan cho bạn duyệt."
	case run:
		text += "\nAgent vào hàng chờ; workbench sẽ báo khi có kết quả."
	case auto:
		text += fmt.Sprintf("\nChưa chạy. Gửi /run %d khi muốn agent bắt đầu.", t.ID)
	}
	text += fmt.Sprintf("\nXem task: /t%d", t.ID)
	s.edit(ctx, d.msgID, text, nil)
	return result{toast: "Đã tạo task"}
}

// rememberChoice lưu lựa chọn vừa dùng để lần tạo task sau chọn lại bằng một nút.
func (b *Bot) rememberChoice(ctx context.Context, c store.TelegramChoice) {
	if _, _, err := b.update(ctx, func(cfg *store.Telegram) error { cfg.Last = c; return nil }); err != nil {
		log.Printf("telegram: lưu lựa chọn tạo task: %v", err)
	}
}
