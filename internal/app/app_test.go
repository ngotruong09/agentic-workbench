package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"workbench/internal/api"
)

// Bảng quyết định khi cổng đã có chương trình khác giữ: không bao giờ đụng tới chương trình không phải workbench, không
// tự tắt một workbench đang chạy dở việc, và không tự tắt bản cũ vì không biết nó có đang chạy dở việc gì.
func TestDecide(t *testing.T) {
	db := filepath.Join(t.TempDir(), "workbench.db")
	self := api.Health{Status: "ok", App: api.AppName, PID: 1, Exe: selfExe(), DB: db, Build: Build(), CanStop: true}
	newer := self
	newer.Build = "bản-khác"
	busy := newer
	busy.Tasks = 1
	chatting := newer
	chatting.Chats = 1
	elsewhere := newer
	elsewhere.DB = filepath.Join(t.TempDir(), "khác.db")

	for name, c := range map[string]struct {
		other   Other
		restart bool
		want    Action
	}{
		"chương trình khác":               {Other{}, false, Refuse},
		"chương trình khác, -restart":     {Other{}, true, Refuse},
		"chính bản này":                   {Other{Workbench: true, Health: self}, false, Open},
		"chính bản này, -restart":         {Other{Workbench: true, Health: self}, true, Replace},
		"bản khác, đang rảnh":             {Other{Workbench: true, Health: newer}, false, Replace},
		"bản khác, đang chạy task":        {Other{Workbench: true, Health: busy}, false, Ask},
		"bản khác, đang chat":             {Other{Workbench: true, Health: chatting}, false, Ask},
		"bản khác, đang chạy, -restart":   {Other{Workbench: true, Health: busy}, true, Replace},
		"workbench của database khác":     {Other{Workbench: true, Health: elsewhere}, false, Refuse},
		"database khác, -restart":         {Other{Workbench: true, Health: elsewhere}, true, Replace},
		"bản cũ không tự giới thiệu":      {Other{Workbench: true, Legacy: true, Health: api.Health{Status: "ok"}}, false, Ask},
		"bản cũ không tự giới thiệu, -re": {Other{Workbench: true, Legacy: true, Health: api.Health{Status: "ok"}}, true, Replace},
	} {
		if got := Decide(c.other, db, c.restart); got != c.want {
			t.Errorf("%s: nhận %d, muốn %d", name, got, c.want)
		}
	}
}

// Probe nhận ra workbench qua /api/health, và coi mọi thứ khác đang nghe ở cổng đó là chương trình lạ.
func TestProbe(t *testing.T) {
	serve := func(body string, status int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://")
	}
	wb, _ := json.Marshal(api.Health{Status: "ok", App: api.AppName, PID: 4321, Tasks: 2, CanStop: true})

	if o, found := Probe(serve(string(wb), 200)); !found || !o.Workbench || o.Legacy || o.PID != 4321 || o.Idle() || !strings.Contains(o.Describe(), "2 task") {
		t.Errorf("workbench: %+v (found=%v)", o, found)
	}
	// Tiến trình test không tên là workbench, nên một trang chỉ trả {"status":"ok"} không được coi là workbench bản cũ.
	if o, found := Probe(serve(`{"status":"ok"}`, 200)); !found || o.Workbench {
		t.Errorf("chương trình lạ trả status ok: %+v (found=%v)", o, found)
	}
	if o, found := Probe(serve(`<html>404</html>`, 404)); !found || o.Workbench {
		t.Errorf("web server khác: %+v (found=%v)", o, found)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := ln.Addr().String()
	ln.Close()
	if o, found := Probe(free); found {
		t.Errorf("cổng trống mà Probe thấy có chương trình: %+v", o)
	}
}

// Listen trả về BusyError nói rõ ai đang giữ cổng; cổng trống thì giữ được.
func TestListenBusy(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")

	_, err := Listen(addr)
	var busy *BusyError
	if !errors.As(err, &busy) || busy.Other.Workbench || !strings.Contains(err.Error(), "-addr") {
		t.Fatalf("muốn BusyError của chương trình lạ, nhận %v", err)
	}
	if err := StopOther(busy.Other, "test"); err == nil {
		t.Error("StopOther phải từ chối chương trình không phải workbench")
	}

	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("cổng trống: %v", err)
	}
	ln.Close()
}

