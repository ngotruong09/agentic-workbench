package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// OpenAI chạy task bằng vòng lặp agent của workbench trên một endpoint Chat Completions chuẩn OpenAI.
type OpenAI struct {
	Client *http.Client // mặc định: timeout 10 phút mỗi lần gọi
	Retry  time.Duration
}

const systemPrompt = `You are a coding agent working unattended inside a project directory on the user's machine. The current directory is the workspace root and every path you give to a tool is relative to it.
Inspect the code with the tools before changing it, make the changes the task asks for, and keep them focused on the task.
You cannot ask the user questions while you work. When you are finished, stop calling tools and reply with a short summary of what you did and anything the user should check. Write that summary in the language the task was written in.`

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []toolDef     `json:"tools,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func (o OpenAI) Run(ctx context.Context, req Request, sink Sink) (Result, error) {
	tools, err := newToolbox(req.Workdir, req.AllowCommands)
	if err != nil {
		return Result{}, err
	}
	tools.readOnly, tools.extra = req.ReadOnly, req.Extra
	defs := tools.defs()
	if req.OneShot {
		defs = nil // lượt hỏi đáp một lần: model chỉ trả lời bằng chữ
	}
	toolBytes := 0
	if raw, err := json.Marshal(defs); err == nil {
		toolBytes = len(raw)
	}
	ses := loadSession(req.SessionData)

	res := Result{}
	finish := func(err error) (Result, error) {
		res.SessionData = ses.dump()
		return res, err
	}
	// measure ghi mức đầy ngữ cảnh hiện tại vào mức dùng của lần chạy.
	measure := func() {
		res.Usage.Context, res.Usage.ContextLimit = ses.size(toolBytes), newBudget(req, &ses, toolBytes).limit
		sink.Usage(res.Usage)
	}

	if req.Compact {
		// Lượt tóm gọn bấm tay: không có tin nhắn mới, chỉ thu nhỏ lịch sử đang có.
		if len(ses.Messages) < 2 {
			return finish(errors.New("Phiên chưa có gì để tóm gọn."))
		}
		changed, err := o.compact(ctx, req, &ses, toolBytes, compactManual, &res.Usage, sink)
		if err == nil && !changed {
			sink.Event(EventSystem, fmt.Sprintf("Phiên còn ngắn (khoảng %s token), chưa có phần cũ nào để tóm gọn.", dots(ses.size(toolBytes))))
		}
		measure()
		return finish(err)
	}

	if len(ses.Messages) == 0 {
		system := systemPrompt
		if req.System != "" {
			system = req.System
		}
		ses.Messages = []chatMessage{{Role: "system", Content: system}}
	}
	ses.Messages = append(ses.Messages, chatMessage{Role: "user", Content: req.Prompt})
	sink.Event(EventSystem, "Bắt đầu · model "+req.Model)

	compactedAt := -compactMinNew // số tin nhắn của lịch sử ngay sau lần tự tóm gọn gần nhất
	overflowed := false           // đã thử tóm gọn sau khi endpoint báo ngữ cảnh quá dài
	for {
		if req.MaxTurns > 0 && res.Usage.Turns >= req.MaxTurns {
			return finish(ErrMaxTurns)
		}
		if ses.size(toolBytes) > newBudget(req, &ses, toolBytes).level(compactTrigger) && len(ses.Messages)-compactedAt >= compactMinNew {
			changed, err := o.compact(ctx, req, &ses, toolBytes, compactAuto, &res.Usage, sink)
			if ctx.Err() != nil {
				return finish(context.Cause(ctx))
			}
			if err != nil {
				// Không tóm được thì vẫn gửi thử: giới hạn đặt cho provider có thể thấp hơn sức chứa thật của model.
				sink.Event(EventSystem, capitalize(err.Error())+".")
			}
			compactedAt = len(ses.Messages)
			if changed {
				measure()
			}
		}
		resp, err := o.complete(ctx, req, chatRequest{Model: req.Model, Messages: ses.Messages, Tools: defs})
		if err != nil {
			if !overflowed && ctx.Err() == nil && isContextOverflow(err) {
				overflowed = true
				if changed, cerr := o.compact(ctx, req, &ses, toolBytes, compactOverflow, &res.Usage, sink); cerr == nil && changed {
					compactedAt = len(ses.Messages)
					measure()
					continue
				}
			}
			return finish(err)
		}
		account(&res.Usage, resp, req)
		res.Usage.Turns++

		if len(resp.Choices) == 0 {
			sink.Usage(res.Usage)
			return finish(errors.New("endpoint trả về phản hồi không có lựa chọn nào (choices rỗng)"))
		}
		msg := resp.Choices[0].Message
		msg.Role = "assistant"
		for i := range msg.ToolCalls {
			if msg.ToolCalls[i].ID == "" {
				msg.ToolCalls[i].ID = fmt.Sprintf("call_%d_%d", res.Usage.Turns, i)
			}
			if msg.ToolCalls[i].Type == "" {
				msg.ToolCalls[i].Type = "function"
			}
		}
		ses.Messages = append(ses.Messages, msg)
		if total := resp.Usage.PromptTokens + resp.Usage.CompletionTokens; total > 0 {
			ses.Tokens, ses.Counted = total, len(ses.Messages)
		}
		measure()
		if strings.TrimSpace(msg.Content) != "" {
			sink.Event(EventText, msg.Content)
		}
		if len(msg.ToolCalls) == 0 {
			res.Text = msg.Content
			return finish(nil)
		}
		for _, call := range msg.ToolCalls {
			// Luôn trả lời đủ mọi tool call để lịch sử hội thoại còn hợp lệ khi nối lại ở lần chạy sau.
			out := "error: the run was stopped before this tool was executed"
			if ctx.Err() == nil {
				sink.Event(EventTool, call.Function.Name+" "+truncate(call.Function.Arguments, 2000))
				out = tools.call(ctx, call.Function.Name, call.Function.Arguments)
				sink.Event(EventToolResult, truncate(out, 2000))
			}
			ses.Messages = append(ses.Messages, chatMessage{Role: "tool", ToolCallID: call.ID, Content: out})
		}
		if ctx.Err() != nil {
			return finish(context.Cause(ctx))
		}
	}
}

// account cộng mức dùng của một lần gọi model vào mức dùng của lần chạy.
func account(u *Usage, resp chatResponse, req Request) {
	cached := min(resp.Usage.PromptTokensDetails.CachedTokens, resp.Usage.PromptTokens)
	u.Input += resp.Usage.PromptTokens - cached
	u.Cached += cached
	u.Output += resp.Usage.CompletionTokens
	u.Cost += float64(resp.Usage.PromptTokens)*req.PriceIn/1e6 + float64(resp.Usage.CompletionTokens)*req.PriceOut/1e6
}

// capitalize viết hoa chữ cái đầu của một câu báo lỗi để hiện thành một dòng trong log.
func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// complete gọi endpoint một lần, thử lại khi bị giới hạn tốc độ hoặc lỗi phía máy chủ.
func (o OpenAI) complete(ctx context.Context, req Request, body chatRequest) (chatResponse, error) {
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	retry := o.Retry
	if retry == 0 {
		retry = 3 * time.Second
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return chatResponse{}, err
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return chatResponse{}, context.Cause(ctx)
			case <-time.After(retry * time.Duration(attempt)):
			}
		}
		out, retryable, err := post(ctx, client, req.BaseURL, req.APIKey, payload)
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil {
			return chatResponse{}, context.Cause(ctx)
		}
		lastErr = err
		if !retryable {
			break
		}
	}
	return chatResponse{}, lastErr
}

func chatURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

func post(ctx context.Context, client *http.Client, baseURL, apiKey string, payload []byte) (out chatResponse, retryable bool, err error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, chatURL(baseURL), bytes.NewReader(payload))
	if err != nil {
		return out, false, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return out, true, fmt.Errorf("không gọi được endpoint: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return out, true, fmt.Errorf("đọc phản hồi của endpoint: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		retryable = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return out, retryable, fmt.Errorf("endpoint trả về HTTP %d: %s", resp.StatusCode, truncate(strings.TrimSpace(string(data)), 500))
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, false, fmt.Errorf("phản hồi của endpoint không phải JSON chuẩn OpenAI: %s", truncate(strings.TrimSpace(string(data)), 300))
	}
	return out, false, nil
}

// ProbeResult là kết quả thử một endpoint.
type ProbeResult struct {
	OK          bool   `json:"ok"`
	ToolCalling bool   `json:"toolCalling"` // model có trả về tool call khi được yêu cầu
	Message     string `json:"message"`
}

// Probe gửi một yêu cầu nhỏ để kiểm tra endpoint trả lời được và model biết gọi tool.
func (o OpenAI) Probe(ctx context.Context, baseURL, apiKey, model string) ProbeResult {
	body := chatRequest{
		Model:    model,
		Messages: []chatMessage{{Role: "user", Content: "Call the tool named ping with the argument value set to \"ok\". Do not reply with text."}},
		Tools: []toolDef{{Type: "function", Function: toolFuncDef{
			Name: "ping", Description: "Connectivity check.",
			Parameters: schema([]string{"value"}, map[string]any{"value": str("Any short string.")}),
		}}},
	}
	resp, err := o.complete(ctx, Request{BaseURL: baseURL, APIKey: apiKey}, body)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	if len(resp.Choices) == 0 {
		return ProbeResult{Message: "Endpoint trả lời nhưng không có nội dung (choices rỗng)."}
	}
	for _, call := range resp.Choices[0].Message.ToolCalls {
		if call.Function.Name == "ping" {
			return ProbeResult{OK: true, ToolCalling: true, Message: "Kết nối được và model gọi tool đúng cách."}
		}
	}
	return ProbeResult{OK: true, Message: "Kết nối được nhưng model không gọi tool. Agent cần tool để đọc và sửa file, nên model này sẽ không làm được task."}
}
