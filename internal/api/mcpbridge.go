package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// MCPBridge là cầu nối stdio của MCP server: đọc từng tin JSON-RPC (mỗi tin một dòng) từ in, gửi tới MCP server của
// workbench đang chạy ở url, và ghi phản hồi ra out, mỗi phản hồi một dòng. Dùng cho agent ngoài chỉ biết nối MCP bằng
// cách chạy một lệnh (`workbench mcp`). Trả về khi in đóng hoặc ctx bị hủy.
//
// Workbench chưa chạy thì cầu nối vẫn sống và trả lỗi cho từng request, để agent báo được cho người dùng thay vì thấy
// một server chết ngay lúc khởi động.
func MCPBridge(ctx context.Context, in io.Reader, out io.Writer, url string) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	session := ""
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), maxBodyBytes)
	for lines.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		reply, sid, err := bridgeSend(ctx, client, url, session, line)
		if sid != "" {
			session = sid
		}
		if err != nil {
			// Chỉ request (có id) mới cần phản hồi; thông báo gửi hỏng thì bỏ qua.
			var msg struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(line, &msg) != nil || len(msg.ID) == 0 {
				continue
			}
			reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{
				"code": rpcInternalError, "message": fmt.Sprintf("Không gọi được workbench ở %s (%v). Hãy kiểm tra workbench đang chạy.", url, err),
			}})
		}
		if len(reply) == 0 {
			continue
		}
		if _, err := out.Write(append(bytes.TrimSpace(reply), '\n')); err != nil {
			return err
		}
	}
	return lines.Err()
}

// bridgeSend gửi một tin tới MCP server. reply rỗng nghĩa là server đã nhận và không có gì để trả lời (thông báo).
func bridgeSend(ctx context.Context, client *http.Client, url, session string, msg []byte) (reply []byte, sid string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(msg))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	sid = resp.Header.Get("Mcp-Session-Id")
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil, sid, nil
	case resp.StatusCode != http.StatusOK:
		return nil, sid, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Một dòng một tin: phản hồi phải là JSON gọn trên một dòng.
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		return nil, sid, fmt.Errorf("phản hồi không phải JSON")
	}
	return compact.Bytes(), sid, nil
}
