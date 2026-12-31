package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// chainFixture dựng ba cụm: Dev-UAT giao được cho Kiểm thử; Kiểm thử giao được cho Triển khai và Dev-UAT;
// Triển khai giao được cho Dev-UAT. behave quyết định mỗi cụm làm gì khi được chạy.
func chainFixture(t *testing.T, behave func(ctx context.Context, f *fixture, crews map[string]store.Crew, req runner.Request, sink runner.Sink) (runner.Result, error)) (*fixture, map[string]store.Crew) {
	t.Helper()
	f, crewRunner, dev := crewFixture(t)
	f.e.SetA2AURL("http://127.0.0.1:7900/a2a/crews/")
	crews := map[string]store.Crew{}
	save := func(c store.Crew) store.Crew {
		saved, err := f.st.SaveCrew(f.ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		crews[saved.Name] = saved
		return saved
	}
	one := func(name, desc string, calls ...int64) store.Crew {
		return store.Crew{
			Name: name, Description: desc, ProviderID: dev.ProviderID, Model: "m2", Calls: calls,
			Agents: []store.CrewAgent{{Key: "a", Role: "Người làm " + name}},
			Steps:  []store.CrewStep{{Agent: "a", Description: "Làm {yeu_cau}"}},
		}
	}
	deploy := save(one("Triển khai", "", dev.ID))
	test := save(one("Kiểm thử", "Chạy test", deploy.ID, dev.ID))
	dev.Calls = []int64{test.ID}
	save(dev)
	crewRunner.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		return behave(ctx, f, crews, req, sink)
	}
	return f, crews
}

