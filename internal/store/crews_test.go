package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func sampleCrew(providerID int64, name string) Crew {
	return Crew{
		Name: name, Description: "Code rồi review", ProviderID: providerID, Model: "m1",
		Agents: []CrewAgent{
			{Key: "coder", Role: "Lập trình viên", Goal: "Viết code", Backstory: "Kỹ sư", Tools: []string{CrewToolRead, CrewToolWrite}},
			{Key: "rev", Role: "Người review", Model: "m2", Tools: []string{CrewToolRead}},
		},
		Steps: []CrewStep{
			{Agent: "coder", Description: "Làm {yeu_cau}", ExpectedOutput: "Tóm tắt"},
			{Agent: "rev", Description: "Review"},
		},
	}
}

func TestCrewsRoundTrip(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "workbench.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := st.CreateProvider(ctx, Provider{Name: "hub", Kind: KindOpenAI, BaseURL: "https://x/v1", Models: []string{"m1", "m2"}})
	if err != nil {
		t.Fatal(err)
	}
	if crews, err := st.ListCrews(ctx); err != nil || crews == nil || len(crews) != 0 {
		t.Fatalf("danh sách rỗng phải là mảng rỗng: %v %v", crews, err)
	}

	dev, err := st.SaveCrew(ctx, sampleCrew(hub.ID, "Dev-UAT"))
	if err != nil {
		t.Fatalf("SaveCrew: %v", err)
	}
	if dev.ID == 0 || dev.ProviderName != "hub" || len(dev.Agents) != 2 || len(dev.Steps) != 2 || len(dev.Calls) != 0 {
		t.Fatalf("cụm vừa tạo: %+v", dev)
	}
	qa := sampleCrew(hub.ID, "Kiểm thử")
	qa.Calls = []int64{dev.ID, dev.ID}
	if qa, err = st.SaveCrew(ctx, qa); err != nil || !reflect.DeepEqual(qa.Calls, []int64{dev.ID}) {
		t.Fatalf("cụm gọi cụm khác (bỏ trùng): %+v %v", qa.Calls, err)
	}

	// Tên riêng biệt, không phân biệt hoa thường.
	if taken, _ := st.CrewNameTaken(ctx, "dev-uat", 0); !taken {
		t.Error("tên trùng (khác hoa thường) phải bị coi là đã dùng")
	}
	if taken, _ := st.CrewNameTaken(ctx, "dev-uat", dev.ID); taken {
		t.Error("cụm đang sửa được giữ tên của chính nó")
	}
	if _, err := st.SaveCrew(ctx, sampleCrew(hub.ID, "DEV-UAT")); err == nil {
		t.Error("database phải chặn tên cụm trùng")
	}

	// Sửa: ghi đè định nghĩa và danh sách cụm được gọi.
	dev.Description, dev.Steps, dev.Calls = "mới", dev.Steps[:1], []int64{qa.ID}
	if dev, err = st.SaveCrew(ctx, dev); err != nil || dev.Description != "mới" || len(dev.Steps) != 1 || !reflect.DeepEqual(dev.Calls, []int64{qa.ID}) {
		t.Fatalf("sửa cụm: %+v %v", dev, err)
	}
	if _, err := st.SaveCrew(ctx, Crew{ID: 9999, Name: "x", ProviderID: hub.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sửa cụm không tồn tại: %v", err)
	}

	// Mở lại database: định nghĩa còn nguyên.
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	again, err := st.GetCrew(ctx, qa.ID)
	if err != nil || !reflect.DeepEqual(again.Agents, qa.Agents) || !reflect.DeepEqual(again.Steps, qa.Steps) || again.Name != "Kiểm thử" {
		t.Fatalf("đọc lại cụm: %+v %v", again, err)
	}
	crews, _ := st.ListCrews(ctx)
	if len(crews) != 2 || crews[0].Name != "Dev-UAT" {
		t.Fatalf("danh sách theo tên: %+v", crews)
	}

	// Task giao cho cụm; cụm và provider đang dùng thì không xóa được.
	project, _ := st.CreateProject(ctx, "demo", `C:\repo`)
	task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "API", Assignee: AssigneeCrew, ProjectID: project.ID, CrewID: dev.ID}})
	if err != nil || task.CrewID == nil || *task.CrewID != dev.ID || task.CrewName != "Dev-UAT" || task.ProviderID != nil {
		t.Fatalf("task giao cho cụm: %+v %v", task, err)
	}
	if f := task.Fields(); f.CrewID != dev.ID {
		t.Fatalf("Fields phải giữ cụm: %+v", f)
	}
	if err := st.DeleteCrew(ctx, dev.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa cụm đang có task: %v", err)
	}
	if err := st.DeleteProvider(ctx, hub.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa provider đang được cụm dùng: %v", err)
	}
	f := task.Fields()
	f.Assignee, f.CrewID = AssigneeMe, 0
	if err := st.UpdateTask(ctx, task.ID, f, StatusTodo); err != nil {
		t.Fatal(err)
	}
	// Xóa cụm thì quan hệ gọi tới nó ở cụm khác cũng mất.
	if err := st.DeleteCrew(ctx, dev.ID); err != nil {
		t.Fatalf("xóa cụm không còn task: %v", err)
	}
	if qa, _ := st.GetCrew(ctx, qa.ID); len(qa.Calls) != 0 {
		t.Fatalf("quan hệ gọi tới cụm đã xóa phải mất: %+v", qa.Calls)
	}
	if err := st.DeleteCrew(ctx, dev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa cụm không tồn tại: %v", err)
	}
	if !Automated(AssigneeCrew) || !Automated(AssigneeAgent) || Automated(AssigneeMe) || Automated(AssigneeNone) {
		t.Error("Automated phải đúng với agent và cụm")
	}
}

