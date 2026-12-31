package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/testutil"
)

// crewFixture thêm vào fixture một provider chuẩn OpenAI, một cụm hai agent và runner giả cho cụm.
func crewFixture(t *testing.T) (*fixture, *fakeRunner, store.Crew) {
	t.Helper()
	f := setup(t)
	crewRunner := &fakeRunner{fn: func(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		if err := writeFile(filepath.Join(req.Workdir, "api.py"), "print(1)\n"); err != nil {
			return runner.Result{}, err
		}
		sink.Event(runner.EventStep, "Bước 1/2 · Lập trình viên")
		u := runner.Usage{Input: 400, Output: 100, Cost: 0.01, Turns: 2}
		sink.Usage(u)
		return runner.Result{Text: "— Bước 1 · Lập trình viên —\nĐã viết api.py", Usage: u}, nil // cụm không có phiên để nối lại
	}}
	f.e.runners[store.KindCrew] = crewRunner
	hub, err := f.st.CreateProvider(f.ctx, store.Provider{Name: "hub", Kind: store.KindOpenAI, BaseURL: "https://hub/v1", APIKey: "khoa", Models: []string{"m1", "m2"}, PriceIn: 1, PriceOut: 2})
	if err != nil {
		t.Fatal(err)
	}
	crew, err := f.st.SaveCrew(f.ctx, store.Crew{
		Name: "Dev-UAT", Description: "Code rồi review", ProviderID: hub.ID,
		Agents: []store.CrewAgent{
			{Key: "coder", Role: "Lập trình viên", Goal: "Viết code", Tools: []string{store.CrewToolRead, store.CrewToolWrite}},
			{Key: "rev", Role: "Người review", Model: "m2", Tools: []string{store.CrewToolRead}},
		},
		Steps: []store.CrewStep{{Agent: "coder", Description: "Làm {yeu_cau}"}, {Agent: "rev", Description: "Review", ExpectedOutput: "Nhận xét"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, crewRunner, crew
}

func (f *fixture) crewTask(title string, crewID int64) store.Task {
	f.t.Helper()
	task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: title, Prompt: "đề bài", Assignee: store.AssigneeCrew, ProjectID: f.project.ID, CrewID: crewID}})
	if err != nil {
		f.t.Fatal(err)
	}
	return task
}

func TestCrewTaskRunsWithTheCrewDefinition(t *testing.T) {
	f, crewRunner, crew := crewFixture(t)
	task := f.crewTask("Phát triển API", crew.ID)
	f.runToReview(task.ID)

	if f.fake.count() != 0 || crewRunner.count() != 1 {
		t.Fatalf("task giao cho cụm phải chạy bằng runner của cụm: claude %d lần, cụm %d lần", f.fake.count(), crewRunner.count())
	}
	req := crewRunner.request(0)
	if req.BaseURL != "https://hub/v1" || req.APIKey != "khoa" || req.Model != "m1" || req.PriceIn != 1 || req.PriceOut != 2 {
		t.Fatalf("provider và model lấy từ cụm (model trống thì lấy model đầu của provider): %+v", req)
	}
	if !strings.HasPrefix(req.Prompt, "Phát triển API\n\nđề bài") || req.Workdir != f.project.RepoPath {
		t.Fatalf("đề bài và thư mục làm việc: %q, %q", req.Prompt, req.Workdir)
	}
	spec := req.Crew
	if spec == nil || spec.Name != "Dev-UAT" || len(spec.Agents) != 2 || len(spec.Steps) != 2 {
		t.Fatalf("đặc tả cụm: %+v", spec)
	}
	if a := spec.Agents[1]; a.Key != "rev" || a.Role != "Người review" || a.Model != "m2" || strings.Join(a.Tools, ",") != "read" {
		t.Fatalf("agent thứ hai: %+v", a)
	}
	if s := spec.Steps[1]; s.Agent != "rev" || s.Description != "Review" || s.ExpectedOutput != "Nhận xét" {
		t.Fatalf("bước thứ hai: %+v", s)
	}

	runs, _ := f.st.ListRuns(f.ctx, task.ID)
	if len(runs) != 1 || runs[0].ProviderName != "cụm Dev-UAT" || runs[0].Model != "m1" || runs[0].InputTokens != 400 || runs[0].Status != store.RunSucceeded {
		t.Fatalf("lần chạy: %+v", runs)
	}
	events, _ := f.st.ListRunEvents(f.ctx, runs[0].ID, 0, 100)
	if len(events) == 0 || events[0].Kind != runner.EventStep {
		t.Fatalf("log phải có dòng bước của cụm: %+v", events)
	}
	comments, _ := f.st.ListComments(f.ctx, task.ID, 0, store.AuthorAgent)
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "Đã viết api.py") {
		t.Fatalf("kết quả của cụm phải thành bình luận: %+v", comments)
	}

	// Bình luận rồi chạy lại: cụm không nối phiên nên nhận lại cả đề bài kèm ghi chú mới.
	if _, err := f.st.AddComment(f.ctx, task.ID, store.AuthorUser, "thêm kiểm tra đầu vào", nil); err != nil {
		t.Fatal(err)
	}
	f.e.Enqueue(f.ctx, task.ID, "comment")
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	if again := crewRunner.request(1); !strings.Contains(again.Prompt, "đề bài") || !strings.Contains(again.Prompt, "- thêm kiểm tra đầu vào") {
		t.Fatalf("lần chạy lại phải gửi cả đề bài và ghi chú: %q", again.Prompt)
	}

	// Nhận kết quả: file cụm ghi đã nằm sẵn trong thư mục dự án, như task giao cho agent đơn.
	if err := f.e.Accept(f.ctx, task.ID); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if got := testutil.Read(t, filepath.Join(f.repo, "api.py")); got != "print(1)\n" || f.status(task.ID) != store.StatusDone {
		t.Fatalf("sau khi nhận: file %q, trạng thái %s", got, f.status(task.ID))
	}
}

