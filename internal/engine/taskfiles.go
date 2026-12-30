package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"workbench/internal/store"
)

// TaskDir là thư mục riêng của task, nằm cạnh database. Hiện chỉ chứa hình bạn đính kèm khi trao đổi.
func (e *Engine) TaskDir(taskID int64) string {
	return filepath.Join(e.dataDir, "tasks", strconv.FormatInt(taskID, 10))
}

// TaskFilesDir là nơi lưu hình bạn đính kèm theo các lời trao đổi của task.
func (e *Engine) TaskFilesDir(taskID int64) string { return filepath.Join(e.TaskDir(taskID), "files") }

// NoImages trả về lý do task không nhận được hình đính kèm, rỗng nếu nhận được. Chỉ Claude Code mở được file hình;
// agent chạy bằng provider chuẩn OpenAI (kể cả trong cụm) chỉ đọc được chữ. Task bạn tự làm hoặc chưa giao cho ai thì
// hình để bạn xem.
func (e *Engine) NoImages(ctx context.Context, t store.Task) (string, error) {
	if !store.Automated(t.Assignee) {
		return "", nil
	}
	providerID := t.ProviderID
	if t.Assignee == store.AssigneeCrew {
		if t.CrewID == nil {
			return "", nil
		}
		crew, err := e.st.GetCrew(ctx, *t.CrewID)
		if err != nil {
			return "", err
		}
		providerID = &crew.ProviderID
	}
	if providerID == nil {
		return "", nil
	}
	provider, err := e.st.GetProvider(ctx, *providerID)
	if err != nil {
		return "", err
	}
	if provider.Kind != store.KindClaudeCLI {
		return "Agent nhận task này chỉ đọc được chữ, không xem được hình. Hãy mô tả bằng chữ, hoặc giao task cho Claude Code.", nil
	}
	return "", nil
}

// commentText là một lời của người giao việc để gửi agent, kèm phần nói về hình đính kèm. Claude Code tự mở hình theo
// đường dẫn; hình của lời agent đã thấy ở lần chạy trước thì chỉ nhắc lại đường dẫn, không bắt mở lại.
func commentText(c store.Comment, o promptOpts, unread bool) string {
	if len(c.Files) == 0 {
		return c.Body
	}
	var sb strings.Builder
	if strings.TrimSpace(c.Body) == "" {
		sb.WriteString("(Lời này không có chữ, chỉ có hình.)")
	} else {
		sb.WriteString(c.Body)
	}
	switch {
	case !o.seesImages:
		fmt.Fprintf(&sb, "\n[Người giao việc đính kèm %d hình (%s) mà bạn không mở được. Cần biết trong hình có gì thì hỏi lại người giao việc.]",
			len(c.Files), strings.Join(c.Files, ", "))
		return sb.String()
	case unread:
		sb.WriteString("\nHình đính kèm của lời này (hãy mở bằng tool Read trước khi làm):")
	default:
		sb.WriteString("\nHình đính kèm của lời này (đã gửi từ trước; chỉ mở bằng tool Read khi cần xem lại):")
	}
	for _, name := range c.Files {
		sb.WriteString("\n    " + filepath.Join(o.imageDir, name))
	}
	return sb.String()
}
