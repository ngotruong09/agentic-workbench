package api

import (
	"net/http"
	"slices"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// Mức effort: danh sách khai báo ở provider Claude Code, rồi chọn ở task, mẫu task, phiên chat và cụm agent. Không chọn
// thì lấy mức đứng đầu; provider chuẩn OpenAI và danh sách trống thì không có mức nào.
func TestEffortOverHTTP(t *testing.T) {
	agent := &chatRunner{reply: say("Chào bạn.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindOpenAI: fakeRunner{}, store.KindCrew: fakeRunner{}})
	projectID, claudeID, _ := e.seed()
	var claude, hub store.Provider
	put := func(efforts []string, want int) {
		t.Helper()
		body := map[string]any{"name": "Claude Code (CLI)", "models": []string{"sonnet", "haiku"}, "efforts": efforts}
		if code := e.call("PUT", "/api/providers/"+itoa(claudeID), body, &claude); code != want {
			t.Fatalf("sửa effort thành %q: HTTP %d, muốn %d", efforts, code, want)
		}
	}
	put([]string{" Medium", "high ", "medium", ""}, http.StatusOK)
	if !slices.Equal(claude.Efforts, []string{"medium", "high"}) {
		t.Fatalf("danh sách sau khi chuẩn hóa: %q", claude.Efforts)
	}
	put([]string{"rất cao"}, http.StatusBadRequest)
	// Provider chuẩn OpenAI không có effort, gửi lên cũng bị bỏ.
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"m1"}, "efforts": []string{"high"}}, &hub); code != http.StatusCreated || len(hub.Efforts) != 0 {
		t.Fatalf("provider chuẩn OpenAI: HTTP %d %q", code, hub.Efforts)
	}

	// Task.
	task := func(body map[string]any, want int) taskView {
		t.Helper()
		var out taskView
		full := map[string]any{"title": "Việc", "projectId": projectID}
		for k, v := range body {
			full[k] = v
		}
		if code := e.call("POST", "/api/tasks", full, &out); code != want {
			t.Fatalf("tạo task %v: HTTP %d, muốn %d", body, code, want)
		}
		return out
	}
	byClaude := map[string]any{"assignee": "agent", "providerId": claudeID, "model": "haiku"}
	with := func(base map[string]any, k string, v any) map[string]any {
		out := map[string]any{k: v}
		for key, val := range base {
			out[key] = val
		}
		return out
	}
	if got := task(byClaude, http.StatusCreated); got.Effort != "medium" {
		t.Fatalf("không chọn thì lấy mức đứng đầu: %q", got.Effort)
	}
	chosen := task(with(byClaude, "effort", "High"), http.StatusCreated)
	if chosen.Effort != "high" {
		t.Fatalf("mức đã chọn: %q", chosen.Effort)
	}
	task(with(byClaude, "effort", "rất cao"), http.StatusBadRequest)
	if got := task(map[string]any{"assignee": "agent", "providerId": hub.ID, "effort": "high"}, http.StatusCreated); got.Effort != "" {
		t.Fatalf("provider chuẩn OpenAI không có effort: %q", got.Effort)
	}
	if got := task(map[string]any{"assignee": "me", "effort": "high"}, http.StatusCreated); got.Effort != "" {
		t.Fatalf("task của người không có effort: %q", got.Effort)
	}
	// Sửa mức của task đã chạy xong một lần vẫn được: lần chạy sau dùng mức mới.
	e.call("POST", "/api/tasks/"+itoa(chosen.ID)+"/run", nil, nil)
	e.waitStatus(chosen.ID, store.StatusReview)
	if got := agent.last().Effort; got != "high" {
		t.Fatalf("mức gửi cho Claude Code: %q", got)
	}
	var edited struct {
		Task taskView `json:"task"`
	}
	if code := e.call("PATCH", "/api/tasks/"+itoa(chosen.ID), map[string]any{"effort": "medium"}, &edited); code != http.StatusOK || edited.Task.Effort != "medium" {
		t.Fatalf("đổi mức của task đã chạy: HTTP %d %q", code, edited.Task.Effort)
	}

	// Mẫu task: mức của mẫu đi theo task tạo từ mẫu; chọn lại sang provider khác thì bỏ.
	var tpl store.TaskTemplate
	if code := e.call("POST", "/api/task-templates", with(with(with(byClaude, "effort", "high"), "name", "Mẫu kỹ"), "title", "Việc cần làm kỹ"), &tpl); code != http.StatusCreated || tpl.Effort != "high" {
		t.Fatalf("tạo mẫu: HTTP %d %+v", code, tpl)
	}
	use := func(body map[string]any) taskView {
		t.Helper()
		var made taskView
		if code := e.call("POST", "/api/task-templates/"+itoa(tpl.ID)+"/tasks", body, &made); code != http.StatusCreated || made.ID == 0 {
			t.Fatalf("tạo task từ mẫu %v: HTTP %d %+v", body, code, made)
		}
		return made
	}
	if got := use(map[string]any{"projectId": projectID}); got.Effort != "high" {
		t.Fatalf("task từ mẫu: %q", got.Effort)
	}
	if got := use(map[string]any{"projectId": projectID, "providerId": hub.ID}); got.Effort != "" {
		t.Fatalf("task từ mẫu giao sang provider chuẩn OpenAI: %q", got.Effort)
	}

	// Phiên chat: mức phải nằm trong danh sách, đổi được giữa chừng.
	var chat store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID}, &chat); code != http.StatusCreated || chat.Effort != "medium" {
		t.Fatalf("phiên mặc định: HTTP %d %q", code, chat.Effort)
	}
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "effort": "max"}, nil); code != http.StatusBadRequest {
		t.Fatalf("mức ngoài danh sách: HTTP %d", code)
	}
	if code := e.call("PATCH", "/api/chats/"+itoa(chat.ID), map[string]any{"effort": "high"}, &chat); code != http.StatusOK || chat.Effort != "high" || chat.Model != "sonnet" {
		t.Fatalf("đổi mức giữa chừng: HTTP %d %+v", code, chat)
	}
	if code := e.call("POST", "/api/chats/"+itoa(chat.ID)+"/messages", map[string]any{"text": "chào"}, nil); code != http.StatusCreated {
		t.Fatalf("gửi tin nhắn: HTTP %d", code)
	}
	e.waitChat(chat.ID)
	if got := agent.last().Effort; got != "high" {
		t.Fatalf("mức gửi cho Claude Code trong phiên chat: %q", got)
	}
	var onHub store.Chat
	if code := e.call("POST", "/api/chats", map[string]any{"providerId": hub.ID, "effort": "high"}, &onHub); code != http.StatusCreated || onHub.Effort != "" {
		t.Fatalf("phiên chạy bằng provider chuẩn OpenAI: HTTP %d %q", code, onHub.Effort)
	}

	// Cụm agent: mức mặc định của cụm và mức riêng của từng agent.
	var crew store.Crew
	body := crewBody("Dev", claudeID)
	body["agents"].([]map[string]any)[1]["model"] = ""
	body["agents"].([]map[string]any)[1]["effort"] = "High"
	if code := e.call("POST", "/api/crews", body, &crew); code != http.StatusCreated || crew.Effort != "medium" || crew.Agents[0].Effort != "" || crew.Agents[1].Effort != "high" {
		t.Fatalf("tạo cụm: HTTP %d %+v", code, crew)
	}
	body["agents"].([]map[string]any)[1]["effort"] = "rất cao"
	if code := e.call("PUT", "/api/crews/"+itoa(crew.ID), body, nil); code != http.StatusBadRequest {
		t.Fatalf("agent có mức không hợp lệ: HTTP %d", code)
	}
	hubBody := crewBody("Dev hub", hub.ID)
	hubBody["effort"] = "high"
	hubBody["agents"].([]map[string]any)[1]["model"] = ""
	hubBody["agents"].([]map[string]any)[1]["effort"] = "high"
	var hubCrew store.Crew
	if code := e.call("POST", "/api/crews", hubBody, &hubCrew); code != http.StatusCreated || hubCrew.Effort != "" || hubCrew.Agents[1].Effort != "" {
		t.Fatalf("cụm chạy bằng provider chuẩn OpenAI: HTTP %d %+v", code, hubCrew)
	}

	// Xóa trống danh sách: không còn mức nào ở chỗ mới tạo, và phiên cũ không gửi mức nữa.
	put([]string{}, http.StatusOK)
	if got := task(with(byClaude, "effort", "high"), http.StatusCreated); got.Effort != "" {
		t.Fatalf("danh sách trống: %q", got.Effort)
	}
	e.call("POST", "/api/chats/"+itoa(chat.ID)+"/messages", map[string]any{"text": "còn đó không"}, nil)
	e.waitChat(chat.ID)
	if got := agent.last().Effort; got != "" {
		t.Fatalf("danh sách trống mà phiên cũ vẫn gửi mức: %q", got)
	}
}
