package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// says trả về hành vi agent: không sửa file, chỉ trả lời bằng text.
func says(text string) func(context.Context, runner.Request, runner.Sink) (runner.Result, error) {
	return func(_ context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		u := runner.Usage{Input: 10, Turns: 1}
		sink.Usage(u)
		return runner.Result{Text: text, SessionID: "phiên-1", Usage: u}, nil
	}
}

func (f *fixture) create(fields store.TaskFields, deps ...int64) store.Task {
	f.t.Helper()
	if store.Automated(fields.Assignee) {
		fields.ProjectID, fields.ProviderID, fields.Model = f.project.ID, f.provider.ID, "haiku"
	}
	task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: fields, DependsOn: deps})
	if err != nil {
		f.t.Fatal(err)
	}
	return task
}

// Task ở cột cần làm không tự chạy; tới giờ bắt đầu thì task của agent chạy, task của người sang đang làm.
func TestStartTimeMovesTasksOutOfTodo(t *testing.T) {
	f := setup(t)
	now := time.Date(2027, 3, 1, 9, 0, 0, 0, time.Local)
	f.e.now = func() time.Time { return now }
	at := func(d time.Duration) int64 { return now.Add(d).UnixMilli() }

	idle := f.create(store.TaskFields{Title: "Không hẹn giờ", Assignee: store.AssigneeAgent})
	later := f.create(store.TaskFields{Title: "Hẹn 10 giờ", Assignee: store.AssigneeAgent, StartAt: at(time.Hour)})
	mine := f.create(store.TaskFields{Title: "Việc của tôi", StartAt: at(-2 * time.Hour)})
	missed := f.create(store.TaskFields{Title: "Lỡ giờ khi workbench tắt", Assignee: store.AssigneeAgent, StartAt: at(-24 * time.Hour)})
	after := f.create(store.TaskFields{Title: "Việc của tôi, sau việc của agent", Assignee: store.AssigneeMe, StartAt: at(-time.Hour)}, later.ID)

	f.e.Tick(f.ctx)
	f.waitFor(missed.ID, store.StatusReview)
	if got, _ := f.st.GetTask(f.ctx, mine.ID); got.Status != store.StatusDoing || got.Assignee != store.AssigneeMe {
		t.Fatalf("task của người tới giờ phải sang đang làm và về tay bạn: %+v", got)
	}
	for _, id := range []int64{idle.ID, later.ID, after.ID} {
		if f.status(id) != store.StatusTodo {
			t.Fatalf("task #%d phải còn ở cần làm, đang là %s", id, f.status(id))
		}
	}
	if f.fake.count() != 1 {
		t.Fatalf("chỉ task tới giờ được chạy, đã chạy %d lần", f.fake.count())
	}
	runs, _ := f.st.ListRuns(f.ctx, missed.ID)
	if len(runs) != 1 || runs[0].Cause != "start" {
		t.Fatalf("lý do chạy phải là tới giờ bắt đầu: %+v", runs)
	}

	// Bạn kéo task về cần làm: giờ đã kích hoạt rồi nên không tự bật lại.
	if err := f.e.Move(f.ctx, mine.ID, store.StatusTodo); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	if f.status(mine.ID) != store.StatusTodo {
		t.Fatal("task đã kéo về cần làm không được tự bắt đầu lại")
	}

	// Tới 10 giờ: task hẹn giờ chạy. Task của người chờ nó nên vẫn đứng yên dù giờ của mình đã qua.
	now = now.Add(time.Hour)
	f.e.Tick(f.ctx)
	f.waitFor(later.ID, store.StatusReview)
	f.e.Tick(f.ctx)
	if f.status(after.ID) != store.StatusTodo {
		t.Fatal("task phải chờ task trước xong dù đã tới giờ")
	}
	if err := f.e.Accept(f.ctx, later.ID); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	if f.status(after.ID) != store.StatusDoing || f.status(idle.ID) != store.StatusTodo {
		t.Fatalf("sau khi task trước xong: #%d là %s, task không hẹn giờ là %s", after.ID, f.status(after.ID), f.status(idle.ID))
	}
}

