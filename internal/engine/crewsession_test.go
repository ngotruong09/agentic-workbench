package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// crewClaudeFake là Claude Code giả biết giữ phiên: gọi không kèm phiên thì mở phiên mới (phiên-1, phiên-2, ...), gọi kèm
// phiên thì nối tiếp phiên đó. Phiên có tên trong gone coi như đã bị dọn.
type crewClaudeFake struct {
	mu   sync.Mutex
	n    int
	gone map[string]bool
}

func (s *crewClaudeFake) run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.SessionID != "" && s.gone[req.SessionID] {
		return runner.Result{}, fmt.Errorf("%w (mã phiên %s)", runner.ErrSessionGone, req.SessionID)
	}
	id := req.SessionID
	if id == "" {
		s.n++
		id = fmt.Sprintf("phiên-%d", s.n)
	}
	u := runner.Usage{Input: 10, Turns: 1, Context: 30_000, ContextLimit: 200_000}
	sink.Usage(u)
	return runner.Result{Text: "xong", SessionID: id, Usage: u}, nil
}

// twoSteps là tiến trình giả của cụm Dev-UAT: agent coder làm bước 1 rồi agent rev làm bước 2, đề bài của bước 1 là
// yêu cầu workbench gửi cho cụm.
func twoSteps(ctx context.Context, f *fixture, req runner.Request) (string, error) {
	if _, err := f.e.CrewClaude(ctx, req.A2A.Token, "coder", "Bước 1: "+req.Prompt, 0); err != nil {
		return "", err
	}
	turn, err := f.e.CrewClaude(ctx, req.A2A.Token, "rev", "Bước 2: review", 0)
	return turn.Text, err
}

// Cụm chạy bằng Claude Code: các agent nối tiếp nhau trong một phiên, lần chạy sau nối tiếp phiên của lần chạy trước và
// chỉ nhận ghi chú mới, và phiên đó tóm gọn được như phiên của một agent làm một mình.
func TestCrewAgentsShareOneSessionAcrossRuns(t *testing.T) {
	f, crewRunner, crew := claudeCrewFixture(t, twoSteps)
	claude := &crewClaudeFake{}
	f.fake.fn = claude.run
	task := f.crewTask("Phát triển API", crew.ID)
	done := f.runToReview(task.ID)

	first, second := f.fake.request(0), f.fake.request(1)
	if first.SessionID != "" || second.SessionID != "phiên-1" || f.session(task.ID) != "phiên-1" {
		t.Fatalf("lần chạy đầu: bước 1 mở phiên mới, bước 2 nối vào: %q %q, task giữ %q", first.SessionID, second.SessionID, f.session(task.ID))
	}
	if strings.HasPrefix(first.Prompt, crewHandoff) || !strings.Contains(first.Prompt, "đề bài") {
		t.Fatalf("bước mở phiên mới nhận đủ đề bài, không có lời báo nhận vai: %q", first.Prompt)
	}
	if done.ContextTokens != 30_000 || done.ContextLimit != 200_000 {
		t.Fatalf("mức đầy ngữ cảnh của phiên được ghi vào task: %d / %d", done.ContextTokens, done.ContextLimit)
	}

	// Bình luận rồi chạy tiếp: cụm chỉ nhận ghi chú mới, bước đầu nối vào phiên task đang giữ.
	f.say(task.ID, "đổi tên hàm thành chao")
	f.runToReview(task.ID)
	if got := crewRunner.request(1).Prompt; got != "đổi tên hàm thành chao" {
		t.Fatalf("lần chạy sau chỉ gửi ghi chú mới cho cụm: %q", got)
	}
	third, fourth := f.fake.request(2), f.fake.request(3)
	if third.SessionID != "phiên-1" || !strings.HasPrefix(third.Prompt, crewHandoff) || fourth.SessionID != "phiên-1" || claude.n != 1 {
		t.Fatalf("lần chạy sau nối tiếp phiên cũ: %q %q, đã mở %d phiên", third.SessionID, fourth.SessionID, claude.n)
	}

	// Tóm gọn phiên của task giao cho cụm: Claude Code làm, với model mặc định của cụm.
	f.fake.fn = compactsFine
	_, run := f.compactAndWait(task.ID)
	ask := f.fake.request(4)
	if run.Status != store.RunSucceeded || run.ProviderName != "cụm Dev-UAT" || !ask.Compact || ask.SessionID != "phiên-1" || ask.Model != "sonnet" {
		t.Fatalf("lượt tóm gọn: %+v, yêu cầu %+v", run, ask)
	}
	if f.session(task.ID) != "phiên-1-gọn" {
		t.Fatalf("task giữ phiên đã tóm gọn: %q", f.session(task.ID))
	}
}

