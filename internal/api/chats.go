package api

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"workbench/internal/engine"
	"workbench/internal/store"
	"workbench/internal/xlsx"
)

// Phiên chat: trò chuyện với một agent để làm rõ công việc, đính kèm file làm ngữ cảnh, rồi chốt danh sách task.
// Agent đưa danh sách trong một khối mã nhãn "workbench-tasks"; workbench kiểm từng task bằng đúng quy tắc của nhập
// Excel và chỉ tạo khi người dùng bấm xác nhận.

const (
	maxChatFiles     = 10
	maxChatFileBytes = 10 << 20
	maxChatBodyBytes = (maxChatFiles*maxChatFileBytes)/3*4 + 1<<20 // mọi file ở dạng base64, cộng phần chữ
	maxChatFileName  = 100
	maxProposalTasks = 100
	maxSheetRows     = 20000 // số dòng tối đa của file Excel đính kèm
	chatTitleRunes   = 60    // tên phiên lấy từ tin nhắn đầu
	finalizeDisplay  = "Chốt danh sách task"
)

// tasksBlock là khối mã mà agent dùng để đưa danh sách task đề xuất.
var tasksBlock = regexp.MustCompile("(?s)```workbench-tasks[^\n]*\n(.*?)```")

// chatProposal là danh sách task agent đề xuất trong một tin nhắn, đã kiểm theo tình trạng hiện tại của workbench.
type chatProposal struct {
	Rows    []importRow `json:"rows"` // line là số thứ tự của task trong danh sách, tính từ 1
	Valid   int         `json:"valid"`
	Invalid int         `json:"invalid"`
	Error   string      `json:"error"` // khác rỗng: khối danh sách không đọc được
}

// chatCreated là nội dung của tin nhắn tasks_created: các task đã tạo từ danh sách đề xuất ở tin nhắn MessageID.
type chatCreated struct {
	MessageID int64             `json:"messageId"`
	Tasks     []chatCreatedTask `json:"tasks"`
}

type chatCreatedTask struct {
	Line  int    `json:"line"` // số thứ tự của task trong danh sách đề xuất
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type chatMessageView struct {
	store.ChatMessage
	Proposal *chatProposal `json:"proposal,omitempty"`
	Created  *chatCreated  `json:"created,omitempty"`
}

// rawText đổi một giá trị JSON bất kỳ thành chữ: agent có khi viết số, mảng hoặc null ở chỗ cần chuỗi.
func rawText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			if t := strings.TrimSpace(rawText(item)); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, ", ")
	}
	if t := strings.TrimSpace(string(raw)); t != "null" {
		return t
	}
	return ""
}

// proposalKeys là tên trường JSON của từng cột, theo thứ tự cột của file nhập Excel.
var proposalKeys = [importColCount]string{
	colTitle: "title", colPrompt: "prompt", colAssignee: "assignee", colProject: "project",
	colPriority: "priority", colStart: "startAt", colDue: "dueDate", colSkills: "skills",
}

// item hiểu một task agent đưa ra dưới dạng đối tượng JSON (các trường theo proposalKeys), theo đúng quy tắc của một
// dòng trong file nhập Excel. line là số thứ tự của task để báo lỗi.
func (im *importer) item(ctx context.Context, line int, item map[string]json.RawMessage) (importRow, error) {
	var cols [importColCount]int
	cells := make([]xlsx.Value, importColCount)
	for c, key := range proposalKeys {
		cols[c] = c
		cells[c] = xlsx.Value{Text: rawText(item[key])}
	}
	row, err := im.row(ctx, xlsx.Row{Line: line, Cells: cells}, cols)
	if err != nil {
		return row, err
	}
	// Agent có khi viết [3, 5], "3, 5" hoặc "#3": lấy mọi số trong đó.
	for _, digits := range backlogNumber.FindAllString(rawText(item["backlog"]), -1) {
		if id, perr := strconv.ParseInt(digits, 10, 64); perr == nil && id > 0 && !slices.Contains(row.Backlog, id) {
			row.Backlog = append(row.Backlog, id)
		}
	}
	slices.Sort(row.Backlog)
	return row, nil
}

