// Package api chìa ra REST API của workbench và phục vụ giao diện React đã build.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/telegram"
)

const (
	maxBodyBytes  = 1 << 20
	maxTitleRunes = 200
	maxPromptLen  = 200_000
)

// CrewEnv là môi trường chạy cụm agent (Python và CrewAI): báo tình trạng và cài theo yêu cầu từ giao diện.
type CrewEnv interface {
	Status() runner.CrewStatus
	Install() error
}

// DefaultAddr là địa chỉ workbench nghe khi không được chỉ định địa chỉ khác.
const DefaultAddr = "127.0.0.1:7900"

type server struct {
	store      *store.Store
	engine     *engine.Engine
	crewEnv    CrewEnv       // nil = coi như môi trường chạy cụm agent đã sẵn sàng
	tg         *telegram.Bot // bot Telegram; nil = bản này không có Telegram
	mcpClients mcpSessions   // tên các agent ngoài đang nối vào MCP server, để ghi nhật ký
	inst       Instance      // tiến trình này là ai và tắt nó thế nào; rỗng trong test
}

// AppName là tên workbench tự xưng ở /api/health, để một bản workbench vừa mở nhận ra bản đang chạy sẵn.
const AppName = "workbench"

// Instance mô tả tiến trình workbench đang phục vụ API này.
type Instance struct {
	PID     int       // số tiến trình
	Exe     string    // đường dẫn file chạy
	DB      string    // đường dẫn tuyệt đối của file database
	Build   string    // dấu nhận ra bản build: hai bản build khác nhau thì khác dấu
	Started time.Time // lúc khởi động
	// Stop yêu cầu workbench tắt đàng hoàng (dừng agent, ghi xong trạng thái); nil = không tắt được qua API.
	Stop func()
}

// Option chỉnh handler mà New trả về.
type Option func(*server)

// WithInstance cho API biết tiến trình này là ai, và mở đường dẫn POST /api/shutdown nếu inst.Stop khác nil.
func WithInstance(inst Instance) Option { return func(s *server) { s.inst = inst } }

