package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

const recapAsked = "Dưới đây là cuộc trao đổi đã lưu"

// lostSession là hành vi agent khi phiên cũ đã bị dọn: nối lại phiên nào cũng hỏng ngay như Claude Code báo; lời nhờ tóm
// tắt thì trả về summary (hoặc lỗi summaryErr); còn lại là một phiên mới chạy bình thường.
func lostSession(summary string, summaryErr error) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if req.SessionID != "" {
			return runner.Result{}, errors.New("No conversation found with session ID")
		}
		u := runner.Usage{Input: 10, Turns: 1}
		sink.Usage(u)
		if strings.HasPrefix(req.Prompt, recapAsked) {
			if summaryErr != nil {
				return runner.Result{Usage: u}, summaryErr
			}
			return runner.Result{Text: summary, SessionID: "phiên-tóm-tắt", Usage: u}, nil
		}
		return runner.Result{Text: "làm tiếp xong", SessionID: "phiên-mới", Usage: u}, nil
	}
}

// say ghi một lời của người giao việc vào task.
func (f *fixture) say(id int64, body string) {
	f.t.Helper()
	if _, err := f.st.AddComment(f.ctx, id, store.AuthorUser, body, nil); err != nil {
		f.t.Fatal(err)
	}
}

// systemNotes trả về các lời do workbench ghi vào cuộc trao đổi của task.
func (f *fixture) systemNotes(id int64) []store.Comment {
	f.t.Helper()
	all, err := f.st.ListComments(f.ctx, id, 0, "")
	if err != nil {
		f.t.Fatal(err)
	}
	var out []store.Comment
	for _, c := range all {
		if c.Author == store.AuthorSystem {
			out = append(out, c)
		}
	}
	return out
}

// talkedThenLost dựng một task đã trao đổi hai lượt với agent (agent trả lời hai lần, bạn ghi chú một lần), rồi bạn ghi
// chú thêm "đổi tên file" và chạy tiếp đúng lúc phiên cũ đã mất: lần chạy đó hỏng. Trả về task sau lần chạy hỏng.
func (f *fixture) talkedThenLost(summary string, summaryErr error) store.Task {
	f.t.Helper()
	task := f.task("Việc")
	f.runToReview(task.ID)
	f.say(task.ID, "sửa thêm phần A")
	f.runToReview(task.ID)
	f.say(task.ID, "đổi tên file")
	f.fake.fn = lostSession(summary, summaryErr)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	return f.waitFor(task.ID, store.StatusFailed)
}

// Nối lại phiên cũ hỏng sau khi agent đã từng trả lời: task báo lỗi và chờ bạn chọn, workbench không tự chạy lại và
// không tự tóm tắt.
func TestLostSessionAsksInsteadOfRunningAgain(t *testing.T) {
	f := setup(t)
	failed := f.talkedThenLost("", nil)
	if failed.LostSession != store.LostAsk || !strings.Contains(failed.Error, "Không nối lại được phiên làm việc cũ của agent") {
		t.Fatalf("task sau khi mất phiên: lostSession=%q, lỗi=%q", failed.LostSession, failed.Error)
	}
	if f.session(failed.ID) != "" {
		t.Fatalf("phiên đã mất phải được bỏ, còn %q", f.session(failed.ID))
	}
	f.e.Tick(f.ctx)
	if n := f.fake.count(); n != 3 || f.status(failed.ID) != store.StatusFailed {
		t.Fatalf("workbench không được tự chạy lại: %d lần gọi agent, trạng thái %s", n, f.status(failed.ID))
	}
	if len(f.systemNotes(failed.ID)) != 0 {
		t.Fatal("chưa ai chọn tóm tắt thì không được có bản tóm tắt")
	}
}

// Agent chưa từng trả lời thì mất phiên không có gì đáng tóm tắt: không hỏi, lần chạy sau tự bắt đầu phiên mới.
func TestLostSessionWithoutAnyReplyDoesNotAsk(t *testing.T) {
	f := setup(t)
	task := f.task("Việc")
	if err := f.st.SetTaskSession(f.ctx, task.ID, "phiên-đã-mất", ""); err != nil {
		t.Fatal(err)
	}
	f.fake.fn = lostSession("", nil)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	if failed := f.waitFor(task.ID, store.StatusFailed); failed.LostSession != "" {
		t.Fatalf("agent chưa trả lời lần nào thì không hỏi, được %q", failed.LostSession)
	}
	refused(t, f.e.RunFresh(f.ctx, task.ID, true), "không ở tình trạng mất phiên")
	f.runToReview(task.ID)
	if req := f.fake.request(f.fake.count() - 1); req.SessionID != "" || !strings.HasPrefix(req.Prompt, "Việc\n\nđề bài") {
		t.Fatalf("lần chạy sau phải là phiên mới từ đề bài: %+v", req)
	}
}

