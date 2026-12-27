package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Tóm gọn ngữ cảnh cho phiên chạy trên provider chuẩn OpenAI. Mỗi lần gọi model, workbench gửi lại cả lịch sử của
// phiên, nên phiên dài sẽ chạm giới hạn ngữ cảnh của model và endpoint từ chối. Khi lịch sử vượt ngưỡng, runner thu
// nhỏ nó theo hai nấc: (1) thay kết quả tool cũ bằng một dòng ghi chú, không tốn lần gọi model nào; (2) nếu vẫn dài,
// nhờ chính model đó tóm tắt phần cũ rồi thay phần cũ bằng bản tóm tắt, phần gần nhất giữ nguyên văn. Không bao giờ
// cắt bỏ thẳng tin nhắn cũ: cắt như vậy làm mất đề bài và các quyết định đã chốt.

// DefaultContextLimit là giới hạn ngữ cảnh (token) dùng khi provider chưa đặt con số riêng.
const DefaultContextLimit = 100_000

// Các mức dưới đây (trừ compactTranscript) tính trên phần chỗ dành cho cuộc trò chuyện, xem budget.
const (
	compactTrigger    = 0.70 // cuộc trò chuyện chiếm quá mức này thì tóm gọn
	compactTarget     = 0.50 // lược kết quả tool cũ mà xuống dưới mức này thì chưa cần tóm tắt
	compactKeep       = 0.25 // phần cuối của lịch sử được giữ nguyên văn khi tự tóm gọn
	compactKeepManual = 0.10 // phần giữ nguyên văn khi người dùng bấm Tóm gọn
	compactRequest    = 0.10 // yêu cầu gần nhất của người dùng ngắn hơn mức này thì được chép nguyên văn vào bản tóm tắt
	compactTranscript = 0.60 // bản chép gửi đi để tóm tắt không dài quá mức này của cả giới hạn ngữ cảnh
	compactMinNew     = 4    // số tin nhắn mới tối thiểu giữa hai lần tự tóm gọn, để không tóm đi tóm lại khi phần giữ lại quá lớn
	prunedMinBytes    = 600  // kết quả tool ngắn hơn thế này thì để nguyên
)

const (
	prunedToolResult = "[workbench đã lược bớt kết quả tool này để tiết kiệm ngữ cảnh. Cần lại thì gọi tool lần nữa.]"
	summaryHeader    = "[Tóm tắt phần trước của phiên, do workbench lập để tiết kiệm ngữ cảnh. Nguyên văn phần đó không còn trong ngữ cảnh.]"
	summaryRequest   = "[Yêu cầu gần nhất của người dùng trong phần đã tóm tắt, nguyên văn:]"
	summaryAck       = "Tôi đã nắm phần tóm tắt và tiếp tục từ đó."
)

const summarizerPrompt = `You compress the history of a conversation between a user and an AI agent so the agent can keep working with a smaller context. You get the older part of the conversation as a transcript. Write the summary that will replace it. The agent will see only your summary, not the transcript, so anything you leave out is lost.
Keep, in this order:
1. What the user asked for and why, including later corrections and instructions. Use the user's own words where the wording matters.
2. Decisions and agreements already reached. If a list of tasks is being discussed or was agreed, reproduce every item with all of its fields (title, description, assignee, project, dates). Never shorten such a list.
3. Facts learned along the way that are still needed: file paths, names, identifiers, numbers, commands, error messages, findings from files and tools.
4. What has been done so far (files read, created or changed, and how), what is in progress, and what is still to do.
If the transcript starts with an earlier summary, carry its content over in full.
Do not address the user, do not comment on the conversation, and do not invent anything. Write in the language the conversation is written in. Be as compact as the content allows.`

// session là lịch sử của một phiên trên provider chuẩn OpenAI, kèm số đo ngữ cảnh ở lần gọi model gần nhất.
// Bản cũ của workbench lưu phiên là một mảng tin nhắn trần; loadSession đọc được cả hai dạng.
type session struct {
	Messages []chatMessage `json:"messages"`
	Tokens   int64         `json:"tokens"`  // số token của Messages[:Counted] theo endpoint báo ở lần gọi gần nhất (gồm cả phần mô tả tool)
	Counted  int           `json:"counted"` // 0 = chưa có số đo, phải ước lượng cả lịch sử
}

