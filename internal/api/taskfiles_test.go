package api

import (
	"archive/zip"
	"bytes"
	"context"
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

// wordFile dựng một file Word (.docx) tối thiểu có một đoạn chữ.
func wordFile(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`+text+`</w:t></w:r></w:p></w:body></w:document>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Tạo task kèm file: hình, PDF, file chữ và file Word được lưu thành lời trao đổi đầu tiên của task trước khi agent chạy;
// agent Claude Code nhận đường dẫn từng file, riêng file Word thì nhận bản chữ workbench dựng sẵn. File loại khác, file
// Word bị mã hóa và task giao cho agent chỉ đọc được chữ đều bị từ chối mà không tạo task nào.
func TestCreateTaskWithFilesOverHTTP(t *testing.T) {
	agent := &chatRunner{reply: say("Đã đọc.")}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: agent, store.KindOpenAI: fakeRunner{}, store.KindCrew: fakeRunner{}})
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub)
	file := func(name string, raw []byte) map[string]string {
		return map[string]string{"name": name, "data": b64(raw)}
	}
	pdf := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
	encrypted := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 64)...)
	mine := map[string]any{"title": "Sửa theo tài liệu", "prompt": "làm theo file", "projectId": projectID, "providerId": claudeID}
	with := func(base map[string]any, files ...map[string]string) map[string]any {
		out := map[string]any{"files": files}
		for k, v := range base {
			out[k] = v
		}
		return out
	}

	// Những lần tạo bị từ chối: không có task nào được tạo, không để lại file.
	var bad struct{ Error string }
	for name, c := range map[string]struct {
		body map[string]any
		want string
	}{
		"file Excel":                     {with(mine, file("bang.xlsx", []byte("PK\x03\x04 không phải loại nhận"))), "chỉ đính kèm được hình"},
		"file chữ đội lốt Word":          {with(mine, file("gia.docx", []byte("chỉ là chữ"))), "Không đọc được file Word"},
		"file Word bị mã hóa":            {with(mine, file("mat.docx", encrypted)), "đã bị mã hóa"},
		"file Word không có chữ":         {with(mine, file("trong.docx", wordFile(t, ""))), "không có chữ nào"},
		"file .txt không phải chữ":       {with(mine, file("la.txt", []byte{0xff, 0xfe, 'a', 0})), "UTF-8"},
		"file trống":                     {with(mine, file("a.txt", nil)), "trống"},
		"agent chỉ đọc được chữ":         {with(map[string]any{"title": "Việc của hub", "projectId": projectID, "providerId": hub.ID}, file("a.txt", []byte("chữ"))), "chỉ đọc được chữ"},
		"file hợp lệ nhưng task sai":     {with(map[string]any{"title": " ", "projectId": projectID, "providerId": claudeID}, file("a.txt", []byte("chữ"))), ""},
		"file hỏng đi cùng file hợp lệ":  {with(mine, file("a.txt", []byte("chữ")), map[string]string{"name": "b.png", "data": "###"}), "bị hỏng"},
		"hình hợp lệ đi cùng file lạ":    {with(mine, file("a.png", tinyPNG), file("chay.exe", []byte("MZ\x90\x00"))), "chỉ đính kèm được hình"},
		"file pdf đội đuôi nhưng là chữ": {with(mine, file("gia.pdf", []byte("không phải pdf"))), "chỉ đính kèm được hình"},
	} {
		bad.Error = ""
		if code := e.call("POST", "/api/tasks", c.body, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, c.want) {
			t.Errorf("%s: HTTP %d %q", name, code, bad.Error)
		}
	}
	if tasks, err := e.st.ListTasks(context.Background()); err != nil || len(tasks) != 0 {
		t.Fatalf("lần tạo bị từ chối không được để lại task: %v %+v", err, tasks)
	}
	if entries, _ := os.ReadDir(filepath.Join(filepath.Dir(e.eng.TaskDir(1)))); len(entries) != 0 {
		t.Fatalf("lần tạo bị từ chối không được để lại file: %v", entries)
	}

	// Tạo và chạy ngay: file đã nằm trong lời trao đổi đầu tiên khi agent bắt đầu.
	var task store.Task
	body := with(mine, file("màn hình.png", tinyPNG), file("yêu cầu.pdf", pdf), file("ghi chú.txt", []byte("ưu tiên nút Lưu")), file("mô tả.docx", wordFile(t, "Nút Lưu phải màu xanh")), file("bản in.bin", pdf))
	body["run"] = true
	if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
		t.Fatalf("tạo task kèm file: HTTP %d", code)
	}
	d := e.waitStatus(task.ID, store.StatusReview)
	names := []string{"màn hình.png", "yêu cầu.pdf", "ghi chú.txt", "mô tả.docx", "bản in.pdf"}
	if len(d.Comments) < 1 || d.Comments[0].Author != store.AuthorUser || d.Comments[0].Body != taskFilesNote || !slices.Equal(d.Comments[0].Files, names) {
		t.Fatalf("lời trao đổi đầu tiên phải mang các file đính kèm: %+v", d.Comments)
	}
	dir, textDir := e.eng.TaskFilesDir(task.ID), e.eng.TaskTextDir(task.ID)
	req := agent.last()
	if !slices.Equal(req.AddDirs, []string{dir, textDir}) {
		t.Errorf("phiên Claude Code phải đọc được thư mục file và thư mục bản chữ: %v", req.AddDirs)
	}
	wordText := filepath.Join(textDir, "mô tả.docx.txt")
	for _, want := range []string{
		"- " + taskFilesNote + "\nFile đính kèm của lời này (hãy đọc bằng tool Read trước khi làm):",
		"\n    " + filepath.Join(dir, "màn hình.png"),
		"\n    " + filepath.Join(dir, "yêu cầu.pdf"),
		"\n    " + filepath.Join(dir, "ghi chú.txt"),
		"\n    " + wordText + " (bản chữ workbench đã chuyển sẵn từ file mô tả.docx)",
		"\n    " + filepath.Join(dir, "bản in.pdf"),
	} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("lời gửi agent thiếu %q:\n%s", want, req.Prompt)
		}
	}
	if strings.Contains(req.Prompt, filepath.Join(dir, "mô tả.docx")) {
		t.Errorf("agent không tự đọc được file Word nên không được chỉ vào file gốc:\n%s", req.Prompt)
	}
	if raw, err := os.ReadFile(wordText); err != nil || string(raw) != "Nút Lưu phải màu xanh" {
		t.Errorf("bản chữ của file Word: %q (%v)", raw, err)
	}

	// Xem lại: hình hiện thẳng, file khác được tải về chứ không mở như một trang của workbench.
	resp, err := http.Get(e.srv.URL + "/api/tasks/" + itoa(task.ID) + "/files/yêu cầu.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || !bytes.Equal(got, pdf) || resp.Header.Get("Content-Disposition") != "attachment" {
		t.Errorf("tải file pdf: HTTP %d %v", resp.StatusCode, resp.Header)
	}

	// Task bạn tự làm cũng kèm được file (để bạn xem), và không có file thì không sinh lời trao đổi nào.
	var own, plain store.Task
	if code := e.call("POST", "/api/tasks", with(map[string]any{"title": "Tự làm", "assignee": "me"}, file("ghi chú.txt", []byte("nhớ hỏi lại"))), &own); code != http.StatusCreated {
		t.Fatalf("task tự làm kèm file: HTTP %d", code)
	}
	if e.call("GET", "/api/tasks/"+itoa(own.ID), nil, &d); len(d.Comments) != 1 || !slices.Equal(d.Comments[0].Files, []string{"ghi chú.txt"}) {
		t.Errorf("task tự làm: %+v", d.Comments)
	}
	e.call("POST", "/api/tasks", map[string]any{"title": "Không file"}, &plain)
	if e.call("GET", "/api/tasks/"+itoa(plain.ID), nil, &d); len(d.Comments) != 0 {
		t.Errorf("task không file không được có lời trao đổi nào: %+v", d.Comments)
	}

	// Xóa task thì file đính kèm và bản chữ cũng mất.
	if code := e.call("DELETE", "/api/tasks/"+itoa(own.ID), nil, nil); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("xóa task: HTTP %d", code)
	}
	if _, err := os.Stat(e.eng.TaskDir(own.ID)); !os.IsNotExist(err) {
		t.Errorf("thư mục của task đã xóa phải mất: %v", err)
	}
}
