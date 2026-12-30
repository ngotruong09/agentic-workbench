package api

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// Trao đổi trong task kèm hình: hình được kiểm theo nội dung, lưu trong thư mục của task, hiện lại qua địa chỉ riêng, và
// lần chạy sau agent Claude Code nhận đường dẫn hình. Task của agent chỉ đọc được chữ thì không nhận hình.
func TestCommentImagesOverHTTP(t *testing.T) {
	agent := &chatRunner{reply: say("Đã xem.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindOpenAI: fakeRunner{}, store.KindCrew: fakeRunner{}})
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub)

	var task, textOnly store.Task
	e.call("POST", "/api/tasks", map[string]any{"title": "Sửa giao diện", "prompt": "sửa nút", "projectId": projectID, "providerId": claudeID}, &task)
	e.call("POST", "/api/tasks", map[string]any{"title": "Việc của hub", "prompt": "p", "projectId": projectID, "providerId": hub.ID}, &textOnly)
	base := "/api/tasks/" + itoa(task.ID)
	tinyJPEG := []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01")
	file := func(name string, raw []byte) map[string]string {
		return map[string]string{"name": name, "data": b64(raw)}
	}

	var d struct {
		detail
		NoImages string `json:"noImages"`
	}
	if e.call("GET", base, nil, &d); d.NoImages != "" {
		t.Fatalf("task của Claude Code phải nhận được hình: %q", d.NoImages)
	}
	if e.call("GET", "/api/tasks/"+itoa(textOnly.ID), nil, &d); !strings.Contains(d.NoImages, "chỉ đọc được chữ") {
		t.Fatalf("task của provider chuẩn OpenAI phải báo lý do không nhận hình: %q", d.NoImages)
	}

	// Những lần gửi bị từ chối: không ghi bình luận, không để lại file.
	var bad struct{ Error string }
	many := make([]map[string]string, maxChatFiles+1)
	for i := range many {
		many[i] = file("a.png", tinyPNG)
	}
	for name, c := range map[string]struct {
		path  string
		files []map[string]string
		want  string
	}{
		"file không phải hình":         {base, []map[string]string{file("ghi chú.txt", []byte("chữ"))}, "chỉ đính kèm được hình"},
		"file chữ đội lốt hình":        {base, []map[string]string{file("gia.png", []byte("<html><script>alert(1)</script>"))}, "chỉ đính kèm được hình"},
		"hình SVG":                     {base, []map[string]string{file("a.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))}, "chỉ đính kèm được hình"},
		"hình trống":                   {base, []map[string]string{file("a.png", nil)}, "trống"},
		"dữ liệu hỏng":                 {base, []map[string]string{{"name": "a.png", "data": "###"}}, "bị hỏng"},
		"quá nhiều hình":               {base, many, "tối đa"},
		"task của agent chỉ đọc chữ":   {"/api/tasks/" + itoa(textOnly.ID), []map[string]string{file("a.png", tinyPNG)}, "chỉ đọc được chữ"},
		"không chữ cũng không có hình": {base, nil, "trống"},
	} {
		bad.Error = ""
		if code := e.call("POST", c.path+"/comments", map[string]any{"body": " ", "files": c.files}, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, c.want) {
			t.Errorf("%s: HTTP %d %q", name, code, bad.Error)
		}
	}
	if e.call("GET", base, nil, &d); len(d.Comments) != 0 {
		t.Fatalf("lần gửi bị từ chối không được ghi bình luận: %+v", d.Comments)
	}
	for _, id := range []int64{task.ID, textOnly.ID} {
		if entries, _ := os.ReadDir(e.eng.TaskFilesDir(id)); len(entries) != 0 {
			t.Fatalf("lần gửi bị từ chối không được để lại file trong task #%d: %v", id, entries)
		}
	}

	// Gửi hình không kèm chữ rồi chạy: tên file được làm sạch, đuôi sửa theo nội dung thật, tên trùng được đánh số.
	code := e.call("POST", base+"/comments", map[string]any{"run": true, "files": []map[string]string{
		file("../../màn hình: lỗi?.png", tinyPNG), file("ảnh.png", tinyJPEG), file("ảnh.jpg", tinyJPEG),
	}}, &d)
	names := []string{"màn hình_ lỗi_.png", "ảnh.jpg", "ảnh (2).jpg"}
	if code != http.StatusOK || len(d.Comments) != 1 || d.Comments[0].Body != "" || !slices.Equal(d.Comments[0].Files, names) {
		t.Fatalf("gửi hình: HTTP %d %+v", code, d.Comments)
	}
	e.waitStatus(task.ID, store.StatusReview)
	dir := e.eng.TaskFilesDir(task.ID)
	req := agent.last()
	if !slices.Equal(req.AddDirs, []string{dir}) {
		t.Errorf("phiên Claude Code phải đọc được thư mục hình: %v", req.AddDirs)
	}
	for _, name := range names {
		if !strings.Contains(req.Prompt, "\n    "+filepath.Join(dir, name)) {
			t.Errorf("lời gửi agent thiếu hình %s:\n%s", name, req.Prompt)
		}
	}

	// Xem lại hình: đúng loại, không cho trình duyệt đoán loại; tên lạ và đường dẫn thoát ra ngoài đều là 404.
	get := func(name string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(e.srv.URL + base + "/files/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}
	if resp, raw := get("màn hình_ lỗi_.png"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(raw, tinyPNG) || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("hình png: HTTP %d %v", resp.StatusCode, resp.Header)
	}
	if resp, raw := get("ảnh (2).jpg"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(raw, tinyJPEG) {
		t.Errorf("hình jpg: HTTP %d %v", resp.StatusCode, resp.Header)
	}
	for _, name := range []string{"khong-co.png", "..%2F..%2F..%2Fworkbench.db", "..%5C..%5C..%5Cworkbench.db"} {
		if resp, _ := get(name); resp.StatusCode != http.StatusNotFound {
			t.Errorf("file %q: HTTP %d, muốn 404", name, resp.StatusCode)
		}
	}
	if resp, err := http.Get(e.srv.URL + "/api/tasks/999/files/a.png"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("hình của task không có: %v %v", resp, err)
	}

	// Cổng MCP: agent thấy lời đó có hình nào (chỉ tên hình).
	text, failed := e.mcp(MCPPath, "codex").tool("get_task", map[string]any{"id": task.ID}, nil)
	if failed || !strings.Contains(text, `"images":["màn hình_ lỗi_.png","ảnh.jpg","ảnh (2).jpg"]`) {
		t.Errorf("get_task phải kèm tên hình của bình luận: failed=%v %s", failed, text)
	}
}
