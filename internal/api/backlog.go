package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"workbench/internal/store"
)

// maxBacklogRunes là độ dài tối đa của một mục backlog.
const maxBacklogRunes = 20000

type backlogReq struct {
	Content   *string `json:"content"`
	ProjectID *int64  `json:"projectId"` // 0 hoặc null khi sửa = bỏ project; không gửi = giữ nguyên
	Done      *bool   `json:"done"`
	// dùng để phân biệt "không gửi projectId" với "gửi null".
	raw map[string]json.RawMessage
}

func (q *backlogReq) UnmarshalJSON(data []byte) error {
	type plain backlogReq
	if err := json.Unmarshal(data, (*plain)(q)); err != nil {
		return err
	}
	return json.Unmarshal(data, &q.raw)
}

// cleanBacklog kiểm tra nội dung và project của một mục backlog; projectID bằng 0 là không gắn project.
func (s *server) cleanBacklog(ctx context.Context, content string, projectID int64) (string, error) {
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	switch {
	case content == "":
		return "", badRequest("Mục backlog đang trống.")
	case utf8.RuneCountInString(content) > maxBacklogRunes:
		return "", badRequest("Mục backlog dài quá " + strconv.Itoa(maxBacklogRunes) + " ký tự.")
	case projectID < 0:
		return "", badRequest("Project không tồn tại.")
	}
	if projectID != 0 {
		if _, err := s.store.GetProject(ctx, projectID); errors.Is(err, store.ErrNotFound) {
			return "", badRequest("Project không tồn tại.")
		} else if err != nil {
			return "", err
		}
	}
	return content, nil
}

// backlogLabel là vài chữ đầu của một mục backlog, để ghi vào nhật ký.
func backlogLabel(content string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	if r := []rune(strings.TrimSpace(line)); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return strings.TrimSpace(line)
}

func (s *server) listBacklog(r *http.Request) (any, error) {
	items, err := s.store.ListBacklog(r.Context(), r.URL.Query().Get("done") == "1")
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []store.BacklogItem{}
	}
	return map[string]any{"items": items}, nil
}

func (s *server) createBacklog(r *http.Request) (any, error) {
	var req backlogReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var content string
	if req.Content != nil {
		content = *req.Content
	}
	var projectID int64
	if req.ProjectID != nil {
		projectID = *req.ProjectID
	}
	content, err := s.cleanBacklog(ctx, content, projectID)
	if err != nil {
		return nil, err
	}
	item, err := s.store.CreateBacklogItem(ctx, content, projectID)
	if err != nil {
		return nil, err
	}
	s.note(ctx, "backlog.created", nil, fmt.Sprintf("Ghi vào backlog: %q.", backlogLabel(item.Content)))
	return created{item}, nil
}

func (s *server) updateBacklog(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req backlogReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	item, err := s.store.GetBacklogItem(ctx, id)
	if err != nil {
		return nil, err
	}
	content, done := item.Content, item.Done
	var projectID int64
	if item.ProjectID != nil {
		projectID = *item.ProjectID
	}
	if req.Content != nil {
		content = *req.Content
	}
	if _, sent := req.raw["projectId"]; sent {
		projectID = 0
		if req.ProjectID != nil {
			projectID = *req.ProjectID
		}
	}
	if req.Done != nil {
		done = *req.Done
	}
	if content, err = s.cleanBacklog(ctx, content, projectID); err != nil {
		return nil, err
	}
	updated, err := s.store.UpdateBacklogItem(ctx, id, content, projectID, done)
	if err != nil {
		return nil, err
	}
	switch {
	case updated.Done && !item.Done:
		s.note(ctx, "backlog.done", nil, fmt.Sprintf("Đánh dấu mục backlog đã xong: %q.", backlogLabel(updated.Content)))
	case !updated.Done && item.Done:
		s.note(ctx, "backlog.reopened", nil, fmt.Sprintf("Mở lại mục backlog: %q.", backlogLabel(updated.Content)))
	}
	return updated, nil
}

func (s *server) deleteBacklog(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	item, err := s.store.GetBacklogItem(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteBacklogItem(ctx, id); err != nil {
		return nil, err
	}
	s.note(ctx, "backlog.deleted", nil, fmt.Sprintf("Xóa mục backlog: %q.", backlogLabel(item.Content)))
	return map[string]any{"ok": true}, nil
}

// backlogIDs dọn danh sách mục backlog mà một task sắp tạo được ghi là sinh ra từ đó: bỏ số trùng, và báo lỗi nếu có
// số không phải mục nào.
func (s *server) backlogIDs(ctx context.Context, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	missing, err := s.store.MissingBacklog(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		refs := make([]string, len(missing))
		for i, id := range missing {
			refs[i] = strconv.FormatInt(id, 10)
		}
		return nil, badRequest("Backlog không có mục số " + strings.Join(refs, ", ") + ".")
	}
	return ids, nil
}
