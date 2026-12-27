package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// checkHistory kiểm tra lịch sử còn hợp lệ với endpoint: mỗi kết quả tool phải đứng ngay sau lời gọi tool của nó.
func checkHistory(t *testing.T, msgs []chatMessage) {
	t.Helper()
	if len(msgs) == 0 || msgs[0].Role != "system" {
		t.Fatalf("lịch sử phải mở đầu bằng lời dặn hệ thống: %+v", msgs)
	}
	open := map[string]bool{}
	for i, m := range msgs {
		switch m.Role {
		case "tool":
			if !open[m.ToolCallID] {
				t.Fatalf("tin %d: kết quả tool %q không có lời gọi đứng trước", i, m.ToolCallID)
			}
			delete(open, m.ToolCallID)
		default:
			if len(open) > 0 {
				t.Fatalf("tin %d: còn lời gọi tool chưa có kết quả: %v", i, open)
			}
			for _, c := range m.ToolCalls {
				open[c.ID] = true
			}
		}
	}
}

func call(id, name string) chatMessage {
	c := toolCall{ID: id, Type: "function"}
	c.Function.Name, c.Function.Arguments = name, `{}`
	return chatMessage{Role: "assistant", ToolCalls: []toolCall{c}}
}

func sessionJSON(t *testing.T, msgs []chatMessage) string {
	t.Helper()
	raw, err := json.Marshal(msgs) // dạng cũ: mảng tin nhắn trần
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func compactEvents(sink *recSink) []string {
	var out []string
	for _, e := range sink.events {
		if strings.HasPrefix(e, EventCompact+": ") {
			out = append(out, strings.TrimPrefix(e, EventCompact+": "))
		}
	}
	return out
}

func TestOpenAIPrunesOldToolResultsWithoutCallingModel(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{textResp("Xong.")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	big := strings.Repeat("dòng dữ liệu cũ\n", 500) // khoảng 10 KB
	history := []chatMessage{
		{Role: "system", Content: "s"},
		{Role: "user", Content: "đọc hai file"},
		call("a", "read_file"), {Role: "tool", ToolCallID: "a", Content: big},
		call("b", "read_file"), {Role: "tool", ToolCallID: "b", Content: big},
		{Role: "assistant", Content: "Đã đọc xong hai file."},
	}
	sink := &recSink{}
	res, err := OpenAI{}.Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "tiếp tục", Model: "m", BaseURL: srv.URL + "/v1", ContextLimit: 8000,
		SessionData: sessionJSON(t, history),
	}, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(llm.requests) != 1 {
		t.Fatalf("lược kết quả tool không được tốn lần gọi model nào: %d request", len(llm.requests))
	}
	sent := llm.requests[0].Messages
	checkHistory(t, sent)
	if len(sent) != len(history)+1 || sent[3].Content != prunedToolResult || sent[5].Content != prunedToolResult {
		t.Fatalf("hai kết quả tool cũ phải được thay bằng dòng ghi chú: %+v", sent)
	}
	if sent[1].Content != "đọc hai file" || sent[6].Content != "Đã đọc xong hai file." || sent[7].Content != "tiếp tục" {
		t.Fatalf("lời của người dùng và agent phải còn nguyên: %+v", sent)
	}
	notes := compactEvents(sink)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Đã lược bớt 2 kết quả tool cũ") {
		t.Fatalf("sự kiện tóm gọn: %q", notes)
	}
	if res.Usage.Turns != 1 || res.Usage.Context != 2100 || res.Usage.ContextLimit != 8000 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	saved := loadSession(res.SessionData)
	if saved.Tokens != 2100 || saved.Counted != len(saved.Messages) {
		t.Fatalf("phiên phải nhớ số đo ngữ cảnh gần nhất: tokens=%d counted=%d/%d", saved.Tokens, saved.Counted, len(saved.Messages))
	}
}

