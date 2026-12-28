package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Các trường mới của task: giờ bắt đầu, duyệt plan, tự nhận kết quả, MCP server và skill.
func TestTaskOptionsRoundTrip(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	projectID, providerID := seed(t, st)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)

	task, err := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{
		Title: "Có tùy chọn", Assignee: AssigneeAgent, ProjectID: projectID, ProviderID: providerID,
		StartAt: start.UnixMilli(), AutoAccept: true, PlanFirst: true, MCP: IDList([]int64{3, 1, 3}), Skills: NameList([]string{"b", "a", " ", "a"}), SkillsMust: true,
		MCPTools: ToolPick{3: {"query", "describe", "query"}}.String(), DueDate: "2027-03-01T17:30",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if task.StartAt == nil || !task.StartAt.Equal(start) || !task.AutoAccept || !task.PlanFirst || task.PlanApproved || !task.SkillsMust ||
		!slices.Equal(task.MCPIDs, []int64{1, 3}) || !slices.Equal(task.Skills, []string{"a", "b"}) || task.DueDate != "2027-03-01T17:30" ||
		task.RunStartedAt != nil || task.RunEndedAt != nil || task.WaitingFor != "" {
		t.Fatalf("task vừa tạo: %+v", task)
	}
	if f := task.Fields(); f.StartAt != start.UnixMilli() || f.MCP != "1,3" || f.Skills != "a,b" || f.MCPTools != `{"3":["describe","query"]}` {
		t.Fatalf("Fields: %+v", f)
	}
	if len(task.MCPTools) != 1 || !slices.Equal(task.MCPTools[3], []string{"describe", "query"}) {
		t.Fatalf("tool được chọn của task: %+v", task.MCPTools)
	}
	// Sửa task ghi lại cả phần chọn tool; bỏ chọn thì cột trở về rỗng.
	cleared := task.Fields()
	cleared.MCPTools = ""
	if err := st.UpdateTask(ctx, task.ID, cleared, task.Status); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, task.ID); got.MCPTools == nil || len(got.MCPTools) != 0 || got.Fields().MCPTools != "" {
		t.Fatalf("bỏ chọn tool: %+v", got.MCPTools)
	}

	plain, _ := st.CreateTask(ctx, NewTask{TaskFields: TaskFields{Title: "Không hẹn"}, Status: StatusReview})
	if plain.Status != StatusReview || plain.StartAt != nil || plain.MCPIDs == nil || plain.Skills == nil || plain.MCPTools == nil {
		t.Fatalf("task tạo ở phase chờ duyệt: %+v", plain)
	}

	// Tới giờ: chỉ task còn ở cần làm, có giờ đã qua và chưa kích hoạt.
	due, err := st.DueToStart(ctx, time.Now())
	if err != nil || len(due) != 1 || due[0].ID != task.ID {
		t.Fatalf("DueToStart: %+v %v", due, err)
	}
	if due, _ := st.DueToStart(ctx, start.Add(-time.Hour)); len(due) != 0 {
		t.Fatal("chưa tới giờ mà đã có task")
	}
	st.MarkStartFired(ctx, task.ID)
	if due, _ := st.DueToStart(ctx, time.Now()); len(due) != 0 {
		t.Fatal("giờ bắt đầu đã kích hoạt không được kích hoạt lại")
	}
	// Sửa mà không đổi giờ thì vẫn coi như đã kích hoạt; đổi giờ thì giờ mới có hiệu lực.
	f := task.Fields()
	f.Title = "Đổi tên"
	st.UpdateTask(ctx, task.ID, f, StatusTodo)
	if due, _ := st.DueToStart(ctx, time.Now()); len(due) != 0 {
		t.Fatal("sửa tiêu đề không được kích hoạt lại giờ bắt đầu")
	}
	f.StartAt, f.AutoAccept, f.Skills = start.Add(-time.Second).UnixMilli(), false, ""
	st.UpdateTask(ctx, task.ID, f, StatusTodo)
	due, _ = st.DueToStart(ctx, time.Now())
	if len(due) != 1 || due[0].AutoAccept || len(due[0].Skills) != 0 || due[0].Title != "Đổi tên" {
		t.Fatalf("sau khi đổi giờ: %+v", due)
	}

	// Chờ bạn: lý do chỉ còn khi task ở trạng thái waiting.
	st.SetTaskWaiting(ctx, task.ID, WaitPlan)
	if got, _ := st.GetTask(ctx, task.ID); got.Status != StatusWaiting || got.WaitingFor != WaitPlan {
		t.Fatalf("chờ duyệt plan: %+v", got)
	}
	st.SetPlanApproved(ctx, task.ID, true)
	st.QueueTask(ctx, task.ID)
	if got, _ := st.GetTask(ctx, task.ID); got.WaitingFor != "" || !got.PlanApproved {
		t.Fatalf("sau khi duyệt plan: %+v", got)
	}

	// Thời gian chạy thực tế: còn lần đang chạy thì chưa có giờ kết thúc.
	run, _ := st.StartRun(ctx, task.ID, "Claude", "haiku", "manual", 0)
	if got, _ := st.GetTask(ctx, task.ID); got.RunStartedAt == nil || got.RunEndedAt != nil {
		t.Fatalf("đang chạy: %+v", got)
	}
	st.FinishRun(ctx, run.ID, RunSucceeded, "")
	if got, _ := st.GetTask(ctx, task.ID); got.RunStartedAt == nil || got.RunEndedAt == nil {
		t.Fatalf("chạy xong: %+v", got)
	}
	st.AddComment(ctx, task.ID, AuthorUser, "ghi chú", nil)
	st.AddComment(ctx, task.ID, AuthorAgent, "plan một", nil)
	st.AddComment(ctx, task.ID, AuthorAgent, "plan hai", nil)
	if body, err := st.LastAgentComment(ctx, task.ID); err != nil || body != "plan hai" {
		t.Fatalf("LastAgentComment: %q %v", body, err)
	}
	if body, err := st.LastAgentComment(ctx, plain.ID); err != nil || body != "" {
		t.Fatalf("task chưa có bình luận của agent: %q %v", body, err)
	}

	// Đổi thứ tự.
	if err := st.SetTaskDeps(ctx, plain.ID, []int64{task.ID}); err != nil {
		t.Fatal(err)
	}
	all, _ := st.AllDeps(ctx)
	if got, _ := st.GetTask(ctx, plain.ID); !slices.Equal(got.DependsOn, []int64{task.ID}) || !slices.Equal(all[plain.ID], []int64{task.ID}) {
		t.Fatalf("phụ thuộc: %+v %v", got.DependsOn, all)
	}
	st.SetTaskDeps(ctx, plain.ID, nil)
	if got, _ := st.GetTask(ctx, plain.ID); len(got.DependsOn) != 0 {
		t.Fatalf("bỏ phụ thuộc: %v", got.DependsOn)
	}
}

