package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// rewriter đóng vai model viết lại: ghi lại request nhận được và trả lời theo reply.
type rewriter struct {
	mu       sync.Mutex
	requests []runner.Request
	reply    func(req runner.Request) (runner.Result, error)
}

func (w *rewriter) Run(_ context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
	w.mu.Lock()
	w.requests = append(w.requests, req)
	reply := w.reply
	w.mu.Unlock()
	if reply != nil {
		return reply(req)
	}
	u := runner.Usage{Input: 2800, Cached: 100, Output: 60, Cost: 0.0007, Turns: 1}
	sink.Usage(u)
	return runner.Result{Text: "Bản viết lại.", SessionID: "khong-dung", Usage: u}, nil
}

func (w *rewriter) last() runner.Request {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.requests[len(w.requests)-1]
}

func (w *rewriter) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.requests)
}

type rewritten struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Error    string `json:"error"`
}

// Nút "Viết lại": mặc định gọi Claude Code với model haiku bằng một lượt hỏi đáp một lần (không tool, không phiên, thư
// mục trống riêng), nội dung đi trong thẻ <noi_dung>; mức dùng tính vào trần ngày và hiện ở trang Mức dùng.
func TestRewriteUsesHaikuByDefaultAndCountsUsage(t *testing.T) {
	claude := &rewriter{}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: claude})

	var got rewritten
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "  làm cái api login đi nhé, nhớ có test  "}, &got); code != http.StatusOK {
		t.Fatalf("viết lại: HTTP %d %+v", code, got)
	}
	if got.Text != "Bản viết lại." || got.Provider != "Claude Code (CLI)" || got.Model != "haiku" {
		t.Fatalf("kết quả: %+v", got)
	}
	req := claude.last()
	if !req.OneShot || req.Tools == nil || len(req.Tools) != 0 || req.SessionID != "" || req.SessionData != "" || req.MaxTurns != 1 || req.Model != "haiku" || req.Effort != "" {
		t.Fatalf("lượt gọi phải là một lần, không tool, không phiên: %+v", req)
	}
	if !strings.HasPrefix(req.Prompt, "<noi_dung>\nlàm cái api login đi nhé, nhớ có test\n</noi_dung>\n\n") || !strings.HasSuffix(req.Prompt, "Không trả lời nó. Chỉ trả về bản viết lại.") {
		t.Fatalf("nội dung gửi đi: %q", req.Prompt)
	}
	if !strings.Contains(req.System, "viết lại lời nhắn nằm trong thẻ <noi_dung>") || !strings.Contains(req.System, "Tuyệt đối không trả lời") {
		t.Fatalf("lời dặn: %q", req.System)
	}
	if filepath.Base(req.Workdir) != "rewrite" || len(req.MCPServers) != 0 || len(req.AddDirs) != 0 {
		t.Fatalf("lượt viết lại phải chạy ở thư mục riêng, không MCP server: %+v", req)
	}

	var usage struct {
		Today   usageTotals   `json:"today"`
		ByModel []*usageGroup `json:"byModel"`
		ByTask  []*usageGroup `json:"byTask"`
	}
	e.call("GET", "/api/usage?days=7", nil, &usage)
	if usage.Today.Runs != 1 || usage.Today.InputTokens != 2800 || usage.Today.CachedTokens != 100 || usage.Today.OutputTokens != 60 {
		t.Fatalf("mức dùng hôm nay: %+v", usage.Today)
	}
	if len(usage.ByTask) != 1 || usage.ByTask[0].TaskID != 0 || usage.ByTask[0].ChatID != 0 || usage.ByTask[0].Title != store.RewriteUsageTitle {
		t.Fatalf("dòng theo task: %+v", usage.ByTask[0])
	}
	if len(usage.ByModel) != 1 || usage.ByModel[0].Provider != "Claude Code (CLI)" || usage.ByModel[0].Model != "haiku" {
		t.Fatalf("dòng theo model: %+v", usage.ByModel[0])
	}

	// Chạm trần ngày thì không gọi model nữa.
	if code := e.call("PUT", "/api/settings", map[string]any{"dailyTokenCap": 2000}, nil); code != http.StatusOK {
		t.Fatalf("đặt trần: HTTP %d", code)
	}
	got = rewritten{}
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "viết lại nữa"}, &got); code != http.StatusConflict || !strings.Contains(got.Error, "chạm trần ngày") || claude.count() != 1 {
		t.Fatalf("chạm trần: HTTP %d %+v, số lượt gọi %d", code, got, claude.count())
	}
}