func TestOpenAISummarizesOldPartAndKeepsRecentTurns(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{textResp("TÓM TẮT: chốt 3 task, file a.go."), textResp("Tiếp nhé."), textResp("Vẫn nhớ.")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	long := strings.Repeat("bàn về cách chia việc. ", 300) // khoảng 8 KB
	history := []chatMessage{
		{Role: "system", Content: "s"},
		{Role: "user", Content: "YÊU CẦU ĐẦU " + long},
		{Role: "assistant", Content: "TRẢ LỜI ĐẦU " + long},
		{Role: "user", Content: "chốt 3 task nhé"},
		{Role: "assistant", Content: "TRẢ LỜI HAI " + long},
		call("a", "list_files"), {Role: "tool", ToolCallID: "a", Content: "a.go"},
		{Role: "assistant", Content: "Trong thư mục có a.go."},
	}
	sink := &recSink{}
	req := Request{
		Workdir: t.TempDir(), Prompt: "câu hỏi mới", Model: "m", BaseURL: srv.URL + "/v1", ContextLimit: 8000,
		PriceIn: 1, PriceOut: 1, SessionData: sessionJSON(t, history),
	}
	res, err := OpenAI{}.Run(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(llm.requests) != 2 {
		t.Fatalf("muốn 2 request (tóm tắt rồi trả lời), có %d", len(llm.requests))
	}
	sum := llm.requests[0]
	if len(sum.Tools) != 0 || len(sum.Messages) != 2 || sum.Messages[0].Content != summarizerPrompt {
		t.Fatalf("request tóm tắt không được kèm tool: %+v", sum)
	}
	for _, want := range []string{"[USER]\nYÊU CẦU ĐẦU", "[ASSISTANT]\nTRẢ LỜI ĐẦU", "chốt 3 task nhé", "TRẢ LỜI HAI"} {
		if !strings.Contains(sum.Messages[1].Content, want) {
			t.Fatalf("bản chép gửi đi tóm tắt thiếu %q", want)
		}
	}
	sent := llm.requests[1].Messages
	checkHistory(t, sent)
	// Phần cũ thành một tin tóm tắt (kèm nguyên văn yêu cầu gần nhất của phần đó); lời gọi tool gần nhất, câu trả lời
	// sau nó và tin nhắn mới còn nguyên.
	if len(sent) != 6 || !isSummary(sent[1]) || len(sent[2].ToolCalls) != 1 || sent[3].Role != "tool" || sent[3].Content != "a.go" ||
		sent[4].Content != "Trong thư mục có a.go." || sent[5].Content != "câu hỏi mới" {
		t.Fatalf("lịch sử sau khi tóm gọn sai: %+v", sent)
	}
	if !strings.Contains(sent[1].Content, "TÓM TẮT: chốt 3 task, file a.go.") || !strings.HasSuffix(sent[1].Content, summaryRequest+"\nchốt 3 task nhé") {
		t.Fatalf("tin tóm tắt sai: %q", sent[1].Content)
	}
	if strings.Contains(sent[1].Content, "YÊU CẦU ĐẦU") {
		t.Fatalf("nguyên văn phần cũ không được còn trong ngữ cảnh")
	}
	notes := compactEvents(sink)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Ngữ cảnh gần đầy nên workbench đã tóm gọn phần cũ của phiên (khoảng ") ||
		!strings.HasSuffix(notes[0], "\n\nTÓM TẮT: chốt 3 task, file a.go.") {
		t.Fatalf("sự kiện tóm gọn: %q", notes)
	}
	// Lần gọi tóm tắt cũng tính token và tiền, nhưng không tính là một lượt của agent.
	if res.Usage.Input != 4000 || res.Usage.Output != 200 || res.Usage.Turns != 1 || res.Usage.Cost < 0.0042-1e-9 || res.Usage.Cost > 0.0042+1e-9 {
		t.Fatalf("usage = %+v", res.Usage)
	}

	// Lượt sau nối tiếp từ lịch sử đã gọn, không tóm lại lần nữa.
	req.SessionData, req.Prompt = res.SessionData, "còn nhớ không"
	if _, err := (OpenAI{}).Run(context.Background(), req, sink); err != nil {
		t.Fatalf("Run lần hai: %v", err)
	}
	if len(llm.requests) != 3 || len(llm.requests[2].Messages) != 8 || !isSummary(llm.requests[2].Messages[1]) {
		t.Fatalf("lượt sau phải gửi lịch sử đã gọn: %d request", len(llm.requests))
	}
	if len(compactEvents(sink)) != 1 {
		t.Fatalf("lượt sau không được tóm gọn lần nữa: %q", compactEvents(sink))
	}
}

func TestOpenAIKeepsGoingWhenSummaryFails(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "không phục vụ", http.StatusForbidden)
			return
		}
		w.Write([]byte(textResp("Vẫn trả lời được.")))
	}))
	defer srv.Close()
	long := strings.Repeat("bàn về cách chia việc. ", 400)
	history := []chatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: long}, {Role: "assistant", Content: long}}
	sink := &recSink{}
	res, err := OpenAI{}.Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "tiếp", Model: "m", BaseURL: srv.URL + "/v1", ContextLimit: 8000, SessionData: sessionJSON(t, history),
	}, sink)
	if err != nil || res.Text != "Vẫn trả lời được." {
		t.Fatalf("tóm tắt lỗi thì vẫn phải gửi thử: text=%q err=%v", res.Text, err)
	}
	if got := loadSession(res.SessionData).Messages; len(got) != 5 || got[1].Content != long {
		t.Fatalf("tóm tắt lỗi thì lịch sử phải còn nguyên: %d tin", len(got))
	}
	found := false
	for _, e := range sink.events {
		found = found || strings.HasPrefix(e, EventSystem+": Không tóm gọn được ngữ cảnh")
	}
	if !found || len(compactEvents(sink)) != 0 {
		t.Fatalf("phải báo không tóm gọn được: %q", sink.events)
	}
}