// New trả về handler gồm API dưới /api/ và giao diện (dist) cho mọi đường dẫn còn lại.
// crewEnv báo môi trường chạy cụm agent đã cài chưa và cài nó khi người dùng bấm; nil thì coi như đã sẵn sàng.
// tg là bot Telegram để cấu hình qua API; nil thì không có các đường dẫn /api/telegram.
func New(st *store.Store, eng *engine.Engine, dist fs.FS, crewEnv CrewEnv, tg *telegram.Bot, opts ...Option) http.Handler {
	s := &server{store: st, engine: eng, crewEnv: crewEnv, tg: tg}
	for _, opt := range opts {
		opt(s)
	}
	// Phiên chat chạy trên provider chuẩn OpenAI nhận các tool của cổng MCP ngay trong tiến trình.
	eng.SetChatTools(s.chatTools)
	mux := http.NewServeMux()
	route := func(pattern string, fn func(r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(r)
			if err != nil {
				writeError(w, r, err)
				return
			}
			status := http.StatusOK
			if c, ok := v.(created); ok {
				status, v = http.StatusCreated, c.v
			}
			writeJSON(w, status, v)
		})
	}

	route("GET /api/health", s.health)
	route("POST /api/shutdown", s.shutdown)
	route("GET /api/logs", s.getLogs)
	route("POST /api/logs/open", s.openLogs)
	route("GET /api/status", s.status)

	route("GET /api/projects", s.listProjects)
	route("POST /api/projects", s.createProject)
	route("DELETE /api/projects/{id}", s.deleteProject)
	route("POST /api/projects/{id}/open", s.openProject)
	route("POST /api/projects/{id}/open-vscode", s.openProjectInVSCode)

	route("GET /api/providers", s.listProviders)
	route("POST /api/providers", s.createProvider)
	route("PUT /api/providers/{id}", s.updateProvider)
	route("DELETE /api/providers/{id}", s.deleteProvider)
	route("POST /api/providers/{id}/test", s.testProvider)

	route("GET /api/crews", s.listCrews)
	route("GET /api/crews/runtime", s.getCrewRuntime)
	route("POST /api/crews/runtime/install", s.installCrewRuntime)
	route("POST /api/crews", s.createCrew)
	route("PUT /api/crews/{id}", s.updateCrew)
	route("DELETE /api/crews/{id}", s.deleteCrew)

	route("GET /api/tasks", s.listTasks)
	route("GET /api/tasks/search", s.searchTasks)
	mux.HandleFunc("GET /api/tasks/export", s.exportTasks)
	mux.HandleFunc("GET /api/tasks/import-template", s.importTemplate)
	route("POST /api/tasks/import", s.importTasks)
	route("POST /api/tasks/delete", s.deleteTasks)
	route("POST /api/tasks", s.createTask)
	route("GET /api/tasks/{id}", s.getTask)
	route("PATCH /api/tasks/{id}", s.updateTask)
	route("DELETE /api/tasks/{id}", s.deleteTask)
	route("POST /api/tasks/{id}/run", s.runTask)
	route("POST /api/tasks/{id}/run-fresh", s.runTaskFresh)
	route("POST /api/tasks/{id}/cancel", s.cancelTask)
	route("POST /api/tasks/{id}/compact", s.compactTask)
	route("POST /api/tasks/{id}/comments", s.addComment)
	mux.HandleFunc("GET /api/tasks/{id}/files/{name}", s.taskFile)
	route("GET /api/tasks/{id}/diff", s.taskDiff)
	route("POST /api/tasks/{id}/accept", s.acceptTask)
	route("POST /api/tasks/{id}/reopen", s.reopenTask)
	route("POST /api/tasks/{id}/undo-reopen", s.undoReopenTask)
	route("POST /api/tasks/{id}/approve-plan", s.approvePlan)
	route("POST /api/tasks/{id}/open", s.openTask)
	route("POST /api/tasks/{id}/open-session", s.openTaskSession)
	route("POST /api/tasks/{id}/discard", s.discardTask)

	route("GET /api/backlog", s.listBacklog)
	route("POST /api/backlog", s.createBacklog)
	route("PATCH /api/backlog/{id}", s.updateBacklog)
	route("DELETE /api/backlog/{id}", s.deleteBacklog)

	route("GET /api/chats", s.listChats)
	route("POST /api/chats", s.createChat)
	route("GET /api/chats/{id}", s.getChat)
	route("PATCH /api/chats/{id}", s.updateChat)
	route("DELETE /api/chats/{id}", s.deleteChat)
	route("POST /api/chats/{id}/messages", s.sendChatMessage)
	route("POST /api/chats/{id}/stop", s.stopChat)
	route("POST /api/chats/{id}/compact", s.compactChat)
	route("POST /api/chats/{id}/open-session", s.openChatSession)
	route("POST /api/chats/{id}/tasks", s.createChatTasks)
	mux.HandleFunc("GET /api/chats/{id}/files/{name}", s.chatFile)

	route("GET /api/runs/{id}/events", s.runEvents)
	mux.HandleFunc("GET /api/runs/{id}/stream", s.streamRun)

	route("GET /api/task-templates", s.listTaskTemplates)
	route("POST /api/task-templates", s.createTaskTemplate)
	route("PUT /api/task-templates/{id}", s.updateTaskTemplate)
	route("DELETE /api/task-templates/{id}", s.deleteTaskTemplate)
	route("POST /api/task-templates/{id}/tasks", s.createTaskFromTemplate)
	route("GET /api/task-chains", s.listTaskChains)
	route("POST /api/task-chains", s.createTaskChain)
	route("PUT /api/task-chains/{id}", s.updateTaskChain)
	route("DELETE /api/task-chains/{id}", s.deleteTaskChain)
	route("POST /api/task-chains/{id}/tasks", s.createTasksFromChain)

	route("GET /api/schedules", s.listSchedules)
	route("POST /api/schedules", s.createSchedule)
	route("PUT /api/schedules/{id}", s.updateSchedule)
	route("DELETE /api/schedules/{id}", s.deleteSchedule)
	route("POST /api/schedules/{id}/run", s.runSchedule)

	route("GET /api/mcp-servers", s.listMCP)
	route("POST /api/mcp-servers", s.createMCP)
	route("PUT /api/mcp-servers/{id}", s.updateMCP)
	route("DELETE /api/mcp-servers/{id}", s.deleteMCP)
	route("POST /api/mcp-servers/{id}/tools", s.refreshMCPTools)

	route("GET /api/skills", s.listSkills)
	route("POST /api/skills", s.createSkill)
	route("GET /api/skills/{name}", s.getSkill)
	route("PUT /api/skills/{name}", s.updateSkill)
	route("DELETE /api/skills/{name}", s.deleteSkill)
	route("GET /api/skill-imports", s.listSkillImports)
	route("POST /api/skill-imports", s.importSkills)

	if tg != nil {
		route("GET /api/telegram", s.getTelegram)
		route("PUT /api/telegram", s.putTelegram)
		route("DELETE /api/telegram", s.deleteTelegram)
		route("POST /api/telegram/pair", s.pairTelegram)
		route("POST /api/telegram/unpair", s.unpairTelegram)
		route("POST /api/telegram/test", s.testTelegram)
	}

	route("GET /api/usage", s.usage)
	route("GET /api/reports", s.report)
	mux.HandleFunc("GET /api/reports/export", s.exportReport)
	route("GET /api/activity", s.activity)
	route("GET /api/settings", s.getSettings)
	route("PUT /api/settings", s.putSettings)
	route("POST /api/rewrite", s.rewrite)

	// MCP server của workbench, cho agent ngoài và agent trong phiên chat.
	mux.HandleFunc(MCPPath, s.mcp)
	route("GET /api/mcp-info", s.mcpInfo)
	route("PUT /api/mcp-groups", s.putMCPGroups)

	// Các cụm agent giao việc cho nhau qua giao thức A2A: thẻ của cụm và JSON-RPC message/send.
	mux.HandleFunc("GET "+A2APath+"/{id}/.well-known/agent-card.json", s.agentCard)
	mux.HandleFunc("GET "+A2APath+"/{id}/.well-known/agent.json", s.agentCard)
	mux.HandleFunc("POST "+A2APath+"/{id}", s.a2aRPC)
	// Tiến trình của một cụm chạy bằng Claude Code gọi về đây để chạy từng bước.
	mux.HandleFunc("POST "+CrewClaudePath, s.crewClaude)

	notFound := func(w http.ResponseWriter, _ *http.Request) { writeErr(w, http.StatusNotFound, "không có API này") }
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/a2a/", notFound)
	mux.Handle("/", spa(dist))
	return accessLog(guard(mux))
}

