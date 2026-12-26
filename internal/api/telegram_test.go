package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// Bot trong môi trường thử trỏ tới một địa chỉ không có ai nghe, nên chỉ thử được phần cấu hình.
func TestTelegramConfigAPI(t *testing.T) {
	e := newEnv(t)
	var v map[string]any
	if code := e.call("GET", "/api/telegram", nil, &v); code != 200 || v["state"] != "off" || v["hasToken"] != false || v["details"] != true {
		t.Fatalf("GET lúc đầu: %d %v", code, v)
	}
	var fail map[string]string
	if code := e.call("PUT", "/api/telegram", map[string]any{"token": "abc", "enabled": true}, &fail); code != 400 || !strings.Contains(fail["error"], "Token không đúng dạng") {
		t.Errorf("token sai dạng: %d %v", code, fail)
	}
	if code := e.call("PUT", "/api/telegram", map[string]any{"enabled": true}, &fail); code != 400 {
		t.Errorf("bật khi chưa có token: %d %v", code, fail)
	}
	if code := e.call("POST", "/api/telegram/pair", nil, &fail); code != 400 {
		t.Errorf("ghép đôi khi chưa có token: %d %v", code, fail)
	}

	// Chưa nối được Telegram thì token vẫn được lưu, và không bao giờ quay lại trong phản hồi.
	const token = "123456789:AAtestTOKENtestTOKENtestTOKENtest123"
	if code := e.call("PUT", "/api/telegram", map[string]any{"token": token, "enabled": false, "details": false}, &v); code != 200 || v["hasToken"] != true || v["details"] != false {
		t.Fatalf("lưu token: %d %v", code, v)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), token) {
		t.Errorf("phản hồi chứa token: %s", raw)
	}
	if cfg, _ := e.st.GetTelegram(t.Context()); cfg.Token != token {
		t.Errorf("token chưa được lưu: %+v", cfg)
	}
	if code := e.call("POST", "/api/telegram/test", nil, &fail); code != 400 || !strings.Contains(fail["error"], "Chưa ghép đôi") {
		t.Errorf("gửi thử khi chưa ghép đôi: %d %v", code, fail)
	}
	var acts struct {
		Activity []struct{ Kind, Message string } `json:"activity"`
	}
	e.call("GET", "/api/activity", nil, &acts)
	for _, a := range acts.Activity {
		if strings.Contains(a.Message, token) {
			t.Errorf("nhật ký chứa token: %q", a.Message)
		}
	}
	if code := e.call("DELETE", "/api/telegram", nil, &v); code != 200 || v["hasToken"] != false {
		t.Errorf("xóa token: %d %v", code, v)
	}
}
