package telegram

import (
	"context"
	"fmt"
	"log"
	"slices"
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
	stepSkills  = "skills" // mở từ bước xác nhận: tick các skill agent được dùng
	stepMCP     = "mcp"    // mở từ bước xác nhận: tick các MCP server agent được dùng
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
	// skills và mcp là skill và MCP server đã tick cho task này. Trên Telegram chỉ tick cả server; chọn riêng từng
	// tool của một server thì làm trên web.
	skills []string
	mcp    []int64
	// skillList là danh sách skill lúc mở bước chọn skill: nút mang số thứ tự trong danh sách này, vì tên skill có
	// thể dài hơn chỗ Telegram dành cho dữ liệu của một nút.
	skillList []string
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
	d := &draft{id: newID(), expires: time.Now().Add(draftTTL), step: stepWho, title: title, prompt: prompt}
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
		sb.WriteString(extraLines(slices.Sorted(slices.Values(d.skills)), s.mcpNames(ctx, d.mcp)))
		sb.WriteString("\n\nTạo task?")
		kb = append(kb, []button{{Text: "▶️ Tạo và chạy ngay", Data: draftData(d, "go")}})
		if d.choice.Assignee == store.AssigneeAgent {
			mark := "☐"
			if d.planFirst {
				mark = "☑"
			}
			kb = append(kb, []button{{Text: mark + " Duyệt plan trước khi làm", Data: draftData(d, "plan")}})
		}
		// Nút chọn skill và MCP server chỉ hiện khi có thứ để chọn. MCP server là tính năng của Claude Code.
		if len(s.skillNames()) > 0 {
			kb = append(kb, []button{{Text: countLabel("Skill", len(d.skills)), Data: draftData(d, "sk")}})
		}
		if s.byClaude(ctx, d.choice) {
			if servers, _ := st.ListMCPServers(ctx); len(servers) > 0 {
				kb = append(kb, []button{{Text: countLabel("MCP server", len(d.mcp)), Data: draftData(d, "mc")}})
			}
		}
		kb = append(kb, []button{{Text: "Tạo, chưa chạy", Data: draftData(d, "todo")}})

	case stepSkills:
		sb.WriteString("\n" + s.whoLabel(ctx, d.choice) + "\n\nAgent được dùng skill nào? Bấm để tick, bấm lại để bỏ.")
		for i, name := range d.skillList {
			if i == maxMenuItems {
				sb.WriteString("\n(Còn skill khác: chọn trên workbench.)")
				break
			}
			kb = append(kb, []button{{Text: tick(slices.Contains(d.skills, name)) + " " + name, Data: draftData(d, "s", strconv.Itoa(i))}})
		}
		kb = append(kb, []button{{Text: "◀️ Chọn xong", Data: draftData(d, "ok")}})

	case stepMCP:
		sb.WriteString("\n" + s.whoLabel(ctx, d.choice) + "\n\nAgent được dùng MCP server nào? Bấm để tick, bấm lại để bỏ. Agent dùng được mọi tool của server đã tick.")
		servers, _ := st.ListMCPServers(ctx)
		for i, m := range servers {
			if i == maxMenuItems {
				sb.WriteString("\n(Còn MCP server khác: chọn trên workbench.)")
				break
			}
			kb = append(kb, []button{{Text: tick(slices.Contains(d.mcp, m.ID)) + " " + m.Name, Data: draftData(d, "c", strconv.FormatInt(m.ID, 10))}})
		}
		kb = append(kb, []button{{Text: "◀️ Chọn xong", Data: draftData(d, "ok")}})
	}
	return sb.String(), append(kb, cancel)
}

func tick(on bool) string {
	if on {
		return "☑"
	}
	return "☐"
}

// countLabel là chữ trên nút mở bước chọn skill hoặc MCP server: tên và số mục đang tick.
func countLabel(what string, n int) string {
	if n == 0 {
		return what + ": chưa chọn"
	}
	return fmt.Sprintf("%s: đã chọn %d", what, n)
}

// toggle thêm v vào list nếu chưa có, bỏ ra nếu đã có.
func toggle[T comparable](list []T, v T) []T {
	if i := slices.Index(list, v); i >= 0 {
		return slices.Delete(list, i, i+1)
	}
	return append(list, v)
}

// extraLines viết skill và MCP server đã chọn thành các dòng nối vào sau một tin nhắn; không chọn gì thì rỗng.
func extraLines(skills, servers []string) string {
	out := ""
	if len(skills) > 0 {
		out += "\nSkill: " + strings.Join(skills, ", ")
	}
	if len(servers) > 0 {
		out += "\nMCP server: " + strings.Join(servers, ", ")
	}
	return out
}

// skillNames là tên các skill trong thư viện.
func (s *session) skillNames() []string {
	list, _ := s.b.eng.Skills().List()
	names := make([]string, len(list))
	for i, sk := range list {
		names[i] = sk.Name
	}
	return names
}

// mcpNames đổi id các MCP server thành tên; server đã bị xóa thì bỏ qua.
func (s *session) mcpNames(ctx context.Context, ids []int64) []string {
	var names []string
	for _, id := range ids {
		if m, err := s.b.st.GetMCPServer(ctx, id); err == nil {
			names = append(names, m.Name)
		}
	}
	return names
}

// byClaude cho biết người nhận có chạy bằng Claude Code không: agent thì xét provider của nó, cụm thì xét provider của cụm.
func (s *session) byClaude(ctx context.Context, c store.TelegramChoice) bool {
	id := c.ProviderID
	if c.Assignee == store.AssigneeCrew {
		crew, err := s.b.st.GetCrew(ctx, c.CrewID)
		if err != nil {
			return false
		}
		id = crew.ProviderID
	}
	p, err := s.b.st.GetProvider(ctx, id)
	return err == nil && p.Kind == store.KindClaudeCLI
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
		d.choice, d.planFirst, d.skills, d.mcp = store.TelegramChoice{}, false, nil, nil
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

	case "sk":
		d.skillList, d.step = s.skillNames(), stepSkills

	case "s":
		i, ierr := strconv.Atoi(arg)
		if d.step != stepSkills || ierr != nil || i < 0 || i >= len(d.skillList) {
			return result{toast: "Nút này không còn dùng được."}
		}
		d.skills = toggle(d.skills, d.skillList[i])

	case "mc":
		d.step = stepMCP

	case "c":
		id, ierr := strconv.ParseInt(arg, 10, 64)
		if d.step != stepMCP || ierr != nil {
			return result{toast: "Nút này không còn dùng được."}
		}
		if _, gerr := b.st.GetMCPServer(ctx, id); gerr != nil && !slices.Contains(d.mcp, id) {
			return result{toast: "MCP server này không còn trong danh sách."}
		}
		d.mcp = toggle(d.mcp, id)

	case "ok":
		d.step = stepConfirm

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
		f.Skills, f.MCP = store.NameList(d.skills), store.IDList(d.mcp)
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
	text := fmt.Sprintf("Đã tạo %s\n%s", head(t), assigneeLabel(t)) + extraLines(t.Skills, s.mcpNames(ctx, t.MCPIDs))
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