func TestCrewTaskFollowsAgentTaskRules(t *testing.T) {
	f, _, crew := crewFixture(t)
	task := f.crewTask("Việc của cụm", crew.ID)

	refused(t, f.e.Move(f.ctx, task.ID, store.StatusDone), "trạng thái đổi theo lần chạy")
	if err := f.e.Cancel(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusCanceled {
		t.Fatalf("hủy task của cụm trước khi chạy: %v, %s", err, f.status(task.ID))
	}
	f.runToReview(task.ID)
	if err := f.e.Discard(f.ctx, task.ID); err != nil || f.status(task.ID) != store.StatusDiscarded {
		t.Fatalf("bỏ kết quả của cụm: %v, %s", err, f.status(task.ID))
	}

	// Đổi cụm của task đã chạy thì bị chặn, giống đổi provider.
	other := f.crewTask("Việc khác", crew.ID)
	f.runToReview(other.ID)
	fields, _ := f.st.GetTask(f.ctx, other.ID)
	changed := fields.Fields()
	changed.CrewID = 0
	changed.Assignee = store.AssigneeMe
	refused(t, f.e.Edit(f.ctx, other.ID, changed), "đã bắt đầu làm task này")

	// Task nói giao cho cụm nhưng không có cụm thì không xếp hàng được.
	orphan, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{Title: "thiếu cụm", Assignee: store.AssigneeCrew, ProjectID: f.project.ID}})
	if err != nil {
		t.Fatal(err)
	}
	refused(t, f.e.Enqueue(f.ctx, orphan.ID, "manual"), "chưa được giao cho agent hoặc cụm agent")
}

func TestCrewTaskFailsClearlyWithoutRunnerOrOpenAIProvider(t *testing.T) {
	f, _, crew := crewFixture(t)
	delete(f.e.runners, store.KindCrew)
	task := f.crewTask("Không có runner", crew.ID)
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	if failed := f.waitFor(task.ID, store.StatusFailed); !strings.Contains(failed.Error, "chưa hỗ trợ cách chạy crew") {
		t.Fatalf("lỗi: %q", failed.Error)
	}

	// Cụm chạy bằng Claude Code nhưng workbench chưa biết địa chỉ của chính nó: báo lỗi rõ thay vì chạy sai.
	f.e.runners[store.KindCrew] = f.fake
	crew.ProviderID = f.provider.ID
	if _, err := f.st.SaveCrew(f.ctx, crew); err != nil {
		t.Fatal(err)
	}
	wrong := f.crewTask("Chưa có địa chỉ", crew.ID)
	f.enqueue(wrong.ID)
	f.e.Tick(f.ctx)
	if failed := f.waitFor(wrong.ID, store.StatusFailed); !strings.Contains(failed.Error, "chưa có địa chỉ để cụm agent gọi Claude Code") || f.fake.count() != 0 {
		t.Fatalf("lỗi: %q (runner được gọi %d lần)", failed.Error, f.fake.count())
	}
}

