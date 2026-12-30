package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// forgetfulRunner đóng vai agent có phiên bị dọn: khi lost bật, nối lại phiên cũ hỏng ngay như Claude Code báo. Lời nhờ
// tóm tắt thì trả về một bản tóm tắt; còn lại chạy bình thường.
type forgetfulRunner struct{ lost *atomic.Bool }

func (r forgetfulRunner) Run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	if req.SessionID != "" && r.lost.Load() {
		return runner.Result{}, errors.New("No conversation found with session ID")
	}
	u := runner.Usage{Input: 10, Output: 5, Turns: 1}
	sink.Usage(u)
	if strings.HasPrefix(req.Prompt, "Dưới đây là cuộc trao đổi đã lưu") {
		return runner.Result{Text: "- bản tóm tắt", SessionID: "s-tóm-tắt", Usage: u}, nil
	}
	return runner.Result{Text: "Xong.", SessionID: "s1", Usage: u}, nil
}

// Phiên cũ của agent không còn: task báo lỗi kèm lostSession "ask"; trả lời qua /run-fresh thì task chạy tiếp, và chọn
// tóm tắt thì bản tóm tắt nằm trong cuộc trao đổi với tác giả "system".
func TestLostSessionChoiceOverHTTP(t *testing.T) {
	lost := &atomic.Bool{}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: forgetfulRunner{lost}})
	projectID, providerID, _ := e.seed()
	var task taskView
	body := map[string]any{"title": "Việc", "prompt": "Làm", "projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku"}
	if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	path := "/api/tasks/" + itoa(task.ID)
	e.call("POST", path+"/run", map[string]any{}, nil)
	if d := e.waitStatus(task.ID, store.StatusReview); d.Task.LostSession != "" {
		t.Fatalf("task chạy bình thường thì lostSession rỗng, được %q", d.Task.LostSession)
	}
	// Chưa mất phiên thì không có gì để chọn.
	if code := e.call("POST", path+"/run-fresh", map[string]any{"recap": true}, nil); code != http.StatusConflict {
		t.Fatalf("chưa mất phiên mà gọi run-fresh: muốn HTTP 409, được %d", code)
	}

	lost.Store(true)
	e.call("POST", path+"/comments", map[string]any{"body": "sửa thêm phần A", "run": true}, nil)
	failed := e.waitStatus(task.ID, store.StatusFailed)
	if failed.Task.LostSession != store.LostAsk || !strings.Contains(failed.Task.Error, "Không nối lại được phiên làm việc cũ") {
		t.Fatalf("sau khi mất phiên: lostSession=%q, lỗi=%q", failed.Task.LostSession, failed.Task.Error)
	}

	var queued detail
	if code := e.call("POST", path+"/run-fresh", map[string]any{"recap": true}, &queued); code != http.StatusOK || queued.Task.ID != task.ID {
		t.Fatalf("chọn tóm tắt rồi chạy tiếp: HTTP %d, %+v", code, queued.Task.Task)
	}
	done := e.waitStatus(task.ID, store.StatusReview)
	var recap *store.Comment
	for i, c := range done.Comments {
		if c.Author == store.AuthorSystem {
			recap = &done.Comments[i]
		}
	}
	if recap == nil || recap.Body != "- bản tóm tắt" || done.Task.LostSession != "" {
		t.Fatalf("sau khi chạy tiếp: lostSession=%q, bản tóm tắt %+v", done.Task.LostSession, recap)
	}

	// Mất phiên lần nữa, lần này chọn không tóm tắt: không có thêm bản tóm tắt nào.
	e.call("POST", path+"/comments", map[string]any{"body": "sửa thêm phần B", "run": true}, nil)
	if d := e.waitStatus(task.ID, store.StatusFailed); d.Task.LostSession != store.LostAsk {
		t.Fatalf("mất phiên lần hai: lostSession=%q", d.Task.LostSession)
	}
	if code := e.call("POST", path+"/run-fresh", map[string]any{"recap": false}, nil); code != http.StatusOK {
		t.Fatalf("chọn chạy tiếp không tóm tắt: HTTP %d", code)
	}
	again := e.waitStatus(task.ID, store.StatusReview)
	n := 0
	for _, c := range again.Comments {
		if c.Author == store.AuthorSystem {
			n++
		}
	}
	if n != 1 || again.Task.LostSession != "" {
		t.Fatalf("không tóm tắt thì không ghi thêm bản tóm tắt: có %d bản, lostSession=%q", n, again.Task.LostSession)
	}
}