// Chọn "Tóm tắt rồi chạy tiếp": một lượt nhờ model tóm tắt cuộc trao đổi đã lưu (không cấp tool), bản tóm tắt được ghi
// vào cuộc trao đổi, rồi agent chạy phiên mới với đề bài, bản tóm tắt, vài lời gần nhất nguyên văn và ghi chú mới.
func TestRunFreshWithRecap(t *testing.T) {
	f := setup(t)
	task := f.talkedThenLost("- TÓM-TẮT-1: đã ghi out.txt, đã sửa phần A", nil)
	before := f.fake.count()
	if err := f.e.RunFresh(f.ctx, task.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := mustTask(f, task.ID); got.Status != store.StatusQueued || got.LostSession != store.LostRecap {
		t.Fatalf("sau khi chọn tóm tắt: trạng thái %s, lostSession %q", got.Status, got.LostSession)
	}
	f.e.Tick(f.ctx)
	done := f.waitFor(task.ID, store.StatusReview)
	if n := f.fake.count(); n != before+2 {
		t.Fatalf("muốn đúng hai lần gọi model (tóm tắt, rồi làm tiếp), được %d", n-before)
	}

	ask := f.fake.request(before)
	if !strings.HasPrefix(ask.Prompt, recapAsked) || ask.SessionID != "" || !ask.ReadOnly || ask.Tools == nil || len(ask.Tools) != 0 || ask.Model != "haiku" {
		t.Fatalf("lượt tóm tắt phải là phiên mới, không tool, dùng model của task: %+v", ask)
	}
	for _, want := range []string{"Tên task: Việc", "Đề bài:\nđề bài", "[Agent]\nĐã ghi out.txt", "[Người giao việc]\nsửa thêm phần A"} {
		if !strings.Contains(ask.Prompt, want) {
			t.Fatalf("lời nhờ tóm tắt thiếu %q:\n%s", want, ask.Prompt)
		}
	}
	if strings.Contains(ask.Prompt, "đổi tên file") {
		t.Fatalf("ghi chú mới chưa được agent xử lý không thuộc phần cần tóm tắt:\n%s", ask.Prompt)
	}

	main := f.fake.request(before + 1)
	if main.SessionID != "" || !strings.HasPrefix(main.Prompt, "Việc\n\nđề bài") {
		t.Fatalf("lượt làm tiếp phải là phiên mới mở đầu bằng đề bài: %+v", main)
	}
	for _, want := range []string{
		"phiên làm việc cũ không còn",
		"Tóm tắt phần đã trao đổi:\n- TÓM-TẮT-1: đã ghi out.txt, đã sửa phần A",
		"[Bạn (agent)]\nĐã ghi out.txt",
		"[Người giao việc]\nsửa thêm phần A",
		"Ghi chú mới của người giao việc, bạn chưa xử lý:\n- đổi tên file",
	} {
		if !strings.Contains(main.Prompt, want) {
			t.Fatalf("lời giao cho phiên mới thiếu %q:\n%s", want, main.Prompt)
		}
	}

	notes := f.systemNotes(task.ID)
	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(notes) != 1 || !strings.Contains(notes[0].Body, "TÓM-TẮT-1") || notes[0].RunID == nil || *notes[0].RunID != runs[len(runs)-1].ID {
		t.Fatalf("bản tóm tắt phải nằm trong cuộc trao đổi, gắn với lần chạy vừa rồi: %+v", notes)
	}
	if done.LostSession != "" || f.session(task.ID) != "phiên-mới" || !f.said("đã tóm tắt cuộc trao đổi đã lưu") {
		t.Fatalf("sau khi chạy tiếp: lostSession=%q, phiên=%q", done.LostSession, f.session(task.ID))
	}
	// Mức dùng của lượt tóm tắt được tính vào lần chạy.
	if last := runs[len(runs)-1]; last.InputTokens != 20 {
		t.Fatalf("lần chạy phải tính cả lượt tóm tắt (10) và lượt làm tiếp (10), được %d", last.InputTokens)
	}

	// Mất phiên lần nữa: bản tóm tắt cũ do workbench ghi không phải lời của ai nên không vào bản ghi để tóm tắt lại,
	// còn lời của hai bên thì vẫn đủ.
	f.say(task.ID, "thêm phần B")
	f.fake.fn = lostSession("- TÓM-TẮT-2", nil)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusFailed)
	again := f.fake.count()
	if err := f.e.RunFresh(f.ctx, task.ID, true); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	if ask := f.fake.request(again).Prompt; strings.Contains(ask, "TÓM-TẮT-1") || !strings.Contains(ask, "[Agent]\nlàm tiếp xong") || !strings.Contains(ask, "[Người giao việc]\nđổi tên file") {
		t.Fatalf("lời nhờ tóm tắt lần hai:\n%s", ask)
	}
	if len(f.systemNotes(task.ID)) != 2 {
		t.Fatalf("mỗi lần tóm tắt ghi một bản vào cuộc trao đổi, có %d", len(f.systemNotes(task.ID)))
	}
}