var backlogNumber = regexp.MustCompile(`\d+`)

// parseProposal tìm khối danh sách task trong lời của agent. text là lời đó đã bỏ khối; p là nil nếu không có khối nào.
func (s *server) parseProposal(ctx context.Context, content string) (text string, p *chatProposal, err error) {
	blocks := tasksBlock.FindAllStringSubmatchIndex(content, -1)
	if len(blocks) == 0 {
		return content, nil, nil
	}
	last := blocks[len(blocks)-1] // agent sửa danh sách ngay trong một tin nhắn thì khối sau cùng là bản chốt
	body := content[last[2]:last[3]]
	text = strings.TrimSpace(tasksBlock.ReplaceAllString(content, ""))
	p = &chatProposal{Rows: []importRow{}}
	var items []map[string]json.RawMessage
	if jerr := json.Unmarshal([]byte(body), &items); jerr != nil {
		p.Error = "Agent đưa danh sách task không đúng mẫu nên workbench không đọc được. Hãy nhờ agent chốt lại."
		return text, p, nil
	}
	switch {
	case len(items) == 0:
		p.Error = "Danh sách task của agent đang trống."
		return text, p, nil
	case len(items) > maxProposalTasks:
		p.Error = fmt.Sprintf("Danh sách có %d task, nhiều hơn mức %d task một lần. Hãy nhờ agent chia nhỏ.", len(items), maxProposalTasks)
		return text, p, nil
	}
	im, err := s.newImporter(ctx)
	if err != nil {
		return text, nil, err
	}
	for i, item := range items {
		row, err := im.item(ctx, i+1, item)
		if err != nil {
			return text, nil, err
		}
		// Mục backlog không còn (đã xóa, hoặc agent ghi nhầm số) thì bỏ khỏi dòng, không chặn việc tạo task.
		if len(row.Backlog) > 0 {
			missing, err := s.store.MissingBacklog(ctx, row.Backlog)
			if err != nil {
				return text, nil, err
			}
			row.Backlog = slices.DeleteFunc(row.Backlog, func(id int64) bool { return slices.Contains(missing, id) })
		}
		if len(row.Errors) > 0 {
			p.Invalid++
		} else {
			p.Valid++
		}
		p.Rows = append(p.Rows, row)
	}
	return text, p, nil
}

func (s *server) chatMessageView(ctx context.Context, m store.ChatMessage) (chatMessageView, error) {
	v := chatMessageView{ChatMessage: m}
	switch m.Kind {
	case store.ChatText:
		text, p, err := s.parseProposal(ctx, m.Content)
		if err != nil {
			return v, err
		}
		v.Content, v.Proposal = text, p
	case store.ChatTasksCreated:
		var c chatCreated
		if json.Unmarshal([]byte(m.Content), &c) == nil {
			v.Created = &c
		}
		v.Content = ""
	}
	return v, nil
}

// listChats trả về các phiên chat, phiên vừa có hoạt động đứng trước, kèm tổng số phiên. Có limit thì chỉ trả chừng
// đó phiên đầu, để thanh bên của trang Chat không phải tải hết khi đã có nhiều phiên.
func (s *server) listChats(r *http.Request) (any, error) {
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, badRequest("limit phải là số từ 1 trở lên.")
		}
		limit = n
	}
	total, err := s.store.CountChats(r.Context())
	if err != nil {
		return nil, err
	}
	chats, err := s.store.ListChats(r.Context(), limit)
	return map[string]any{"chats": chats, "total": total}, err
}

// chatEffort kiểm mức effort cho phiên, như chatModel: để trống thì lấy mức đứng đầu của provider, còn lại phải là một
// mức trong danh sách. Provider không phải Claude Code, hoặc danh sách rỗng, thì phiên không có mức nào.
func chatEffort(p store.Provider, effort string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch {
	case p.Kind != store.KindClaudeCLI || len(p.Efforts) == 0:
		return "", nil
	case effort == "":
		return p.Efforts[0], nil
	case !slices.Contains(p.Efforts, effort):
		return "", badRequest(fmt.Sprintf("Provider %s không có mức effort %q. Các mức đang có: %s.", p.Name, effort, strings.Join(p.Efforts, ", ")))
	}
	return effort, nil
}