// Chạy một workbench thật trên database tạm: /api/health giới thiệu đúng tiến trình này, và POST /api/shutdown tắt nó
// đàng hoàng (Wait trả về, database đóng được) mà không cần tín hiệu nào từ bên ngoài.
func TestStartHealthShutdown(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "data", "workbench.db")
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	a, err := Start(context.Background(), ln, Options{Addr: addr, DBPath: db, ClaudeBin: "claude", CrewDir: filepath.Join(dir, "crew"), UVBin: "uv"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopped := false
	defer func() {
		if !stopped {
			a.Stop()
			a.Wait()
		}
	}()

	o, found := Probe(addr)
	if !found || !o.Workbench || o.Legacy || o.PID != os.Getpid() || !o.CanStop || !o.Idle() || !o.SameBuild() || !o.SameDB(db) {
		t.Fatalf("Probe: %+v (found=%v)", o, found)
	}
	if Decide(o, db, false) != Open || Decide(o, filepath.Join(dir, "khác.db"), false) != Refuse {
		t.Errorf("Decide với chính mình: %d, với database khác: %d", Decide(o, db, false), Decide(o, filepath.Join(dir, "khác.db"), false))
	}
	if _, err := Listen(addr); err == nil {
		t.Error("giữ được cổng lần hai khi workbench đang chạy")
	}

	// Trang web khác không tắt được workbench: thiếu content-type JSON hoặc origin lạ đều bị chặn.
	post := func(set func(*http.Request)) int {
		req, _ := http.NewRequest(http.MethodPost, a.URL+"/api/shutdown", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		set(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /api/shutdown: %v", err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); code != http.StatusForbidden {
		t.Errorf("origin lạ: muốn 403, nhận %d", code)
	}
	if code := post(func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); code != http.StatusUnsupportedMediaType {
		t.Errorf("content-type lạ: muốn 415, nhận %d", code)
	}
	select {
	case <-a.Done():
		t.Fatal("workbench tắt dù yêu cầu tắt đã bị chặn")
	case <-time.After(500 * time.Millisecond):
	}

	if code := post(func(*http.Request) {}); code != http.StatusOK {
		t.Fatalf("POST /api/shutdown: %d", code)
	}
	select {
	case <-a.Done():
		stopped = true
	case <-time.After(30 * time.Second):
		t.Fatal("workbench không tắt sau POST /api/shutdown")
	}
	if err := a.Wait(); err != nil {
		t.Errorf("Wait: %v", err)
	}
	if _, found := Probe(addr); found {
		t.Error("cổng vẫn có chương trình nghe sau khi workbench tắt")
	}
	// Database đã đóng: mở lại và chạy tiếp được trên cùng file.
	ln, err = Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	again, err := Start(context.Background(), ln, Options{Addr: ln.Addr().String(), DBPath: db, ClaudeBin: "claude", CrewDir: filepath.Join(dir, "crew"), UVBin: "uv"})
	if err != nil {
		t.Fatalf("Start lần hai: %v", err)
	}
	again.Stop()
	if err := again.Wait(); err != nil {
		t.Errorf("Wait lần hai: %v", err)
	}
}

// Thư mục hiện tại đã có database thì dùng nó (cách chạy quen thuộc); chưa có ở đâu thì tạo ở thư mục hiện tại.
func TestDefaultPaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	want := Paths{DB: filepath.Join("data", "workbench.db"), Crew: "crew"}
	if p := DefaultPaths(); p != want {
		t.Errorf("chưa có database: %+v", p)
	}
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "workbench.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if p := DefaultPaths(); p != want {
		t.Errorf("thư mục hiện tại có database: %+v", p)
	}
}
