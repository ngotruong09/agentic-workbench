package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"workbench/internal/engine"
	"workbench/internal/store"
)

// A2APath là đường dẫn gốc của các cụm agent theo giao thức A2A: cụm id N nằm ở A2APath/N.
const A2APath = "/a2a/crews"

// Mã lỗi JSON-RPC, và mã riêng của A2A cho thao tác không hỗ trợ.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
	a2aUnsupported    = -32004
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type a2aPart struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type a2aMessage struct {
	Kind      string    `json:"kind"`
	MessageID string    `json:"messageId"`
	Role      string    `json:"role"`
	Parts     []a2aPart `json:"parts"`
	ContextID string    `json:"contextId,omitempty"`
}

// agentCard trả về thẻ A2A của một cụm: tên, mô tả và địa chỉ nhận việc.
func (s *server) agentCard(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	crew, err := s.store.GetCrew(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	summary := crew.Summary()
	writeJSON(w, http.StatusOK, map[string]any{
		"protocolVersion":    "0.3.0",
		"name":               crew.Name,
		"description":        summary,
		"url":                fmt.Sprintf("http://%s%s/%d", r.Host, A2APath, crew.ID),
		"preferredTransport": "JSONRPC",
		"version":            "1",
		"capabilities":       map[string]any{"streaming": false, "pushNotifications": false},
		"defaultInputModes":  []string{"text/plain"},
		"defaultOutputModes": []string{"text/plain"},
		"skills": []map[string]any{{
			"id": fmt.Sprintf("crew-%d", crew.ID), "name": crew.Name, "description": summary, "tags": []string{"crew"},
		}},
		// Chỉ cụm đang chạy một task của workbench mới có token để giao việc.
		"securitySchemes": map[string]any{"bearer": map[string]any{"type": "http", "scheme": "bearer"}},
		"security":        []map[string][]string{{"bearer": {}}},
	})
}

// a2aRPC nhận việc do một cụm đang chạy giao sang (JSON-RPC message/send) và trả lời khi cụm được giao làm xong.
func (s *server) a2aRPC(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeErr(w, http.StatusUnauthorized, "thiếu token của cụm đang chạy")
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeRPCError(w, nil, rpcParseError, "body không phải JSON hợp lệ")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPCError(w, req.ID, rpcInvalidRequest, "không phải request JSON-RPC 2.0")
		return
	}
	switch req.Method {
	case "message/send":
	case "message/stream", "tasks/resubscribe":
		writeRPCError(w, req.ID, a2aUnsupported, "cụm của workbench chỉ trả lời một lần, không hỗ trợ streaming")
		return
	default:
		writeRPCError(w, req.ID, rpcMethodNotFound, "không hỗ trợ "+req.Method)
		return
	}
	var params struct {
		Message a2aMessage `json:"message"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		writeRPCError(w, req.ID, rpcInvalidParams, "params không hợp lệ")
		return
	}
	var texts []string
	for _, p := range params.Message.Parts {
		if p.Kind == "text" && p.Text != "" {
			texts = append(texts, p.Text)
		}
	}

	text, err := s.engine.Delegate(r.Context(), strings.TrimSpace(token), id, strings.Join(texts, "\n"))
	var state engine.Error
	switch {
	case err == nil:
	case errors.Is(err, engine.ErrNoScope):
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	case errors.Is(err, store.ErrNotFound):
		writeRPCError(w, req.ID, rpcInvalidParams, "không có cụm agent này")
		return
	case errors.As(err, &state):
		writeRPCError(w, req.ID, rpcInvalidParams, state.Error())
		return
	default:
		writeRPCError(w, req.ID, rpcInternalError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0", "id": rpcID(req.ID),
		"result": a2aMessage{
			Kind: "message", MessageID: newUUID(), Role: "agent",
			Parts: []a2aPart{{Kind: "text", Text: text}}, ContextID: params.Message.ContextID,
		},
	})
}

func rpcID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

// writeRPCError trả lỗi theo JSON-RPC: HTTP vẫn 200, lỗi nằm trong body.
func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0", "id": rpcID(id), "error": map[string]any{"code": code, "message": msg},
	})
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// CrewClaudePath là nơi tiến trình của một cụm chạy bằng Claude Code gọi về để chạy một bước.
const CrewClaudePath = "/api/crew-runs/claude"

// maxStepBytes là cỡ tối đa của nội dung một bước: việc của bước kèm kết quả các bước trước.
const maxStepBytes = 8 << 20

// crewClaude chạy một bước của cụm đang giữ token bằng Claude Code và trả lời khi bước đó xong.
func (s *server) crewClaude(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeErr(w, http.StatusUnauthorized, "thiếu token của cụm đang chạy")
		return
	}
	var req struct {
		Agent  string `json:"agent"`
		Prompt string `json:"prompt"`
		Step   int    `json:"step"` // số thứ tự của bước trong cụm, từ 1; 0 = bên gọi không biết
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxStepBytes)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "body không phải JSON hợp lệ")
		return
	}
	turn, err := s.engine.CrewClaude(r.Context(), strings.TrimSpace(token), req.Agent, req.Prompt, req.Step)
	if errors.Is(err, engine.ErrNoScope) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"text":  turn.Text,
		"usage": map[string]int64{"input": turn.Usage.Input, "cached": turn.Usage.Cached, "output": turn.Usage.Output},
	})
}
