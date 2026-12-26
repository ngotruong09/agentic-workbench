package telegram

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"workbench/internal/store"
)

const (
	// Telegram nhận tối đa 4096 đơn vị UTF-16 mỗi tin; để dư chỗ cho dòng "tiếp i/n".
	partLimit = 3900
	// Trả lời của agent dài hơn chừng này thì cắt, phần còn lại xem trên workbench.
	maxParts = 4
	// Phần trả lời của agent trong một thẻ task: cắt ở mức này để các dòng hướng dẫn và các nút phía sau vẫn tới nơi.
	bodyLimit = 10_000
)

// clip cắt text còn không quá limit đơn vị UTF-16 và ghi rõ là còn nữa.
func clip(text string, limit int) string {
	if utf16Len(text) <= limit {
		return text
	}
	return strings.TrimRight(text[:cutIndex(text, limit)], " \n") + "\n\n… (còn nữa, xem đầy đủ trên workbench)"
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// split cắt text thành các đoạn không quá limit đơn vị UTF-16, ưu tiên cắt ở chỗ xuống dòng rồi tới khoảng trắng.
func split(text string, limit int) []string {
	var parts []string
	for utf16Len(text) > limit {
		cut := cutIndex(text, limit)
		if part := strings.TrimRight(text[:cut], " \n"); part != "" {
			parts = append(parts, part)
		}
		text = strings.TrimLeft(text[cut:], " \n")
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

// cutIndex trả về vị trí byte để cắt text sao cho phần đầu không quá limit đơn vị UTF-16.
func cutIndex(text string, limit int) int {
	units, end := 0, len(text)
	lastLine, lastSpace := -1, -1
	for i, r := range text {
		n := 1
		if r > 0xFFFF {
			n = 2
		}
		if units+n > limit {
			end = i
			break
		}
		units += n
		switch r {
		case '\n':
			lastLine = i
		case ' ':
			lastSpace = i
		}
	}
	// Chỉ lùi về chỗ ngắt tự nhiên khi không phải bỏ quá nửa đoạn.
	if lastLine > end/2 {
		return lastLine
	}
	if lastSpace > end/2 {
		return lastSpace
	}
	if end == 0 {
		_, size := utf8.DecodeRuneInString(text)
		return size
	}
	return end
}

// taskParts cắt một tin nhắn về task thành nhiều tin. Mỗi tin đều mở đầu bằng "#id" để bạn reply vào tin nào thì
// workbench cũng biết đang nói về task nào.
func taskParts(id int64, text string) []string {
	parts := split(text, partLimit)
	if len(parts) > maxParts {
		parts = parts[:maxParts]
		parts[maxParts-1] += "\n\n… (còn nữa, xem đầy đủ trên workbench)"
	}
	for i := 1; i < len(parts); i++ {
		parts[i] = fmt.Sprintf("#%d (tiếp %d/%d)\n%s", id, i+1, len(parts), parts[i])
	}
	return parts
}

var taskRefRe = regexp.MustCompile(`#(\d+)`)

// taskRef tìm số task ở dòng đầu của một tin nhắn do bot gửi.
func taskRef(text string) (int64, bool) {
	line, _, _ := strings.Cut(text, "\n")
	m := taskRefRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	return id, err == nil && id > 0
}

// parseID đọc số task người dùng gõ: "12" hoặc "#12".
func parseID(arg string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(arg), "#"), 10, 64)
	return id, err == nil && id > 0
}

// splitCommand tách "/lệnh@bot phần còn lại" thành tên lệnh (chữ thường, không có dấu gạch chéo) và phần còn lại.
func splitCommand(text string) (cmd, rest string) {
	end := strings.IndexAny(text, " \n\t")
	if end < 0 {
		end = len(text)
	}
	cmd, rest = text[1:end], strings.TrimSpace(text[end:])
	if at := strings.IndexByte(cmd, '@'); at >= 0 {
		cmd = cmd[:at]
	}
	return strings.ToLower(cmd), rest
}

// titleAndPrompt tách nội dung bạn gõ thành tiêu đề (dòng đầu) và đề bài (phần còn lại) của một task mới.
func titleAndPrompt(text string) (title, prompt string) {
	text = strings.TrimSpace(text)
	title, prompt, _ = strings.Cut(text, "\n")
	title, prompt = strings.TrimSpace(title), strings.TrimSpace(prompt)
	const maxTitle = 120
	if utf8.RuneCountInString(title) > maxTitle {
		// Dòng đầu quá dài để làm tiêu đề: giữ nguyên toàn bộ làm đề bài.
		return string([]rune(title)[:maxTitle-1]) + "…", text
	}
	return title, prompt
}

func head(t store.Task) string { return fmt.Sprintf("#%d %s", t.ID, t.Title) }

func statusLabel(t store.Task) string {
	switch t.Status {
	case store.StatusTodo:
		return "Cần làm"
	case store.StatusDoing:
		return "Đang làm"
	case store.StatusQueued:
		return "Trong hàng chờ"
	case store.StatusRunning:
		return "Agent đang chạy"
	case store.StatusReview:
		return "Chờ duyệt"
	case store.StatusWaiting:
		if t.WaitingFor == store.WaitPlan {
			return "Chờ duyệt plan"
		}
		return "Agent đang hỏi"
	case store.StatusDone:
		return "Xong"
	case store.StatusFailed:
		return "Lỗi"
	case store.StatusCanceled:
		return "Đã hủy"
	case store.StatusDiscarded:
		return "Đã bỏ"
	}
	return t.Status
}

func assigneeLabel(t store.Task) string {
	switch t.Assignee {
	case store.AssigneeMe:
		return "Tôi"
	case store.AssigneeAgent:
		name := t.ProviderName
		if name == "" {
			name = "Agent"
		}
		if t.Model != "" {
			name += " · " + t.Model
		}
		return name
	case store.AssigneeCrew:
		if t.CrewName != "" {
			return "Cụm " + t.CrewName
		}
		return "Cụm agent"
	}
	return "Chưa gán"
}

// statLine rút dòng tổng kết của `git diff --stat`, ví dụ "3 files changed, 20 insertions(+), 2 deletions(-)".
func statLine(stat string) string {
	stat = strings.TrimSpace(stat)
	if i := strings.LastIndexByte(stat, '\n'); i >= 0 {
		stat = stat[i+1:]
	}
	return strings.TrimSpace(stat)
}