func TestOpenAICompactsWhenEndpointSaysContextTooLong(t *testing.T) {
	calls := 0
	var last chatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewDecoder(r.Body).Decode(&last)
		switch calls {
		case 1:
			http.Error(w, `{"error":{"message":"This model's maximum context length is 4096 tokens."}}`, http.StatusBadRequest)
		case 2:
			w.Write([]byte(textResp("TÓM TẮT NGẮN")))
		default:
			w.Write([]byte(textResp("Ổn rồi.")))
		}
	}))
	defer srv.Close()
	long := strings.Repeat("bàn về cách chia việc. ", 100) // dưới ngưỡng tự tóm gọn của giới hạn 8.000 token
	history := []chatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: long}, {Role: "assistant", Content: long}}
	sink := &recSink{}
	res, err := OpenAI{}.Run(context.Background(), Request{
		Workdir: t.TempDir(), Prompt: "tiếp", Model: "m", BaseURL: srv.URL + "/v1", ContextLimit: 8000, SessionData: sessionJSON(t, history),
	}, sink)
	if err != nil || res.Text != "Ổn rồi." || calls != 3 {
		t.Fatalf("endpoint báo quá dài thì phải tóm gọn rồi gửi lại: text=%q err=%v calls=%d", res.Text, err, calls)
	}
	if len(last.Messages) != 4 || !isSummary(last.Messages[1]) || last.Messages[2].Content != summaryAck || last.Messages[3].Content != "tiếp" {
		t.Fatalf("lịch sử gửi lại sai: %+v", last.Messages)
	}
	if notes := compactEvents(sink); len(notes) != 1 || !strings.HasPrefix(notes[0], "Endpoint báo ngữ cảnh quá dài") {
		t.Fatalf("sự kiện tóm gọn: %q", notes)
	}
}