// Cụm có project chung: lưu và đọc lại được, task chưa chạy của cụm đi theo khi cụm đổi project, và project đang được
// cụm dùng thì không xóa được.
func TestCrewKeepsItsProject(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "workbench.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hub, _ := st.CreateProvider(ctx, Provider{Name: "hub", Kind: KindOpenAI, BaseURL: "https://x/v1", Models: []string{"m1"}})
	shop, _ := st.CreateProject(ctx, "shop", `C:\shop`)
	blog, _ := st.CreateProject(ctx, "blog", `C:\blog`)

	old, err := st.SaveCrew(ctx, sampleCrew(hub.ID, "Cụm cũ"))
	if err != nil || old.ProjectID != 0 || old.ProjectName != "" {
		t.Fatalf("cụm không chọn project: %+v %v", old, err)
	}
	c := sampleCrew(hub.ID, "Dev")
	c.ProjectID = shop.ID
	if c, err = st.SaveCrew(ctx, c); err != nil || c.ProjectID != shop.ID || c.ProjectName != "shop" {
		t.Fatalf("cụm có project: %+v %v", c, err)
	}
	if err := st.DeleteProject(ctx, shop.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("xóa project đang được cụm dùng: %v", err)
	}

	newTask := func(title string, crewID int64) Task {
		t.Helper()
		task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: title, Assignee: AssigneeCrew, ProjectID: shop.ID, CrewID: crewID}})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	waiting, started, closed, other := newTask("chưa chạy", c.ID), newTask("đã chạy", c.ID), newTask("đã xong", c.ID), newTask("cụm khác", old.ID)
	if err := st.SetTaskWorktree(ctx, started.ID, "", "", "abc123"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTaskStatus(ctx, closed.ID, StatusDone, ""); err != nil {
		t.Fatal(err)
	}

	c.ProjectID = blog.ID
	if c, err = st.SaveCrew(ctx, c); err != nil || c.ProjectName != "blog" {
		t.Fatalf("đổi project của cụm: %+v %v", c, err)
	}
	if n, err := st.MoveCrewTasks(ctx, c.ID, blog.ID); err != nil || n != 1 {
		t.Fatalf("chỉ task chưa chạy đi theo cụm: %d %v", n, err)
	}
	for _, want := range []struct {
		id      int64
		project int64
	}{{waiting.ID, blog.ID}, {started.ID, shop.ID}, {closed.ID, shop.ID}, {other.ID, shop.ID}} {
		got, err := st.GetTask(ctx, want.id)
		if err != nil || got.ProjectID == nil || *got.ProjectID != want.project {
			t.Errorf("task #%d: project %v, muốn %d (%v)", want.id, got.ProjectID, want.project, err)
		}
	}
	if n, _ := st.MoveCrewTasks(ctx, c.ID, blog.ID); n != 0 {
		t.Errorf("gọi lại không còn gì để chuyển: %d", n)
	}
}