// chatModel kiểm model cho phiên: để trống thì lấy model đầu của provider; provider có danh sách model thì model phải
// nằm trong đó.
func chatModel(p store.Provider, model string) (string, error) {
	model = strings.TrimSpace(model)
	if len(p.Models) == 0 {
		return model, nil
	}
	if model == "" {
		return p.Models[0], nil
	}
	if !slices.Contains(p.Models, model) {
		return "", badRequest(fmt.Sprintf("Provider %s không có model %q.", p.Name, model))
	}
	return model, nil
}

func (s *server) createChat(r *http.Request) (any, error) {
	var req struct {
		Title      string `json:"title"`
		ProviderID int64  `json:"providerId"`
		Model      string `json:"model"`
		Effort     string `json:"effort"` // mức effort của Claude Code; để trống là mức mặc định của provider
		ProjectID  int64  `json:"projectId"`
		// WorkbenchMCP: phiên được dùng tool của chính workbench. Bỏ trống là có.
		WorkbenchMCP *bool          `json:"workbenchMcp"`
		MCPIDs       []int64        `json:"mcpIds"`
		MCPTools     store.ToolPick `json:"mcpTools"` // tool được chọn của từng server trong mcpIds; không có = mọi tool
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	provider, err := s.store.GetProvider(ctx, req.ProviderID)
	if err != nil {
		return nil, badRequest("Hãy chọn một provider có sẵn.")
	}
	if provider.Kind != store.KindClaudeCLI && provider.Kind != store.KindOpenAI {
		return nil, badRequest("Provider này không chat được.")
	}
	model, err := chatModel(provider, req.Model)
	if err != nil {
		return nil, err
	}
	effort, err := chatEffort(provider, req.Effort)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return nil, badRequest("Tên phiên dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
	}
	var project *store.Project
	if req.ProjectID != 0 {
		p, err := s.store.GetProject(ctx, req.ProjectID)
		if err != nil {
			return nil, badRequest("Hãy chọn một project có sẵn.")
		}
		project = &p
	}
	mcp, tools, err := s.chatMCP(ctx, provider.Kind, req.MCPIDs, req.MCPTools)
	if err != nil {
		return nil, err
	}
	chat, err := s.store.CreateChat(ctx, title, provider, model, effort, project, req.WorkbenchMCP == nil || *req.WorkbenchMCP, mcp, tools)
	if err != nil {
		return nil, err
	}
	return created{chat}, nil
}

// getChat trả về phiên và các tin nhắn có id lớn hơn tham số after (mặc định 0: mọi tin nhắn), để giao diện chỉ tải
// phần mới trong lúc agent đang trả lời.
func (s *server) getChat(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	// Đọc phiên trước tin nhắn: lượt trả lời ghi tin nhắn xong mới trả phiên về rảnh, nên thấy phiên rảnh thì đã đủ tin.
	chat, err := s.store.GetChat(ctx, id)
	if err != nil {
		return nil, err
	}
	messages, err := s.store.ListChatMessages(ctx, id, max(after, 0))
	if err != nil {
		return nil, err
	}
	// Đọc lại phiên: tin nhắn cuối có thể vừa tới sau lần đọc đầu, khi đó trạng thái ở trên đã cũ.
	if chat, err = s.store.GetChat(ctx, id); err != nil {
		return nil, err
	}
	views := make([]chatMessageView, 0, len(messages))
	for _, m := range messages {
		v, err := s.chatMessageView(ctx, m)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return map[string]any{"chat": chat, "messages": views}, nil
}

func (s *server) updateChat(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Title        *string         `json:"title"`
		Model        *string         `json:"model"`
		Effort       *string         `json:"effort"`
		WorkbenchMCP *bool           `json:"workbenchMcp"`
		MCPIDs       *[]int64        `json:"mcpIds"`
		MCPTools     *store.ToolPick `json:"mcpTools"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	chat, err := s.store.GetChat(ctx, id)
	if err != nil {
		return nil, err
	}
	title, model, effort := chat.Title, chat.Model, chat.Effort
	if req.Title != nil {
		if title = strings.TrimSpace(*req.Title); utf8.RuneCountInString(title) > maxTitleRunes {
			return nil, badRequest("Tên phiên dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
		}
	}
	if req.Model != nil || req.Effort != nil {
		if chat.ProviderID == nil {
			return nil, badRequest("Provider của phiên này đã bị xóa.")
		}
		provider, err := s.store.GetProvider(ctx, *chat.ProviderID)
		if err != nil {
			return nil, err
		}
		if req.Model != nil {
			if model, err = chatModel(provider, *req.Model); err != nil {
				return nil, err
			}
		}
		if req.Effort != nil {
			if effort, err = chatEffort(provider, *req.Effort); err != nil {
				return nil, err
			}
		}
	}
	// Đổi server mà không gửi phần chọn tool thì giữ phần chọn tool đang có của các server còn lại, và ngược lại.
	mcp, tools := chat.MCPIDs, chat.MCPTools
	setMCP := req.MCPIDs != nil || req.MCPTools != nil
	if setMCP {
		if req.MCPIDs != nil {
			mcp = *req.MCPIDs
		}
		if req.MCPTools != nil {
			tools = *req.MCPTools
		}
		if mcp, tools, err = s.chatMCP(ctx, chat.ProviderKind, mcp, tools); err != nil {
			return nil, err
		}
	}
	if err := s.store.UpdateChat(ctx, id, title, model, effort); err != nil {
		return nil, err
	}
	if req.WorkbenchMCP != nil {
		if err := s.store.SetChatWorkbench(ctx, id, *req.WorkbenchMCP); err != nil {
			return nil, err
		}
	}
	if setMCP {
		if err := s.store.SetChatMCP(ctx, id, mcp, tools); err != nil {
			return nil, err
		}
	}
	return s.store.GetChat(ctx, id)
}

// chatMCP kiểm tra các MCP server chọn cho một phiên chat chạy trên provider loại kind, cùng phần chọn tool của
// chúng, và trả về những gì sẽ lưu. Server đã bị xóa thì bỏ khỏi danh sách, như với task.
func (s *server) chatMCP(ctx context.Context, kind string, ids []int64, pick store.ToolPick) ([]int64, store.ToolPick, error) {
	var out []int64
	for _, id := range store.ParseIDs(store.IDList(ids)) {
		switch _, err := s.store.GetMCPServer(ctx, id); {
		case errors.Is(err, store.ErrNotFound):
			continue
		case err != nil:
			return nil, nil, err
		case kind != store.KindClaudeCLI:
			return nil, nil, badRequest("MCP server chỉ dùng được khi phiên chat chạy bằng Claude Code.")
		}
		out = append(out, id)
	}
	return pickTools(out, pick)
}

func (s *server) deleteChat(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.engine.ChatDelete(r.Context(), id)
}

func (s *server) stopChat(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.GetChat(r.Context(), id); err != nil {
		return nil, err
	}
	return map[string]bool{"stopped": s.engine.ChatStop(id)}, nil
}

// compactChat cho agent tóm gọn ngữ cảnh của phiên ở nền. Trả về ngay; lời báo đến dưới dạng một tin nhắn loại compact.
func (s *server) compactChat(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	if err := s.engine.ChatCompact(r.Context(), id); err != nil {
		return nil, err
	}
	return s.store.GetChat(r.Context(), id)
}

// windowsReserved là các tên file Windows không cho đặt, dù có đuôi hay không.
var windowsReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\..*)?$`)

// safeFileName đưa tên file người dùng gửi lên về một tên an toàn để lưu: chỉ còn tên (không đường dẫn), không có ký tự
// mà Windows cấm, không quá dài.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" || windowsReserved.MatchString(name) {
		name = "file-" + name
	}
	if r := []rune(name); len(r) > maxChatFileName {
		// Giữ đuôi file: agent và trình duyệt dựa vào nó để biết loại file.
		ext := []rune(filepath.Ext(name))
		if len(ext) > 12 {
			ext = nil
		}
		name = string(r[:maxChatFileName-len(ext)]) + string(ext)
	}
	return name
}

