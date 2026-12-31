package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// Lời trao đổi có hình: lần chạy đầu agent được dặn mở hình và được đọc thư mục hình; lần chạy nối phiên chỉ nhận hình
// của lời mới; phải mở phiên mới thì hình cũ chỉ được nhắc đường dẫn, không bắt mở lại.
func TestCommentImagesReachClaudeCode(t *testing.T) {
	f := setup(t)
	task := f.task("Sửa giao diện")
	dir := f.e.TaskFilesDir(task.ID)
	first, second := filepath.Join(dir, "lỗi.png"), filepath.Join(dir, "sau khi sửa.jpg")

	// Chưa có hình nào: phiên không được mở thêm thư mục, lời gửi không nhắc gì tới hình.
	f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "làm gọn thôi", nil)
	f.runToReview(task.ID)
	if req := f.fake.request(0); len(req.AddDirs) != 0 || strings.Contains(req.Prompt, "Hình đính kèm") {
		t.Fatalf("task không hình: addDirs %v\n%s", req.AddDirs, req.Prompt)
	}

	// Lời có hình, task nối phiên cũ: chỉ lời mới và hình của nó được gửi.
	f.st.AddCommentFiles(f.ctx, task.ID, store.AuthorUser, "nút bị lệch như hình", nil, []string{"lỗi.png"})
	f.runToReview(task.ID)
	req := f.fake.request(1)
	if !slices.Equal(req.AddDirs, []string{dir}) || req.SessionID == "" {
		t.Fatalf("lần chạy nối phiên: addDirs %v, phiên %q", req.AddDirs, req.SessionID)
	}
	if want := "nút bị lệch như hình\nHình đính kèm của lời này (hãy mở bằng tool Read trước khi làm):\n    " + first; req.Prompt != want {
		t.Fatalf("lời gửi khi nối phiên:\n%s\nmuốn:\n%s", req.Prompt, want)
	}

	// Lời chỉ có hình, và phiên cũ đã mất: lời gửi dựng lại từ đầu. Hình đã gửi ở lần trước chỉ nhắc đường dẫn.
	f.st.AddCommentFiles(f.ctx, task.ID, store.AuthorUser, "", nil, []string{"sau khi sửa.jpg"})
	if err := f.st.SetTaskSession(f.ctx, task.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	f.runToReview(task.ID)
	req = f.fake.request(2)
	for _, want := range []string{
		"- làm gọn thôi\n",
		"- nút bị lệch như hình\nHình đính kèm của lời này (đã gửi từ trước; chỉ mở bằng tool Read khi cần xem lại):\n    " + first + "\n",
		"- (Lời này không có chữ, chỉ có hình.)\nHình đính kèm của lời này (hãy mở bằng tool Read trước khi làm):\n    " + second,
	} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("lời gửi phiên mới thiếu %q:\n%s", want, req.Prompt)
		}
	}
	if !slices.Equal(req.AddDirs, []string{dir}) {
		t.Errorf("phiên mới phải đọc được thư mục hình: %v", req.AddDirs)
	}
}

// Agent chạy bằng provider chuẩn OpenAI chỉ đọc được chữ: task của nó không nhận hình, và hình đã gửi từ lúc task còn
// giao cho Claude Code thì agent được báo là không mở được.
func TestImagesNeedClaudeCode(t *testing.T) {
	f, _, crew := crewFixture(t)
	other := &fakeRunner{fn: writes("out.txt", "kết quả\n", 100)}
	f.e.runners[store.KindOpenAI] = other
	providers, _ := f.st.ListProviders(f.ctx)
	hub := providers[len(providers)-1]
	if hub.Kind != store.KindOpenAI {
		t.Fatalf("provider cuối phải là hub: %+v", hub)
	}

	mine := f.own("Tự làm", store.AssigneeMe)
	claude := f.task("Claude Code làm")
	openai, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: "Hub làm", Prompt: "đề bài", Assignee: store.AssigneeAgent, ProjectID: f.project.ID, ProviderID: hub.ID, Model: "m1"}})
	if err != nil {
		t.Fatal(err)
	}
	byCrew := f.crewTask("Cụm làm", crew.ID)
	for name, c := range map[string]struct {
		task    store.Task
		blocked bool
	}{"task tự làm": {mine, false}, "task của Claude Code": {claude, false}, "task của provider chuẩn OpenAI": {openai, true}, "task của cụm chạy bằng provider chuẩn OpenAI": {byCrew, true}} {
		reason, err := f.e.NoImages(f.ctx, c.task)
		if err != nil || (reason != "") != c.blocked {
			t.Errorf("%s: lý do %q (%v), muốn chặn = %v", name, reason, err, c.blocked)
		}
	}

	f.st.AddCommentFiles(f.ctx, openai.ID, store.AuthorUser, "xem hình", nil, []string{"a.png"})
	f.runToReview(openai.ID)
	req := other.request(0)
	if len(req.AddDirs) != 0 || !strings.Contains(req.Prompt, "- xem hình\n[Người giao việc đính kèm 1 hình (a.png) mà bạn không mở được.") || strings.Contains(req.Prompt, f.e.TaskFilesDir(openai.ID)) {
		t.Errorf("task của provider chuẩn OpenAI: addDirs %v\n%s", req.AddDirs, req.Prompt)
	}
}

