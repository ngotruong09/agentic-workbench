package engine

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/robfig/cron/v3"

	"workbench/internal/store"
)

// NextRun trả về lần chạy kế tiếp của biểu thức cron (5 trường chuẩn, hoặc dạng @every 2h, @daily…) tính từ bây giờ.
func (e *Engine) NextRun(expr string) (time.Time, error) {
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return time.Time{}, Error("Biểu thức cron không hợp lệ: " + err.Error())
	}
	return sched.Next(e.now()), nil
}

// skipMissedSchedules dời các lịch đã quá hạn trong lúc workbench tắt sang lần kế tiếp, không chạy bù.
func (e *Engine) skipMissedSchedules(ctx context.Context) {
	schedules, err := e.st.ListSchedules(ctx)
	if err != nil {
		log.Printf("đọc lịch: %v", err)
		return
	}
	now := e.now()
	for _, sc := range schedules {
		if !sc.Enabled || sc.NextRunAt == nil || sc.NextRunAt.After(now) {
			continue
		}
		next, err := e.NextRun(sc.Cron)
		if err != nil {
			continue
		}
		e.st.MarkScheduleRun(ctx, sc.ID, time.Time{}, next)
		e.log(ctx, "schedule.skipped", nil, fmt.Sprintf("Lịch %q bị lỡ lúc %s vì workbench đang tắt, không chạy bù.", sc.Name, sc.NextRunAt.In(now.Location()).Format("02/01 15:04")))
	}
}

func (e *Engine) fireSchedules(ctx context.Context) {
	schedules, err := e.st.ListSchedules(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("đọc lịch: %v", err)
		}
		return
	}
	now := e.now()
	for _, sc := range schedules {
		if !sc.Enabled {
			continue
		}
		next, err := e.NextRun(sc.Cron)
		if err != nil {
			continue
		}
		if sc.NextRunAt == nil {
			e.st.MarkScheduleRun(ctx, sc.ID, time.Time{}, next)
			continue
		}
		if sc.NextRunAt.After(now) {
			continue
		}
		// Lần trước chưa xong (đang chờ hoặc đang chạy) thì bỏ lượt này, tránh dồn task và đốt token.
		if busy, err := e.st.ScheduleBusy(ctx, sc.ID); err == nil && busy {
			e.st.MarkScheduleRun(ctx, sc.ID, time.Time{}, next)
			e.log(ctx, "schedule.skipped", nil, fmt.Sprintf("Lịch %q tới giờ nhưng task của lần trước chưa xong, bỏ lượt này.", sc.Name))
			continue
		}
		if _, err := e.fire(ctx, sc); err != nil {
			log.Printf("kích hoạt lịch %d: %v", sc.ID, err)
		}
		e.st.MarkScheduleRun(ctx, sc.ID, now, next)
	}
}

// FireSchedule chạy lịch ngay lập tức theo yêu cầu của người dùng, không đổi giờ chạy kế tiếp.
func (e *Engine) FireSchedule(ctx context.Context, id int64) (store.Task, error) {
	sc, err := e.st.GetSchedule(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	return e.fire(ctx, sc)
}

func (e *Engine) fire(ctx context.Context, sc store.Schedule) (store.Task, error) {
	fields := store.TaskFields{
		Title:    sc.Name + " · " + e.now().Format("02/01 15:04"),
		Prompt:   sc.Prompt,
		Assignee: store.AssigneeAgent, ProjectID: sc.ProjectID, ProviderID: sc.ProviderID, Model: sc.Model,
	}
	if sc.CrewID != 0 {
		fields.Assignee, fields.CrewID, fields.ProviderID, fields.Model = store.AssigneeCrew, sc.CrewID, 0, ""
		// Cụm có project chung thì task giao cho cụm theo project đó, kể cả khi cụm đổi project sau lúc đặt lịch.
		if crew, err := e.st.GetCrew(ctx, sc.CrewID); err == nil && crew.ProjectID != 0 {
			fields.ProjectID = crew.ProjectID
		}
	}
	// Skill bị xóa khỏi thư viện sau khi đặt lịch thì bỏ qua, lịch vẫn chạy với các skill còn lại.
	var skills []string
	for _, name := range sc.Skills {
		if _, err := e.skills.Get(name); err == nil {
			skills = append(skills, name)
		}
	}
	fields.Skills, fields.SkillsMust = store.NameList(skills), sc.SkillsMust && len(skills) > 0
	task, err := e.st.CreateTask(ctx, store.NewTask{TaskFields: fields, ScheduleID: &sc.ID})
	if err != nil {
		return store.Task{}, err
	}
	e.log(ctx, "schedule.fired", &task.ID, fmt.Sprintf("Lịch %q tạo task #%d.", sc.Name, task.ID))
	if err := e.Enqueue(ctx, task.ID, "schedule"); err != nil {
		return task, err
	}
	return e.st.GetTask(ctx, task.ID)
}
