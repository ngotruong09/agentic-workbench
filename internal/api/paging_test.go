package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"workbench/internal/store"
)

// Nhật ký trả theo trang, mới nhất trước, kèm tổng số; trang vượt quá thì về trang cuối.
func TestActivityPaging(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	before, err := e.st.CountActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 120; i++ {
		if err := e.st.AddActivity(ctx, "thu.dong", nil, fmt.Sprintf("dòng %03d", i)); err != nil {
			t.Fatal(err)
		}
	}
	total := before + 120

	type page struct {
		Activity []store.Activity `json:"activity"`
		Total    int              `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"pageSize"`
		Pages    int              `json:"pages"`
	}
	var first page
	if code := e.call("GET", "/api/activity", nil, &first); code != http.StatusOK || len(first.Activity) != 50 || first.Total != total ||
		first.Page != 1 || first.PageSize != 50 || first.Pages != (total+49)/50 || first.Activity[0].Message != "dòng 120" || first.Activity[49].Message != "dòng 071" {
		t.Fatalf("trang đầu mặc định: HTTP %d, %d dòng, tổng %d, trang %d/%d cỡ %d", code, len(first.Activity), first.Total, first.Page, first.Pages, first.PageSize)
	}

	var second page
	e.call("GET", "/api/activity?page=2&pageSize=20", nil, &second)
	if len(second.Activity) != 20 || second.Page != 2 || second.PageSize != 20 || second.Total != total ||
		second.Activity[0].Message != "dòng 100" || second.Activity[19].Message != "dòng 081" {
		t.Errorf("trang 2 cỡ 20: %d dòng, trang %d, đầu %q", len(second.Activity), second.Page, second.Activity[0].Message)
	}

	// Mọi trang ghép lại đủ tổng số dòng và không dòng nào lặp.
	seen := map[int64]bool{}
	for n := 1; ; n++ {
		var p page
		e.call("GET", fmt.Sprintf("/api/activity?page=%d&pageSize=50", n), nil, &p)
		for _, a := range p.Activity {
			if seen[a.ID] {
				t.Fatalf("dòng %d lặp ở trang %d", a.ID, n)
			}
			seen[a.ID] = true
		}
		if n >= p.Pages {
			break
		}
	}
	if len(seen) != total {
		t.Errorf("ghép các trang được %d dòng, cần %d", len(seen), total)
	}

	var last page
	e.call("GET", "/api/activity?page=999&pageSize=50", nil, &last)
	if last.Page != last.Pages || len(last.Activity) != total-(last.Pages-1)*50 {
		t.Errorf("trang vượt quá: trang %d/%d với %d dòng", last.Page, last.Pages, len(last.Activity))
	}

	for _, query := range []string{"page=0", "page=x", "pageSize=0", "pageSize=201", "pageSize=x"} {
		var bad struct{ Error string }
		if code := e.call("GET", "/api/activity?"+query, nil, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "phải") {
			t.Errorf("%s: HTTP %d %q", query, code, bad.Error)
		}
	}
}

// Danh sách phiên chat: có limit thì chỉ trả chừng đó phiên vừa hoạt động nhất, luôn kèm tổng số phiên.
func TestChatListLimit(t *testing.T) {
	e := newEnv(t)
	_, claudeID, _ := e.seed()
	for i := 1; i <= 7; i++ {
		var chat store.Chat
		if code := e.call("POST", "/api/chats", map[string]any{"providerId": claudeID, "title": fmt.Sprintf("Phiên %d", i)}, &chat); code != http.StatusCreated {
			t.Fatalf("tạo phiên %d: HTTP %d", i, code)
		}
	}

	type list struct {
		Chats []store.Chat `json:"chats"`
		Total int          `json:"total"`
	}
	var all list
	if code := e.call("GET", "/api/chats", nil, &all); code != http.StatusOK || len(all.Chats) != 7 || all.Total != 7 {
		t.Fatalf("không có limit: HTTP %d, %d phiên, tổng %d", code, len(all.Chats), all.Total)
	}
	var some list
	e.call("GET", "/api/chats?limit=3", nil, &some)
	if len(some.Chats) != 3 || some.Total != 7 {
		t.Fatalf("limit=3: %d phiên, tổng %d", len(some.Chats), some.Total)
	}
	for i, c := range some.Chats {
		if c.ID != all.Chats[i].ID {
			t.Errorf("limit=3 phải là 3 phiên đầu của danh sách đầy đủ: vị trí %d là #%d, cần #%d", i, c.ID, all.Chats[i].ID)
		}
	}
	var more list
	e.call("GET", "/api/chats?limit=50", nil, &more)
	if len(more.Chats) != 7 || more.Total != 7 {
		t.Errorf("limit lớn hơn số phiên: %d phiên, tổng %d", len(more.Chats), more.Total)
	}
	for _, query := range []string{"limit=0", "limit=-1", "limit=x"} {
		var bad struct{ Error string }
		if code := e.call("GET", "/api/chats?"+query, nil, &bad); code != http.StatusBadRequest || !strings.Contains(bad.Error, "limit") {
			t.Errorf("%s: HTTP %d %q", query, code, bad.Error)
		}
	}
}