// Duyệt plan trước: lần chạy đầu agent chỉ có tool đọc và trả về plan; bạn góp ý thì lập lại, duyệt thì mới làm thật.
func TestPlanFirstWaitsForApproval(t *testing.T) {
	f := setup(t)
	f.fake.fn = says("Plan: sửa file a rồi chạy test.")
	task := f.create(store.TaskFields{Title: "Thêm API", Prompt: "đề bài", Assignee: store.AssigneeAgent, PlanFirst: true})

	refused(t, f.e.ApprovePlan(f.ctx, task.ID), "không có plan nào")
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	got := f.waitFor(task.ID, store.StatusWaiting)
	if got.WaitingFor != store.WaitPlan || got.PlanApproved {
		t.Fatalf("chạy xong bước lập plan: %+v", got)
	}
	req := f.fake.request(0)
	if !slices.Equal(req.Tools, runner.PlanTools(true, false)) || !req.ReadOnly || req.Chrome || len(req.MCPServers) != 0 || len(req.ExtraTools) != 0 {
		t.Fatalf("bước lập plan chỉ được có tool đọc: %+v", req)
	}
	if !strings.HasSuffix(req.Prompt, planFooter) || strings.Contains(req.Prompt, "Không cần commit") {
		t.Fatalf("lời mở đầu của bước lập plan: %q", req.Prompt)
	}
	comments, _ := f.st.ListComments(f.ctx, task.ID, 0, store.AuthorAgent)
	if len(comments) != 1 || comments[0].Body != "Plan: sửa file a rồi chạy test." {
		t.Fatalf("plan phải nằm trong phần trao đổi: %+v", comments)
	}
	refused(t, f.e.Accept(f.ctx, task.ID), "chờ duyệt")

	// Góp ý: agent lập lại plan trong cùng phiên, vẫn chỉ có tool đọc.
	f.fake.fn = says("Plan mới: thêm cả test.")
	f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "nhớ thêm test", nil)
	if err := f.e.Enqueue(f.ctx, task.ID, "comment"); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	deadline := time.Now().Add(10 * time.Second)
	for f.fake.count() < 2 || f.status(task.ID) != store.StatusWaiting {
		if time.Now().After(deadline) {
			t.Fatalf("chờ lần lập plan thứ hai: %s", f.status(task.ID))
		}
		time.Sleep(10 * time.Millisecond)
	}
	req = f.fake.request(1)
	if req.SessionID != "phiên-1" || req.Tools == nil || req.Prompt != "nhớ thêm test"+planResumeNote {
		t.Fatalf("lập lại plan: %+v", req)
	}

	// Duyệt: lần chạy sau nối phiên cũ, có đủ tool và được làm thật.
	f.fake.fn = writes("api.go", "package api\n", 20)
	if err := f.e.ApprovePlan(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	done := f.waitFor(task.ID, store.StatusReview)
	if !done.PlanApproved || done.WaitingFor != "" {
		t.Fatalf("sau khi duyệt plan: %+v", done)
	}
	req = f.fake.request(2)
	if req.Tools != nil || req.ReadOnly || req.SessionID != "phiên-1" || req.Prompt != planApproved+promptFooter {
		t.Fatalf("lần chạy sau khi duyệt: %+v", req)
	}
	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 3 || runs[2].Cause != "plan" {
		t.Fatalf("các lần chạy: %+v", runs)
	}
	if done.Worktree != "" || !testutil.Exists(filepath.Join(f.project.RepoPath, "api.go")) {
		t.Fatal("sau khi duyệt, agent phải ghi được file")
	}
}