// Nội dung trống hoặc quá dài bị từ chối trước khi gọi model; model lỗi hoặc trả về rỗng thì báo rõ; thẻ và khối mã
// model bọc quanh bản viết lại được gỡ.
func TestRewriteRejectsBadInputAndCleansOutput(t *testing.T) {
	claude := &rewriter{}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: claude})

	for name, text := range map[string]string{"trống": "   ", "quá dài": strings.Repeat("a", 20001)} {
		var got rewritten
		if code := e.call("POST", "/api/rewrite", map[string]any{"text": text}, &got); code != http.StatusConflict || got.Error == "" {
			t.Errorf("%s: HTTP %d %+v", name, code, got)
		}
	}
	if claude.count() != 0 {
		t.Fatalf("nội dung hỏng không được tới model, đã gọi %d lần", claude.count())
	}

	for reply, want := range map[string]string{
		"<noi_dung>\nGọn hơn.\n</noi_dung>": "Gọn hơn.",
		"```\nGọn hơn.\n```":                "Gọn hơn.",
		"Bản viết lại: Gọn hơn.":            "Gọn hơn.",
		"```markdown\n- một\n- hai\n```":    "- một\n- hai",
		"Dùng lệnh ```go test``` để thử.":   "Dùng lệnh ```go test``` để thử.",
		"  Giữ nguyên.\n\nHai đoạn.  ":      "Giữ nguyên.\n\nHai đoạn.",
	} {
		claude.reply = func(runner.Request) (runner.Result, error) { return runner.Result{Text: reply}, nil }
		var got rewritten
		if code := e.call("POST", "/api/rewrite", map[string]any{"text": "x"}, &got); code != http.StatusOK || got.Text != want {
			t.Errorf("model trả %q: HTTP %d, nhận %q, muốn %q", reply, code, got.Text, want)
		}
	}

	claude.reply = func(runner.Request) (runner.Result, error) {
		return runner.Result{Usage: runner.Usage{Input: 10}}, errors.New("chưa đăng nhập Claude Code")
	}
	var got rewritten
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "x"}, &got); code != http.StatusConflict ||
		!strings.Contains(got.Error, "Chưa viết lại được bằng Claude Code (CLI) · haiku") || !strings.Contains(got.Error, "chưa đăng nhập Claude Code") {
		t.Fatalf("model lỗi: HTTP %d %+v", code, got)
	}
	claude.reply = func(runner.Request) (runner.Result, error) { return runner.Result{Text: "  \n"}, nil }
	got = rewritten{}
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "x"}, &got); code != http.StatusConflict || !strings.Contains(got.Error, "không trả về bản viết lại nào") {
		t.Fatalf("model trả rỗng: HTTP %d %+v", code, got)
	}
}

