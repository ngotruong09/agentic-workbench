package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"workbench/internal/docx"
	"workbench/internal/engine"
	"workbench/internal/store"
)

// taskFilesNote là chữ của lời trao đổi đầu tiên mang các file bạn đính kèm lúc tạo task.
const taskFilesNote = "File đính kèm theo đề bài."

// imageExt là đuôi file ứng với loại hình nhận ra từ nội dung file.
var imageExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// taskImages kiểm các hình đính kèm của một lời trao đổi trong task. Chỉ nhận hình trình duyệt hiện được và Claude Code
// mở được; loại hình xét theo nội dung file chứ không tin đuôi file.
func taskImages(files []struct{ Name, Data string }) ([]chatUpload, error) {
	return taskUploads(files, false)
}

// taskUploads kiểm các file đính kèm của một task. docs = false: chỉ nhận hình (ô trao đổi). docs = true: nhận thêm
// PDF, file chữ .txt và file Word .docx (lúc tạo task); file Word được chuyển sẵn thành bản chữ vì Claude Code không tự
// đọc được loại này.
func taskUploads(files []struct{ Name, Data string }, docs bool) ([]chatUpload, error) {
	what, title := "hình", "Hình"
	if docs {
		what, title = "file", "File"
	}
	if len(files) > maxChatFiles {
		return nil, badRequest(fmt.Sprintf("Mỗi lần gửi đính kèm tối đa %d %s.", maxChatFiles, what))
	}
	out := make([]chatUpload, 0, len(files))
	for _, f := range files {
		up := chatUpload{name: safeFileName(f.Name)}
		raw, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, badRequest(fmt.Sprintf("%s %s gửi lên bị hỏng.", title, up.name))
		}
		switch {
		case len(raw) == 0:
			return nil, badRequest(fmt.Sprintf("File %s trống.", up.name))
		case len(raw) > maxChatFileBytes:
			return nil, badRequest(fmt.Sprintf("%s %s lớn hơn %d MB.", title, up.name, maxChatFileBytes>>20))
		}
		up.raw = raw
		ctype := http.DetectContentType(raw)
		old := filepath.Ext(up.name)
		if ext, ok := imageExt[ctype]; ok {
			// Đuôi file lệch với nội dung (ví dụ hình jpg mang tên .png) thì sửa đuôi, để trình duyệt và agent đọc đúng loại.
			if inlineImages[strings.ToLower(old)] != inlineImages[ext] {
				up.name = strings.TrimSuffix(up.name, old) + ext
			}
			out = append(out, up)
			continue
		}
		if !docs {
			return nil, badRequest(fmt.Sprintf("Ở đây chỉ đính kèm được hình (png, jpg, gif, webp), nên không gửi được %s.", up.name))
		}
		switch ext := strings.ToLower(old); {
		case ctype == "application/pdf":
			if ext != ".pdf" {
				up.name = strings.TrimSuffix(up.name, old) + ".pdf"
			}
		case ext == ".docx":
			text, err := docx.Text(raw)
			switch {
			case errors.Is(err, docx.ErrEncrypted):
				return nil, badRequest(fmt.Sprintf("File %s đã bị mã hóa nên workbench không đọc được: Word đã đặt mật khẩu hoặc gắn nhãn bảo mật có mã hóa khi lưu.", up.name))
			case err != nil:
				return nil, badRequest(fmt.Sprintf("Không đọc được file Word %s.", up.name))
			case text == "":
				return nil, badRequest(fmt.Sprintf("File Word %s không có chữ nào để agent đọc. Nếu nội dung là hình, hãy đính kèm hình.", up.name))
			}
			up.text = text
		case ext == ".txt" && utf8.Valid(raw) && !slices.Contains(raw, 0):
		case ext == ".txt":
			return nil, badRequest(fmt.Sprintf("File %s không đọc được như file chữ. Hãy lưu lại ở dạng UTF-8 rồi đính kèm lại.", up.name))
		default:
			return nil, badRequest(fmt.Sprintf("Ở đây chỉ đính kèm được hình (png, jpg, gif, webp), file PDF, file chữ .txt và file Word .docx, nên không gửi được %s.", up.name))
		}
		out = append(out, up)
	}
	return out, nil
}

