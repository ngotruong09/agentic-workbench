package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"workbench/internal/store"
)

// TaskDir là thư mục riêng của task, nằm cạnh database. Hiện chỉ chứa file bạn đính kèm lúc tạo task và khi trao đổi.
func (e *Engine) TaskDir(taskID int64) string {
	return filepath.Join(e.dataDir, "tasks", strconv.FormatInt(taskID, 10))
}

// TaskFilesDir là nơi lưu hình và file bạn đính kèm theo các lời trao đổi của task.
func (e *Engine) TaskFilesDir(taskID int64) string { return filepath.Join(e.TaskDir(taskID), "files") }

// TaskTextDir là nơi lưu bản chữ workbench dựng sẵn cho file đính kèm mà agent không tự đọc được (file Word). Bản chữ
// của file tên X là X + ChatTextSuffix.
func (e *Engine) TaskTextDir(taskID int64) string { return filepath.Join(e.TaskDir(taskID), "text") }

// imageNames là đuôi của các loại hình đính kèm được.
var imageNames = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}

// onlyImages báo mọi file trong danh sách đều là hình.
func onlyImages(files []string) bool {
	for _, name := range files {
		if !slices.Contains(imageNames, strings.ToLower(filepath.Ext(name))) {
			return false
		}
	}
	return true
}

// NoImages trả về lý do task không nhận được hình và file đính kèm, rỗng nếu nhận được. Chỉ Claude Code mở được file
// theo đường dẫn; agent chạy bằng provider chuẩn OpenAI (kể cả trong cụm) chỉ đọc được chữ trong lời giao việc. Task bạn
// tự làm hoặc chưa giao cho ai thì file để bạn xem.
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
		return "Agent nhận task này chỉ đọc được chữ, không mở được hình và file đính kèm. Hãy đưa nội dung vào phần chữ, hoặc giao task cho Claude Code.", nil
	}
	return "", nil
}

// commentText là một lời của người giao việc để gửi agent, kèm phần nói về hình và file đính kèm. Claude Code tự mở
// file theo đường dẫn (hình, PDF, file chữ); file Word thì đọc bản chữ workbench đã dựng sẵn. File của lời agent đã thấy
// ở lần chạy trước thì chỉ nhắc lại đường dẫn, không bắt mở lại.
func commentText(c store.Comment, o promptOpts, unread bool) string {
	if len(c.Files) == 0 {
		return c.Body
	}
	// Lời chỉ có hình giữ cách nói "hình"; có file loại khác thì gọi chung là "file".
	what, title, open := "hình", "Hình", "mở"
	if !onlyImages(c.Files) {
		what, title, open = "file", "File", "đọc"
	}
	var sb strings.Builder
	if strings.TrimSpace(c.Body) == "" {
		fmt.Fprintf(&sb, "(Lời này không có chữ, chỉ có %s.)", what)
	} else {
		sb.WriteString(c.Body)
	}
	switch {
	case !o.seesImages:
		fmt.Fprintf(&sb, "\n[Người giao việc đính kèm %d %s (%s) mà bạn không mở được. Cần biết trong %s có gì thì hỏi lại người giao việc.]",
			len(c.Files), what, strings.Join(c.Files, ", "), what)
		return sb.String()
	case unread:
		fmt.Fprintf(&sb, "\n%s đính kèm của lời này (hãy %s bằng tool Read trước khi làm):", title, open)
	default:
		fmt.Fprintf(&sb, "\n%s đính kèm của lời này (đã gửi từ trước; chỉ %s bằng tool Read khi cần xem lại):", title, open)
	}
	for _, name := range c.Files {
		if text := filepath.Join(o.textDir, name+ChatTextSuffix); o.textDir != "" && exists(text) {
			fmt.Fprintf(&sb, "\n    %s (bản chữ workbench đã chuyển sẵn từ file %s)", text, name)
			continue
		}
		sb.WriteString("\n    " + filepath.Join(o.imageDir, name))
	}
	return sb.String()
}
