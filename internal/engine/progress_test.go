package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// clock là đồng hồ giả mà bài thử vặn được trong lúc agent đang chạy.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// kinds đếm số dòng nhật ký theo loại của một task.
func (f *fixture) kinds(taskID int64) map[string]int {
	f.t.Helper()
	items, err := f.st.ListActivity(f.ctx, 200)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]int{}
	for _, it := range items {
		if it.TaskID != nil && *it.TaskID == taskID {
			out[it.Kind]++
		}
	}
	return out
}

func TestProgressAndStuckWarnings(t *testing.T) {
	f := setup(t)
	c := &clock{now: time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local)}
	f.e.now = c.Now
	var notified []Event
	var notifyMu sync.Mutex
	f.e.SetNotify(func(ev Event) {
		notifyMu.Lock()
		notified = append(notified, ev)
		notifyMu.Unlock()
	})

	started, proceed := make(chan struct{}), make(chan struct{})
	f.fake.fn = func(ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		sink.Event(runner.EventSystem, "Cụm Dev-UAT bắt đầu")
		sink.Event(runner.EventStep, "Bước 2/3 · Người review\nXem lại thay đổi")
		sink.Event(runner.EventStep, "Cụm Kiểm thử · Bước 1/1 · Tester") // bước của cụm được gọi sang không làm lệch số bước
		sink.Event(runner.EventTool, `Read {"file":"a.go"}`)
		u := runner.Usage{Input: 300, Output: 50, Turns: 4}
		sink.Usage(u)
		close(started)
		select {
		case <-proceed:
		case <-ctx.Done():
			return runner.Result{Usage: u}, context.Cause(ctx)
		}
		// Bảy lần gọi cùng một lệnh, lời mô tả mỗi lần một khác: chạm ngưỡng 5 một lần, chỉ cảnh báo một lần.
		for i := 0; i < 7; i++ {
			sink.Event(runner.EventTool, fmt.Sprintf(`Bash {"command":"npm test","description":"chạy lần %d"}`, i+1))
			sink.Event(runner.EventToolResult, "lỗi như cũ")
		}
		return runner.Result{Text: "xong", Usage: u}, nil
	}

	task := f.task("Việc dài")
	if f.e.Progress(task.ID) != nil {
		t.Fatal("task chưa chạy mà đã có tiến độ")
	}
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	<-started

	p := f.e.Progress(task.ID)
	if p == nil || p.Step != 2 || p.Steps != 3 || p.Role != "Người review" || p.Doing != `gọi Read {"file":"a.go"}` || p.Turns != 4 || p.Tokens != 350 ||
		p.Stalled || p.Looping || p.Repeats != 1 || p.StallMinutes != 10 || !p.StartedAt.Equal(c.Now()) || !p.LastEventAt.Equal(c.Now()) {
		t.Fatalf("tiến độ lúc đang chạy: %+v", p)
	}

	// Chín phút im lặng: chưa tới ngưỡng 10 phút.
	c.add(9 * time.Minute)
	f.e.Tick(f.ctx)
	if p = f.e.Progress(task.ID); p.Stalled || f.kinds(task.ID)["run.stalled"] != 0 {
		t.Fatalf("chưa tới ngưỡng mà đã cảnh báo: %+v", p)
	}
	// Quá ngưỡng: cảnh báo đúng một lần dù vòng điều phối chạy nhiều lần.
	c.add(2 * time.Minute)
	f.e.Tick(f.ctx)
	f.e.Tick(f.ctx)
	if p = f.e.Progress(task.ID); !p.Stalled || f.kinds(task.ID)["run.stalled"] != 1 {
		t.Fatalf("im lặng 11 phút: tiến độ %+v, nhật ký %v", p, f.kinds(task.ID))
	}
	if f.status(task.ID) != store.StatusRunning {
		t.Fatal("workbench không được tự dừng agent khi nghi nó kẹt")
	}

	close(proceed)
	f.waitFor(task.ID, store.StatusReview)
	if f.e.Progress(task.ID) != nil {
		t.Error("task chạy xong mà vẫn còn tiến độ")
	}
	if kinds := f.kinds(task.ID); kinds["run.looping"] != 1 || kinds["run.stalled"] != 1 {
		t.Errorf("mỗi loại cảnh báo chỉ một lần cho một lần chạy: %v", kinds)
	}
	notifyMu.Lock()
	defer notifyMu.Unlock()
	var stalled, looping string
	for _, ev := range notified {
		switch ev.Kind {
		case "run.stalled":
			stalled = ev.Message
		case "run.looping":
			looping = ev.Message
		}
	}
	if !strings.Contains(stalled, "không có động tĩnh nào trong 10 phút") || !strings.Contains(stalled, `gọi Read {"file":"a.go"}`) || !strings.Contains(stalled, "không tự dừng") {
		t.Errorf("lời cảnh báo im lặng: %q", stalled)
	}
	if !strings.Contains(looping, "5 lần liên tiếp") || !strings.Contains(looping, `Bash {"command":"npm test"`) {
		t.Errorf("lời cảnh báo lặp: %q", looping)
	}
}

func TestStuckWarningsCanBeTurnedOff(t *testing.T) {
	f := setup(t)
	c := &clock{now: time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local)}
	f.e.now = c.Now
	set := store.DefaultSettings()
	set.StallMinutes, set.LoopRepeats = 0, 0
	if err := f.st.SaveSettings(f.ctx, set); err != nil {
		t.Fatal(err)
	}
	started, proceed := make(chan struct{}), make(chan struct{})
	f.fake.fn = func(ctx context.Context, _ runner.Request, sink runner.Sink) (runner.Result, error) {
		for i := 0; i < 20; i++ {
			sink.Event(runner.EventTool, `Bash {"command":"npm test"}`)
		}
		close(started)
		<-proceed
		return runner.Result{Text: "xong"}, nil
	}
	task := f.task("Việc dài")
	f.enqueue(task.ID)
	f.e.Tick(f.ctx)
	<-started
	c.add(5 * time.Hour)
	f.e.Tick(f.ctx)
	if p := f.e.Progress(task.ID); p == nil || p.Stalled || p.Looping || p.Repeats != 20 {
		t.Errorf("đã tắt cảnh báo: %+v", p)
	}
	close(proceed)
	f.waitFor(task.ID, store.StatusReview)
	if kinds := f.kinds(task.ID); kinds["run.stalled"] != 0 || kinds["run.looping"] != 0 {
		t.Errorf("đã tắt mà vẫn cảnh báo: %v", kinds)
	}
}