// uniqueName trả về name, hoặc name thêm số thứ tự trước đuôi nếu thư mục dir (hay taken) đã có file tên đó.
func uniqueName(dir, name string, taken map[string]bool) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		candidate := name
		if i > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		key := strings.ToLower(candidate)
		if _, err := os.Stat(filepath.Join(dir, candidate)); errors.Is(err, os.ErrNotExist) && !taken[key] {
			taken[key] = true
			return candidate
		}
	}
}

// sheetText đổi sheet đầu của một file Excel thành bảng chữ, mỗi dòng một dòng, các ô cách nhau bằng dấu tab.
func sheetText(name string, raw []byte) (string, error) {
	table, err := xlsx.Read(raw, "", maxSheetRows)
	switch {
	case errors.Is(err, xlsx.ErrEncrypted):
		return "", badRequest(fmt.Sprintf("File %s đã bị mã hóa nên workbench không đọc được: Excel đã đặt mật khẩu hoặc gắn nhãn bảo mật có mã hóa khi lưu.", name))
	case errors.Is(err, xlsx.ErrTooManyRows):
		return "", badRequest(fmt.Sprintf("File %s có hơn %d dòng. Hãy cắt bớt phần cần hỏi.", name, maxSheetRows))
	case err != nil:
		return "", badRequest(fmt.Sprintf("Không đọc được file Excel %s.", name))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "File Excel %s, sheet %q (chỉ sheet đầu). Mỗi dòng bắt đầu bằng số dòng trong Excel; các ô cách nhau bằng dấu tab. Ô ngày giờ hiện dưới dạng số ngày của Excel.\n", name, table.Sheet)
	clean := strings.NewReplacer("\t", " ", "\n", " ⏎ ")
	for _, row := range table.Rows {
		sb.WriteString(strconv.Itoa(row.Line))
		for _, cell := range row.Cells {
			sb.WriteString("\t" + clean.Replace(cell.Text))
		}
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

type chatUpload struct {
	name string
	raw  []byte
	text string // bản chữ dựng sẵn (file Excel); rỗng nếu agent đọc thẳng file gốc
}

// chatUploads kiểm và chuẩn bị các file đính kèm của một tin nhắn. openAI: provider chuẩn OpenAI chỉ nhận được chữ,
// vì nội dung file được chép vào tin nhắn.
func chatUploads(files []struct{ Name, Data string }, openAI bool) ([]chatUpload, error) {
	if len(files) > maxChatFiles {
		return nil, badRequest(fmt.Sprintf("Mỗi tin nhắn đính kèm tối đa %d file.", maxChatFiles))
	}
	out := make([]chatUpload, 0, len(files))
	for _, f := range files {
		up := chatUpload{name: safeFileName(f.Name)}
		raw, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, badRequest(fmt.Sprintf("File %s gửi lên bị hỏng.", up.name))
		}
		switch {
		case len(raw) == 0:
			return nil, badRequest(fmt.Sprintf("File %s trống.", up.name))
		case len(raw) > maxChatFileBytes:
			return nil, badRequest(fmt.Sprintf("File %s lớn hơn %d MB.", up.name, maxChatFileBytes>>20))
		}
		up.raw = raw
		isSheet := strings.EqualFold(filepath.Ext(up.name), ".xlsx")
		if isSheet {
			if up.text, err = sheetText(up.name, raw); err != nil {
				return nil, err
			}
		}
		if openAI {
			text := raw
			if isSheet {
				text = []byte(up.text)
			} else if !utf8.Valid(raw) || slices.Contains(raw, 0) {
				return nil, badRequest(fmt.Sprintf("Provider này chỉ nhận file chữ và file Excel, nên không gửi được %s. Ảnh và PDF dùng được với Claude Code.", up.name))
			}
			if len(text) > engine.ChatInlineLimit {
				return nil, badRequest(fmt.Sprintf("File %s dài hơn %d KB chữ, quá mức gửi kèm được cho provider này. Hãy cắt bớt phần cần hỏi.", up.name, engine.ChatInlineLimit>>10))
			}
		}
		out = append(out, up)
	}
	return out, nil
}

// finalizePrompt là chỉ dẫn gửi kèm khi người dùng bấm "Chốt danh sách task": mẫu danh sách và các tên đang có trong
// workbench, để agent điền người nhận, project, skill đúng tên.
func (s *server) finalizePrompt(ctx context.Context) (string, error) {
	im, err := s.newImporter(ctx)
	if err != nil {
		return "", err
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return "(chưa có)"
		}
		return strings.Join(names, "; ")
	}
	var who, projects, skills []string
	for _, c := range im.crews {
		who = append(who, "Cụm "+c.Name)
	}
	for _, p := range im.providers {
		if len(p.Models) == 0 {
			who = append(who, p.Name)
		}
		for _, m := range p.Models {
			who = append(who, p.Name+" · "+m)
		}
	}
	for _, p := range im.projects {
		projects = append(projects, p.Name)
	}
	for _, name := range im.skills {
		skills = append(skills, name)
	}
	slices.Sort(skills)
	var sb strings.Builder
	sb.WriteString("Hãy chốt danh sách task từ những gì chúng ta đã thống nhất trong cuộc trò chuyện này.\n")
	sb.WriteString("Viết vài dòng tóm tắt, rồi đưa danh sách trong đúng MỘT khối mã có nhãn workbench-tasks, nội dung là một mảng JSON theo mẫu:\n\n")
	sb.WriteString("```workbench-tasks\n")
	sb.WriteString(`[{"title": "", "prompt": "", "assignee": "", "project": "", "priority": "Thường", "startAt": "", "dueDate": "", "skills": [], "backlog": []}]` + "\n")
	sb.WriteString("```\n\nQuy tắc cho từng trường:\n")
	sb.WriteString("- title: bắt buộc, ngắn gọn, tối đa 200 ký tự.\n")
	sb.WriteString("- prompt: lời giao việc đầy đủ, tự đứng được một mình. Người hoặc agent nhận task KHÔNG đọc được cuộc trò chuyện này và không thấy file đính kèm, nên hãy ghi đủ bối cảnh, yêu cầu cụ thể và tiêu chí hoàn thành.\n")
	fmt.Fprintf(&sb, "- assignee: \"\" là chưa gán; \"Tôi\" là người dùng tự làm; hoặc đúng một trong các tên sau: %s. Người dùng chưa nói ai làm thì để \"\".\n", list(who))
	fmt.Fprintf(&sb, "- project: bắt buộc khi assignee là một cụm agent hoặc một provider, còn lại để \"\" nếu không rõ. Các project đang có: %s.\n", list(projects))
	sb.WriteString("- priority: \"Cao\", \"Thường\" hoặc \"Thấp\".\n")
	fmt.Fprintf(&sb, "- startAt: \"\" hoặc ngày giờ dạng \"dd/MM/yyyy HH:mm\", phải ở tương lai (bây giờ là %s). Chỉ điền khi người dùng muốn hẹn giờ: tới giờ đó task giao cho agent sẽ tự chạy.\n", im.now.Format("02/01/2006 15:04"))
	sb.WriteString("- dueDate: \"\" hoặc \"dd/MM/yyyy\", có thể kèm \" HH:mm\".\n")
	fmt.Fprintf(&sb, "- skills: mảng tên skill, chỉ dùng cho task giao cho cụm agent hoặc provider. Các skill đang có: %s.\n", list(skills))
	sb.WriteString("- backlog: mảng số của các mục backlog mà task này được tạo ra từ đó (số lấy từ tool list_backlog). Một mục có thể nằm ở nhiều task và một task có thể gom nhiều mục. Task không đến từ backlog thì để [].\n")
	sb.WriteString("\nBạn không tự tạo task: workbench sẽ hiện danh sách này cho người dùng xem lại rồi mới tạo. Khi người dùng muốn sửa, hãy đưa lại toàn bộ danh sách trong một khối workbench-tasks mới.")
	return sb.String(), nil
}

