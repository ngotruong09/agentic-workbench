package telegram

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	"workbench/internal/store"
)

// Templates là cách dùng mẫu task và chuỗi tuần tự theo đúng quy tắc của API.
type Templates interface {
	// CheckTemplate và CheckChain trả lỗi nói vì sao mẫu hoặc chuỗi chưa dùng được; nil là dùng được. pick là project,
	// người nhận, ưu tiên chọn lại cho task tạo từ mẫu; wide là lựa chọn chung cho cả chuỗi.
	CheckTemplate(ctx context.Context, t store.TaskTemplate, pick store.TaskChoice) error
	CheckChain(ctx context.Context, c store.TaskChain, wide store.TaskChoice) error
	// NeedsProject cho biết lỗi của hai hàm trên có phải chỉ là thiếu project: mẫu hoặc chuỗi không hỏng, chọn project
	// là tạo được task.
	NeedsProject(err error) bool
	// FromTemplate tạo một task từ mẫu. FromChain tạo mỗi bước của chuỗi một task, task sau chờ task trước xong.
	// run là cho các task của agent và cụm agent vào hàng chờ ngay.
	FromTemplate(ctx context.Context, id int64, pick store.TaskChoice, run bool) (store.Task, error)
	FromChain(ctx context.Context, id int64, wide store.TaskChoice, run bool) ([]store.Task, error)
}

const (
	menuTTL = 15 * time.Minute
	// Một tin nhắn chỉ mang được một số nút có hạn; mẫu và chuỗi nhiều hơn mức này thì phần còn lại dùng trên web.
	maxMenuItems = 30
)

// Thứ đang xem trong một danh sách.
const (
	menuTemplate = "t"
	menuChain    = "c"
	menuSchedule = "s"
)

// Ô đang chọn lại trước khi tạo task từ một mẫu hoặc một chuỗi.
const (
	subProject  = "p"
	subWho      = "w"
	subModel    = "wm"
	subPriority = "u"
)

var priorityNames = map[string]string{store.PriorityHigh: "Cao", store.PriorityNormal: "Thường", store.PriorityLow: "Thấp"}

// priorityName là tên một mức ưu tiên; mức không ghi là Thường.
func priorityName(p string) string {
	if name := priorityNames[p]; name != "" {
		return name
	}
	return priorityNames[store.PriorityNormal]
}

// menu là một danh sách đang mở trong Telegram: mẫu task và chuỗi (lệnh /mau), hoặc lịch định kỳ (lệnh /lich). Mỗi lúc
// chỉ có một danh sách; id của nó nằm trong dữ liệu của các nút, nên nút của danh sách cũ và nút bấm lần hai không tạo
// thêm task.
type menu struct {
	id      string
	expires time.Time
	lich    bool   // danh sách lịch định kỳ, thay vì mẫu và chuỗi
	kind    string // menuTemplate, menuChain, menuSchedule, hoặc rỗng khi đang ở danh sách
	item    int64
	name    string
	// stamp là dấu của nội dung bạn đang xem. Lúc bấm tạo mà dấu đã khác (mẫu vừa được sửa trên web) thì bot cho xem
	// lại, thay vì tạo task từ thứ bạn chưa đọc.
	stamp string
	// pick là project, người nhận, ưu tiên bạn chọn lại cho lần tạo này. Với một mẫu, thứ đã chọn thay cho giá trị
	// của mẫu; với một chuỗi, đó là lựa chọn chung của cả chuỗi (lúc mở lấy theo chuỗi đã lưu).
	pick store.TaskChoice
	sub  string // ô đang chọn lại (subProject, subWho, ...); rỗng là đang ở phần xem trước
}

// toList đưa danh sách về trạng thái chưa xem mục nào.
func (m *menu) toList() {
	m.kind, m.item, m.name, m.stamp, m.pick, m.sub = "", 0, "", "", store.TaskChoice{}, ""
}