func TestOpenAIManualCompact(t *testing.T) {
	llm := &fakeLLM{t: t, responses: []string{textResp("BẢN TÓM TẮT")}}
	srv := httptest.NewServer(http.HandlerFunc(llm.handler))
	defer srv.Close()
	long := strings.Repeat("bàn về cách chia việc. ", 100)
	history := []chatMessage{
		{Role: "system", Content: "s"},
		{Role: "user", Content: long}, {Role: "assistant", Content: long},
		{Role: "user", Content: "câu gần nhất"}, {Role: "assistant", Content: "trả lời gần nhất"},
	}
	req := Request{Workdir: t.TempDir(), Model: "m", BaseURL: srv.URL + "/v1", ContextLimit: 8000, Compact: true, SessionData: sessionJSON(t, history)}
	sink := &recSink{}
	res, err := OpenAI{}.Run(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := loadSession(res.SessionData).Messages
	checkHistory(t, got)
	if len(got) != 5 || !isSummary(got[1]) || got[2].Content != summaryAck || got[3].Content != "câu gần nhất" || got[4].Content != "trả lời gần nhất" {
		t.Fatalf("lịch sử sau khi tóm gọn bấm tay sai: %+v", got)
	}
	if notes := compactEvents(sink); len(notes) != 1 || !strings.HasPrefix(notes[0], "Đã tóm gọn phần cũ của phiên (khoảng ") {
		t.Fatalf("sự kiện tóm gọn: %q", notes)
	}
	if res.Usage.Input != 2000 || res.Usage.Turns != 0 || res.Usage.Context == 0 || res.Usage.Context > 1500 || res.Usage.ContextLimit != 8000 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if len(llm.requests) != 1 || len(llm.requests[0].Tools) != 0 {
		t.Fatalf("lượt tóm gọn chỉ gọi model một lần và không gửi tin nhắn mới: %d request", len(llm.requests))
	}

	// Phiên còn ngắn: không gọi model, chỉ báo.
	req.SessionData = res.SessionData
	sink = &recSink{}
	res, err = OpenAI{}.Run(context.Background(), req, sink)
	if err != nil || len(llm.requests) != 1 || len(loadSession(res.SessionData).Messages) != 5 {
		t.Fatalf("phiên ngắn thì không tóm gọn: err=%v requests=%d", err, len(llm.requests))
	}
	if len(sink.events) != 1 || !strings.HasPrefix(sink.events[0], EventSystem+": Phiên còn ngắn") {
		t.Fatalf("phải báo phiên còn ngắn: %q", sink.events)
	}

	// Phiên chưa có gì.
	req.SessionData = ""
	if _, err := (OpenAI{}).Run(context.Background(), req, &recSink{}); err == nil {
		t.Fatal("phiên trống thì phải báo lỗi")
	}
}

func TestTailStartNeverSplitsToolCallFromItsResults(t *testing.T) {
	text := strings.Repeat("x", 3000) // khoảng 1.000 token
	msgs := []chatMessage{
		{Role: "system", Content: "s"},
		{Role: "user", Content: text},
		call("a", "read_file"), {Role: "tool", ToolCallID: "a", Content: text}, {Role: "tool", ToolCallID: "a2", Content: text},
		{Role: "assistant", Content: text},
	}
	cases := []struct {
		budget int64
		want   int
	}{
		{0, 5},     // nhóm cuối luôn được giữ
		{1500, 5},  // không đủ chỗ cho cả nhóm gọi tool (hơn 2.000 token) nên không lấy nửa nhóm
		{3500, 2},  // đủ chỗ cho nhóm gọi tool
		{10000, 1}, // đủ chỗ cho tất cả, trừ lời dặn hệ thống
	}
	for _, c := range cases {
		if got := tailStart(msgs, 1, c.budget); got != c.want {
			t.Errorf("budget %d: tailStart = %d, muốn %d", c.budget, got, c.want)
		}
	}
	// Nhóm cuối là lời gọi tool cùng kết quả: giữ cả nhóm dù vượt budget.
	if got := tailStart(msgs[:5], 1, 0); got != 2 {
		t.Errorf("nhóm cuối là kết quả tool: tailStart = %d, muốn 2", got)
	}
}

func TestLoadSessionReadsBothFormats(t *testing.T) {
	old := loadSession(`[{"role":"system","content":"s"},{"role":"user","content":"u"}]`)
	if len(old.Messages) != 2 || old.Counted != 0 {
		t.Fatalf("dạng mảng cũ: %+v", old)
	}
	cur := loadSession(`{"messages":[{"role":"system","content":"s"},{"role":"user","content":"u"}],"tokens":40,"counted":2}`)
	if len(cur.Messages) != 2 || cur.Tokens != 40 || cur.Counted != 2 || cur.size(900) != 40 {
		t.Fatalf("dạng mới: %+v", cur)
	}
	if bad := loadSession(`{"messages":[{"role":"user","content":"u"}],"tokens":40,"counted":9}`); bad.Counted != 0 || bad.Tokens != 0 {
		t.Fatalf("số đo lệch với lịch sử thì bỏ số đo: %+v", bad)
	}
	if broken := loadSession(`{hỏng`); len(broken.Messages) != 0 {
		t.Fatalf("phiên hỏng thì bắt đầu lại: %+v", broken)
	}
	if !isContextOverflow(errFor(400, "maximum context length is 4096")) || isContextOverflow(errFor(401, "maximum context length")) || isContextOverflow(errFor(400, "model not found")) {
		t.Fatal("isContextOverflow nhận sai")
	}
}

type httpErr string

func (e httpErr) Error() string { return string(e) }

func errFor(status int, body string) error {
	return httpErr("endpoint trả về HTTP " + dots(int64(status)) + ": " + body)
}
