package api

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"workbench/internal/store"
)

type taskPage struct {
	Tasks    []store.Task `json:"tasks"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"pageSize"`
	Pages    int          `json:"pages"`
}

func TestTaskListFiltersSortsPagesAndExports(t *testing.T) {
	e := newEnv(t)
	projectID, claudeID, _ := e.seed()
	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "k", "models": []string{"m1"}}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}
	var crew store.Crew
	if code := e.call("POST", "/api/crews", crewBody("Dev-UAT", hub.ID), &crew); code != http.StatusCreated {
		t.Fatalf("tạo cụm: HTTP %d", code)
	}
	create := func(body map[string]any) int64 {
		t.Helper()
		var task store.Task
		if code := e.call("POST", "/api/tasks", body, &task); code != http.StatusCreated {
			t.Fatalf("tạo task %v: HTTP %d", body["title"], code)
		}
		return task.ID
	}
	t1 := create(map[string]any{"title": "Báo cáo tuần", "prompt": "tổng hợp số liệu", "priority": "high", "dueDate": "2026-12-30"})
	t2 := create(map[string]any{"title": "viết API đăng nhập", "assignee": "me", "projectId": projectID, "priority": "low", "dueDate": "2027-01-05T17:00", "status": "doing"})
	t3 := create(map[string]any{"title": "Rà soát BÁO CÁO", "prompt": "Dòng 1\nDòng <2> & hết", "assignee": "agent", "projectId": projectID, "providerId": claudeID})
	t4 := create(map[string]any{"title": "Kiểm thử cụm", "assignee": "crew", "projectId": projectID, "crewId": crew.ID})

	ids := func(query string) []int64 {
		t.Helper()
		var page taskPage
		if code := e.call("GET", "/api/tasks/search?"+query, nil, &page); code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", query, code)
		}
		out := []int64{}
		for _, task := range page.Tasks {
			out = append(out, task.ID)
		}
		if page.Total != len(out) {
			t.Fatalf("%s: total %d nhưng trang có %d task", query, page.Total, len(out))
		}
		return out
	}
	want := func(query string, expect ...int64) {
		t.Helper()
		got := ids(query)
		if len(got) != len(expect) {
			t.Fatalf("%s: nhận %v, muốn %v", query, got, expect)
		}
		for i := range got {
			if got[i] != expect[i] {
				t.Fatalf("%s: nhận %v, muốn %v", query, got, expect)
			}
		}
	}
	today, day := time.Now().Format("2006-01-02"), 24*time.Hour
	yesterday, tomorrow := time.Now().Add(-day).Format("2006-01-02"), time.Now().Add(day).Format("2006-01-02")

	want("", t4, t3, t2, t1) // mặc định: mới nhất trước
	want("q="+url.QueryEscape("báo cáo"), t3, t1)
	want("q="+url.QueryEscape("  SỐ LIỆU "), t1) // tìm cả trong nội dung, không phân biệt hoa thường
	want("q="+url.QueryEscape("#"+itoa(t2)), t2)
	want("status=doing", t2)
	want("status=todo,doing", t4, t3, t2, t1)
	want("status=done")
	want("who=none", t1)
	want("who=me", t2)
	want("who=agent", t3)
	want("who=agent:"+itoa(claudeID), t3)
	want("who=agent:" + itoa(hub.ID))
	want("who=crew", t4)
	want("who=crew:"+itoa(crew.ID), t4)
	want("priority=high", t1)
	want("project="+itoa(projectID), t4, t3, t2)
	want("project="+itoa(projectID)+"&who=me&priority=low&status=doing", t2)
	want("dueFrom=2026-12-30&dueTo=2026-12-31", t1)
	want("dueFrom=2027-01-05", t2) // hạn có kèm giờ vẫn tính theo ngày
	want("dueTo=2027-01-05", t2, t1)
	want("createdFrom="+today+"&createdTo="+today, t4, t3, t2, t1)
	want("createdTo=" + yesterday)
	want("createdFrom=" + tomorrow)
	want("sort=id&dir=asc", t1, t2, t3, t4)
	want("sort=title&dir=asc", t1, t4, t3, t2)
	want("sort=due&dir=asc", t1, t2, t4, t3) // task không hạn luôn nằm cuối
	want("sort=due&dir=desc", t2, t1, t4, t3)
	want("sort=priority&dir=desc", t1, t4, t3, t2)
	want("sort=status&dir=asc", t4, t3, t1, t2)

	var page taskPage
	if code := e.call("GET", "/api/tasks/search?pageSize=3&page=2", nil, &page); code != 200 || page.Total != 4 || page.Pages != 2 || page.Page != 2 || len(page.Tasks) != 1 || page.Tasks[0].ID != t1 {
		t.Fatalf("trang 2: HTTP %d %+v", code, page)
	}
	if code := e.call("GET", "/api/tasks/search?pageSize=3&page=9", nil, &page); code != 200 || page.Page != 2 || len(page.Tasks) != 1 {
		t.Fatalf("trang vượt quá phải về trang cuối: HTTP %d %+v", code, page)
	}
	if code := e.call("GET", "/api/tasks/search?status=done", nil, &page); code != 200 || page.Tasks == nil || page.Total != 0 || page.Pages != 1 || page.Page != 1 {
		t.Fatalf("không có task khớp: HTTP %d %+v", code, page)
	}
	for _, bad := range []string{"status=xyz", "pageSize=0", "pageSize=999", "page=0", "sort=abc", "dir=up", "createdFrom=31/12/2026", "dueTo=mai", "who=me:1", "who=ai", "priority=gap", "project=x"} {
		var out struct{ Error string }
		if code := e.call("GET", "/api/tasks/search?"+bad, nil, &out); code != http.StatusBadRequest || out.Error == "" {
			t.Errorf("%s: HTTP %d %q, muốn 400", bad, code, out.Error)
		}
	}

	// Xuất Excel: đúng bộ lọc, không phân trang.
	sheet := func(query string) string {
		t.Helper()
		resp, err := http.Get(e.srv.URL + "/api/tasks/export?" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ||
			!strings.Contains(resp.Header.Get("Content-Disposition"), `attachment; filename="workbench-task-`) {
			t.Fatalf("xuất %s: HTTP %d, header %v", query, resp.StatusCode, resp.Header)
		}
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("file xuất không phải xlsx: %v", err)
		}
		f, err := zr.Open("xl/worksheets/sheet1.xml")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		body, _ := io.ReadAll(f)
		return string(body)
	}
	all := sheet("pageSize=1&page=3&sort=id&dir=asc")
	if strings.Count(all, "<row ") != 5 || !strings.Contains(all, "Nội dung giao việc") {
		t.Fatalf("xuất tất cả phải có dòng tiêu đề và 4 task: %d dòng", strings.Count(all, "<row "))
	}
	if !(strings.Index(all, "Báo cáo tuần") < strings.Index(all, "Kiểm thử cụm")) {
		t.Fatal("file xuất phải theo đúng thứ tự sắp xếp")
	}
	one := sheet("who=agent")
	if strings.Count(one, "<row ") != 2 || !strings.Contains(one, "Rà soát BÁO CÁO") || !strings.Contains(one, "Claude Code (CLI) · sonnet") ||
		!strings.Contains(one, "Dòng 1\nDòng &lt;2&gt; &amp; hết") || !strings.Contains(one, "Cần làm") || strings.Contains(one, "Báo cáo tuần") {
		t.Fatalf("xuất theo bộ lọc: %s", one)
	}
	if none := sheet("status=done"); strings.Count(none, "<row ") != 1 {
		t.Fatal("không có task khớp thì file chỉ có dòng tiêu đề")
	}
	var out struct{ Error string }
	if code := e.call("GET", "/api/tasks/export?status=xyz", nil, &out); code != http.StatusBadRequest || out.Error == "" {
		t.Fatalf("xuất với bộ lọc sai: HTTP %d %q", code, out.Error)
	}
}