func loadSession(raw string) session {
	var s session
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "":
	case strings.HasPrefix(raw, "["):
		if json.Unmarshal([]byte(raw), &s.Messages) != nil {
			return session{} // phiên cũ hỏng thì bắt đầu lại
		}
	default:
		if json.Unmarshal([]byte(raw), &s) != nil {
			return session{}
		}
	}
	if s.Counted < 0 || s.Counted > len(s.Messages) || s.Tokens <= 0 {
		s.Tokens, s.Counted = 0, 0
	}
	return s
}

func (s *session) dump() string {
	raw, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	return string(raw)
}

func messageBytes(m chatMessage) int {
	n := len(m.Content) + 12
	for _, c := range m.ToolCalls {
		n += len(c.Function.Name) + len(c.Function.Arguments) + 24
	}
	return n
}

func messagesBytes(msgs []chatMessage) int {
	n := 0
	for _, m := range msgs {
		n += messageBytes(m)
	}
	return n
}

// estimateTokens đổi số byte ra token, khoảng 3 byte một token. Con số cố ý nghiêng về phía đếm thừa (tiếng Anh thường
// là 4 byte một token) để tóm gọn sớm còn hơn bị endpoint từ chối.
func estimateTokens(bytes int) int64 { return int64(bytes+2) / 3 }

// size là số token của lịch sử nếu gửi đi lúc này: phần đã được endpoint đếm thì lấy số thật, phần thêm sau đó thì
// ước lượng. toolBytes là độ dài phần mô tả tool gửi kèm mỗi lần gọi.
func (s *session) size(toolBytes int) int64 {
	if s.Counted == 0 {
		return estimateTokens(messagesBytes(s.Messages) + toolBytes)
	}
	return s.Tokens + estimateTokens(messagesBytes(s.Messages[s.Counted:]))
}

// budget chia giới hạn ngữ cảnh làm hai: phần cố định lần gọi nào cũng gửi (lời dặn hệ thống và mô tả tool, tóm gọn
// không làm nhỏ đi được) và phần còn lại dành cho cuộc trò chuyện. Các ngưỡng tính trên phần còn lại: nếu tính trên cả
// giới hạn thì với giới hạn nhỏ, riêng phần cố định đã gần chạm ngưỡng và phiên bị tóm gọn ở mọi lượt.
type budget struct {
	limit int64 // giới hạn ngữ cảnh của provider
	fixed int64 // token của phần cố định
	room  int64 // chỗ dành cho cuộc trò chuyện
}

func newBudget(req Request, ses *session, toolBytes int) budget {
	b := budget{limit: req.ContextLimit}
	if b.limit <= 0 {
		b.limit = DefaultContextLimit
	}
	fixed := toolBytes
	if len(ses.Messages) > 0 && ses.Messages[0].Role == "system" {
		fixed += messageBytes(ses.Messages[0])
	}
	b.fixed = estimateTokens(fixed)
	b.room = max(b.limit-b.fixed, b.limit/4)
	return b
}

// level là mức ngữ cảnh (token, gồm cả phần cố định) khi cuộc trò chuyện chiếm frac phần chỗ của nó.
func (b budget) level(frac float64) int64 { return b.fixed + b.part(frac) }

// part là frac phần chỗ dành cho cuộc trò chuyện, tính bằng token.
func (b budget) part(frac float64) int64 { return int64(frac * float64(b.room)) }

func isSummary(m chatMessage) bool {
	return m.Role == "user" && strings.HasPrefix(m.Content, summaryHeader)
}

// tailStart trả về vị trí bắt đầu phần cuối được giữ nguyên văn: lùi từ cuối lịch sử theo từng nhóm (một tin nhắn, hoặc
// một lời gọi tool của agent cùng các kết quả của nó) cho tới khi hết budget token. Nhóm cuối cùng luôn được giữ dù
// lớn tới đâu: đó là tin nhắn bạn vừa gửi hoặc kết quả tool agent vừa nhận. Không tách lời gọi tool khỏi kết quả của
// nó, vì lịch sử như vậy bị endpoint từ chối.
func tailStart(msgs []chatMessage, head int, budget int64) int {
	i := len(msgs)
	var sum int64
	for i > head {
		j := i - 1
		for j > head && msgs[j].Role == "tool" {
			j--
		}
		group := estimateTokens(messagesBytes(msgs[j:i]))
		if i < len(msgs) && sum+group > budget {
			break
		}
		sum += group
		i = j
	}
	return i
}