// Phiên lập plan không nối lại được: lần chạy sau khi duyệt nhận lại đề bài kèm plan đã duyệt.
func TestApprovedPlanIsRestatedInFreshSession(t *testing.T) {
	f := setup(t)
	f.fake.fn = says("Plan: ba bước.")
	task := f.create(store.TaskFields{Title: "Việc", Prompt: "đề bài", Assignee: store.AssigneeAgent, PlanFirst: true})
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusWaiting)
	f.st.SetTaskSession(f.ctx, task.ID, "", "")

	f.fake.fn = writes("x.txt", "x\n", 5)
	if err := f.e.ApprovePlan(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	want := "Việc\n\nđề bài\n\nKế hoạch dưới đây đã được người giao việc duyệt, hãy làm theo:\nPlan: ba bước." + promptFooter
	if got := f.fake.request(1).Prompt; got != want {
		t.Fatalf("lời mở đầu phiên mới sau khi duyệt:\n%q\nmuốn:\n%q", got, want)
	}
}

// Agent cần hỏi: lần chạy dừng ở trạng thái chờ bạn thay vì chờ duyệt; bạn trả lời bằng bình luận rồi agent chạy tiếp.
func TestAgentQuestionWaitsForAnswer(t *testing.T) {
	for text, want := range map[string]bool{
		"Đã xong.":                              false,
		"Tôi cần hỏi thêm vài điều.":            false,
		"Chưa rõ.\nCẦN HỎI: dùng bảng nào?":     true,
		"- **Cần hỏi:** dùng bảng nào?":         true,
		"> cần hỏi : schema nào?\nphần còn lại": true,
	} {
		if asksUser(text) != want {
			t.Errorf("asksUser(%q) phải là %v", text, want)
		}
	}

	f := setup(t)
	f.fake.fn = says("Thiếu thông tin.\nCẦN HỎI: API trả về JSON hay XML?")
	task := f.task("Viết API")
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	got := f.waitFor(task.ID, store.StatusWaiting)
	if got.WaitingFor != store.WaitQuestion {
		t.Fatalf("agent hỏi: %+v", got)
	}
	if st, _ := f.e.Status(f.ctx); st.Review != 1 {
		t.Fatalf("task đang chờ bạn phải được đếm: %+v", st)
	}

	f.fake.fn = writes("api.go", "package api\n", 10)
	f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "JSON", nil)
	if err := f.e.Enqueue(f.ctx, task.ID, "comment"); err != nil {
		t.Fatal(err)
	}
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	if req := f.fake.request(1); req.Prompt != "JSON" || req.SessionID != "phiên-1" {
		t.Fatalf("agent phải nhận câu trả lời trong cùng phiên: %+v", req)
	}

	// Bỏ một task đang chờ bạn thì được.
	other := f.task("Việc khác")
	f.fake.fn = says("CẦN HỎI: làm gì?")
	f.enqueue(other.ID)
	f.e.Tick(f.ctx)
	f.waitFor(other.ID, store.StatusWaiting)
	if err := f.e.Discard(f.ctx, other.ID); err != nil || f.status(other.ID) != store.StatusDiscarded {
		t.Fatalf("bỏ task đang chờ: %v", err)
	}
}