// Chọn "Chạy tiếp, không tóm tắt", hoặc bỏ qua câu hỏi và bấm chạy như thường: phiên mới chỉ nhận đề bài và các ghi chú
// của người giao việc như trước giờ, không có lượt tóm tắt nào.
func TestRunFreshWithoutRecap(t *testing.T) {
	for name, run := range map[string]func(f *fixture, id int64) error{
		"chọn không tóm tắt":  func(f *fixture, id int64) error { return f.e.RunFresh(f.ctx, id, false) },
		"bấm chạy như thường": func(f *fixture, id int64) error { return f.e.Enqueue(f.ctx, id, "manual") },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			task := f.talkedThenLost("không được dùng", nil)
			before := f.fake.count()
			if err := run(f, task.ID); err != nil {
				t.Fatal(err)
			}
			f.e.Tick(f.ctx)
			done := f.waitFor(task.ID, store.StatusReview)
			if n := f.fake.count(); n != before+1 {
				t.Fatalf("muốn đúng một lần gọi model, được %d", n-before)
			}
			req := f.fake.request(before)
			want := "Việc\n\nđề bài\n\nGhi chú bổ sung của người giao việc:\n- sửa thêm phần A\n- đổi tên file"
			if req.SessionID != "" || !strings.HasPrefix(req.Prompt, want) || strings.Contains(req.Prompt, "Tóm tắt phần đã trao đổi") {
				t.Fatalf("lời giao cho phiên mới: %+v", req)
			}
			if done.LostSession != "" || len(f.systemNotes(task.ID)) != 0 || f.session(task.ID) != "phiên-mới" {
				t.Fatalf("sau khi chạy tiếp: lostSession=%q, phiên=%q, %d bản tóm tắt", done.LostSession, f.session(task.ID), len(f.systemNotes(task.ID)))
			}
			refused(t, f.e.RunFresh(f.ctx, task.ID, true), "không ở tình trạng mất phiên")
		})
	}
}

// Không tóm tắt được (model lỗi hoặc không trả về gì): task vẫn chạy tiếp bằng phiên mới không có bản tóm tắt, và nhật
// ký nói rõ vì sao.
func TestRecapFailureStillRunsFresh(t *testing.T) {
	for name, tc := range map[string]struct {
		summary string
		err     error
	}{
		"model lỗi":             {"", errors.New("hết hạn mức")},
		"model không trả về gì": {"  ", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			task := f.talkedThenLost(tc.summary, tc.err)
			before := f.fake.count()
			if err := f.e.RunFresh(f.ctx, task.ID, true); err != nil {
				t.Fatal(err)
			}
			f.e.Tick(f.ctx)
			done := f.waitFor(task.ID, store.StatusReview)
			if n := f.fake.count(); n != before+2 {
				t.Fatalf("muốn hai lần gọi model (tóm tắt hỏng, rồi làm tiếp), được %d", n-before)
			}
			main := f.fake.request(before + 1)
			if !strings.HasPrefix(main.Prompt, "Việc\n\nđề bài\n\nGhi chú bổ sung của người giao việc:\n- sửa thêm phần A\n- đổi tên file") || strings.Contains(main.Prompt, "Tóm tắt phần đã trao đổi") {
				t.Fatalf("tóm tắt hỏng thì phiên mới nhận lời giao thường: %s", main.Prompt)
			}
			if done.LostSession != "" || len(f.systemNotes(task.ID)) != 0 || !f.said("Không tóm tắt được cuộc trao đổi đã lưu") {
				t.Fatalf("sau khi chạy tiếp: lostSession=%q, %d bản tóm tắt", done.LostSession, len(f.systemNotes(task.ID)))
			}
		})
	}
}