// transcript chép phần lịch sử cần tóm tắt ra chữ, không dài quá maxBytes. Tin nhắn dài bị cắt bớt, càng chật thì cắt
// càng mạnh; kết quả tool bị cắt nhiều hơn lời của người dùng và agent.
func transcript(msgs []chatMessage, maxBytes int) string {
	render := func(textCap, toolCap int) string {
		var sb strings.Builder
		for _, m := range msgs {
			switch {
			case isSummary(m):
				sb.WriteString("[EARLIER SUMMARY]\n" + strings.TrimSpace(strings.TrimPrefix(m.Content, summaryHeader)) + "\n\n")
			case m.Role == "user":
				sb.WriteString("[USER]\n" + truncate(m.Content, textCap) + "\n\n")
			case m.Role == "tool":
				sb.WriteString("[TOOL RESULT]\n" + truncate(m.Content, toolCap) + "\n\n")
			default:
				if strings.TrimSpace(m.Content) != "" {
					sb.WriteString("[ASSISTANT]\n" + truncate(m.Content, textCap) + "\n\n")
				}
				for _, c := range m.ToolCalls {
					sb.WriteString("[TOOL CALL] " + c.Function.Name + " " + truncate(c.Function.Arguments, toolCap) + "\n\n")
				}
			}
		}
		return sb.String()
	}
	out := ""
	for _, caps := range [][2]int{{12000, 3000}, {4000, 1000}, {1500, 400}, {500, 150}} {
		if out = render(caps[0], caps[1]); len(out) <= maxBytes {
			return out
		}
	}
	// Vẫn quá dài: giữ phần đầu (đề bài) và phần cuối (việc đang làm), bỏ quãng giữa.
	head, tail := maxBytes*3/10, maxBytes*7/10
	for head > 0 && out[head]&0xC0 == 0x80 { // không cắt giữa một ký tự UTF-8
		head--
	}
	start := len(out) - tail
	for start < len(out) && out[start]&0xC0 == 0x80 {
		start++
	}
	return out[:head] + "\n\n… (a long middle part of the transcript was left out) …\n\n" + out[start:]
}

// compactMode là lý do tóm gọn.
type compactMode int

const (
	compactAuto     compactMode = iota // lịch sử vượt ngưỡng
	compactManual                      // người dùng bấm Tóm gọn
	compactOverflow                    // endpoint vừa từ chối vì ngữ cảnh quá dài
)