// Lịch giao cho cụm: tới giờ thì tạo task của cụm, mang theo skill của lịch; skill đã bị xóa khỏi thư viện thì bỏ qua.
func TestScheduleForCrewCarriesSkills(t *testing.T) {
	f, crewRunner, crew := crewFixture(t)
	if _, err := f.e.Skills().Save("viet-api", "Cách viết API ở đây", "Bước 1: đọc code.", true); err != nil {
		t.Fatal(err)
	}
	sc, err := f.st.CreateSchedule(f.ctx, store.Schedule{
		Name: "rà soát tuần", Cron: "@weekly", ProjectID: f.project.ID, CrewID: crew.ID,
		Prompt: "rà soát", Skills: []string{"viet-api", "da-xoa"}, SkillsMust: true, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := f.e.FireSchedule(f.ctx, sc.ID)
	if err != nil {
		t.Fatalf("chạy lịch của cụm: %v", err)
	}
	if task.Assignee != store.AssigneeCrew || task.CrewID == nil || *task.CrewID != crew.ID || task.ProviderID != nil || task.Model != "" ||
		task.ScheduleID == nil || len(task.Skills) != 1 || task.Skills[0] != "viet-api" || !task.SkillsMust {
		t.Fatalf("task do lịch của cụm tạo: %+v", task)
	}
	f.e.Tick(f.ctx)
	f.waitFor(task.ID, store.StatusReview)
	if f.fake.count() != 0 || crewRunner.count() != 1 {
		t.Fatalf("task của lịch phải chạy bằng runner của cụm: claude %d lần, cụm %d lần", f.fake.count(), crewRunner.count())
	}

	// Lịch của agent đơn mà mọi skill đã bị xóa: task không còn skill nào, nên cũng không còn "bắt buộc".
	solo, err := f.st.CreateSchedule(f.ctx, store.Schedule{
		Name: "một mình", Cron: "@daily", ProjectID: f.project.ID, ProviderID: f.provider.ID, Model: "haiku",
		Prompt: "p", Skills: []string{"da-xoa"}, SkillsMust: true, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.e.FireSchedule(f.ctx, solo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Assignee != store.AssigneeAgent || plain.CrewID != nil || plain.ProviderID == nil || plain.Model != "haiku" || len(plain.Skills) != 0 || plain.SkillsMust {
		t.Fatalf("task do lịch của agent tạo: %+v", plain)
	}
	f.e.Tick(f.ctx)
	f.waitFor(plain.ID, store.StatusReview)
}

// Cụm có bước chấm dừng mà vẫn chưa đạt: task đặt "tự nhận kết quả" ở lại chờ duyệt thay vì tự sang Xong, và định nghĩa
// bước chấm được gửi cho tiến trình của cụm.
func TestCrewWithUnmetCheckIsNotAutoAccepted(t *testing.T) {
	f, crewRunner, crew := crewFixture(t)
	crew.Steps = []store.CrewStep{
		{Agent: "coder", Description: "Làm {yeu_cau}"}, {Agent: "rev", Description: "Soát", Rounds: 2}, {Agent: "coder", Description: "Sửa"},
	}
	crew, err := f.st.SaveCrew(f.ctx, crew)
	if err != nil {
		t.Fatal(err)
	}
	unmet := true
	crewRunner.fn = func(_ context.Context, _ runner.Request, _ runner.Sink) (runner.Result, error) {
		return runner.Result{Text: "Kết luận: kết quả của cụm", Unmet: unmet}, nil
	}
	create := func(title string) store.Task {
		task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{
			Title: title, Prompt: "đề bài", Assignee: store.AssigneeCrew, ProjectID: f.project.ID, CrewID: crew.ID, AutoAccept: true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}

	task := create("Chưa đạt")
	f.runToReview(task.ID)
	if !f.said("bước chấm của cụm chưa ghi ĐẠT nên không tự nhận kết quả") {
		t.Fatal("nhật ký phải nói vì sao task không tự nhận kết quả")
	}
	if got := crewRunner.request(0).Crew.Steps; len(got) != 3 || got[0].Rounds != 0 || got[1].Rounds != 2 {
		t.Fatalf("đặc tả gửi cho cụm thiếu bước chấm: %+v", got)
	}

	// Bước chấm đã đạt thì task tự nhận kết quả như thường.
	unmet = false
	ok := create("Đạt")
	f.enqueue(ok.ID)
	f.e.Tick(f.ctx)
	f.waitFor(ok.ID, store.StatusDone)
}
