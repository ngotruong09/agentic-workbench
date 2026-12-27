// Package mcpkit là phần dùng chung của các MCP server nhỏ chạy trên stdio (Mantis, Redmine): vòng đọc/ghi tin
// JSON-RPC, cách đọc tham số của tool, file cấu hình dùng chung và các lệnh phụ -init, -check.
package mcpkit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
)

// Tool là một việc agent gọi được. Write: tool làm thay đổi hệ thống bên kia, chỉ có khi server được bật quyền ghi.
type Tool struct {
	Name, Title, Desc string
	Props             map[string]any
	Required          []string
	Write             bool
	Run               func(ctx context.Context, a Args) (any, error)
}

// Prop mô tả một tham số của tool trong schema.
func Prop(kind, desc string) map[string]any { return map[string]any{"type": kind, "description": desc} }

// Server là một MCP server trên stdio.
type Server struct {
	Name, Title  string // tên báo cho agent khi bắt tay
	Instructions string // lời dặn chung cho agent
	Tools        []Tool
	Write        bool // false: các tool có Write coi như không tồn tại
	// Problem khác nil: cấu hình thiếu hoặc hỏng. Server vẫn chạy và báo lời này ở mỗi lời gọi tool, để agent nói lại
	// được cho người dùng thay vì thấy một server chết ngay lúc khởi động.
	Problem error
}

// Protocols là các phiên bản giao thức MCP nói được; agent xin bản khác thì nhận bản mới nhất ở đây.
var Protocols = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Mã lỗi JSON-RPC.
const (
	ParseError     = -32700
	InvalidRequest = -32600
	MethodNotFound = -32601
	InvalidParams  = -32602
)

// maxLine là cỡ tối đa của một tin JSON-RPC đọc từ agent.
const maxLine = 8 << 20

// Serve đọc từng tin JSON-RPC (mỗi tin một dòng) từ in và ghi phản hồi ra out, mỗi phản hồi một dòng. Trả về khi in
// đóng hoặc ctx bị hủy.
func (s Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), maxLine)
	for lines.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		reply := s.handle(ctx, line)
		if reply == nil {
			continue
		}
		raw, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		if _, err := out.Write(append(raw, '\n')); err != nil {
			return err
		}
	}
	return lines.Err()
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func rpcResult(id json.RawMessage, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

func rpcError(id json.RawMessage, code int, msg string) map[string]any {
	if id == nil {
		id = json.RawMessage("null")
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}}
}

// handle xử lý một tin; trả về nil khi tin là thông báo (không có id) nên không cần phản hồi.
func (s Server) handle(ctx context.Context, line []byte) map[string]any {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return rpcError(nil, ParseError, "tin không phải JSON hợp lệ")
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return nil
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return rpcError(req.ID, InvalidRequest, "không phải tin JSON-RPC 2.0")
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		version := Protocols[0]
		if slices.Contains(Protocols, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return rpcResult(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.Name, "title": s.Title, "version": "1"},
			"instructions":    s.Instructions,
		})
	case "ping":
		return rpcResult(req.ID, map[string]any{})
	case "tools/list":
		list := []map[string]any{}
		for _, t := range s.Tools {
			if t.Write && !s.Write {
				continue
			}
			props := t.Props
			if props == nil {
				props = map[string]any{}
			}
			schema := map[string]any{"type": "object", "properties": props}
			if len(t.Required) > 0 {
				schema["required"] = t.Required
			}
			list = append(list, map[string]any{
				"name": t.Name, "title": t.Title, "description": t.Desc, "inputSchema": schema,
				"annotations": map[string]any{"title": t.Title, "readOnlyHint": !t.Write, "destructiveHint": false, "openWorldHint": true},
			})
		}
		return rpcResult(req.ID, map[string]any{"tools": list})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcError(req.ID, InvalidParams, "params không hợp lệ")
		}
		i := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == p.Name })
		if i < 0 || (s.Tools[i].Write && !s.Write) {
			// Tool ghi đang tắt được coi như không tồn tại, giống như nó không có trong tools/list.
			return rpcError(req.ID, InvalidParams, "không có tool "+p.Name)
		}
		a := Args{}
		if raw := bytes.TrimSpace(p.Arguments); len(raw) > 0 && string(raw) != "null" {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if err := dec.Decode(&a); err != nil {
				return rpcError(req.ID, InvalidParams, "arguments phải là một object")
			}
		}
		var result any
		err := s.Problem
		if err == nil {
			result, err = s.Tools[i].Run(ctx, a)
		}
		if err != nil {
			return rpcResult(req.ID, toolText(err.Error(), true))
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return rpcResult(req.ID, toolText("không viết được kết quả: "+err.Error(), true))
		}
		return rpcResult(req.ID, toolText(string(raw), false))
	}
	return rpcError(req.ID, MethodNotFound, "không hỗ trợ "+req.Method)
}

func toolText(text string, failed bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": failed}
}