// saveTaskImages lưu các hình và file vào thư mục của task và trả về tên đã lưu. File có bản chữ dựng sẵn (file Word)
// thì bản chữ được lưu cạnh đó cho agent đọc. undo xóa lại các file đó, dùng khi bước ghi bình luận phía sau thất bại.
func (s *server) saveTaskImages(taskID int64, images []chatUpload) (names []string, undo func(), err error) {
	dir, textDir := s.engine.TaskFilesDir(taskID), s.engine.TaskTextDir(taskID)
	var written []string
	undo = func() {
		for _, path := range written {
			os.Remove(path)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, undo, fmt.Errorf("tạo thư mục của task: %w", err)
	}
	taken := map[string]bool{}
	for _, up := range images {
		name := uniqueName(dir, up.name, taken)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, up.raw, 0o644); err != nil {
			undo()
			return nil, undo, fmt.Errorf("lưu file đính kèm: %w", err)
		}
		written = append(written, path)
		names = append(names, name)
		if up.text == "" {
			continue
		}
		if err := os.MkdirAll(textDir, 0o755); err != nil {
			undo()
			return nil, undo, fmt.Errorf("tạo thư mục của task: %w", err)
		}
		text := filepath.Join(textDir, name+engine.ChatTextSuffix)
		if err := os.WriteFile(text, []byte(up.text), 0o644); err != nil {
			undo()
			return nil, undo, fmt.Errorf("lưu bản chữ của file đính kèm: %w", err)
		}
		written = append(written, text)
	}
	return names, undo, nil
}

// addComment ghi một lời trao đổi của bạn vào task, có thể kèm hình; run thì cho agent chạy tiếp luôn.
func (s *server) addComment(r *http.Request) (any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxChatBodyBytes+1))
	if err != nil {
		return nil, badRequest("Không đọc được bình luận gửi lên.")
	}
	if len(raw) > maxChatBodyBytes {
		return nil, badRequest("Bình luận và hình đính kèm quá lớn.")
	}
	var req struct {
		Body  string                        `json:"body"`
		Run   bool                          `json:"run"`
		Files []struct{ Name, Data string } `json:"files"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, badRequest("body không phải JSON hợp lệ")
	}
	body := strings.TrimSpace(req.Body)
	if (body == "" && len(req.Files) == 0) || len(body) > maxPromptLen {
		return nil, badRequest("Bình luận trống hoặc quá dài.")
	}
	images, err := taskImages(req.Files)
	if err != nil {
		return nil, err
	}
	return s.taskAction(r, func(ctx context.Context, id int64) error {
		t, err := s.store.GetTask(ctx, id)
		if err != nil {
			return err
		}
		var names []string
		undo := func() {}
		if len(images) > 0 {
			reason, err := s.engine.NoImages(ctx, t)
			if err != nil {
				return err
			}
			if reason != "" {
				return badRequest(reason)
			}
			if names, undo, err = s.saveTaskImages(id, images); err != nil {
				return err
			}
		}
		if _, err := s.store.AddCommentFiles(ctx, id, store.AuthorUser, body, nil, names); err != nil {
			undo()
			return err
		}
		if req.Run {
			return s.engine.Enqueue(ctx, id, "comment")
		}
		return nil
	})
}

// taskFile trả về một hình hoặc file đính kèm của task.
func (s *server) taskFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if _, err := s.store.GetTask(r.Context(), id); err != nil {
		writeError(w, r, err)
		return
	}
	serveUpload(w, r, s.engine.TaskFilesDir(id))
}

// serveUpload trả về file tên {name} trong dir, là file người dùng đã đưa vào workbench. Ảnh hiện thẳng trong trang; mọi
// loại khác được tải về, để file do người dùng đưa vào (HTML, SVG) không chạy như một trang của workbench.
func serveUpload(w http.ResponseWriter, r *http.Request, dir string) {
	name := r.PathValue("name")
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		writeErr(w, http.StatusNotFound, "không tìm thấy")
		return
	}
	f, err := os.Open(filepath.Join(dir, name))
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