func TestCrewsDelegateAlongAChainWithinOneRun(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]runner.Request{}
	var refusals []string
	usage := map[string]runner.Usage{
		"Dev-UAT":    {Input: 400, Output: 100, Cost: 0.01, Turns: 2},
		"Kiểm thử":   {Input: 50, Cached: 7, Output: 10, Cost: 0.002, Turns: 1},
		"Triển khai": {Input: 5, Output: 1, Cost: 0.001, Turns: 1},
	}
	f, crews := chainFixture(t, func(ctx context.Context, f *fixture, crews map[string]store.Crew, req runner.Request, sink runner.Sink) (runner.Result, error) {
		name := req.Crew.Name
		mu.Lock()
		seen[name] = req
		mu.Unlock()
		sink.Event(runner.EventStep, "Bước 1/1 · Người làm")
		sink.Event(runner.EventSystem, "Bước 1 xong")
		text := name + " xong"
		refuse := func(target string, want string) {
			_, err := f.e.Delegate(f.ctx, req.A2A.Token, crews[target].ID, "việc")
			mu.Lock()
			defer mu.Unlock()
			if err == nil || !strings.Contains(err.Error(), want) {
				refusals = append(refusals, fmt.Sprintf("%s → %s: %v (cần lỗi chứa %q)", name, target, err, want))
			}
		}
		switch name {
		case "Dev-UAT":
			refuse("Triển khai", "không được phép giao việc")
			if _, err := f.e.Delegate(f.ctx, req.A2A.Token, crews["Kiểm thử"].ID, "  "); err == nil {
				refusals = append(refusals, "nội dung trống phải bị từ chối")
			}
			got, err := f.e.Delegate(f.ctx, req.A2A.Token, crews["Kiểm thử"].ID, "Hãy kiểm thử api.py")
			if err != nil {
				return runner.Result{}, err
			}
			text += " | " + got
		case "Kiểm thử":
			refuse("Dev-UAT", "đang chờ kết quả")
			got, err := f.e.Delegate(f.ctx, req.A2A.Token, crews["Triển khai"].ID, "Đưa lên UAT")
			if err != nil {
				return runner.Result{}, err
			}
			text += " | " + got
		}
		u := usage[name]
		sink.Usage(u)
		return runner.Result{Text: text, Usage: u}, nil
	})

	task := f.crewTask("Phát triển API", crews["Dev-UAT"].ID)
	f.runToReview(task.ID)
	if len(refusals) > 0 {
		t.Fatalf("các lần giao việc phải bị từ chối: %v", refusals)
	}

	top, mid, last := seen["Dev-UAT"], seen["Kiểm thử"], seen["Triển khai"]
	if top.A2A == nil || top.A2A.URL != "http://127.0.0.1:7900/a2a/crews" || len(top.A2A.Token) != 64 ||
		len(top.A2A.Peers) != 1 || top.A2A.Peers[0] != (runner.A2APeer{ID: crews["Kiểm thử"].ID, Name: "Kiểm thử", Description: "Chạy test"}) {
		t.Fatalf("cụm nhận task phải được cấp đúng cụm nó giao việc được: %+v", top.A2A)
	}
	// Kiểm thử được phép gọi cả Dev-UAT, nhưng Dev-UAT đang chờ nó nên không nằm trong danh sách.
	if mid.A2A == nil || len(mid.A2A.Peers) != 1 || mid.A2A.Peers[0].Name != "Triển khai" || mid.A2A.Peers[0].Description != "Người làm Triển khai" || mid.A2A.Token == top.A2A.Token {
		t.Fatalf("cụm ở giữa chuỗi: %+v", mid.A2A)
	}
	if last.A2A != nil {
		t.Fatalf("cụm thứ %d của chuỗi không được giao việc tiếp: %+v", maxCrewDepth, last.A2A)
	}
	if mid.Prompt != "Hãy kiểm thử api.py" || last.Prompt != "Đưa lên UAT" || mid.Workdir != f.project.RepoPath || last.Workdir != f.project.RepoPath {
		t.Fatalf("cụm được giao nhận đúng nội dung và làm trong thư mục làm việc của task: %q %q %q %q", mid.Prompt, last.Prompt, mid.Workdir, last.Workdir)
	}
	if mid.Model != "m2" || mid.BaseURL != "https://hub/v1" || mid.APIKey != "khoa" || mid.Crew.Agents[0].Role != "Người làm Kiểm thử" {
		t.Fatalf("cụm được giao chạy bằng provider và định nghĩa của chính nó: %+v", mid)
	}

	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.RunSucceeded || runs[0].InputTokens != 455 || runs[0].CachedTokens != 7 || runs[0].OutputTokens != 111 || runs[0].Turns != 4 {
		t.Fatalf("mức dùng của lần chạy phải gồm cả các cụm được giao việc: %+v", runs)
	}
	if got := f.waitFor(task.ID, store.StatusReview).Tokens; got != 455+111 {
		t.Fatalf("token của task: %d", got)
	}
	comments, _ := f.st.ListComments(f.ctx, task.ID, 0, store.AuthorAgent)
	if len(comments) != 1 || comments[0].Body != "Dev-UAT xong | Kiểm thử xong | Triển khai xong" {
		t.Fatalf("kết quả đi ngược chuỗi về cụm nhận task: %+v", comments)
	}

	events, _ := f.st.ListRunEvents(f.ctx, runs[0].ID, 0, 100)
	var log []string
	for _, ev := range events {
		log = append(log, ev.Kind+": "+strings.SplitN(ev.Content, "\n", 2)[0])
	}
	joined := strings.Join(log, "\n")
	for _, want := range []string{
		"step: Bước 1/1 · Người làm",
		"system: Cụm Dev-UAT giao việc cho cụm Kiểm thử (A2A):",
		"step: Cụm Kiểm thử · Bước 1/1 · Người làm",
		"system: Cụm Kiểm thử · Bước 1 xong",
		"system: Cụm Kiểm thử giao việc cho cụm Triển khai (A2A):",
		"step: Cụm Triển khai · Bước 1/1 · Người làm",
		"system: Cụm Triển khai đã trả kết quả cho cụm Kiểm thử · 6 token",
		"system: Cụm Kiểm thử đã trả kết quả cho cụm Dev-UAT · 66 token", // gồm cả 6 token của cụm Triển khai
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log thiếu dòng %q:\n%s", want, joined)
		}
	}

	// Chạy xong thì token hết hiệu lực.
	f.e.mu.Lock()
	open := len(f.e.scopes)
	f.e.mu.Unlock()
	if _, err := f.e.Delegate(f.ctx, top.A2A.Token, crews["Kiểm thử"].ID, "việc"); !errors.Is(err, ErrNoScope) || open != 0 {
		t.Fatalf("token của lần chạy đã xong: %v, còn %d quyền chưa thu hồi", err, open)
	}
}

