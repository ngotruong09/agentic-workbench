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
	// CheckTemplate và CheckChain trả lỗi nói vì sao mẫu hoặc chuỗi chưa dùng được; nil là dùng được.
	CheckTemplate(ctx context.Context, t store.TaskTemplate) error
	CheckChain(ctx context.Context, c store.TaskChain) error
	// FromTemplate tạo một task từ mẫu. FromChain tạo mỗi bước của chuỗi một task, task sau chờ task trước xong.
	// run là cho các task của agent và cụm agent vào hàng chờ ngay.
	FromTemplate(ctx context.Context, id int64, run bool) (store.Task, error)
	FromChain(ctx context.Context, id int64, run bool) ([]store.Task, error)
}

const (
	menuTTL = 15 * time.Minute
	// Một tin nhắn chỉ mang được một số nút có hạn; mẫu và chuỗi nhiều hơn mức này thì phần còn lại dùng trên web.
	maxMenuItems = 30
)

// Thứ đang xem trong danh sách mẫu.
const (
	menuTemplate = "t"
	menuChain    = "c"
)

// menu là danh sách mẫu task và chuỗi đang mở trong Telegram (lệnh /mau). Mỗi lúc chỉ có một danh sách; id của nó nằm
// trong dữ liệu của các nút, nên nút của danh sách cũ và nút bấm lần hai không tạo thêm task.
type menu struct {
	id      string
	expires time.Time
	kind    string // menuTemplate, menuChain, hoặc rỗng khi đang ở danh sách
	item    int64
	name    string
	// stamp là dấu của nội dung bạn đang xem. Lúc bấm tạo mà dấu đã khác (mẫu vừa được sửa trên web) thì bot cho xem
	// lại, thay vì tạo task từ thứ bạn chưa đọc.
	stamp string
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

// openMenu gửi danh sách mẫu task và chuỗi tuần tự, mỗi mục một nút.
func (s *session) openMenu(ctx context.Context) {
	if s.b.templates == nil {
		s.say(ctx, "Bản workbench này chưa bật dùng mẫu task qua Telegram.")
		return
	}
	m := &menu{id: newID(), expires: time.Now().Add(menuTTL)}
	text, kb := s.menuList(ctx, m)
	if kb == nil {
		s.say(ctx, text)
		return
	}
	s.b.setMenu(m)
	s.sayKB(ctx, text, kb)
}

// menuList dựng danh sách mẫu và chuỗi. Không có gì để chọn thì trả về lời giải thích và không có nút nào.
func (s *session) menuList(ctx context.Context, m *menu) (string, keyboard) {
	b := s.b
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
		if b.templates.CheckTemplate(ctx, t) != nil {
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
		if b.templates.CheckChain(ctx, c) != nil {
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

// templateWho là người nhận của một mẫu, viết ngắn.
func (s *session) templateWho(ctx context.Context, t store.TaskTemplate) string {
	c := store.TelegramChoice{Assignee: t.Assignee, ProviderID: t.ProviderID, CrewID: t.CrewID, Model: t.Model}
	return strings.TrimPrefix(s.whoLabel(ctx, c), "Người nhận: ")
}

// templateView dựng phần xem trước của một mẫu; ok là false khi mẫu không còn.
func (s *session) templateView(ctx context.Context, m *menu) (text string, kb keyboard, ok bool) {
	b := s.b
	t, err := b.st.GetTaskTemplate(ctx, m.item)
	if err != nil {
		return "", nil, false
	}
	m.name, m.stamp = t.Name, stampOf(t)
	auto := store.Automated(t.Assignee)

	var sb strings.Builder
	sb.WriteString("Mẫu: " + t.Name)
	if t.Title != t.Name {
		sb.WriteString("\nTask sẽ tạo: " + t.Title)
	}
	line := "Người nhận: " + s.templateWho(ctx, t)
	if p, err := b.st.GetProject(ctx, t.ProjectID); err == nil {
		line += " · " + p.Name
	}
	sb.WriteString("\n" + line)
	if auto && t.PlanFirst {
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
	switch err := b.templates.CheckTemplate(ctx, t); {
	case err != nil:
		sb.WriteString("\n\n⚠️ Mẫu chưa dùng được: " + err.Error() + " Hãy sửa ở trang Mẫu task của workbench.")
	case auto:
		kb = keyboard{
			{{Text: "▶️ Tạo và chạy ngay", Data: menuData(m, "go")}},
			{{Text: "Tạo, chưa chạy", Data: menuData(m, "todo")}},
		}
	default:
		kb = keyboard{{{Text: "Tạo task", Data: menuData(m, "todo")}}}
	}
	return sb.String(), kb, true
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
		auto = auto || store.Automated(t.Assignee)
		fmt.Fprintf(&sb, "\n%d. %s — %s", i+1, short(t.Title, 60), s.templateWho(ctx, t))
	}
	m.name, m.stamp = c.Name, stampOf(seen...)
	if c.AutoAccept {
		sb.WriteString("\n\nChạy liền mạch: agent xong bước nào là bước kế chạy luôn, không chờ bạn duyệt.")
	} else {
		sb.WriteString("\n\nSau mỗi bước của agent, bạn nhận kết quả thì bước kế mới chạy.")
	}
	n := len(c.Steps)
	switch err := b.templates.CheckChain(ctx, c); {
	case err != nil:
		sb.WriteString("\n\n⚠️ Chuỗi chưa dùng được: " + err.Error() + " Hãy sửa ở trang Mẫu task của workbench.")
	case auto:
		kb = keyboard{
			{{Text: fmt.Sprintf("▶️ Tạo %d task và chạy", n), Data: menuData(m, "go")}},
			{{Text: fmt.Sprintf("Tạo %d task, chưa chạy", n), Data: menuData(m, "todo")}},
		}
	default:
		kb = keyboard{{{Text: fmt.Sprintf("Tạo %d task", n), Data: menuData(m, "todo")}}}
	}
	return sb.String(), kb, true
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
	}
	if ok {
		return text, append(kb, []button{{Text: "◀️ Danh sách", Data: menuData(m, "l")}, {Text: "Đóng", Data: menuData(m, "x")}})
	}
	note := ""
	if m.kind != "" {
		note = "Mục vừa chọn không còn nữa.\n\n"
	}
	m.kind, m.item, m.name, m.stamp = "", 0, "", ""
	text, kb = s.menuList(ctx, m)
	return note + text, kb
}

// menuAction xử lý một nút của danh sách mẫu. args là phần sau id danh sách trong dữ liệu của nút.
func (s *session) menuAction(ctx context.Context, msgID int64, menuID string, args []string) result {
	b := s.b
	m := b.currentMenu(menuID)
	if m == nil || b.templates == nil {
		return result{toast: "Danh sách này đã hết hạn. Gửi /mau để mở lại.", strip: true}
	}
	switch args[0] {
	case "x":
		b.setMenu(nil)
		s.edit(ctx, msgID, "Đã đóng danh sách mẫu.", nil)
		return result{}
	case "l":
		m.kind, m.item, m.name, m.stamp = "", 0, "", ""
	case menuTemplate, menuChain:
		if len(args) < 2 {
			return result{toast: "Nút này không còn dùng được."}
		}
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return result{toast: "Nút này không còn dùng được."}
		}
		m.kind, m.item = args[0], id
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
	kind, seen := m.kind, m.stamp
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

	if kind == menuTemplate {
		t, err := b.templates.FromTemplate(ctx, m.item, run)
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

	tasks, err := b.templates.FromChain(ctx, m.item, run)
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