// Phiên cũ của task giao cho cụm không còn: lần chạy dừng lại hỏi người dùng như với một agent làm một mình, vì cụm chỉ
// vừa nhận ghi chú mới. Phiên mất giữa hai bước của cùng một lần chạy thì bước sau tự chạy phiên mới.
func TestCrewSessionLost(t *testing.T) {
	f, crewRunner, crew := claudeCrewFixture(t, twoSteps)
	claude := &crewClaudeFake{gone: map[string]bool{}}
	f.fake.fn = claude.run
	task := f.crewTask("Phát triển API", crew.ID)
	f.runToReview(task.ID)

	claude.mu.Lock()
	claude.gone["phiên-1"] = true
	claude.mu.Unlock()
	f.say(task.ID, "thêm test")
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	failed := f.waitFor(task.ID, store.StatusFailed)
	if failed.LostSession != store.LostAsk || f.session(task.ID) != "" || !strings.Contains(failed.Error, "Không nối lại được phiên làm việc cũ") {
		t.Fatalf("mất phiên cũ thì hỏi người dùng: %+v, phiên %q", failed, f.session(task.ID))
	}
	if n := f.fake.count(); n != 3 {
		t.Fatalf("bước đầu hỏng thì không chạy lại và không chạy bước sau: %d lần gọi", n)
	}

	// Chọn chạy không tóm tắt: cụm nhận lại đủ đề bài và mở phiên mới.
	if err := f.e.RunFresh(f.ctx, task.ID, false); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	if got := crewRunner.request(2).Prompt; !strings.Contains(got, "đề bài") || !strings.Contains(got, "thêm test") {
		t.Fatalf("phiên mới nhận đủ đề bài và ghi chú: %q", got)
	}
	if again := f.fake.request(3); again.SessionID != "" || f.session(task.ID) != "phiên-2" {
		t.Fatalf("chạy lại bằng phiên mới: %q, task giữ %q", again.SessionID, f.session(task.ID))
	}

	// Phiên vừa tạo ở bước 1 mất trước bước 2: bước 2 chạy phiên mới thay vì làm hỏng cả lần chạy.
	claude.mu.Lock()
	claude.gone["phiên-2"], claude.gone["phiên-3"] = false, true
	claude.mu.Unlock()
	fresh := f.crewTask("Việc khác", crew.ID)
	claude.mu.Lock()
	claude.n = 2 // bước 1 của task này sẽ mở phiên-3, là phiên đã bị dọn
	claude.mu.Unlock()
	f.runToReview(fresh.ID)
	if f.session(fresh.ID) != "phiên-4" || !f.said("Không nối được phiên của bước trước trong cụm Dev-UAT") {
		t.Fatalf("bước sau phải tự mở phiên mới: task giữ %q", f.session(fresh.ID))
	}
	last := f.fake.request(f.fake.count() - 1)
	if last.SessionID != "" || last.Prompt != "Bước 2: review" {
		t.Fatalf("lần gọi lại của bước 2: phiên %q, lời giao %q", last.SessionID, last.Prompt)
	}
}