func TestDelegatedCrewCountsTowardCapsAndFailuresComeBack(t *testing.T) {
	var mu sync.Mutex
	var answers []string
	f, crews := chainFixture(t, func(ctx context.Context, f *fixture, crews map[string]store.Crew, req runner.Request, sink runner.Sink) (runner.Result, error) {
		switch req.Crew.Name {
		case "Dev-UAT":
			_, err := f.e.Delegate(f.ctx, req.A2A.Token, crews["Kiểm thử"].ID, req.Prompt)
			mu.Lock()
			answers = append(answers, fmt.Sprint(err))
			mu.Unlock()
			if ctx.Err() != nil { // lần chạy bị dừng: tiến trình thật của cụm cũng bị tắt ở đây
				return runner.Result{}, context.Cause(ctx)
			}
			u := runner.Usage{Input: 100, Turns: 1}
			sink.Usage(u)
			return runner.Result{Text: "Dev-UAT xong", Usage: u}, nil
		default:
			if strings.Contains(req.Prompt, "hỏng") {
				return runner.Result{Usage: runner.Usage{Input: 20, Turns: 1}}, errors.New("model từ chối")
			}
			return blocks(600)(ctx, req, sink)
		}
	})

	// Cụm được giao báo lỗi: bên gọi nhận lỗi và vẫn làm tiếp; token đã tốn vẫn được tính.
	broken, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: "việc hỏng", Assignee: store.AssigneeCrew, ProjectID: f.project.ID, CrewID: crews["Dev-UAT"].ID}})
	if err != nil {
		t.Fatal(err)
	}
	f.runToReview(broken.ID)
	runs, _ := f.st.ListRuns(f.ctx, broken.ID)
	if len(answers) != 1 || !strings.Contains(answers[0], "Cụm Kiểm thử không hoàn thành việc được giao: model từ chối") || runs[0].InputTokens != 120 {
		t.Fatalf("lỗi của cụm được giao: %v, lần chạy %+v", answers, runs[0])
	}

	// Cụm được giao tiêu quá trần của task: cả lần chạy dừng.
	set := store.DefaultSettings()
	set.TaskTokenCap = 500
	f.st.SaveSettings(f.ctx, set)
	task := f.crewTask("tốn token", crews["Dev-UAT"].ID)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	failed := f.waitFor(task.ID, store.StatusFailed)
	runs, _ = f.st.ListRuns(f.ctx, task.ID)
	if failed.Error != errTaskCap.Error() || runs[0].Status != store.RunFailed || runs[0].InputTokens < 600 {
		t.Fatalf("task=%+v runs=%+v", failed, runs)
	}
}

func TestDelegationCountIsLimitedPerRun(t *testing.T) {
	var last error
	done := 0
	f, crews := chainFixture(t, func(ctx context.Context, f *fixture, crews map[string]store.Crew, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if req.Crew.Name == "Dev-UAT" {
			for i := 0; i < maxDelegations+1; i++ {
				if _, last = f.e.Delegate(f.ctx, req.A2A.Token, crews["Kiểm thử"].ID, "việc"); last == nil {
					done++
				}
			}
		}
		return runner.Result{Text: "xong"}, nil
	})
	f.runToReview(f.crewTask("giao liên tục", crews["Dev-UAT"].ID).ID)
	if done != maxDelegations || last == nil || !strings.Contains(last.Error(), "không giao thêm được nữa") {
		t.Fatalf("giao được %d lần, lỗi cuối: %v", done, last)
	}
}