// statusWriter nhớ mã HTTP của phản hồi để ghi vào log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// accessLog ghi vào file log mọi request thay đổi dữ liệu: đường dẫn, mã trả về, thời gian. Request GET (giao diện hỏi
// lại liên tục, luồng log SSE) không ghi; lời gọi tới cổng MCP đã có dòng log riêng nói rõ tool nào.
func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || r.URL.Path == MCPPath {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		level := applog.Debug
		switch {
		case sw.status >= 500:
			level = applog.Error
		case sw.status >= 400:
			level = applog.Warn
		}
		applog.Logf(level, "api", "%s %s → %d sau %s", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
	})
}

// guard chặn request từ trang web khác: workbench chạy agent có quyền sửa file trên máy,
// nên chỉ nhận request tới localhost, từ origin localhost, và thay đổi dữ liệu phải gửi JSON
// (content-type này buộc trình duyệt hỏi CORS trước, mà server không cấp).
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, "chỉ nhận request tới localhost")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !isLoopbackHost(u.Host) {
				writeErr(w, http.StatusForbidden, "origin không được phép")
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, "content-type phải là application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// spa phục vụ file tĩnh; đường dẫn không khớp file nào thì trả index.html để React tự định tuyến.
func spa(dist fs.FS) http.Handler {
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "Giao diện chưa được build. Chạy: pnpm --dir web build, rồi build lại workbench.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

// created bọc kết quả của một request tạo mới để trả về HTTP 201.
type created struct{ v any }

// badRequest là lỗi do dữ liệu người dùng gửi lên không hợp lệ.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var bad badRequest
	var state engine.Error
	var tgErr telegram.Error
	switch {
	case errors.As(err, &bad):
		writeErr(w, http.StatusBadRequest, bad.Error())
	case errors.As(err, &tgErr):
		writeErr(w, http.StatusBadRequest, tgErr.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "không tìm thấy")
	case errors.Is(err, store.ErrDuplicate):
		writeErr(w, http.StatusConflict, "Tên này đã được dùng, hãy chọn tên khác.")
	case errors.Is(err, store.ErrInUse):
		writeErr(w, http.StatusConflict, "Không xóa được vì đang được task, lịch hoặc cụm agent sử dụng.")
	case errors.As(err, &state):
		writeErr(w, http.StatusConflict, state.Error())
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		writeErr(w, http.StatusInternalServerError, "lỗi máy chủ: "+err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(v); err != nil {
		return badRequest("body không phải JSON hợp lệ")
	}
	return nil
}

// decodeOptional đọc body như decode, nhưng body trống thì coi như không gửi gì.
func decodeOptional(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return badRequest("body không phải JSON hợp lệ")
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, badRequest("id không hợp lệ")
	}
	return id, nil
}