// Tự nhận kết quả: chạy xong là task xong luôn, nên task chạy sau nó bắt đầu được mà không cần bạn bấm.
func TestAutoAcceptRunsAChainUnattended(t *testing.T) {
	f := setup(t)
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		name := "một.txt"
		if testutil.Exists(filepath.Join(req.Workdir, "một.txt")) {
			name = "hai.txt" // task sau thấy kết quả của task trước ngay trong thư mục dự án
		}
		return writes(name, "x\n", 10)(ctx, req, sink)
	}
	first := f.create(store.TaskFields{Title: "Bước một", Assignee: store.AssigneeAgent, AutoAccept: true})
	second := f.create(store.TaskFields{Title: "Bước hai", Assignee: store.AssigneeAgent}, first.ID)
	f.enqueue(second.ID)
	f.enqueue(first.ID)
	f.e.Tick(f.ctx)
	f.waitFor(first.ID, store.StatusDone)
	if !testutil.Exists(filepath.Join(f.repo, "một.txt")) {
		t.Fatal("kết quả của task trước phải nằm trong thư mục dự án")
	}
	f.e.Tick(f.ctx)
	f.waitFor(second.ID, store.StatusReview)
	if !testutil.Exists(filepath.Join(f.repo, "hai.txt")) {
		t.Fatal("task sau phải chạy trên code đã có kết quả của task trước")
	}

	// Task cũ còn worktree riêng: không merge được thì task ở lại chờ duyệt kèm lý do, không mất kết quả.
	// Trong lúc agent làm, repo chính có thêm một commit đụng cùng file.
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		testutil.Write(t, filepath.Join(f.repo, "xung-dot.txt"), "của người\n")
		testutil.Git(t, f.repo, "add", "-A")
		testutil.Git(t, f.repo, "commit", "-m", "xung đột")
		return writes("xung-dot.txt", "của agent\n", 10)(ctx, req, sink)
	}
	clash := f.create(store.TaskFields{Title: "Sẽ xung đột", Assignee: store.AssigneeAgent, AutoAccept: true})
	f.withWorktree(clash.ID)
	f.enqueue(clash.ID)
	f.e.Tick(f.ctx)
	deadline := time.Now().Add(15 * time.Second)
	for {
		got, _ := f.st.GetTask(f.ctx, clash.ID)
		if got.Status == store.StatusReview && got.Error != "" {
			if !strings.Contains(got.Error, "Không tự nhận được kết quả") || got.Worktree == "" {
				t.Fatalf("task không merge được: %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("chờ task xung đột: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSetDepsRejectsCyclesAndBusyTasks(t *testing.T) {
	f := setup(t)
	a := f.own("A", store.AssigneeMe)
	b := f.own("B", store.AssigneeMe, a.ID)
	c := f.own("C", store.AssigneeMe, b.ID)

	refused(t, f.e.SetDeps(f.ctx, a.ID, []int64{a.ID}), "chính nó")
	refused(t, f.e.SetDeps(f.ctx, a.ID, []int64{c.ID}), "không thể chờ ngược lại")
	refused(t, f.e.SetDeps(f.ctx, a.ID, []int64{999}), "không tồn tại")
	if err := f.e.SetDeps(f.ctx, c.ID, []int64{a.ID, b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetTask(f.ctx, c.ID); !slices.Equal(got.DependsOn, []int64{a.ID, b.ID}) {
		t.Fatalf("phụ thuộc mới: %v", got.DependsOn)
	}
	if err := f.e.SetDeps(f.ctx, c.ID, nil); err != nil {
		t.Fatal(err)
	}
	if blocked, _ := f.e.Blocked(f.ctx, mustTask(f, c.ID)); len(blocked) != 0 {
		t.Fatalf("đã bỏ phụ thuộc mà vẫn bị chặn: %v", blocked)
	}

	f.fake.fn = blocks(5)
	busy := f.task("Đang chạy")
	f.enqueue(busy.ID)
	refused(t, f.e.SetDeps(f.ctx, busy.ID, []int64{a.ID}), "hàng chờ hoặc đang chạy")
	// Gửi lại đúng danh sách đang có thì không coi là thay đổi, kể cả với task đã đóng.
	f.e.Move(f.ctx, a.ID, store.StatusDone)
	if err := f.e.SetDeps(f.ctx, a.ID, nil); err != nil {
		t.Fatalf("không đổi gì trên task đã đóng: %v", err)
	}
	refused(t, f.e.SetDeps(f.ctx, a.ID, []int64{b.ID}), "đã đóng")
}

func mustTask(f *fixture, id int64) store.Task {
	f.t.Helper()
	task, err := f.st.GetTask(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return task
}

// Skill và MCP server của task tới được phiên Claude Code, và skill không lọt vào kết quả của task.
func TestTaskSkillsAndMCPReachClaudeCode(t *testing.T) {
	f := setup(t)
	if _, err := f.e.Skills().Save("viet-api", "Cách viết API ở đây", "Bước 1: đọc code.", true); err != nil {
		t.Fatal(err)
	}
	mcp, err := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "oracle", Kind: store.MCPStdio, Command: "npx", Args: []string{"-y", "pkg"}, Vars: map[string]string{"TOKEN": "bí mật"}})
	if err != nil {
		t.Fatal(err)
	}
	web, _ := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "web", Kind: store.MCPHTTP, URL: "https://x/mcp", Vars: map[string]string{"Authorization": "Bearer t"}})
	set := store.DefaultSettings()
	set.ClaudeExtraTools, set.ClaudeDeniedTools = "Bash(git log *)", "WebSearch, Bash(rm *)"
	f.st.SaveSettings(f.ctx, set)

	var seen string
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		raw, _ := os.ReadFile(filepath.Join(req.Workdir, ".claude", "skills", "viet-api", "SKILL.md"))
		seen = string(raw)
		return writes("api.go", "package api\n", 10)(ctx, req, sink)
	}
	task := f.create(store.TaskFields{
		Title: "Viết API", Prompt: "đề bài", Assignee: store.AssigneeAgent,
		MCP: store.IDList([]int64{mcp.ID, web.ID, 999}), Skills: store.NameList([]string{"viet-api", "da-xoa"}), SkillsMust: true,
	})
	got := f.runToReview(task.ID)

	if !strings.Contains(seen, "Bước 1: đọc code.") {
		t.Fatalf("trong lúc chạy, skill phải nằm trong .claude/skills của thư mục dự án: %q", seen)
	}
	if got.Worktree != "" || testutil.Exists(filepath.Join(f.project.RepoPath, ".claude")) {
		t.Fatal("skill phải được gỡ khỏi thư mục dự án sau lần chạy")
	}
	if diff, _ := f.e.Diff(f.ctx, task.ID); strings.Contains(diff.Patch, "SKILL.md") || !strings.Contains(diff.Patch, "api.go") {
		t.Fatalf("skill không được nằm trong kết quả của task:\n%s", diff.Stat)
	}
	req := f.fake.request(0)
	if !strings.Contains(req.Prompt, "Skill có sẵn cho task này (gọi bằng tool Skill):\n- viet-api: Cách viết API ở đây\nBắt buộc dùng các skill trên") {
		t.Fatalf("đề bài phải nhắc tới skill: %q", req.Prompt)
	}
	if !slices.Equal(req.ExtraTools, []string{"Bash(git log *)", "Skill"}) || !slices.Equal(req.DeniedTools, []string{"WebSearch", "Bash(rm *)"}) || req.Tools != nil {
		t.Fatalf("tool cấp thêm và tool cấm: %+v / %+v", req.ExtraTools, req.DeniedTools)
	}
	if len(req.MCPServers) != 2 || req.MCPServers[0].Name != "oracle" || req.MCPServers[0].Config["command"] != "npx" ||
		req.MCPServers[0].Config["env"].(map[string]string)["TOKEN"] != "bí mật" ||
		req.MCPServers[1].Config["type"] != "http" || req.MCPServers[1].Config["headers"].(map[string]string)["Authorization"] != "Bearer t" {
		t.Fatalf("MCP server gửi cho Claude Code: %+v", req.MCPServers)
	}
	events, _ := f.st.ListRunEvents(f.ctx, mustRun(f, task.ID).ID, 0, 100)
	var log []string
	for _, ev := range events {
		log = append(log, ev.Content)
	}
	joined := strings.Join(log, "\n")
	for _, want := range []string{"MCP server #999 mà task chọn không còn nữa", "MCP server được cấp cho lần chạy: oracle, web.", "Skill được nạp cho lần chạy: viet-api.", "Skill da-xoa: không còn trong thư viện skill."} {
		if !strings.Contains(joined, want) {
			t.Errorf("log lần chạy thiếu %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "bí mật") {
		t.Fatal("giá trị bí mật của MCP server không được ghi vào log")
	}
	if req.MCPServers[0].Tools != nil || req.MCPServers[0].Hidden != nil {
		t.Fatalf("task không chọn riêng tool thì dùng mọi tool: %+v", req.MCPServers[0])
	}
}

// Task chọn riêng vài tool của một MCP server: phiên Claude Code chỉ được cấp các tool đó, và các tool còn lại mà
// workbench biết tên bị giấu khỏi phiên.
func TestTaskUsesOnlyChosenMCPTools(t *testing.T) {
	f := setup(t)
	k8s, _ := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "k8s", Kind: store.MCPStdio, Command: "npx"})
	if _, err := f.st.SetMCPTools(f.ctx, k8s.ID, []store.MCPTool{{Name: "pods_list"}, {Name: "pods_delete"}, {Name: "logs_get"}}); err != nil {
		t.Fatal(err)
	}
	jira, _ := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "jira", Kind: store.MCPHTTP, URL: "https://j/mcp"}) // chưa hỏi danh sách tool
	web, _ := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "web", Kind: store.MCPHTTP, URL: "https://x/mcp"})
	f.fake.fn = writes("a.txt", "x\n", 10)
	task := f.create(store.TaskFields{
		Title: "Xem pod", Prompt: "đề bài", Assignee: store.AssigneeAgent, MCP: store.IDList([]int64{k8s.ID, jira.ID, web.ID}),
		MCPTools: store.ToolPick{k8s.ID: {"pods_list", "da_bi_go"}, jira.ID: {"issue_get"}}.String(),
	})
	f.runToReview(task.ID)

	req := f.fake.request(0)
	if len(req.MCPServers) != 3 {
		t.Fatalf("MCP server của lần chạy: %+v", req.MCPServers)
	}
	if s := req.MCPServers[0]; s.Name != "k8s" || !slices.Equal(s.Tools, []string{"da_bi_go", "pods_list"}) || !slices.Equal(s.Hidden, []string{"pods_delete", "logs_get"}) {
		t.Fatalf("k8s: %+v", s)
	}
	if s := req.MCPServers[1]; s.Name != "jira" || !slices.Equal(s.Tools, []string{"issue_get"}) || len(s.Hidden) != 0 {
		t.Fatalf("jira: %+v", s)
	}
	if s := req.MCPServers[2]; s.Name != "web" || s.Tools != nil || s.Hidden != nil {
		t.Fatalf("web: %+v", s)
	}
	events, _ := f.st.ListRunEvents(f.ctx, mustRun(f, task.ID).ID, 0, 100)
	var log []string
	for _, ev := range events {
		log = append(log, ev.Content)
	}
	joined := strings.Join(log, "\n")
	if !strings.Contains(joined, "MCP server được cấp cho lần chạy: k8s (2/3 tool), jira (1 tool được chọn; chưa có danh sách tool của server nên các tool khác chưa được giấu khỏi agent), web.") {
		t.Fatalf("log lần chạy:\n%s", joined)
	}
}