// Xóa task thì hình đính kèm của nó cũng bị xóa khỏi máy.
func TestDeleteTaskRemovesItsImages(t *testing.T) {
	f := setup(t)
	task := f.task("Chưa chạy")
	dir := f.e.TaskFilesDir(task.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("hình"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Delete(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if testutil.Exists(f.e.TaskDir(task.ID)) {
		t.Fatal("thư mục của task phải bị xóa cùng task")
	}
}

// Cụm chạy bằng Claude Code: đề bài gửi cụm có đường dẫn hình, và mỗi bước (một phiên Claude Code riêng) đọc được thư
// mục hình của task.
func TestCrewStepsCanOpenCommentImages(t *testing.T) {
	f, crewRunner, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		turn, err := f.e.CrewClaude(ctx, req.A2A.Token, "coder", "Bước 1: sửa theo hình", 0)
		return turn.Text, err
	})
	task := f.crewTask("Sửa giao diện", crew.ID)
	if reason, err := f.e.NoImages(f.ctx, task); err != nil || reason != "" {
		t.Fatalf("cụm chạy bằng Claude Code phải nhận được hình: %q (%v)", reason, err)
	}
	f.st.AddCommentFiles(f.ctx, task.ID, store.AuthorUser, "như hình", nil, []string{"lỗi.png"})
	f.runToReview(task.ID)

	dir := f.e.TaskFilesDir(task.ID)
	if top := crewRunner.request(0); !strings.Contains(top.Prompt, "hãy mở bằng tool Read trước khi làm):\n    "+filepath.Join(dir, "lỗi.png")) {
		t.Errorf("đề bài gửi cụm thiếu đường dẫn hình:\n%s", top.Prompt)
	}
	if step := f.fake.request(0); !slices.Equal(step.AddDirs, []string{dir}) {
		t.Errorf("bước của cụm phải đọc được thư mục hình: %v", step.AddDirs)
	}
}

// Lời có file không phải hình (PDF, file chữ, file Word): agent được dặn đọc "file" thay vì "hình", file Word được chỉ
// sang bản chữ workbench dựng sẵn, và agent chỉ đọc được chữ thì được báo là không mở được các file đó.
func TestCommentTextNamesAttachedFiles(t *testing.T) {
	dir, textDir := filepath.Join(t.TempDir(), "files"), filepath.Join(t.TempDir(), "text")
	if err := os.MkdirAll(textDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wordText := filepath.Join(textDir, "mô tả.docx"+ChatTextSuffix)
	if err := os.WriteFile(wordText, []byte("chữ"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := store.Comment{Body: "làm theo tài liệu", Files: []string{"màn hình.PNG", "yêu cầu.pdf", "mô tả.docx"}}
	claude := promptOpts{imageDir: dir, textDir: textDir, seesImages: true}
	list := "\n    " + filepath.Join(dir, "màn hình.PNG") + "\n    " + filepath.Join(dir, "yêu cầu.pdf") +
		"\n    " + wordText + " (bản chữ workbench đã chuyển sẵn từ file mô tả.docx)"

	if got, want := commentText(c, claude, true), "làm theo tài liệu\nFile đính kèm của lời này (hãy đọc bằng tool Read trước khi làm):"+list; got != want {
		t.Errorf("lời mới:\n%s\nmuốn:\n%s", got, want)
	}
	if got, want := commentText(c, claude, false), "làm theo tài liệu\nFile đính kèm của lời này (đã gửi từ trước; chỉ đọc bằng tool Read khi cần xem lại):"+list; got != want {
		t.Errorf("lời đã gửi từ trước:\n%s\nmuốn:\n%s", got, want)
	}
	c.Body = ""
	if got := commentText(c, claude, true); !strings.HasPrefix(got, "(Lời này không có chữ, chỉ có file.)\nFile đính kèm") {
		t.Errorf("lời chỉ có file:\n%s", got)
	}
	if got, want := commentText(c, promptOpts{imageDir: dir, textDir: textDir}, true),
		"(Lời này không có chữ, chỉ có file.)\n[Người giao việc đính kèm 3 file (màn hình.PNG, yêu cầu.pdf, mô tả.docx) mà bạn không mở được. Cần biết trong file có gì thì hỏi lại người giao việc.]"; got != want {
		t.Errorf("agent chỉ đọc được chữ:\n%s\nmuốn:\n%s", got, want)
	}
	// Lời chỉ có hình vẫn nói "hình" như trước.
	if got := commentText(store.Comment{Body: "xem", Files: []string{"a.PNG", "b.jpeg"}}, claude, true); !strings.Contains(got, "\nHình đính kèm của lời này (hãy mở bằng tool Read trước khi làm):") {
		t.Errorf("lời chỉ có hình:\n%s", got)
	}
}