func TestMCPServers(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	m, err := st.CreateMCPServer(ctx, MCPServer{Name: "oracle", Kind: MCPStdio, Command: "npx", Args: []string{"-y", "pkg"}, Vars: map[string]string{"B": "2", "A": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Command != "npx" || !slices.Equal(m.Args, []string{"-y", "pkg"}) || !slices.Equal(m.VarKeys, []string{"A", "B"}) || m.Vars["B"] != "2" {
		t.Fatalf("server vừa tạo: %+v", m)
	}
	if _, err := st.CreateMCPServer(ctx, MCPServer{Name: "ORACLE", Kind: MCPHTTP, URL: "https://x"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("trùng tên (không phân biệt hoa thường): %v", err)
	}
	web, _ := st.CreateMCPServer(ctx, MCPServer{Name: "web", Kind: MCPHTTP, URL: "https://x/mcp"})
	if web.Args == nil || web.VarKeys == nil || len(web.Vars) != 0 {
		t.Fatalf("server không có tham số: %+v", web)
	}
	web.Name = "oracle"
	if _, err := st.UpdateMCPServer(ctx, web); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("đổi tên trùng: %v", err)
	}
	m.Vars = map[string]string{"A": "9"}
	m.Args = nil
	if got, err := st.UpdateMCPServer(ctx, m); err != nil || got.Vars["A"] != "9" || len(got.Vars) != 1 || len(got.Args) != 0 {
		t.Fatalf("sửa: %+v %v", got, err)
	}
	if list, _ := st.ListMCPServers(ctx); len(list) != 2 || list[0].Name != "oracle" {
		t.Fatalf("danh sách: %+v", list)
	}

	// Danh sách tool của server: chưa hỏi thì rỗng; hỏi xong thì nhớ kèm giờ; sửa tên hay biến thì còn, đổi cách nối
	// tới server thì bị bỏ vì có thể đã là server khác.
	if m, _ = st.GetMCPServer(ctx, m.ID); m.Tools == nil || len(m.Tools) != 0 || m.ToolsAt != nil {
		t.Fatalf("chưa hỏi tool: %+v", m)
	}
	m, err = st.SetMCPTools(ctx, m.ID, []MCPTool{{Name: "query", Description: "Chạy SELECT"}, {Name: "describe"}})
	if err != nil || len(m.Tools) != 2 || m.Tools[0].Description != "Chạy SELECT" || m.ToolsAt == nil {
		t.Fatalf("SetMCPTools: %+v %v", m, err)
	}
	m.Name, m.Vars = "oracle-uat", map[string]string{"A": "10"}
	if m, err = st.UpdateMCPServer(ctx, m); err != nil || len(m.Tools) != 2 || m.ToolsAt == nil {
		t.Fatalf("đổi tên và biến phải giữ danh sách tool: %+v %v", m, err)
	}
	m.Args = []string{"-y", "pkg-khac"}
	if m, err = st.UpdateMCPServer(ctx, m); err != nil || len(m.Tools) != 0 || m.ToolsAt != nil {
		t.Fatalf("đổi tham số phải bỏ danh sách tool: %+v %v", m, err)
	}
	if _, err := st.SetMCPTools(ctx, m.ID+100, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("server không tồn tại: %v", err)
	}
	if p := ParseToolPick(ToolPick{9: {"b", "a"}, 10: {}, 2: {"x"}}.String()); len(p) != 3 || !slices.Equal(p[9], []string{"a", "b"}) || p[10] == nil ||
		(ToolPick{}).String() != "" || ToolPick(nil).String() != "" || len(ToolPick{1: {"a"}, 2: {"b"}}.Tidy([]int64{2})) != 1 {
		t.Fatalf("ToolPick: %+v", p)
	}
	if err := st.DeleteMCPServer(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMCPServer(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("đã xóa: %v", err)
	}
	if err := st.DeleteMCPServer(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa lần hai: %v", err)
	}
}