// picks là hàng nút mở các ô chọn lại; wide là đang xem một chuỗi (chọn chung cho cả chuỗi).
func picks(m *menu, wide bool) []button {
	if wide {
		return []button{{Text: "Project chung", Data: menuData(m, subProject)}, {Text: "Người nhận chung", Data: menuData(m, subWho)}, {Text: "Ưu tiên chung", Data: menuData(m, subPriority)}}
	}
	return []button{{Text: "Đổi project", Data: menuData(m, subProject)}, {Text: "Đổi người nhận", Data: menuData(m, subWho)}, {Text: "Đổi ưu tiên", Data: menuData(m, subPriority)}}
}

func newID() string {
	raw := make([]byte, 3)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (b *Bot) setMenu(m *menu) {
	b.mu.Lock()
	b.menu = m
	b.mu.Unlock()
}

func (b *Bot) currentMenu(id string) *menu {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.menu
	if m == nil || m.id != id || time.Now().After(m.expires) {
		return nil
	}
	return m
}

func menuData(m *menu, parts ...string) string { return "m:" + m.id + ":" + strings.Join(parts, ":") }

func stampOf(parts ...any) string {
	h := fnv.New64a()
	fmt.Fprintf(h, "%+v", parts)
	return strconv.FormatUint(h.Sum64(), 36)
}

// short cắt một cái tên cho vừa một nút bấm.
func short(name string, limit int) string {
	r := []rune(name)
	if len(r) <= limit {
		return name
	}
	return string(r[:limit-1]) + "…"
}

// openMenu gửi danh sách mẫu task và chuỗi tuần tự, hoặc danh sách lịch định kỳ khi lich là true; mỗi mục một nút.
func (s *session) openMenu(ctx context.Context, lich bool) {
	if !lich && s.b.templates == nil {
		s.say(ctx, "Bản workbench này chưa bật dùng mẫu task qua Telegram.")
		return
	}
	m := &menu{id: newID(), expires: time.Now().Add(menuTTL), lich: lich}
	text, kb := s.menuList(ctx, m)
	if kb == nil {
		s.say(ctx, text)
		return
	}
	s.b.setMenu(m)
	s.sayKB(ctx, text, kb)
}

// menuList dựng danh sách của m. Không có gì để chọn thì trả về lời giải thích và không có nút nào.
func (s *session) menuList(ctx context.Context, m *menu) (string, keyboard) {
	b := s.b
	if m.lich {
		return s.scheduleList(ctx, m)
	}
	templates, err := b.st.ListTaskTemplates(ctx)
	if err != nil {
		return "Không đọc được danh sách mẫu: " + err.Error(), nil
	}
	chains, err := b.st.ListTaskChains(ctx)
	if err != nil {
		return "Không đọc được danh sách chuỗi: " + err.Error(), nil
	}
	if len(templates) == 0 && len(chains) == 0 {
		return "Chưa có mẫu task nào. Soạn mẫu ở trang Mẫu task của workbench rồi gửi /mau để dùng.", nil
	}
	var kb keyboard
	hidden := 0
	for i, t := range templates {
		if i >= maxMenuItems {
			hidden += len(templates) - i
			break
		}
		label := "Mẫu: " + short(t.Name, 50)
		// Mẫu để trống project không hỏng: chọn project lúc tạo là được, nên không gắn dấu cảnh báo.
		if err := b.templates.CheckTemplate(ctx, t, store.TaskChoice{}); err != nil && !b.templates.NeedsProject(err) {
			label = "⚠️ " + label
		}
		kb = append(kb, []button{{Text: label, Data: menuData(m, menuTemplate, strconv.FormatInt(t.ID, 10))}})
	}
	for i, c := range chains {
		if i >= maxMenuItems {
			hidden += len(chains) - i
			break
		}
		label := fmt.Sprintf("Chuỗi: %s (%d bước)", short(c.Name, 40), len(c.Steps))
		if err := b.templates.CheckChain(ctx, c, c.Choice); err != nil && !b.templates.NeedsProject(err) {
			label = "⚠️ " + label
		}
		kb = append(kb, []button{{Text: label, Data: menuData(m, menuChain, strconv.FormatInt(c.ID, 10))}})
	}
	text := "Mẫu task và chuỗi tuần tự. Bấm một mục để xem trước rồi tạo task."
	if hidden > 0 {
		text += fmt.Sprintf("\nCòn %d mục không hiện ở đây; hãy dùng trang Mẫu task của workbench.", hidden)
	}
	return text, append(kb, []button{{Text: "Đóng", Data: menuData(m, "x")}})
}

// fieldsWho là người nhận của một task sắp tạo, viết ngắn; kèm tên project nếu có.
func (s *session) fieldsWho(ctx context.Context, f store.TaskFields) string {
	c := store.TelegramChoice{Assignee: f.Assignee, ProviderID: f.ProviderID, CrewID: f.CrewID, Model: f.Model}
	who := strings.TrimPrefix(s.whoLabel(ctx, c), "Người nhận: ")
	if p, err := s.b.st.GetProject(ctx, f.ProjectID); err == nil {
		who += " · " + p.Name
	}
	return who
}

// pickLabel viết một lựa chọn thành chữ, ví dụ "project demo, người nhận tôi, ưu tiên Cao"; rỗng khi không chọn gì.
func (s *session) pickLabel(ctx context.Context, c store.TaskChoice) string {
	var parts []string
	if p, err := s.b.st.GetProject(ctx, c.ProjectID); err == nil {
		parts = append(parts, "project "+p.Name)
	}
	if c.Assignee != "" {
		who := s.whoLabel(ctx, store.TelegramChoice{Assignee: c.Assignee, ProviderID: c.ProviderID, CrewID: c.CrewID, Model: c.Model})
		parts = append(parts, "người nhận "+strings.TrimPrefix(who, "Người nhận: "))
	}
	if name := priorityNames[c.Priority]; name != "" {
		parts = append(parts, "ưu tiên "+name)
	}
	return strings.Join(parts, ", ")
}

// templateView dựng phần xem trước của một mẫu; ok là false khi mẫu không còn.
func (s *session) templateView(ctx context.Context, m *menu) (text string, kb keyboard, ok bool) {
	b := s.b
	t, err := b.st.GetTaskTemplate(ctx, m.item)
	if err != nil {
		return "", nil, false
	}
	m.name, m.stamp = t.Name, stampOf(t)
	// Task sẽ tạo: theo mẫu, trừ những thứ bạn vừa chọn lại.
	f := t.Fields()
	m.pick.Over(&f)
	auto := store.Automated(f.Assignee)

	var sb strings.Builder
	sb.WriteString("Mẫu: " + t.Name)
	if t.Title != t.Name {
		sb.WriteString("\nTask sẽ tạo: " + t.Title)
	}
	sb.WriteString("\nNgười nhận: " + s.fieldsWho(ctx, f))
	sb.WriteString("\nƯu tiên: " + priorityName(f.Priority))
	if label := s.pickLabel(ctx, m.pick); label != "" {
		sb.WriteString("\nBạn đã chọn lại cho task này: " + label + ". Mẫu không đổi.")
	}
	if f.Assignee == store.AssigneeAgent && t.PlanFirst {
		sb.WriteString("\nAgent lập plan cho bạn duyệt trước khi làm.")
	}
	if auto && t.AutoAccept {
		sb.WriteString("\nTự nhận kết quả khi agent chạy xong.")
	}
	if prompt := strings.TrimSpace(t.Prompt); prompt != "" {
		if b.config().Details {
			sb.WriteString("\n\n" + clip(prompt, 600))
		} else {
			sb.WriteString("\n\nNội dung giao việc không được gửi qua Telegram (đang tắt trong Cài đặt).")
		}
	}
	switch err := b.templates.CheckTemplate(ctx, t, m.pick); {
	case err != nil && b.templates.NeedsProject(err):
		sb.WriteString("\n\nMẫu này để trống project. Bấm Đổi project bên dưới để chọn project cho task này, rồi tạo.")
	case err != nil && m.pick.Empty():
		sb.WriteString("\n\n⚠️ Mẫu chưa dùng được: " + err.Error() + " Hãy sửa ở trang Mẫu task của workbench, hoặc chọn lại bằng các nút bên dưới.")
	case err != nil:
		sb.WriteString("\n\n⚠️ Chưa tạo được task: " + err.Error() + " Hãy chọn lại bằng các nút bên dưới.")
	case auto:
		kb = keyboard{
			{{Text: "▶️ Tạo và chạy ngay", Data: menuData(m, "go")}},
			{{Text: "Tạo, chưa chạy", Data: menuData(m, "todo")}},
		}
	default:
		kb = keyboard{{{Text: "Tạo task", Data: menuData(m, "todo")}}}
	}
	return sb.String(), append(kb, picks(m, false)), true
}

// chainView dựng phần xem trước của một chuỗi: các bước theo thứ tự và cách chuỗi chạy; ok là false khi chuỗi không còn.
func (s *session) chainView(ctx context.Context, m *menu) (text string, kb keyboard, ok bool) {
	b := s.b
	c, err := b.st.GetTaskChain(ctx, m.item)
	if err != nil {
		return "", nil, false
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Chuỗi: %s (%d bước)", c.Name, len(c.Steps))
	seen := []any{c}
	auto := false
	for i, id := range c.Steps {
		t, err := b.st.GetTaskTemplate(ctx, id)
		if err != nil {
			fmt.Fprintf(&sb, "\n%d. (mẫu đã bị xóa)", i+1)
			continue
		}
		seen = append(seen, t)
		f := c.StepFields(i, t, m.pick)
		auto = auto || store.Automated(f.Assignee)
		fmt.Fprintf(&sb, "\n%d. %s — %s", i+1, short(t.Title, 60), s.fieldsWho(ctx, f))
		if name := priorityName(f.Priority); name != priorityNames[store.PriorityNormal] {
			sb.WriteString(" · ưu tiên " + name)
		}
	}
	m.name, m.stamp = c.Name, stampOf(seen...)
	if label := s.pickLabel(ctx, m.pick); label != "" {
		sb.WriteString("\n\nChọn chung cho cả chuỗi: " + label + ". Project và người nhận chỉ điền vào bước còn trống; ưu tiên áp cho mọi bước chưa chọn riêng.")
	}
	if c.AutoAccept {
		sb.WriteString("\n\nChạy liền mạch: agent xong bước nào là bước kế chạy luôn, không chờ bạn duyệt.")
	} else {
		sb.WriteString("\n\nSau mỗi bước của agent, bạn nhận kết quả thì bước kế mới chạy.")
	}
	n := len(c.Steps)
	switch err := b.templates.CheckChain(ctx, c, m.pick); {
	case err != nil && b.templates.NeedsProject(err):
		sb.WriteString("\n\n" + err.Error() + " Bấm Project chung bên dưới để chọn project cho cả chuỗi, rồi tạo.")
	case err != nil:
		sb.WriteString("\n\n⚠️ Chuỗi chưa dùng được: " + err.Error() + " Hãy chọn lại bằng các nút bên dưới, hoặc sửa ở trang Mẫu task của workbench.")
	case auto:
		kb = keyboard{
			{{Text: fmt.Sprintf("▶️ Tạo %d task và chạy", n), Data: menuData(m, "go")}},
			{{Text: fmt.Sprintf("Tạo %d task, chưa chạy", n), Data: menuData(m, "todo")}},
		}
	default:
		kb = keyboard{{{Text: fmt.Sprintf("Tạo %d task", n), Data: menuData(m, "todo")}}}
	}
	return sb.String(), append(kb, picks(m, true)), true
}

// pickerView dựng ô chọn lại đang mở (m.sub): danh sách project, người nhận, model hoặc mức ưu tiên.
func (s *session) pickerView(ctx context.Context, m *menu) (string, keyboard) {
	st := s.b.st
	wide := m.kind == menuChain
	head, scope, keep := "Mẫu: "+m.name, "cho task này", "Theo mẫu"
	if wide {
		head, scope, keep = "Chuỗi: "+m.name, "chung cho cả chuỗi", "Không chọn chung"
	}
	var kb keyboard
	var ask string
	switch m.sub {
	case subProject:
		ask = "Chọn project " + scope + "."
		if wide {
			ask += " Project chung chỉ điền vào bước chưa có project."
		}
		projects, _ := st.ListProjects(ctx)
		for i, p := range projects {
			if i >= maxMenuItems {
				break
			}
			kb = append(kb, []button{{Text: p.Name, Data: menuData(m, "pp", strconv.FormatInt(p.ID, 10))}})
		}
		kb = append(kb, []button{{Text: keep, Data: menuData(m, "pp", "0")}})
	case subWho:
		ask = "Chọn người nhận " + scope + "."
		if wide {
			ask += " Người nhận chung chỉ điền vào bước chưa gán ai."
		}
		kb = append(kb, []button{{Text: "Tôi tự làm", Data: menuData(m, "ww", "me")}})
		providers, _ := st.ListProviders(ctx)
		for _, p := range providers {
			kb = append(kb, []button{{Text: "Agent: " + p.Name, Data: menuData(m, "ww", "a"+strconv.FormatInt(p.ID, 10))}})
		}
		crews, _ := st.ListCrews(ctx)
		for _, c := range crews {
			kb = append(kb, []button{{Text: "Cụm: " + c.Name, Data: menuData(m, "ww", "c"+strconv.FormatInt(c.ID, 10))}})
		}
		kb = append(kb, []button{{Text: keep, Data: menuData(m, "ww", "-")}})
	case subModel:
		ask = "Dùng model nào?"
		if p, err := st.GetProvider(ctx, m.pick.ProviderID); err == nil {
			var row []button
			for i, name := range p.Models {
				row = append(row, button{Text: name, Data: menuData(m, "wm", strconv.Itoa(i))})
				if len(row) == 3 {
					kb, row = append(kb, row), nil
				}
			}
			if len(row) > 0 {
				kb = append(kb, row)
			}
		}
	case subPriority:
		ask = "Chọn ưu tiên " + scope + "."
		if wide {
			ask += " Ưu tiên chung áp cho mọi bước chưa chọn ưu tiên riêng."
		}
		kb = append(kb, []button{
			{Text: "Cao", Data: menuData(m, "uu", store.PriorityHigh)},
			{Text: "Thường", Data: menuData(m, "uu", store.PriorityNormal)},
			{Text: "Thấp", Data: menuData(m, "uu", store.PriorityLow)},
		}, []button{{Text: keep, Data: menuData(m, "uu", "-")}})
	}
	return head + "\n\n" + ask, append(kb, []button{{Text: "◀️ Quay lại", Data: menuData(m, "b")}})
}

// pickAction ghi một lựa chọn vừa bấm trong ô chọn lại vào m. Trả về lời nhắc khi nút không còn dùng được.
func (s *session) pickAction(ctx context.Context, m *menu, act, arg string) string {
	const gone = "Nút này không còn dùng được."
	st := s.b.st
	switch act {
	case "pp":
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil {
			return gone
		}
		if _, err := st.GetProject(ctx, id); err != nil && id != 0 {
			return "Project này không còn nữa."
		}
		m.pick.ProjectID, m.sub = id, ""
	case "ww":
		m.pick.Assignee, m.pick.ProviderID, m.pick.CrewID, m.pick.Model, m.sub = "", 0, 0, "", ""
		switch {
		case arg == "-":
		case arg == "me":
			m.pick.Assignee = store.AssigneeMe
		case strings.HasPrefix(arg, "a"):
			id, _ := strconv.ParseInt(arg[1:], 10, 64)
			p, err := st.GetProvider(ctx, id)
			if err != nil {
				return "Agent này không còn nữa."
			}
			m.pick.Assignee, m.pick.ProviderID = store.AssigneeAgent, p.ID
			switch len(p.Models) {
			case 0:
			case 1:
				m.pick.Model = p.Models[0]
			default:
				m.sub = subModel
			}
		case strings.HasPrefix(arg, "c"):
			id, _ := strconv.ParseInt(arg[1:], 10, 64)
			c, err := st.GetCrew(ctx, id)
			if err != nil {
				return "Cụm agent này không còn nữa."
			}
			m.pick.Assignee, m.pick.CrewID = store.AssigneeCrew, c.ID
		default:
			return gone
		}
	case "wm":
		p, perr := st.GetProvider(ctx, m.pick.ProviderID)
		i, ierr := strconv.Atoi(arg)
		if perr != nil || ierr != nil || i < 0 || i >= len(p.Models) || m.pick.Assignee != store.AssigneeAgent {
			return "Model này không còn trong danh sách."
		}
		m.pick.Model, m.sub = p.Models[i], ""
	case "uu":
		switch {
		case arg == "-":
			m.pick.Priority = ""
		case priorityNames[arg] != "":
			m.pick.Priority = arg
		default:
			return gone
		}
		m.sub = ""
	}
	return ""
}

// menuView dựng nội dung và các nút cho thứ đang xem: một mẫu, một chuỗi, hoặc cả danh sách. Mục đang xem không còn
// (vừa bị xóa trên web) thì quay về danh sách.
func (s *session) menuView(ctx context.Context, m *menu) (string, keyboard) {
	var (
		text string
		kb   keyboard
		ok   bool
	)
	switch m.kind {
	case menuTemplate:
		text, kb, ok = s.templateView(ctx, m)
	case menuChain:
		text, kb, ok = s.chainView(ctx, m)
	case menuSchedule:
		text, kb, ok = s.scheduleView(ctx, m)
	}
	if ok && m.sub != "" {
		return s.pickerView(ctx, m)
	}
	if ok {
		return text, append(kb, []button{{Text: "◀️ Danh sách", Data: menuData(m, "l")}, {Text: "Đóng", Data: menuData(m, "x")}})
	}
	note := ""
	if m.kind != "" {
		note = "Mục vừa chọn không còn nữa.\n\n"
	}
	m.toList()
	text, kb = s.menuList(ctx, m)
	return note + text, kb
}

// menuAction xử lý một nút của danh sách mẫu. args là phần sau id danh sách trong dữ liệu của nút.
func (s *session) menuAction(ctx context.Context, msgID int64, menuID string, args []string) result {
	b := s.b
	m := b.currentMenu(menuID)
	if m == nil || (!m.lich && b.templates == nil) {
		return result{toast: "Danh sách này đã hết hạn. Gửi lại /mau hoặc /lich để mở.", strip: true}
	}
	switch args[0] {
	case "x":
		b.setMenu(nil)
		s.edit(ctx, msgID, "Đã đóng danh sách.", nil)
		return result{}
	case "l":
		m.toList()
	case menuTemplate, menuChain, menuSchedule:
		if len(args) < 2 || m.lich != (args[0] == menuSchedule) {
			return result{toast: "Nút này không còn dùng được."}
		}
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return result{toast: "Nút này không còn dùng được."}
		}
		m.toList()
		m.kind, m.item = args[0], id
		// Một chuỗi mở ra với lựa chọn chung đã lưu sẵn trong nó, để bạn đổi nếu muốn.
		if c, err := b.st.GetTaskChain(ctx, id); err == nil && m.kind == menuChain {
			m.pick = c.Choice
		}
	case subProject, subWho, subPriority, "b":
		if m.kind != menuTemplate && m.kind != menuChain {
			return result{toast: "Nút này không còn dùng được."}
		}
		if m.sub = args[0]; m.sub == "b" {
			m.sub = ""
		}
	case "pp", "ww", "wm", "uu":
		if len(args) < 2 || (m.kind != menuTemplate && m.kind != menuChain) {
			return result{toast: "Nút này không còn dùng được."}
		}
		if toast := s.pickAction(ctx, m, args[0], args[1]); toast != "" {
			return result{toast: toast}
		}
	case "go", "todo":
		return s.menuCreate(ctx, msgID, m, args[0] == "go")
	default:
		return result{toast: "Nút này không còn dùng được."}
	}
	text, kb := s.menuView(ctx, m)
	s.edit(ctx, msgID, text, kb)
	return result{}
}

// menuCreate tạo task từ mẫu hoặc chuỗi đang xem rồi thay tin nhắn chứa các nút bằng kết quả.
func (s *session) menuCreate(ctx context.Context, msgID int64, m *menu, run bool) result {
	b := s.b
	kind, seen, pick := m.kind, m.stamp, m.pick
	m.sub = ""
	text, kb := s.menuView(ctx, m)
	if m.kind == "" {
		s.edit(ctx, msgID, text, kb)
		return result{toast: "Mục này không còn nữa"}
	}
	if m.stamp != seen {
		s.edit(ctx, msgID, "Nội dung dưới đây vừa được sửa trên workbench sau khi bạn mở tin này. Hãy xem lại rồi bấm tạo.\n\n"+text, kb)
		return result{toast: "Vừa được sửa, hãy xem lại"}
	}
	b.setMenu(nil)
	fail := func(err error) result {
		s.edit(ctx, msgID, "Chưa tạo được task: "+err.Error(), nil)
		return result{toast: "Chưa tạo được task"}
	}

	if kind == menuSchedule {
		t, err := b.eng.FireSchedule(ctx, m.item)
		if err != nil {
			s.edit(ctx, msgID, fmt.Sprintf("Chưa cho lịch %q chạy được: %s", m.name, err.Error()), nil)
			return result{toast: "Chưa chạy được"}
		}
		b.note(ctx, "telegram.action", &t.ID, fmt.Sprintf("Qua Telegram: cho lịch %q chạy ngay.", m.name))
		s.edit(ctx, msgID, fmt.Sprintf("Đã cho lịch %q chạy ngay.\nTạo %s\n%s\nAgent vào hàng chờ; workbench sẽ báo khi có kết quả.\nXem task: /t%d", m.name, head(t), assigneeLabel(t), t.ID), nil)
		return result{toast: "Đã cho lịch chạy"}
	}
	if kind == menuTemplate {
		t, err := b.templates.FromTemplate(ctx, m.item, pick, run)
		if err != nil {
			return fail(err)
		}
		b.note(ctx, "telegram.action", &t.ID, fmt.Sprintf("Qua Telegram: tạo task từ mẫu %q.", m.name))
		auto := store.Automated(t.Assignee)
		out := fmt.Sprintf("Đã tạo %s\n%s", head(t), assigneeLabel(t))
		switch {
		case run && auto && t.PlanFirst:
			out += "\nAgent vào hàng chờ để lập plan; workbench sẽ gửi plan cho bạn duyệt."
		case run && auto:
			out += "\nAgent vào hàng chờ; workbench sẽ báo khi có kết quả."
		case auto:
			out += fmt.Sprintf("\nChưa chạy. Gửi /run %d khi muốn agent bắt đầu.", t.ID)
		}
		out += fmt.Sprintf("\nXem task: /t%d", t.ID)
		s.edit(ctx, msgID, out, nil)
		return result{toast: "Đã tạo task"}
	}

	tasks, err := b.templates.FromChain(ctx, m.item, pick, run)
	if err != nil {
		return fail(err)
	}
	b.note(ctx, "telegram.action", nil, fmt.Sprintf("Qua Telegram: tạo %d task từ chuỗi %q.", len(tasks), m.name))
	var sb strings.Builder
	fmt.Fprintf(&sb, "Đã tạo %d task từ chuỗi %q:", len(tasks), m.name)
	auto := false
	for _, t := range tasks {
		auto = auto || store.Automated(t.Assignee)
		sb.WriteString("\n" + s.listLine(ctx, t))
	}
	switch {
	case run && auto:
		sb.WriteString("\n\nCác task của agent đã vào hàng chờ và chạy lần lượt; workbench sẽ báo khi có kết quả.")
	case auto:
		sb.WriteString("\n\nChưa chạy. Gửi /run kèm số task khi muốn agent bắt đầu; task sau chỉ chạy khi task trước xong.")
	}
	s.edit(ctx, msgID, sb.String(), nil)
	return result{toast: fmt.Sprintf("Đã tạo %d task", len(tasks))}
}

// ---------- Lịch định kỳ ----------

func clock(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Local().Format("02/01 15:04")
}

// scheduleList dựng danh sách lịch định kỳ: mỗi lịch một nút, kèm giờ chạy kế tiếp.
func (s *session) scheduleList(ctx context.Context, m *menu) (string, keyboard) {
	schedules, err := s.b.st.ListSchedules(ctx)
	if err != nil {
		return "Không đọc được danh sách lịch: " + err.Error(), nil
	}
	if len(schedules) == 0 {
		return "Chưa có lịch định kỳ nào. Tạo lịch ở trang Lịch của workbench.", nil
	}
	var kb keyboard
	hidden := 0
	for i, sc := range schedules {
		if i >= maxMenuItems {
			hidden = len(schedules) - i
			break
		}
		label := short(sc.Name, 40)
		switch next := clock(sc.NextRunAt); {
		case !sc.Enabled:
			label += " · đang tắt"
		case next != "":
			label += " · " + next
		}
		kb = append(kb, []button{{Text: label, Data: menuData(m, menuSchedule, strconv.FormatInt(sc.ID, 10))}})
	}
	text := "Lịch định kỳ, kèm giờ chạy kế tiếp. Bấm một lịch để xem rồi cho chạy ngay."
	if hidden > 0 {
		text += fmt.Sprintf("\nCòn %d lịch không hiện ở đây; hãy dùng trang Lịch của workbench.", hidden)
	}
	return text, append(kb, []button{{Text: "Đóng", Data: menuData(m, "x")}})
}

// scheduleView dựng phần xem trước của một lịch; ok là false khi lịch không còn.
func (s *session) scheduleView(ctx context.Context, m *menu) (text string, kb keyboard, ok bool) {
	b := s.b
	sc, err := b.st.GetSchedule(ctx, m.item)
	if err != nil {
		return "", nil, false
	}
	// Dấu chỉ tính những gì quyết định task sẽ tạo; giờ chạy kế tiếp đổi thì không cần xem lại.
	m.name, m.stamp = sc.Name, stampOf(sc.Name, sc.Cron, sc.ProjectID, sc.ProviderID, sc.CrewID, sc.Model, sc.Prompt, sc.Skills, sc.SkillsMust)

	var sb strings.Builder
	sb.WriteString("Lịch: " + sc.Name)
	who := sc.ProviderName
	if sc.Model != "" {
		who += " · " + sc.Model
	}
	if sc.CrewID != 0 {
		who = "cụm " + sc.CrewName
	}
	sb.WriteString("\nNgười nhận: " + who + " · " + sc.ProjectName)
	sb.WriteString("\nGiờ chạy (cron): " + sc.Cron)
	switch next := clock(sc.NextRunAt); {
	case !sc.Enabled:
		sb.WriteString("\nĐang tắt: lịch không tự chạy, nhưng vẫn cho chạy ngay được.")
	case next != "":
		sb.WriteString("\nLần chạy tới: " + next)
	}
	if last := clock(sc.LastRunAt); last != "" {
		sb.WriteString("\nLần chạy gần nhất: " + last)
	}
	if busy, err := b.st.ScheduleBusy(ctx, sc.ID); err == nil && busy {
		sb.WriteString("\n⚠️ Task của lần chạy trước chưa xong.")
	}
	if prompt := strings.TrimSpace(sc.Prompt); prompt != "" {
		if b.config().Details {
			sb.WriteString("\n\n" + clip(prompt, 600))
		} else {
			sb.WriteString("\n\nNội dung giao việc không được gửi qua Telegram (đang tắt trong Cài đặt).")
		}
	}
	sb.WriteString("\n\nChạy ngay sẽ tạo một task mới và cho agent chạy luôn; giờ chạy kế tiếp của lịch không đổi.")
	return sb.String(), keyboard{{{Text: "▶️ Chạy ngay", Data: menuData(m, "go")}}}, true
}