// sendChatMessage ghi tin nhắn của người dùng (kèm file) vào phiên và cho agent trả lời ở nền. finalize là bấm nút
// "Chốt danh sách task": workbench gửi kèm mẫu danh sách cho agent.
func (s *server) sendChatMessage(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxChatBodyBytes+1))
	if err != nil {
		return nil, badRequest("Không đọc được tin nhắn gửi lên.")
	}
	if len(body) > maxChatBodyBytes {
		return nil, badRequest("Tin nhắn và file đính kèm quá lớn.")
	}
	var req struct {
		Text     string                        `json:"text"`
		Files    []struct{ Name, Data string } `json:"files"`
		Finalize bool                          `json:"finalize"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, badRequest("body không phải JSON hợp lệ")
	}
	ctx := r.Context()
	chat, err := s.store.GetChat(ctx, id)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(req.Text)
	switch {
	case text == "" && len(req.Files) == 0 && !req.Finalize:
		return nil, badRequest("Tin nhắn đang trống.")
	case len(text) > maxPromptLen:
		return nil, badRequest("Tin nhắn quá dài.")
	case chat.Status == store.ChatRunning:
		return nil, engine.Error("Agent đang trả lời. Hãy chờ xong hoặc bấm Dừng rồi gửi tiếp.")
	}
	uploads, err := chatUploads(req.Files, chat.ProviderKind == store.KindOpenAI)
	if err != nil {
		return nil, err
	}
	in := engine.ChatInput{Display: text}
	if req.Finalize {
		guide, err := s.finalizePrompt(ctx)
		if err != nil {
			return nil, err
		}
		in.Display = cmp.Or(text, finalizeDisplay)
		in.Prompt = strings.TrimSpace(text + "\n\n" + guide)
	}

	filesDir, textDir := s.engine.ChatFilesDir(id), s.engine.ChatTextDir(id)
	var written []string
	cleanup := func() {
		for _, path := range written {
			os.Remove(path)
		}
	}
	if len(uploads) > 0 {
		for _, dir := range []string{filesDir, textDir} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("tạo thư mục của phiên chat: %w", err)
			}
		}
	}
	taken := map[string]bool{}
	for _, up := range uploads {
		name := uniqueName(filesDir, up.name, taken)
		path := filepath.Join(filesDir, name)
		if err := os.WriteFile(path, up.raw, 0o644); err != nil {
			cleanup()
			return nil, fmt.Errorf("lưu file đính kèm: %w", err)
		}
		written = append(written, path)
		if up.text != "" {
			textPath := filepath.Join(textDir, name+engine.ChatTextSuffix)
			if err := os.WriteFile(textPath, []byte(up.text), 0o644); err != nil {
				cleanup()
				return nil, fmt.Errorf("lưu file đính kèm: %w", err)
			}
			written = append(written, textPath)
		}
		in.Files = append(in.Files, name)
	}

	msg, err := s.engine.ChatSend(ctx, id, in)
	if err != nil {
		cleanup()
		return nil, err
	}
	// Phiên chưa đặt tên thì lấy tên từ tin nhắn đầu.
	if chat.Title == "" {
		title := strings.Join(strings.Fields(cmp.Or(text, in.Display, strings.Join(in.Files, ", "))), " ")
		if r := []rune(title); len(r) > chatTitleRunes {
			title = string(r[:chatTitleRunes]) + "…"
		}
		if err := s.store.UpdateChat(ctx, id, title, chat.Model, chat.Effort); err != nil {
			return nil, err
		}
	}
	return created{msg}, nil
}

// inlineImages là các loại ảnh trình duyệt hiện thẳng được mà không chạy mã bên trong (SVG thì có thể chứa script).
var inlineImages = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// chatFile trả về một file đính kèm của phiên. Ảnh hiện thẳng trong trang; mọi loại khác được tải về, để file do người
// dùng đưa vào (HTML, SVG) không chạy như một trang của workbench.
func (s *server) chatFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	name := r.PathValue("name")
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		writeErr(w, http.StatusNotFound, "không tìm thấy")
		return
	}
	if _, err := s.store.GetChat(r.Context(), id); err != nil {
		writeError(w, r, err)
		return
	}
	f, err := os.Open(filepath.Join(s.engine.ChatFilesDir(id), name))
	if err != nil {
		writeErr(w, http.StatusNotFound, "không tìm thấy")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeErr(w, http.StatusNotFound, "không tìm thấy")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if ctype, ok := inlineImages[strings.ToLower(filepath.Ext(name))]; ok {
		w.Header().Set("Content-Type", ctype)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// createChatTasks tạo task từ danh sách agent đề xuất ở một tin nhắn. lines là số thứ tự các task người dùng chọn;
// chỉ tạo khi mọi task được chọn đều hợp lệ và chưa được tạo từ chính danh sách này.
func (s *server) createChatTasks(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		MessageID int64 `json:"messageId"`
		Lines     []int `json:"lines"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	chat, err := s.store.GetChat(ctx, id)
	if err != nil {
		return nil, err
	}
	msg, err := s.store.GetChatMessage(ctx, req.MessageID)
	if err != nil || msg.ChatID != id || msg.Kind != store.ChatText {
		return nil, badRequest("Không thấy danh sách task này trong phiên.")
	}
	_, proposal, err := s.parseProposal(ctx, msg.Content)
	if err != nil {
		return nil, err
	}
	switch {
	case proposal == nil:
		return nil, badRequest("Tin nhắn này không có danh sách task.")
	case proposal.Error != "":
		return nil, badRequest(proposal.Error)
	case len(req.Lines) == 0:
		return nil, badRequest("Hãy chọn ít nhất một task để tạo.")
	}
	// Task đã tạo từ chính danh sách này thì không tạo lần nữa.
	done := map[int]int64{}
	all, err := s.store.ListChatMessages(ctx, id, msg.ID)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		var c chatCreated
		if m.Kind == store.ChatTasksCreated && json.Unmarshal([]byte(m.Content), &c) == nil && c.MessageID == msg.ID {
			for _, t := range c.Tasks {
				done[t.Line] = t.ID
			}
		}
	}
	lines := slices.Compact(slices.Sorted(slices.Values(req.Lines)))
	picked := make([]importRow, 0, len(lines))
	for _, line := range lines {
		switch {
		case line < 1 || line > len(proposal.Rows):
			return nil, badRequest(fmt.Sprintf("Danh sách không có task số %d.", line))
		case done[line] != 0:
			return nil, badRequest(fmt.Sprintf("Task số %d đã được tạo rồi (#%d).", line, done[line]))
		}
		row := proposal.Rows[line-1]
		if len(row.Errors) > 0 {
			return nil, badRequest(fmt.Sprintf("Task số %d còn lỗi nên chưa tạo task nào: %s", line, strings.Join(row.Errors, " ")))
		}
		picked = append(picked, row)
	}
	tasks := make([]store.NewTask, len(picked))
	for i, row := range picked {
		tasks[i] = store.NewTask{TaskFields: row.fields, Status: store.StatusTodo}
	}
	ids, err := s.store.CreateTasks(ctx, tasks)
	if err != nil {
		return nil, err
	}
	out := chatCreated{MessageID: msg.ID}
	refs := make([]string, len(ids))
	for i, taskID := range ids {
		if err := s.store.LinkBacklog(ctx, taskID, picked[i].Backlog); err != nil {
			return nil, err
		}
		out.Tasks = append(out.Tasks, chatCreatedTask{Line: picked[i].Line, ID: taskID, Title: picked[i].fields.Title})
		refs[i] = "#" + strconv.FormatInt(taskID, 10)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	note, err := s.store.AddChatMessage(ctx, id, store.ChatTasksCreated, string(raw), nil)
	if err != nil {
		return nil, err
	}
	s.note(ctx, "chat.tasks", nil, fmt.Sprintf("Tạo %d task từ phiên chat %q vào Cần làm: %s.", len(ids), chat.Title, strings.Join(refs, ", ")))
	view, err := s.chatMessageView(ctx, note)
	if err != nil {
		return nil, err
	}
	return created{view}, nil
}
