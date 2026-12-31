package engine

import (
	"context"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// Mức effort của task đi tới Claude Code: không chọn thì là mức đứng đầu danh sách của provider. Provider để trống danh
// sách thì không gửi mức nào, kể cả khi task còn giữ mức đã chọn từ trước.
func TestTaskEffortReachesClaudeCode(t *testing.T) {
	f := setup(t)
	if got := strings.Join(f.provider.Efforts, ","); got != "high,low,medium,xhigh,max" {
		t.Fatalf("mức effort có sẵn của provider Claude Code: %s", got)
	}
	chosen := func(title, effort string) store.Task {
		t.Helper()
		task, err := f.st.CreateTask(f.ctx, store.NewTask{TaskFields: store.TaskFields{
			Title: title, Prompt: "đề bài", Assignee: store.AssigneeAgent, ProjectID: f.project.ID, ProviderID: f.provider.ID, Model: "haiku", Effort: effort,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	f.runToReview(chosen("Chưa chọn mức", "").ID)
	f.runToReview(chosen("Chọn mức cao nhất", "max").ID)
	if a, b := f.fake.request(0).Effort, f.fake.request(1).Effort; a != "high" || b != "max" {
		t.Fatalf("mức gửi cho Claude Code: %q rồi %q", a, b)
	}
	activity, _ := f.st.ListActivity(f.ctx, 100)
	seen := false
	for _, a := range activity {
		seen = seen || strings.Contains(a.Message, "· haiku · effort max.")
	}
	if !seen {
		t.Fatalf("nhật ký phải ghi mức effort của lần chạy: %+v", activity)
	}

	p := f.provider
	p.Efforts = nil
	if _, err := f.st.UpdateProvider(f.ctx, p); err != nil {
		t.Fatal(err)
	}
	f.runToReview(chosen("Danh sách đã để trống", "max").ID)
	if got := f.fake.request(2).Effort; got != "" {
		t.Fatalf("danh sách trống thì không gửi mức nào: %q", got)
	}
}

// Cụm chạy bằng Claude Code: agent chọn mức riêng thì dùng mức đó, agent không chọn thì theo mức của cụm; cụm không
// chọn thì theo mức đứng đầu của provider.
func TestCrewAgentsUseTheirEffort(t *testing.T) {
	f, _, crew := claudeCrewFixture(t, func(ctx context.Context, f *fixture, req runner.Request) (string, error) {
		for _, key := range []string{"coder", "rev"} {
			if _, err := f.e.CrewClaude(ctx, req.A2A.Token, key, "việc của "+key, 0); err != nil {
				return "", err
			}
		}
		return "xong", nil
	})
	crew.Agents[1].Effort = "max"
	crew, err := f.st.SaveCrew(f.ctx, crew)
	if err != nil {
		t.Fatal(err)
	}
	f.runToReview(f.crewTask("Cụm chưa chọn mức", crew.ID).ID)
	if coder, rev := f.fake.request(0).Effort, f.fake.request(1).Effort; coder != "high" || rev != "max" {
		t.Fatalf("cụm chưa chọn mức: coder %q, rev %q", coder, rev)
	}
	crew.Effort = "low"
	if crew, err = f.st.SaveCrew(f.ctx, crew); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetCrew(f.ctx, crew.ID); got.Effort != "low" || got.Agents[1].Effort != "max" || got.Agents[0].Effort != "" {
		t.Fatalf("cụm sau khi lưu: %+v", got)
	}
	f.runToReview(f.crewTask("Cụm chọn mức thấp", crew.ID).ID)
	if coder, rev := f.fake.request(2).Effort, f.fake.request(3).Effort; coder != "low" || rev != "max" {
		t.Fatalf("cụm chọn mức thấp: coder %q, rev %q", coder, rev)
	}
}