func mustRun(f *fixture, taskID int64) store.Run {
	f.t.Helper()
	runs, err := f.st.ListRuns(f.ctx, taskID)
	if err != nil || len(runs) == 0 {
		f.t.Fatalf("task #%d chưa có lần chạy nào (%v)", taskID, err)
	}
	return runs[len(runs)-1]
}

func TestOpenFolders(t *testing.T) {
	f := setup(t)
	var opened []string
	f.e.SetOpener(func(path string) error {
		opened = append(opened, path)
		return nil
	})
	task := f.task("Việc")
	refused(t, second(f.e.OpenTaskFolder(f.ctx, task.ID, true)), "không có thư mục làm việc riêng")
	if path, err := f.e.OpenTaskFolder(f.ctx, task.ID, false); err != nil || path != f.project.RepoPath {
		t.Fatalf("mở repo của task: %q %v", path, err)
	}
	// Task tạo từ bản workbench cũ còn worktree riêng thì mở được worktree đó.
	got := f.withWorktree(f.task("Việc cũ").ID)
	if path, err := f.e.OpenTaskFolder(f.ctx, got.ID, true); err != nil || path != got.Worktree {
		t.Fatalf("mở worktree: %q %v", path, err)
	}
	if path, err := f.e.OpenProjectFolder(f.ctx, f.project.ID); err != nil || path != f.project.RepoPath {
		t.Fatalf("mở project: %q %v", path, err)
	}
	if !slices.Equal(opened, []string{f.project.RepoPath, got.Worktree, f.project.RepoPath}) {
		t.Fatalf("các thư mục đã mở: %v", opened)
	}
	loose := f.own("Không có project", store.AssigneeMe)
	refused(t, second(f.e.OpenTaskFolder(f.ctx, loose.ID, false)), "chưa gắn với project")
	gone, _ := f.st.CreateProject(f.ctx, "mất", filepath.Join(t.TempDir(), "khong-co"))
	refused(t, second(f.e.OpenProjectFolder(f.ctx, gone.ID)), "không còn trên máy")
}