// Đã chọn tóm tắt mà lần chạy đó hỏng trước khi có phiên mới: câu hỏi hiện lại, lựa chọn cũ không tự áp dụng tiếp.
func TestRecapChoiceIsForOneRunOnly(t *testing.T) {
	f := setup(t)
	task := f.talkedThenLost("- tóm tắt", nil)
	f.fake.fn = func(_ context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		return runner.Result{}, errors.New("mất mạng")
	}
	if err := f.e.RunFresh(f.ctx, task.ID, true); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	if failed := f.waitFor(task.ID, store.StatusFailed); failed.LostSession != store.LostAsk {
		t.Fatalf("lần chạy hỏng thì hỏi lại, được %q", failed.LostSession)
	}
}

// Cuộc trao đổi quá dài: bản ghi gửi đi tóm tắt lược các lời ở giữa, giữ yêu cầu ban đầu và phần gần nhất; mỗi lời quá
// dài bị cắt bớt.
func TestRecapRequestTrimsLongTalk(t *testing.T) {
	task := store.Task{Title: "Việc", Prompt: "đề bài"}
	var talk []store.Comment
	for i := range 80 {
		author, mark := store.AuthorUser, "hỏi"
		if i%2 == 1 {
			author, mark = store.AuthorAgent, "đáp"
		}
		talk = append(talk, store.Comment{ID: int64(i + 1), Author: author, Body: mark + "-" + string(rune('A'+i%26)) + strings.Repeat("x", 6000) + "-ĐUÔI"})
	}
	talk[0].Body, talk[79].Body = "LỜI-ĐẦU", "LỜI-CUỐI"
	talk[78].Files = []string{"hinh.png"}
	got := recapRequest(task, talk)
	if len(got) > recapTotalBytes+2*recapEntryBytes+4000 {
		t.Fatalf("bản ghi dài %d byte, quá ngưỡng %d", len(got), recapTotalBytes)
	}
	for _, want := range []string{"[Người giao việc]\nLỜI-ĐẦU", "[Agent]\nLỜI-CUỐI", "lược bớt", "(kèm 1 hình: hinh.png)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("bản ghi thiếu %q", want)
		}
	}
	if strings.Contains(got, "-ĐUÔI") {
		t.Fatal("lời dài hơn ngưỡng phải bị cắt bớt")
	}

	short := recapRequest(task, talk[:4])
	if strings.Contains(short, "lược bớt") || strings.Count(short, "[Agent]") != 2 {
		t.Fatalf("cuộc trao đổi ngắn thì giữ đủ:\n%.300s", short)
	}
}

// Lời giao cho phiên mới chỉ kèm nguyên văn vài lời gần nhất; chưa có ghi chú mới thì nhắc agent làm tiếp.
func TestRecapPromptKeepsOnlyRecentLines(t *testing.T) {
	task := store.Task{Title: "Việc", Prompt: "đề bài"}
	var talk, notes []store.Comment
	for i := range 10 {
		c := store.Comment{ID: int64(i + 1), Author: store.AuthorUser, Body: "lời-" + string(rune('0'+i))}
		if i%2 == 1 {
			c.Author = store.AuthorAgent
		} else {
			notes = append(notes, c)
		}
		talk = append(talk, c)
	}
	got := recapPrompt(task, notes, talk, promptOpts{}, "- bản tóm tắt")
	if strings.Contains(got, "lời-5") || !strings.Contains(got, "[Người giao việc]\nlời-6") || !strings.Contains(got, "[Bạn (agent)]\nlời-9") {
		t.Fatalf("chỉ %d lời gần nhất được kèm nguyên văn:\n%s", recapRecent, got)
	}
	if !strings.Contains(got, "Người giao việc chưa có ghi chú mới") || strings.Contains(got, "bạn chưa xử lý") || !strings.HasSuffix(got, promptFooter) {
		t.Fatalf("không có ghi chú mới thì nhắc làm tiếp, và kết bằng lời dặn chung:\n%s", got)
	}
}
