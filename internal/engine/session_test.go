package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// sessions là hành vi agent dùng để thử việc nối tiếp phiên: mỗi lần chạy trả về một id phiên mới (phiên-1, phiên-2, …)
// trừ khi đang nối lại chính phiên của task (có SessionID mà không chép).
func sessions() func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	n := 0
	return func(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		u := runner.Usage{Input: 10, Turns: 1}
		sink.Usage(u)
		if req.SessionID != "" && !req.ForkSession {
			return runner.Result{Text: "xong", SessionID: req.SessionID, Usage: u}, nil
		}
		n++
		return runner.Result{Text: "xong", SessionID: "phiên-" + string(rune('0'+n)), Usage: u}, nil
	}
}

func (f *fixture) session(id int64) string {
	f.t.Helper()
	sid, _, err := f.st.TaskSession(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return sid
}

func (f *fixture) said(needle string) bool {
	f.t.Helper()
	items, err := f.st.ListActivity(f.ctx, 200)
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.ContainsFunc(items, func(a store.Activity) bool { return strings.Contains(a.Message, needle) })
}

// Task nối tiếp phiên của task khác: lần chạy đầu mở một bản sao phiên của task đó và nhận lời giao đầy đủ; phiên của
// task kia giữ nguyên. Từ lần chạy thứ hai task dùng phiên của riêng nó.
func TestTaskContinuesSessionOfAnotherTask(t *testing.T) {
	f := setup(t)
	f.fake.fn = sessions()
	a := f.task("Tìm hiểu mã nguồn")
	f.runToReview(a.ID)
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	b := f.task("Viết tính năng")
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	b, _ = f.st.GetTask(f.ctx, b.ID)
	if b.ContinueFrom == nil || *b.ContinueFrom != a.ID || !slices.Equal(b.DependsOn, []int64{a.ID}) {
		t.Fatalf("nối tiếp phiên thì cũng chờ task đó: nối %v, chờ %v", b.ContinueFrom, b.DependsOn)
	}
	f.runToReview(b.ID)
	req := f.fake.request(1)
	if req.SessionID != "phiên-1" || !req.ForkSession {
		t.Fatalf("lần chạy đầu phải chép phiên của task trước: phiên %q, chép %v", req.SessionID, req.ForkSession)
	}
	if !strings.HasPrefix(req.Prompt, "(Đây là một task mới") || !strings.Contains(req.Prompt, "Viết tính năng\n\nđề bài") {
		t.Fatalf("lời giao của task nối tiếp phiên: %q", req.Prompt)
	}
	if f.session(a.ID) != "phiên-1" || f.session(b.ID) != "phiên-2" {
		t.Fatalf("mỗi task giữ phiên riêng: A %q, B %q", f.session(a.ID), f.session(b.ID))
	}

	// Chạy lại B: nối phiên của chính nó, không chép nữa.
	if _, err := f.st.AddComment(f.ctx, b.ID, store.AuthorUser, "sửa thêm", nil); err != nil {
		t.Fatal(err)
	}
	f.runToReview(b.ID)
	if again := f.fake.request(2); again.SessionID != "phiên-2" || again.ForkSession || again.Prompt != "sửa thêm" {
		t.Fatalf("lần chạy sau dùng phiên riêng: %+v", again)
	}
	// B đã bắt đầu thì đường nối khóa lại.
	if err := f.e.SetContinue(f.ctx, b.ID, 0); err == nil || !strings.Contains(err.Error(), "đã bắt đầu") {
		t.Fatalf("task đã chạy thì không đổi được phiên: %v", err)
	}
}

// Không lấy được phiên của task trước thì task vẫn chạy, bằng phiên mới, và nhật ký nói rõ lý do: task trước chưa có
// phiên, hoặc Claude Code không mở được bản sao (phiên đã bị xóa).
func TestContinueFallsBackToNewSession(t *testing.T) {
	f := setup(t)
	f.fake.fn = sessions()
	a := f.create(store.TaskFields{Title: "Chưa chạy", Assignee: store.AssigneeAgent})
	b := f.task("Chạy sau")
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	// A được đánh dấu xong mà chưa từng chạy: không có phiên nào để chép.
	if err := f.st.SetTaskStatus(f.ctx, a.ID, store.StatusDone, ""); err != nil {
		t.Fatal(err)
	}
	f.runToReview(b.ID)
	if req := f.fake.request(0); req.SessionID != "" || req.ForkSession || strings.HasPrefix(req.Prompt, "(Đây là một task mới") {
		t.Fatalf("task trước chưa có phiên thì chạy phiên mới: %+v", req)
	}
	if !f.said("chưa có phiên làm việc nào") {
		t.Fatal("nhật ký phải nói vì sao không nối tiếp được phiên")
	}

	// Phiên của task trước đã mất: lần mở bản sao hỏng ngay, workbench chạy lại bằng phiên mới trong cùng lần chạy.
	if err := f.st.SetTaskSession(f.ctx, a.ID, "phiên-đã-mất", ""); err != nil {
		t.Fatal(err)
	}
	c := f.task("Chạy sau nữa")
	if err := f.e.SetContinue(f.ctx, c.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	next := sessions()
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if req.ForkSession {
			return runner.Result{}, errors.New("No conversation found with session ID")
		}
		return next(ctx, req, sink)
	}
	if err := f.e.Accept(f.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	f.runToReview(c.ID)
	n := f.fake.count()
	if first, second := f.fake.request(n-2), f.fake.request(n-1); !first.ForkSession || second.ForkSession || second.SessionID != "" || !strings.HasPrefix(second.Prompt, "Chạy sau nữa") {
		t.Fatalf("mở bản sao hỏng thì chạy lại bằng phiên mới: %+v rồi %+v", first, second)
	}
	if f.session(c.ID) != "phiên-1" || f.session(a.ID) != "phiên-đã-mất" || !f.said("phiên đó có thể đã bị xóa") {
		t.Fatalf("phiên sau khi chạy lại: C %q, A %q", f.session(c.ID), f.session(a.ID))
	}
}

// Luật nối tiếp phiên: hai task phải cùng một agent và cùng project; thôi chờ task trước, hoặc đổi người nhận, là
// thôi nối.
func TestContinueRules(t *testing.T) {
	f := setup(t)
	a := f.task("Task trước")
	b := f.task("Task sau")
	human := f.own("Việc của người", store.AssigneeMe)
	hub, err := f.st.CreateProvider(f.ctx, store.Provider{Name: "hub", Kind: store.KindOpenAI, BaseURL: "https://hub/v1", Models: []string{"m1"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.st.CreateProject(f.ctx, "khác", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	make := func(title string, project, provider int64) store.Task {
		t.Helper()
		task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: title, Assignee: store.AssigneeAgent, ProjectID: project, ProviderID: provider}})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	byHub, elsewhere := make("Agent khác", f.project.ID, hub.ID), make("Project khác", other.ID, f.provider.ID)
	for from, want := range map[int64]string{b.ID: "chính nó", human.ID: "không giao cho agent", byHub.ID: "cùng một agent", elsewhere.ID: "cùng project", 9999: "không tồn tại"} {
		if err := f.e.SetContinue(f.ctx, b.ID, from); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("nối phiên của task #%d: muốn lỗi chứa %q, được %v", from, want, err)
		}
	}
	if err := f.e.SetContinue(f.ctx, human.ID, a.ID); err == nil || !strings.Contains(err.Error(), "Chỉ task giao cho một agent") {
		t.Fatalf("task của người không nối tiếp phiên được: %v", err)
	}
	// Vòng chờ: A đã chờ B thì B không nối tiếp (và chờ) A được.
	if err := f.e.SetDeps(f.ctx, a.ID, []int64{b.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err == nil {
		t.Fatal("nối tiếp phiên không được tạo vòng chờ")
	}
	if err := f.e.SetDeps(f.ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}

	linked := func() *int64 {
		t.Helper()
		task, err := f.st.GetTask(f.ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return task.ContinueFrom
	}
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil || linked() == nil {
		t.Fatalf("nối phiên hợp lệ: %v", err)
	}
	// Thôi chờ A là thôi nối phiên của A.
	if err := f.e.SetDeps(f.ctx, b.ID, nil); err != nil || linked() != nil {
		t.Fatalf("thôi chờ thì thôi nối: %v, còn nối %v", err, linked())
	}
	// Đổi người nhận sang agent khác: không còn cùng agent nên thôi nối, vẫn chờ.
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	task, _ := f.st.GetTask(f.ctx, b.ID)
	fields := task.Fields()
	fields.ProviderID, fields.Model = hub.ID, "m1"
	if err := f.e.Edit(f.ctx, b.ID, fields); err != nil {
		t.Fatal(err)
	}
	if task, _ = f.st.GetTask(f.ctx, b.ID); task.ContinueFrom != nil || !slices.Equal(task.DependsOn, []int64{a.ID}) {
		t.Fatalf("đổi agent thì thôi nối nhưng vẫn chờ: nối %v, chờ %v", task.ContinueFrom, task.DependsOn)
	}
	if !f.said("Thôi nối tiếp phiên của task #") {
		t.Fatal("nhật ký phải ghi việc thôi nối tiếp phiên")
	}
}

// Task nối tiếp phiên có chọn "tóm gọn trước khi làm": lần chạy đầu gồm hai lượt. Lượt đầu chép phiên của task trước
// sang phiên mới và tóm gọn bản chép; lượt sau giao việc vào chính bản đã tóm gọn. Phiên của task trước giữ nguyên, và
// mức dùng của lần chạy gồm cả lượt tóm gọn.
func TestContinueCompactsCopiedSession(t *testing.T) {
	f := setup(t)
	f.fake.fn = func(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		u := runner.Usage{Input: 10, Turns: 1}
		switch {
		case req.Compact:
			u = runner.Usage{Input: 7, Turns: 1}
			sink.Event(runner.EventCompact, "Đã tóm gọn phần cũ của phiên.\n\nBản tóm tắt.")
			sink.Usage(u)
			return runner.Result{SessionID: "bản-gọn", Usage: u}, nil
		case req.SessionID != "":
			sink.Usage(u)
			return runner.Result{Text: "xong", SessionID: req.SessionID, Usage: u}, nil
		}
		sink.Usage(u)
		return runner.Result{Text: "xong", SessionID: "phiên-gốc", Usage: u}, nil
	}
	a := f.task("Tìm hiểu mã nguồn")
	f.runToReview(a.ID)
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	b := f.task("Viết tính năng")
	// Chưa nối phiên thì không có gì để tóm gọn.
	if err := f.e.SetContinueCompact(f.ctx, b.ID, true); err == nil || !strings.Contains(err.Error(), "không nối tiếp phiên") {
		t.Fatalf("task phiên mới không bật tóm gọn được: %v", err)
	}
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.e.SetContinueCompact(f.ctx, b.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetTask(f.ctx, b.ID); !got.ContinueCompact || !f.said("Tóm gọn phiên của task #1 trước khi làm") {
		t.Fatalf("lựa chọn tóm gọn phải được ghi lại: %+v", got.ContinueCompact)
	}
	before := f.fake.count()
	f.runToReview(b.ID)
	if n := f.fake.count() - before; n != 2 {
		t.Fatalf("lần chạy đầu phải gồm lượt tóm gọn và lượt làm việc, đã gọi agent %d lần", n)
	}
	compact, work := f.fake.request(before), f.fake.request(before+1)
	if !compact.Compact || !compact.ForkSession || compact.SessionID != "phiên-gốc" || compact.Prompt != "" || compact.CompactFocus == "" {
		t.Fatalf("lượt tóm gọn phải chép phiên của task trước rồi tóm gọn bản chép: %+v", compact)
	}
	if work.Compact || work.ForkSession || work.SessionID != "bản-gọn" || !strings.HasPrefix(work.Prompt, "(Đây là một task mới") {
		t.Fatalf("lượt làm việc phải nối thẳng vào bản đã tóm gọn: %+v", work)
	}
	if f.session(a.ID) != "phiên-gốc" || f.session(b.ID) != "bản-gọn" {
		t.Fatalf("phiên sau khi chạy: A %q, B %q", f.session(a.ID), f.session(b.ID))
	}
	runs, err := f.st.ListRuns(f.ctx, b.ID)
	if err != nil || len(runs) != 1 || runs[0].InputTokens != 17 {
		t.Fatalf("mức dùng của lần chạy phải gồm cả lượt tóm gọn (7 + 10): %+v (%v)", runs, err)
	}
	// Đã bắt đầu thì lựa chọn khóa lại.
	if err := f.e.SetContinueCompact(f.ctx, b.ID, false); err == nil || !strings.Contains(err.Error(), "đã bắt đầu") {
		t.Fatalf("task đã chạy thì không đổi được: %v", err)
	}

	// Không tóm gọn được (phiên còn quá ngắn, Claude Code từ chối): task vẫn chạy, với bản sao đầy đủ, và nhật ký nói rõ.
	c := f.task("Viết test")
	if err := f.e.SetContinue(f.ctx, c.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.e.SetContinueCompact(f.ctx, c.ID, true); err != nil {
		t.Fatal(err)
	}
	old := f.fake.fn
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		switch {
		case req.Compact:
			return runner.Result{}, errors.New("phiên có thể còn quá ngắn")
		case req.ForkSession:
			u := runner.Usage{Input: 10, Turns: 1}
			sink.Usage(u)
			return runner.Result{Text: "xong", SessionID: "bản-đủ", Usage: u}, nil
		}
		return old(ctx, req, sink)
	}
	if err := f.e.Accept(f.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	f.runToReview(c.ID)
	if last := f.fake.request(f.fake.count() - 1); !last.ForkSession || last.SessionID != "phiên-gốc" || last.Compact {
		t.Fatalf("tóm gọn hỏng thì chạy với bản sao đầy đủ: %+v", last)
	}
	if f.session(c.ID) != "bản-đủ" || !f.said("Không tóm gọn được bản sao phiên của task #1") {
		t.Fatalf("phiên của C: %q", f.session(c.ID))
	}
}

// Task đang chờ lượt trong hàng chờ mà chưa chạy lần nào vẫn nối phiên được: phiên nối tiếp chỉ được đọc lúc task bắt
// đầu chạy. Nối xong task vẫn ở trong hàng chờ, chờ task kia xong rồi chạy với bản sao phiên của nó. Task đang chạy,
// hoặc đang chờ lượt nhưng đã chạy rồi, thì không đổi được nữa.
func TestQueuedTaskCanStillBeLinkedToASession(t *testing.T) {
	f := setup(t)
	next := sessions()
	release := make(chan struct{})
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if strings.HasPrefix(req.Prompt, "Việc trước") {
			select {
			case <-release:
			case <-ctx.Done():
				return runner.Result{}, context.Cause(ctx)
			}
		}
		return next(ctx, req, sink)
	}
	a, b := f.task("Việc trước"), f.task("Việc sau")
	f.enqueue(a.ID)
	f.enqueue(b.ID)
	f.e.Tick(f.ctx)
	f.waitFor(a.ID, store.StatusRunning)
	if got := f.status(b.ID); got != store.StatusQueued {
		t.Fatalf("task sau phải đang chờ lượt vì dự án đang bận: %s", got)
	}

	refused(t, f.e.SetContinue(f.ctx, a.ID, b.ID), "đang chạy")
	if err := f.e.SetContinue(f.ctx, b.ID, a.ID); err != nil {
		t.Fatalf("nối phiên cho task đang chờ lượt: %v", err)
	}
	for _, on := range []bool{true, false} {
		if err := f.e.SetContinueCompact(f.ctx, b.ID, on); err != nil {
			t.Fatalf("đổi ô tóm gọn (%v) cho task đang chờ lượt: %v", on, err)
		}
	}
	linked := mustTask(f, b.ID)
	if linked.Status != store.StatusQueued || linked.ContinueFrom == nil || *linked.ContinueFrom != a.ID || !slices.Equal(linked.DependsOn, []int64{a.ID}) {
		t.Fatalf("nối xong task vẫn ở hàng chờ và chờ task kia: %s, nối %v, chờ %v", linked.Status, linked.ContinueFrom, linked.DependsOn)
	}
	// Đổi thứ tự bằng tay cho task đang chờ lượt thì vẫn không được.
	refused(t, f.e.SetDeps(f.ctx, b.ID, nil), "hàng chờ hoặc đang chạy")

	// Task trước làm xong nhưng chưa được nhận: task sau còn chờ. Nhận rồi thì task sau chạy với bản sao phiên của nó.
	close(release)
	f.waitFor(a.ID, store.StatusReview)
	f.e.Tick(f.ctx)
	if got := f.status(b.ID); got != store.StatusQueued {
		t.Fatalf("task trước chưa được nhận thì task sau còn chờ: %s", got)
	}
	if err := f.e.Accept(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(b.ID, store.StatusReview)
	if req := f.fake.request(1); req.SessionID != "phiên-1" || !req.ForkSession {
		t.Fatalf("task sau phải bắt đầu bằng bản sao phiên của task trước: phiên %q, chép %v", req.SessionID, req.ForkSession)
	}

	// Vào lại hàng chờ sau khi đã chạy: phiên của task đã có, không đổi được nữa.
	f.enqueue(b.ID)
	refused(t, f.e.SetContinue(f.ctx, b.ID, 0), "đã bắt đầu")
}