func TestCrewWithoutA2AAddressGetsNoPeers(t *testing.T) {
	var got *runner.A2ASpec
	f, crews := chainFixture(t, func(_ context.Context, _ *fixture, _ map[string]store.Crew, req runner.Request, _ runner.Sink) (runner.Result, error) {
		got = req.A2A
		return runner.Result{Text: "xong"}, nil
	})
	f.e.SetA2AURL("")
	f.runToReview(f.crewTask("không có địa chỉ", crews["Dev-UAT"].ID).ID)
	if got != nil {
		t.Fatalf("không có địa chỉ A2A thì cụm chạy một mình: %+v", got)
	}
	if _, err := f.e.Delegate(f.ctx, "token-la", crews["Kiểm thử"].ID, "việc"); !errors.Is(err, ErrNoScope) {
		t.Fatalf("token lạ: %v", err)
	}
}

// claudeCrewFixture đổi cụm Dev-UAT sang provider Claude Code. Runner giả của cụm đóng vai tiến trình CrewAI: mỗi bước
// gọi về engine để chạy Claude Code (runner giả f.fake).
func claudeCrewFixture(t *testing.T, steps func(ctx context.Context, f *fixture, req runner.Request) (string, error)) (*fixture, *fakeRunner, store.Crew) {
	t.Helper()
	f, crewRunner, crew := crewFixture(t)
	f.e.SetA2AURL("http://127.0.0.1:7900/a2a/crews")
	f.e.SetCrewClaudeURL("http://127.0.0.1:7900/api/crew-runs/claude")
	crew.ProviderID, crew.Model = f.provider.ID, "sonnet"
	crew, err := f.st.SaveCrew(f.ctx, crew)
	if err != nil {
		t.Fatal(err)
	}
	crewRunner.fn = func(ctx context.Context, req runner.Request, _ runner.Sink) (runner.Result, error) {
		text, err := steps(ctx, f, req)
		return runner.Result{Text: text}, err // tiến trình của cụm không tự báo mức dùng: Claude Code do engine chạy
	}
	return f, crewRunner, crew
}

func TestCrewRunsEachStepWithClaudeCode(t *testing.T) {
	var refusals []string
	f, crewRunner, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		token := req.A2A.Token
		if _, err := f.e.CrewClaude(ctx, token, "khong-co", "việc", 0); err == nil || !strings.Contains(err.Error(), "không có agent") {
			refusals = append(refusals, fmt.Sprint("agent lạ: ", err))
		}
		if _, err := f.e.CrewClaude(ctx, token, "coder", "  ", 0); err == nil {
			refusals = append(refusals, "đề bài trống phải bị từ chối")
		}
		first, err := f.e.CrewClaude(ctx, token, "coder", "Bước 1: viết code", 0)
		if err != nil {
			return "", err
		}
		second, err := f.e.CrewClaude(ctx, token, "rev", "Bước 2: review", 0)
		if err != nil {
			return "", err
		}
		if first.Usage.Input != 100 || second.Usage.Turns != 1 {
			refusals = append(refusals, fmt.Sprintf("mức dùng trả về cho từng bước: %+v %+v", first.Usage, second.Usage))
		}
		return first.Text + " | " + second.Text, nil
	})
	task := f.crewTask("Phát triển API", crew.ID)
	f.runToReview(task.ID)
	if len(refusals) > 0 {
		t.Fatal(refusals)
	}

	top := crewRunner.request(0)
	if top.CrewClaudeURL != "http://127.0.0.1:7900/api/crew-runs/claude" || top.A2A == nil || len(top.A2A.Peers) != 0 || top.BaseURL != "" || top.Model != "sonnet" {
		t.Fatalf("yêu cầu gửi tiến trình của cụm: %+v", top)
	}
	if f.fake.count() != 2 {
		t.Fatalf("mỗi bước là một lần gọi Claude Code: %d lần", f.fake.count())
	}
	coder, rev := f.fake.request(0), f.fake.request(1)
	if coder.Prompt != "Bước 1: viết code" || coder.Workdir != f.project.RepoPath || coder.Model != "sonnet" || coder.SessionID != "" || coder.MCPConfig != "" {
		t.Fatalf("phiên của agent thứ nhất: %+v", coder)
	}
	// Cài đặt mặc định cho Claude Code dùng mọi tool; agent chỉ có quyền đọc và ghi nên không có lệnh shell.
	if got := strings.Join(coder.Tools, ","); got != "Read,Glob,Grep,Edit,Write,NotebookEdit,WebSearch,WebFetch" {
		t.Fatalf("tool của agent đọc + ghi: %s", got)
	}
	if got := strings.Join(rev.Tools, ","); got != "Read,Glob,Grep,WebSearch,WebFetch" || rev.Model != "m2" {
		t.Fatalf("agent review chỉ đọc và dùng model riêng: %s, %s", got, rev.Model)
	}
	// Bước sau mở lại phiên của bước trước, và được báo là nó đang nhận vai mới trong phiên đó.
	if rev.SessionID != "phiên-1" || rev.Prompt != crewHandoff+"Bước 2: review" {
		t.Fatalf("bước thứ hai phải nối tiếp phiên của bước thứ nhất: phiên %q, lời giao %q", rev.SessionID, rev.Prompt)
	}

	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.RunSucceeded || runs[0].ProviderName != "cụm Dev-UAT" || runs[0].InputTokens != 200 || runs[0].Turns != 2 || runs[0].Cost != 0.5 {
		t.Fatalf("mức dùng của lần chạy là tổng các phiên Claude Code: %+v", runs)
	}
	comments, _ := f.st.ListComments(f.ctx, task.ID, 0, store.AuthorAgent)
	if len(comments) != 1 || comments[0].Body != "Đã ghi out.txt | Đã ghi out.txt" {
		t.Fatalf("kết quả: %+v", comments)
	}
	if session, data, _ := f.st.TaskSession(f.ctx, task.ID); session != "phiên-1" || data != "" {
		t.Fatalf("phiên của bước cuối được lưu vào task để lần chạy sau nối tiếp: %q %q", session, data)
	}
	if _, err := f.e.CrewClaude(f.ctx, top.A2A.Token, "coder", "việc", 0); !errors.Is(err, ErrNoScope) {
		t.Fatalf("token của lần chạy đã xong: %v", err)
	}
}