func second(_ string, err error) error { return err }

// Đổi MCP server và skill sau khi agent đã bắt đầu: lần chạy nối tiếp phiên dùng lựa chọn mới. Vì lần đó agent không
// đọc lại đề bài, skill vừa đổi được báo riêng đúng một lần; không đổi gì thì không nhắc lại.
func TestToolsChangedAfterStartReachTheNextRun(t *testing.T) {
	f := setup(t)
	for _, name := range []string{"viet-api", "viet-test"} {
		if _, err := f.e.Skills().Save(name, "Cách làm "+name, "Bước 1.", true); err != nil {
			t.Fatal(err)
		}
	}
	mcp, err := f.st.CreateMCPServer(f.ctx, store.MCPServer{Name: "n8n", Kind: store.MCPHTTP, URL: "https://x/mcp"})
	if err != nil {
		t.Fatal(err)
	}
	task := f.task("Viết API")
	f.runToReview(task.ID)
	if first := f.fake.request(0); len(first.MCPServers) != 0 || strings.Contains(first.Prompt, "skill") {
		t.Fatalf("lần đầu chưa chọn gì: %+v / %q", first.MCPServers, first.Prompt)
	}
	edit := func(change func(*store.TaskFields)) {
		t.Helper()
		fields := mustTask(f, task.ID).Fields()
		change(&fields)
		if err := f.e.Edit(f.ctx, task.ID, fields); err != nil {
			t.Fatalf("sửa task đã chạy: %v", err)
		}
	}
	again := func() runner.Request {
		t.Helper()
		before := f.fake.count()
		f.runToReview(task.ID)
		if f.fake.count() != before+1 {
			t.Fatalf("phải có đúng một lần chạy mới, có %d", f.fake.count()-before)
		}
		return f.fake.request(before)
	}

	// Thêm một MCP server và một skill bắt buộc.
	edit(func(x *store.TaskFields) {
		x.MCP, x.Skills, x.SkillsMust = store.IDList([]int64{mcp.ID}), "viet-api", true
	})
	req := again()
	if req.SessionID != "phiên-1" || len(req.MCPServers) != 1 || req.MCPServers[0].Name != "n8n" || !slices.Contains(req.ExtraTools, "Skill") {
		t.Fatalf("lần chạy nối tiếp phải có MCP server và tool Skill mới: phiên %q, %+v, %v", req.SessionID, req.MCPServers, req.ExtraTools)
	}
	if !strings.Contains(req.Prompt, "vừa thêm skill cho task này") || !strings.Contains(req.Prompt, "- viet-api: Cách làm viet-api\nBắt buộc dùng các skill trên") {
		t.Fatalf("lần chạy nối tiếp phải báo skill mới: %q", req.Prompt)
	}
	// Không đổi gì: không nhắc lại skill.
	if req = again(); strings.Contains(req.Prompt, "skill") || len(req.MCPServers) != 1 {
		t.Fatalf("không đổi skill thì không báo lại: %q", req.Prompt)
	}
	// Đổi sang skill khác và thôi bắt buộc.
	edit(func(x *store.TaskFields) { x.Skills, x.SkillsMust = "viet-test", false })
	if req = again(); !strings.Contains(req.Prompt, "vừa đổi skill của task này") || !strings.Contains(req.Prompt, "- viet-test:") || strings.Contains(req.Prompt, "viet-api") {
		t.Fatalf("đổi skill: %q", req.Prompt)
	}
	// Bỏ hết skill và MCP server.
	edit(func(x *store.TaskFields) { x.MCP, x.Skills = "", "" })
	if req = again(); !strings.Contains(req.Prompt, "đã bỏ hết skill") || len(req.MCPServers) != 0 || slices.Contains(req.ExtraTools, "Skill") {
		t.Fatalf("bỏ hết: %q, %+v, %v", req.Prompt, req.MCPServers, req.ExtraTools)
	}
	if req = again(); strings.Contains(req.Prompt, "skill") {
		t.Fatalf("sau khi đã báo bỏ skill thì không nhắc nữa: %q", req.Prompt)
	}
}