// compact thu nhỏ lịch sử của phiên và báo bằng một sự kiện EventCompact. Trả về true nếu lịch sử có thay đổi. Lần gọi
// model để tóm tắt được cộng vào usage. Lỗi chỉ đến từ lần gọi đó; khi lỗi, lịch sử vẫn hợp lệ (nhiều nhất là đã lược
// kết quả tool cũ).
func (o OpenAI) compact(ctx context.Context, req Request, ses *session, toolBytes int, mode compactMode, usage *Usage, sink Sink) (bool, error) {
	room := newBudget(req, ses, toolBytes)
	before := ses.size(toolBytes)
	msgs := ses.Messages
	head := 0
	if len(msgs) > 0 && msgs[0].Role == "system" {
		head = 1
	}
	keep := compactKeep
	if mode != compactAuto {
		keep = compactKeepManual
	}
	from := tailStart(msgs, head, room.part(keep))

	// Nấc 1: lược kết quả tool cũ.
	pruned, freed := 0, 0
	for i := head; i < from; i++ {
		if msgs[i].Role == "tool" && len(msgs[i].Content) > prunedMinBytes {
			freed += len(msgs[i].Content) - len(prunedToolResult)
			msgs[i].Content = prunedToolResult
			pruned++
		}
	}
	if pruned > 0 && ses.Counted > 0 {
		if ses.Tokens -= estimateTokens(freed); ses.Tokens <= 0 || ses.Counted < from {
			ses.Tokens, ses.Counted = 0, 0
		}
	}
	prunedNote := func() bool {
		if pruned == 0 {
			return false
		}
		sink.Event(EventCompact, fmt.Sprintf("Đã lược bớt %d kết quả tool cũ khỏi ngữ cảnh (khoảng %s → %s token).", pruned, dots(before), dots(ses.size(toolBytes))))
		return true
	}
	if mode == compactAuto && ses.size(toolBytes) <= room.level(compactTarget) {
		return prunedNote(), nil
	}

	// Nấc 2: tóm tắt phần cũ.
	old := msgs[head:from]
	if len(old) == 0 || (len(old) == 1 && isSummary(old[0])) {
		return prunedNote(), nil // phần cũ không có gì ngoài bản tóm tắt lần trước
	}
	text := transcript(old, int(compactTranscript*float64(room.limit))*3)
	resp, err := o.complete(ctx, req, chatRequest{Model: req.Model, Messages: []chatMessage{
		{Role: "system", Content: summarizerPrompt},
		{Role: "user", Content: "Transcript of the older part of the conversation:\n\n<transcript>\n" + text + "</transcript>\n\nWrite the summary now."},
	}})
	if err != nil {
		prunedNote()
		return pruned > 0, fmt.Errorf("không tóm gọn được ngữ cảnh: %w", err)
	}
	account(usage, resp, req)
	summary := ""
	if len(resp.Choices) > 0 {
		summary = strings.TrimSpace(resp.Choices[0].Message.Content)
	}
	if summary == "" {
		prunedNote()
		return pruned > 0, errors.New("không tóm gọn được ngữ cảnh: model trả về bản tóm tắt rỗng")
	}

	content := summaryHeader + "\n\n" + summary
	for i := len(old) - 1; i >= 0; i-- {
		if old[i].Role == "user" && !isSummary(old[i]) {
			if estimateTokens(len(old[i].Content)) <= room.part(compactRequest) {
				content += "\n\n" + summaryRequest + "\n" + old[i].Content
			}
			break
		}
	}
	tail := msgs[from:]
	next := make([]chatMessage, 0, head+2+len(tail))
	next = append(next, msgs[:head]...)
	next = append(next, chatMessage{Role: "user", Content: content})
	// Giữ nhịp người dùng - agent xen kẽ, vì có endpoint từ chối hai tin nhắn người dùng liền nhau. Khi không giữ lại
	// gì và agent còn đang làm dở thì bản tóm tắt là tin nhắn cuối, để model trả lời tiếp từ đó.
	if (len(tail) > 0 && tail[0].Role == "user") || (len(tail) == 0 && mode == compactManual) {
		next = append(next, chatMessage{Role: "assistant", Content: summaryAck})
	}
	ses.Messages = append(next, tail...)
	ses.Tokens, ses.Counted = 0, 0

	notice := "Ngữ cảnh gần đầy nên workbench đã tóm gọn phần cũ của phiên"
	switch mode {
	case compactManual:
		notice = "Đã tóm gọn phần cũ của phiên"
	case compactOverflow:
		notice = "Endpoint báo ngữ cảnh quá dài nên workbench đã tóm gọn phần cũ của phiên"
	}
	sink.Event(EventCompact, fmt.Sprintf("%s (khoảng %s → %s token).\n\n%s", notice, dots(before), dots(ses.size(toolBytes)), summary))
	return true, nil
}

// isContextOverflow nhận ra lỗi endpoint từ chối vì lịch sử gửi đi dài hơn ngữ cảnh của model. Mỗi nhà cung cấp viết
// một kiểu nên chỉ dò theo các cụm từ thường gặp.
func isContextOverflow(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "http 400") && !strings.Contains(msg, "http 413") && !strings.Contains(msg, "http 422") {
		return false
	}
	for _, mark := range []string{"context length", "context_length", "context window", "maximum context", "too many tokens",
		"prompt is too long", "reduce the length", "input is too long", "exceeds the maximum", "token limit"} {
		if strings.Contains(msg, mark) {
			return true
		}
	}
	return false
}

// dots viết số nguyên với dấu chấm ngăn hàng nghìn.
func dots(n int64) string {
	s := strconv.FormatInt(n, 10)
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && s[i-1] != '-' && (len(s)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, s[i])
	}
	return string(out)
}