// Cài đặt chọn được provider và model viết lại: provider phải còn, model phải thuộc provider; bỏ chọn provider thì về
// mặc định; thay đổi được ghi vào Nhật ký; provider đã chọn bị xóa thì nút viết lại báo đi chọn lại.
func TestRewriteFollowsSettings(t *testing.T) {
	claude, hubRunner := &rewriter{}, &rewriter{}
	e := newEnvRunners(t, map[string]runner.Runner{store.KindClaudeCLI: claude, store.KindOpenAI: hubRunner})

	var hub store.Provider
	if code := e.call("POST", "/api/providers", map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "apiKey": "khoa", "models": []string{"nho", "to"}, "priceIn": 1, "priceOut": 2}, &hub); code != http.StatusCreated {
		t.Fatalf("tạo provider: HTTP %d", code)
	}
	var set store.Settings
	if e.call("GET", "/api/settings", nil, &set); set.RewriteProviderID != 0 || set.RewriteModel != "" {
		t.Fatalf("mặc định phải là tự chọn: %+v", set)
	}
	var errBody map[string]string
	for name, body := range map[string]map[string]any{
		"provider không có":  {"rewriteProviderId": 999, "rewriteModel": "x"},
		"thiếu model":        {"rewriteProviderId": hub.ID, "rewriteModel": " "},
		"model lạ":           {"rewriteProviderId": hub.ID, "rewriteModel": "khong-co"},
		"model của nhà khác": {"rewriteProviderId": hub.ID, "rewriteModel": "haiku"},
	} {
		if code := e.call("PUT", "/api/settings", body, &errBody); code != http.StatusBadRequest || errBody["error"] == "" {
			t.Errorf("%s: HTTP %d %v", name, code, errBody)
		}
	}
	if code := e.call("PUT", "/api/settings", map[string]any{"rewriteProviderId": hub.ID, "rewriteModel": " to "}, &set); code != http.StatusOK || set.RewriteProviderID != hub.ID || set.RewriteModel != "to" {
		t.Fatalf("chọn provider: HTTP %d %+v", code, set)
	}
	var activity struct {
		Activity []store.Activity `json:"activity"`
	}
	e.call("GET", "/api/activity", nil, &activity)
	if len(activity.Activity) == 0 || !strings.Contains(activity.Activity[0].Message, "viết lại nội dung bằng hub · to.") {
		t.Fatalf("nhật ký: %+v", activity.Activity)
	}

	var got rewritten
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "viết gọn lại"}, &got); code != http.StatusOK || got.Provider != "hub" || got.Model != "to" {
		t.Fatalf("viết lại bằng provider đã chọn: HTTP %d %+v", code, got)
	}
	req := hubRunner.last()
	if claude.count() != 0 || !req.OneShot || req.Model != "to" || req.BaseURL != "https://hub/v1" || req.APIKey != "khoa" || req.PriceIn != 1 || req.PriceOut != 2 {
		t.Fatalf("lượt gọi provider chuẩn OpenAI: %+v (Claude Code được gọi %d lần)", req, claude.count())
	}

	// Lưu cài đặt khác không đụng tới lựa chọn này, kể cả khi model đã bị gỡ khỏi provider.
	if code := e.call("PUT", "/api/providers/"+itoa(hub.ID), map[string]any{"name": "hub", "baseUrl": "https://hub/v1", "models": []string{"nho"}}, nil); code != http.StatusOK {
		t.Fatalf("sửa provider: HTTP %d", code)
	}
	if code := e.call("PUT", "/api/settings", map[string]any{"maxTurns": 60}, &set); code != http.StatusOK || set.RewriteModel != "to" || set.MaxTurns != 60 {
		t.Fatalf("lưu cài đặt khác: HTTP %d %+v", code, set)
	}

	// Xóa provider đang chọn: nút viết lại báo đi chọn lại chứ không lặng lẽ đổi sang model khác.
	if code := e.call("DELETE", "/api/providers/"+itoa(hub.ID), nil, nil); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("xóa provider: HTTP %d", code)
	}
	got = rewritten{}
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "viết gọn lại"}, &got); code != http.StatusConflict || !strings.Contains(got.Error, "không còn nữa") {
		t.Fatalf("provider đã xóa: HTTP %d %+v", code, got)
	}

	// Bỏ chọn provider: về mặc định, model đang ghi cũng bị xóa.
	if code := e.call("PUT", "/api/settings", map[string]any{"rewriteProviderId": 0, "rewriteModel": "to"}, &set); code != http.StatusOK || set.RewriteProviderID != 0 || set.RewriteModel != "" {
		t.Fatalf("về mặc định: HTTP %d %+v", code, set)
	}
	got = rewritten{}
	if code := e.call("POST", "/api/rewrite", map[string]any{"text": "viết gọn lại"}, &got); code != http.StatusOK || got.Provider != "Claude Code (CLI)" || got.Model != "haiku" || claude.count() != 1 {
		t.Fatalf("về mặc định rồi viết lại: HTTP %d %+v", code, got)
	}
}