func TestClaudeCodeStepFailureAndCapStopTheCrew(t *testing.T) {
	f, _, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		turn, err := f.e.CrewClaude(ctx, req.A2A.Token, "coder", "việc", 0)
		return turn.Text, err
	})
	f.fake.fn = func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
		return runner.Result{Usage: runner.Usage{Input: 30, Turns: 1}}, errors.New("claude báo lỗi: hết lượt")
	}
	broken := f.crewTask("bước lỗi", crew.ID)
	f.enqueue(broken.ID)
	f.e.Tick(f.ctx)
	failed := f.waitFor(broken.ID, store.StatusFailed)
	runs, _ := f.st.ListRuns(f.ctx, broken.ID)
	if !strings.Contains(failed.Error, "Claude Code không hoàn thành bước của agent Lập trình viên: claude báo lỗi: hết lượt") || runs[0].InputTokens != 30 {
		t.Fatalf("task=%+v runs=%+v", failed, runs)
	}

	set := store.DefaultSettings()
	set.TaskTokenCap = 500
	f.st.SaveSettings(f.ctx, set)
	f.fake.fn = blocks(600)
	capped := f.crewTask("tốn token", crew.ID)
	f.enqueue(capped.ID)
	f.e.Tick(f.ctx)
	if failed := f.waitFor(capped.ID, store.StatusFailed); failed.Error != errTaskCap.Error() {
		t.Fatalf("phiên Claude Code của cụm phải chịu trần token: %+v", failed)
	}
}

func TestOpenAICrewCannotRunClaudeCodeSteps(t *testing.T) {
	var got error
	f, crews := chainFixture(t, func(ctx context.Context, f *fixture, crews map[string]store.Crew, req runner.Request, _ runner.Sink) (runner.Result, error) {
		_, got = f.e.CrewClaude(ctx, req.A2A.Token, "coder", "việc", 0)
		return runner.Result{Text: "xong"}, nil
	})
	f.runToReview(f.crewTask("cụm chuẩn OpenAI", crews["Dev-UAT"].ID).ID)
	if got == nil || !strings.Contains(got.Error(), "không chạy bằng Claude Code") || f.fake.count() != 0 {
		t.Fatalf("lỗi: %v, Claude Code chạy %d lần", got, f.fake.count())
	}
}