// Cụm được giao việc có phiên riêng: nó không nối vào phiên của cụm đang chờ nó, và cụm gọi vẫn tiếp tục phiên của mình
// sau khi nhận kết quả.
func TestDelegatedCrewKeepsItsOwnSession(t *testing.T) {
	var qa store.Crew
	f, _, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		if req.Crew.Name != "Dev-UAT" {
			turn, err := f.e.CrewClaude(ctx, req.A2A.Token, "a", "Kiểm thử: "+req.Prompt, 0)
			return turn.Text, err
		}
		if _, err := f.e.CrewClaude(ctx, req.A2A.Token, "coder", "Bước 1", 0); err != nil {
			return "", err
		}
		if _, err := f.e.Delegate(ctx, req.A2A.Token, qa.ID, "chạy test"); err != nil {
			return "", err
		}
		turn, err := f.e.CrewClaude(ctx, req.A2A.Token, "rev", "Bước 2", 0)
		return turn.Text, err
	})
	var err error
	qa, err = f.st.SaveCrew(f.ctx, store.Crew{
		Name: "Kiểm thử", ProviderID: f.provider.ID, Model: "sonnet",
		Agents: []store.CrewAgent{{Key: "a", Role: "Người kiểm thử", Tools: []string{store.CrewToolRead}}},
		Steps:  []store.CrewStep{{Agent: "a", Description: "Làm {yeu_cau}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	crew.Calls = []int64{qa.ID}
	if crew, err = f.st.SaveCrew(f.ctx, crew); err != nil {
		t.Fatal(err)
	}
	claude := &crewClaudeFake{}
	f.fake.fn = claude.run
	task := f.crewTask("Phát triển API", crew.ID)
	done := f.runToReview(task.ID)

	coder, tester, rev := f.fake.request(0), f.fake.request(1), f.fake.request(2)
	if coder.SessionID != "" || tester.SessionID != "" || tester.Prompt != "Kiểm thử: chạy test" {
		t.Fatalf("cụm được giao việc mở phiên riêng: %q %q %q", coder.SessionID, tester.SessionID, tester.Prompt)
	}
	if rev.SessionID != "phiên-1" || f.session(task.ID) != "phiên-1" {
		t.Fatalf("cụm nhận task tiếp tục phiên của mình: %q, task giữ %q", rev.SessionID, f.session(task.ID))
	}
	if done.ContextTokens != 30_000 {
		t.Fatalf("mức ngữ cảnh của task: %d", done.ContextTokens)
	}
}

// Bước được đặt chạy phiên riêng: mở một phiên của riêng nó, nhận kèm đề bài của task, và không đụng tới phiên chung của
// cụm. Bước sau nó nối lại phiên chung, task giữ phiên chung, mức ngữ cảnh của phiên riêng không tính vào task.
func TestCrewStepInItsOwnSession(t *testing.T) {
	f, _, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		calls := []struct{ agent, prompt string }{
			{"coder", "Bước 1: " + req.Prompt}, {"rev", "Bước 2: soát"}, {"coder", "Bước 3: sửa theo góp ý"}, {"rev", "Bước 4: soát lại"},
		}
		var last ClaudeTurn
		for i, c := range calls {
			var err error
			if last, err = f.e.CrewClaude(ctx, req.A2A.Token, c.agent, c.prompt, i+1); err != nil {
				return "", err
			}
		}
		return last.Text, nil
	})
	crew.Steps = []store.CrewStep{
		{Agent: "coder", Description: "Làm {yeu_cau}"}, {Agent: "rev", Description: "Soát", Fresh: true},
		{Agent: "coder", Description: "Sửa theo góp ý"}, {Agent: "rev", Description: "Soát lại", Fresh: true},
	}
	crew, err := f.st.SaveCrew(f.ctx, crew)
	if err != nil {
		t.Fatal(err)
	}
	claude := &crewClaudeFake{}
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if strings.Contains(req.Prompt, "soát") {
			// Phiên riêng của người soát đầy khác hẳn phiên chung, để thấy được nếu nó bị ghi nhầm vào task.
			claude.mu.Lock()
			claude.n++
			id := fmt.Sprintf("phiên-%d", claude.n)
			claude.mu.Unlock()
			u := runner.Usage{Input: 10, Turns: 1, Context: 5_000, ContextLimit: 200_000}
			sink.Usage(u)
			return runner.Result{Text: "có 2 lỗi", SessionID: id, Usage: u}, nil
		}
		return claude.run(ctx, req, sink)
	}
	task := f.crewTask("Phát triển API", crew.ID)
	done := f.runToReview(task.ID)

	write, review, fix, recheck := f.fake.request(0), f.fake.request(1), f.fake.request(2), f.fake.request(3)
	for _, r := range []runner.Request{review, recheck} {
		if r.SessionID != "" || !strings.HasPrefix(r.Prompt, crewBriefIntro) || !strings.Contains(r.Prompt, "đề bài") || strings.Contains(r.Prompt, crewHandoff) {
			t.Fatalf("bước chạy phiên riêng mở phiên mới và nhận kèm đề bài: phiên %q, lời giao %q", r.SessionID, r.Prompt)
		}
	}
	if !strings.HasSuffix(review.Prompt, crewBriefEnd+"Bước 2: soát") {
		t.Fatalf("việc của bước đứng sau đề bài: %q", review.Prompt)
	}
	if write.SessionID != "" || fix.SessionID != "phiên-1" || !strings.HasPrefix(fix.Prompt, crewHandoff) {
		t.Fatalf("bước sau bước chạy phiên riêng nối lại phiên chung: %q rồi %q", write.SessionID, fix.SessionID)
	}
	if f.session(task.ID) != "phiên-1" || done.ContextTokens != 30_000 {
		t.Fatalf("task giữ phiên chung và mức ngữ cảnh của phiên chung: %q, %d", f.session(task.ID), done.ContextTokens)
	}

	// Lần chạy sau cụm chỉ nhận ghi chú mới, nhưng bước chạy phiên riêng vẫn nhận đủ đề bài kèm ghi chú đó.
	f.say(task.ID, "đổi tên hàm thành chao")
	f.runToReview(task.ID)
	again := f.fake.request(5)
	if again.SessionID != "" || !strings.Contains(again.Prompt, "đề bài") || !strings.Contains(again.Prompt, "đổi tên hàm thành chao") {
		t.Fatalf("lần chạy sau, bước chạy phiên riêng: phiên %q, lời giao %q", again.SessionID, again.Prompt)
	}
	if first := f.fake.request(4); first.SessionID != "phiên-1" || f.session(task.ID) != "phiên-1" {
		t.Fatalf("lần chạy sau vẫn nối phiên chung: %q, task giữ %q", first.SessionID, f.session(task.ID))
	}
}