// Đổi model và mức effort sau khi agent đã bắt đầu: lần chạy sau nối tiếp phiên cũ bằng model và mức mới. Đổi sang agent
// khác thì vẫn bị chặn, và task đã đóng thì không đổi được model.
func TestModelChangedAfterStartReachesTheNextRun(t *testing.T) {
	f := setup(t)
	task := f.task("Viết API")
	f.runToReview(task.ID)
	if first := f.fake.request(0); first.Model != "haiku" {
		t.Fatalf("lần đầu chạy bằng model của task: %q", first.Model)
	}
	fields := mustTask(f, task.ID).Fields()
	fields.Model, fields.Effort = "opus", "low"
	if err := f.e.Edit(f.ctx, task.ID, fields); err != nil {
		t.Fatalf("đổi model của task agent đã bắt đầu: %v", err)
	}
	if got := mustTask(f, task.ID); got.Model != "opus" || got.Effort != "low" || got.Status != store.StatusReview {
		t.Fatalf("sau khi đổi: model %q, effort %q, %s", got.Model, got.Effort, got.Status)
	}
	f.runToReview(task.ID)
	if req := f.fake.request(1); req.Model != "opus" || req.Effort != "low" || req.SessionID != "phiên-1" {
		t.Fatalf("lần chạy sau phải nối phiên cũ bằng model và effort mới: model %q, effort %q, phiên %q", req.Model, req.Effort, req.SessionID)
	}
	if runs, _ := f.st.ListRuns(f.ctx, task.ID); len(runs) != 2 || runs[0].Model != "haiku" || runs[1].Model != "opus" {
		t.Fatalf("mỗi lần chạy ghi đúng model đã dùng: %+v", runs)
	}

	// Đổi sang agent khác vẫn là đổi phần cốt lõi.
	other, err := f.st.CreateProvider(f.ctx, store.Provider{Name: "hub", Kind: store.KindOpenAI, BaseURL: "https://hub/v1", Models: []string{"m1"}})
	if err != nil {
		t.Fatal(err)
	}
	moved := mustTask(f, task.ID).Fields()
	moved.ProviderID, moved.Model = other.ID, "m1"
	refused(t, f.e.Edit(f.ctx, task.ID, moved), "Agent đã bắt đầu làm task này")

	// Task đã đóng: không đổi model nữa.
	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	closed := mustTask(f, task.ID).Fields()
	closed.Model = "sonnet"
	refused(t, f.e.Edit(f.ctx, task.ID, closed), "Task đã đóng")
}
