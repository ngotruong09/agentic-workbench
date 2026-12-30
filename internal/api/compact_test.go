package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// longSessionRunner đóng vai agent có phiên dài: lần chạy thường báo phiên đầy 150.000 / 200.000 token, lượt tóm gọn
// đưa phiên về 20.000 token và báo lời tóm gọn kèm bản tóm tắt.
type longSessionRunner struct{}

func (longSessionRunner) Run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	if req.Compact {
		sink.Event(runner.EventCompact, "Đã tóm gọn phần cũ của phiên (khoảng 150.000 → 20.000 token).\n\n- bản tóm tắt")
		u := runner.Usage{Input: 30, Output: 5, Turns: 1, Context: 20_000, ContextLimit: 200_000}
		sink.Usage(u)
		return runner.Result{SessionID: "s1-gọn", Usage: u}, nil
	}
	u := runner.Usage{Input: 10, Output: 5, Turns: 1, Context: 150_000, ContextLimit: 200_000}
	sink.Usage(u)
	return runner.Result{Text: "Xong.", SessionID: "s1", Usage: u}, nil
}

// Tóm gọn phiên qua /compact: chưa có phiên thì bị từ chối; có rồi thì task tạm chạy rồi về lại chờ duyệt, mức đầy ngữ
// cảnh giảm, và cuộc trao đổi có lời báo của workbench gắn với một lần chạy có lý do "compact".
func TestCompactTaskOverHTTP(t *testing.T) {
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: longSessionRunner{}})
	projectID, providerID, _ := e.seed()
	var task taskView
	body := map[string]any{"title": "Việc", "prompt": "Làm", "projectId": projectID, "assignee": "agent", "providerId": providerID, "model": "haiku"}
	if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
		t.Fatalf("tạo task: HTTP %d", code)
	}
	path := "/api/tasks/" + itoa(task.ID)
	if code := e.call("POST", path+"/compact", map[string]any{}, nil); code != http.StatusConflict {
		t.Fatalf("task chưa có phiên mà tóm gọn: muốn HTTP 409, được %d", code)
	}
	e.call("POST", path+"/run", map[string]any{}, nil)
	ran := e.waitStatus(task.ID, store.StatusReview)
	if !ran.Task.HasSession || ran.Task.ContextTokens != 150_000 || ran.Task.ContextLimit != 200_000 {
		t.Fatalf("sau lần chạy, task phải báo mức đầy ngữ cảnh: %+v", ran.Task.Task)
	}

	if code := e.call("POST", path+"/compact", map[string]any{}, nil); code != http.StatusOK {
		t.Fatalf("tóm gọn phiên: HTTP %d", code)
	}
	var done detail
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if code := e.call("GET", path, nil, &done); code != http.StatusOK {
			t.Fatalf("đọc task: HTTP %d", code)
		}
		if len(done.Runs) == 2 && done.Runs[1].Status == store.RunSucceeded && done.Task.Status == store.StatusReview {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lượt tóm gọn không kết thúc: task %s, các lần chạy %+v", done.Task.Status, done.Runs)
		}
	}
	if done.Runs[1].Cause != store.RunCauseCompact || done.Task.ContextTokens != 20_000 {
		t.Fatalf("sau khi tóm gọn: lần chạy %+v, ngữ cảnh %d", done.Runs[1], done.Task.ContextTokens)
	}
	last := done.Comments[len(done.Comments)-1]
	if last.Author != store.AuthorSystem || last.RunID == nil || *last.RunID != done.Runs[1].ID {
		t.Fatalf("lời báo tóm gọn phải là lời của workbench gắn với lượt tóm gọn: %+v", last)
	}
}
