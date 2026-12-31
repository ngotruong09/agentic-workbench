package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"workbench/internal/engine"
	"workbench/internal/gitx"
	"workbench/internal/runner"
	"workbench/internal/store"
)

func (s *server) status(r *http.Request) (any, error) {
	return s.engine.Status(r.Context())
}

// Health là câu trả lời của GET /api/health: workbench còn sống, là tiến trình nào, và có đang chạy dở việc gì không.
// Một bản workbench vừa được mở đọc nó để biết cổng đang do ai giữ và tắt bản đó có làm hỏng việc gì không.
type Health struct {
	Status  string    `json:"status"`
	App     string    `json:"app"`
	PID     int       `json:"pid"`
	Exe     string    `json:"exe"`
	DB      string    `json:"db"`
	Build   string    `json:"build"`
	Started time.Time `json:"startedAt"`
	Tasks   int       `json:"runningTasks"` // task có agent đang chạy
	Chats   int       `json:"runningChats"` // phiên chat có agent đang trả lời
	CanStop bool      `json:"canStop"`      // POST /api/shutdown có tác dụng
}

func (s *server) health(*http.Request) (any, error) {
	tasks, chats := s.engine.Busy()
	return Health{
		Status: "ok", App: AppName, PID: s.inst.PID, Exe: s.inst.Exe, DB: s.inst.DB, Build: s.inst.Build, Started: s.inst.Started,
		Tasks: tasks, Chats: chats, CanStop: s.inst.Stop != nil,
	}, nil
}

// shutdown tắt workbench đàng hoàng theo yêu cầu của một bản workbench khác vừa được mở (chạy lại bản mới, hoặc lệnh
// -stop). Agent đang chạy bị dừng và task của nó được đánh dấu lỗi như mọi lần workbench tắt. Đường dẫn này nằm sau
// guard như mọi API khác: chỉ tiến trình trên máy này gọi được.
func (s *server) shutdown(r *http.Request) (any, error) {
	if s.inst.Stop == nil {
		return nil, badRequest("Bản workbench này không tắt được qua API.")
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	tasks, chats := s.engine.Busy()
	msg := "Workbench tắt theo yêu cầu của một bản Workbench khác vừa được mở."
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		msg = "Workbench tắt theo yêu cầu: " + clip(reason, 200) + "."
	}
	if tasks+chats > 0 {
		msg += fmt.Sprintf(" Đang chạy dở %d task và %d lượt chat, các việc này bị dừng.", tasks, chats)
	}
	s.note(r.Context(), "workbench.stopping", nil, msg)
	// Trả lời xong mới tắt, để bên gọi nhận được phản hồi.
	stop := s.inst.Stop
	time.AfterFunc(200*time.Millisecond, stop)
	return map[string]any{"ok": true, "runningTasks": tasks, "runningChats": chats}, nil
}

func (s *server) note(ctx context.Context, kind string, taskID *int64, msg string) {
	s.store.AddActivity(ctx, kind, taskID, msg)
}

// ---------- Project ----------

func (s *server) listProjects(r *http.Request) (any, error) {
	projects, err := s.store.ListProjects(r.Context())
	return map[string]any{"projects": projects}, err
}

func (s *server) createProject(r *http.Request) (any, error) {
	var req struct {
		Name     string `json:"name"`
		RepoPath string `json:"repoPath"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	p, err := s.addProject(r.Context(), req.Name, req.RepoPath, false)
	if err != nil {
		return nil, err
	}
	s.note(r.Context(), "project.created", nil, fmt.Sprintf("Thêm project %q (%s).", p.Name, p.RepoPath))
	return created{p}, nil
}

// addProject thêm một project trỏ tới thư mục repoPath trên máy; name rỗng thì lấy tên thư mục. Thư mục không cần dùng
// git: agent làm việc ngay trong đó và workbench không commit hay merge gì. Thư mục nằm trong một repo git thì project
// trỏ tới gốc của repo đó. unique: từ chối nếu đã có project cùng tên hoặc cùng thư mục (agent gọi project bằng tên nên
// tên phải riêng).
func (s *server) addProject(ctx context.Context, name, repoPath string, unique bool) (store.Project, error) {
	repoPath = strings.Trim(strings.TrimSpace(repoPath), `"`)
	if repoPath == "" {
		return store.Project{}, badRequest("Thiếu đường dẫn thư mục.")
	}
	// Đường dẫn tương đối sẽ được tính từ nơi workbench đang chạy, không phải nơi người dùng nghĩ tới.
	if !filepath.IsAbs(repoPath) {
		return store.Project{}, badRequest(`Hãy nhập đường dẫn đầy đủ tới thư mục, ví dụ D:\du-an\ten-du-an.`)
	}
	if info, err := os.Stat(repoPath); err != nil || !info.IsDir() {
		return store.Project{}, badRequest("Đường dẫn không dùng được: thư mục không tồn tại.")
	}
	root, err := gitx.RepoRoot(ctx, repoPath)
	if err != nil {
		// Thư mục không dùng git (hoặc máy không cài git): project là chính thư mục đó.
		root = repoPath
	}
	root = filepath.Clean(filepath.FromSlash(root))
	if filepath.Dir(root) == root {
		return store.Project{}, badRequest("Hãy chọn một thư mục cụ thể, không chọn cả ổ đĩa: agent sẽ đọc và sửa file trong thư mục của project.")
	}
	if name = strings.TrimSpace(name); name == "" {
		name = filepath.Base(root)
	}
	if unique {
		projects, err := s.store.ListProjects(ctx)
		if err != nil {
			return store.Project{}, err
		}
		for _, p := range projects {
			switch {
			case fold(p.Name) == fold(name):
				return store.Project{}, badRequest(fmt.Sprintf("Đã có project tên %q (%s). Hãy chọn tên khác.", p.Name, p.RepoPath))
			case strings.EqualFold(filepath.Clean(p.RepoPath), filepath.Clean(root)):
				return store.Project{}, badRequest(fmt.Sprintf("Thư mục này đã là project %q.", p.Name))
			}
		}
	}
	return s.store.CreateProject(ctx, name, root)
}

func (s *server) deleteProject(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.store.DeleteProject(r.Context(), id)
}

// ---------- Provider ----------

type providerReq struct {
	Name     string   `json:"name"`
	BaseURL  string   `json:"baseUrl"`
	APIKey   string   `json:"apiKey"`
	Models   []string `json:"models"`
	Efforts  []string `json:"efforts"` // chỉ provider Claude Code dùng; rỗng = không gửi mức effort nào
	PriceIn  float64  `json:"priceIn"`
	PriceOut float64  `json:"priceOut"`
	// Giới hạn ngữ cảnh (token) của provider chuẩn OpenAI; 0 = dùng mặc định.
	ContextLimit int64 `json:"contextLimit"`
}

// effortRe là dạng của một mức effort: một từ ngắn viết thường như low, medium, high, xhigh, max. Workbench không giữ
// danh sách cứng vì các mức do Claude Code quy định và có thể thêm bớt theo phiên bản.
var effortRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)

// cleanEfforts chuẩn hóa danh sách mức effort nhập ở Cài đặt: viết thường, bỏ khoảng trắng và mức trùng.
func cleanEfforts(list []string) ([]string, error) {
	out := []string{}
	for _, e := range list {
		e = strings.ToLower(strings.TrimSpace(e))
		switch {
		case e == "" || slices.Contains(out, e):
			continue
		case !effortRe.MatchString(e):
			return nil, badRequest(fmt.Sprintf("Mức effort %q không hợp lệ. Mỗi mức là một từ viết liền không dấu, ví dụ: low, medium, high, xhigh, max.", e))
		}
		out = append(out, e)
	}
	return out, nil
}

// minContextLimit là giới hạn ngữ cảnh nhỏ nhất được đặt cho một provider: thấp hơn thì phần mô tả tool và lời dặn đã
// chiếm gần hết, không còn chỗ cho cuộc trò chuyện.
const minContextLimit = 8000

func (q *providerReq) clean(kind string) error {
	q.Name = strings.TrimSpace(q.Name)
	q.BaseURL = strings.TrimRight(strings.TrimSpace(q.BaseURL), "/")
	q.APIKey = strings.TrimSpace(q.APIKey)
	models := []string{}
	for _, m := range q.Models {
		if m = strings.TrimSpace(m); m != "" && !strings.Contains(m, ",") {
			models = append(models, m)
		}
	}
	q.Models = models
	switch {
	case q.Name == "":
		return badRequest("Thiếu tên provider.")
	case len(q.Models) == 0:
		return badRequest("Cần ít nhất một tên model.")
	case q.PriceIn < 0 || q.PriceOut < 0:
		return badRequest("Giá không được âm.")
	case kind == store.KindOpenAI && q.ContextLimit != 0 && q.ContextLimit < minContextLimit:
		return badRequest("Giới hạn ngữ cảnh phải từ 8.000 token trở lên. Để trống thì dùng mặc định 100.000.")
	}
	if kind == store.KindOpenAI {
		u, err := url.Parse(q.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return badRequest("Base URL phải có dạng http(s)://máy-chủ/v1.")
		}
		q.Efforts = []string{} // effort là tính năng của Claude Code
	} else {
		q.BaseURL, q.APIKey, q.PriceIn, q.PriceOut, q.ContextLimit = "", "", 0, 0, 0
		efforts, err := cleanEfforts(q.Efforts)
		if err != nil {
			return err
		}
		q.Efforts = efforts
	}
	return nil
}

func (s *server) listProviders(r *http.Request) (any, error) {
	providers, err := s.store.ListProviders(r.Context())
	return map[string]any{"providers": providers}, err
}

func (s *server) createProvider(r *http.Request) (any, error) {
	var req providerReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := req.clean(store.KindOpenAI); err != nil {
		return nil, err
	}
	p, err := s.store.CreateProvider(r.Context(), store.Provider{
		Name: req.Name, Kind: store.KindOpenAI, BaseURL: req.BaseURL, APIKey: req.APIKey,
		Models: req.Models, Efforts: req.Efforts, PriceIn: req.PriceIn, PriceOut: req.PriceOut, ContextLimit: req.ContextLimit,
	})
	if err != nil {
		return nil, err
	}
	s.note(r.Context(), "provider.created", nil, fmt.Sprintf("Thêm provider %q (%s).", p.Name, p.BaseURL))
	return created{p}, nil
}

func (s *server) updateProvider(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	current, err := s.store.GetProvider(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var req providerReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := req.clean(current.Kind); err != nil {
		return nil, err
	}
	return s.store.UpdateProvider(r.Context(), store.Provider{
		ID: id, Name: req.Name, BaseURL: req.BaseURL, APIKey: req.APIKey,
		Models: req.Models, Efforts: req.Efforts, PriceIn: req.PriceIn, PriceOut: req.PriceOut, ContextLimit: req.ContextLimit,
	})
}

func (s *server) deleteProvider(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	p, err := s.store.GetProvider(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if p.Kind == store.KindClaudeCLI {
		return nil, badRequest("Provider Claude Code có sẵn, không xóa được.")
	}
	return map[string]bool{"ok": true}, s.store.DeleteProvider(r.Context(), id)
}

func (s *server) testProvider(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	p, err := s.store.GetProvider(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Model == "" && len(p.Models) > 0 {
		req.Model = p.Models[0]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if p.Kind == store.KindClaudeCLI {
		// Chỉ kiểm tra lệnh claude có trên máy; không gọi model nên không tốn token.
		out, err := exec.CommandContext(ctx, "claude", "--version").Output()
		if err != nil {
			return runner.ProbeResult{Message: "Không chạy được lệnh claude: " + err.Error()}, nil
		}
		return runner.ProbeResult{OK: true, ToolCalling: true, Message: "Tìm thấy Claude Code " + strings.TrimSpace(string(out)) + ". Phiên đăng nhập sẽ được kiểm tra khi chạy task đầu tiên."}, nil
	}
	return runner.OpenAI{}.Probe(ctx, p.BaseURL, p.APIKey, req.Model), nil
}

// ---------- Task ----------

type taskView struct {
	store.Task
	BlockedBy []int64 `json:"blockedBy"` // task phụ thuộc chưa hoàn tất
	// Tiến độ của lần chạy đang diễn ra: bước, việc đang làm, lần cuối có động tĩnh; nil khi task không chạy.
	Progress *engine.Progress `json:"progress"`
}

func (s *server) view(ctx context.Context, t store.Task) (taskView, error) {
	blocked, err := s.engine.Blocked(ctx, t)
	return taskView{Task: t, BlockedBy: blocked, Progress: s.engine.Progress(t.ID)}, err
}

func (s *server) listTasks(r *http.Request) (any, error) {
	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		return nil, err
	}
	views := make([]taskView, 0, len(tasks))
	for _, t := range tasks {
		v, err := s.view(r.Context(), t)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return map[string]any{"tasks": views}, nil
}

// taskReq là body của request tạo và sửa task. Trường bỏ trống (null) nghĩa là giữ giá trị hiện có.
type taskReq struct {
	Title      *string  `json:"title"`
	Prompt     *string  `json:"prompt"`
	Assignee   *string  `json:"assignee"`
	Priority   *string  `json:"priority"`
	DueDate    *string  `json:"dueDate"`
	ProjectID  *int64   `json:"projectId"`
	ProviderID *int64   `json:"providerId"`
	CrewID     *int64   `json:"crewId"`
	Model      *string  `json:"model"`
	Effort     *string  `json:"effort"`  // mức effort của Claude Code; chuỗi rỗng = mức mặc định của provider
	StartAt    *string  `json:"startAt"` // giờ bắt đầu dạng RFC 3339; chuỗi rỗng = bỏ giờ bắt đầu
	AutoAccept *bool    `json:"autoAccept"`
	PlanFirst  *bool    `json:"planFirst"`
	MCPIDs     *[]int64 `json:"mcpIds"`
	// MCPTools: tool được chọn của từng MCP server trong mcpIds, dạng {"<id server>": ["tên tool", …]}. Server không
	// có ở đây thì agent dùng mọi tool của nó.
	MCPTools   *store.ToolPick `json:"mcpTools"`
	Skills     *[]string       `json:"skills"`
	SkillsMust *bool           `json:"skillsRequired"`
	DependsOn  *[]int64        `json:"dependsOn"` // các task phải xong trước
	// ContinueFrom: task mà task này nối tiếp phiên làm việc (agent bắt đầu với bản sao phiên của task đó); 0 = phiên
	// mới. Task đó tự được thêm vào dependsOn.
	ContinueFrom *int64 `json:"continueFrom"`
	// ContinueCompact: tóm gọn bản sao phiên của task đó trước khi làm. Chỉ dùng được cùng continueFrom.
	ContinueCompact *bool `json:"continueCompact"`
	// BacklogIDs: các mục backlog mà task này được tạo ra từ đó. Chỉ dùng khi tạo task.
	BacklogIDs *[]int64 `json:"backlogIds"`
	// Status: khi tạo là phase ban đầu (todo, doing, review, done; với task giao cho agent, doing nghĩa là chạy ngay);
	// khi sửa là chuyển trạng thái task bạn tự làm.
	Status *string `json:"status"`
	Run    bool    `json:"run"` // đưa task vào hàng chờ ngay (task giao cho agent hoặc cụm agent)
}

func (q taskReq) apply(f *store.TaskFields) error {
	if q.StartAt != nil {
		f.StartAt = 0
		if v := strings.TrimSpace(*q.StartAt); v != "" {
			at, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return badRequest("Giờ bắt đầu không đúng dạng ngày giờ.")
			}
			f.StartAt = at.UnixMilli()
		}
	}
	setBool := func(dst, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	setBool(&f.AutoAccept, q.AutoAccept)
	setBool(&f.PlanFirst, q.PlanFirst)
	setBool(&f.SkillsMust, q.SkillsMust)
	if q.MCPIDs != nil {
		f.MCP = store.IDList(*q.MCPIDs)
	}
	if q.MCPTools != nil {
		f.MCPTools = q.MCPTools.String()
	}
	if q.Skills != nil {
		f.Skills = store.NameList(*q.Skills)
	}
	set := func(dst, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&f.Title, q.Title)
	set(&f.Prompt, q.Prompt)
	set(&f.Assignee, q.Assignee)
	set(&f.Priority, q.Priority)
	set(&f.DueDate, q.DueDate)
	set(&f.Model, q.Model)
	set(&f.Effort, q.Effort)
	if q.ProjectID != nil {
		f.ProjectID = *q.ProjectID
	}
	if q.ProviderID != nil {
		f.ProviderID = *q.ProviderID
	}
	if q.CrewID != nil {
		f.CrewID = *q.CrewID
	}
	return nil
}

func manualStatus(s string) bool {
	return s == store.StatusTodo || s == store.StatusDoing || s == store.StatusReview || s == store.StatusDone
}

// projectError là lỗi "giao cho agent mà chưa có project". Nó vẫn là một badRequest (qua Unwrap), nhưng tách riêng
// để nơi dùng mẫu task nhận ra: mẫu thiếu project không hỏng, chỉ cần chọn project lúc tạo task.
type projectError struct{ bad badRequest }

func (e projectError) Error() string { return e.bad.Error() }
func (e projectError) Unwrap() error { return e.bad }

// needsProject cho biết err có phải là lỗi thiếu project hay không.
func needsProject(err error) bool {
	var p projectError
	return errors.As(err, &p)
}

// cleanTask chuẩn hóa và kiểm tra các trường của task trước khi lưu.
func (s *server) cleanTask(ctx context.Context, f *store.TaskFields) error {
	return s.cleanFields(ctx, f, true)
}

// cleanTemplate kiểm tra các trường của một mẫu task như một task, trừ một điều: giao cho agent hoặc cụm agent mà để
// trống project vẫn được. Project chỉ bắt buộc lúc tạo task từ mẫu hoặc từ chuỗi.
func (s *server) cleanTemplate(ctx context.Context, f *store.TaskFields) error {
	return s.cleanFields(ctx, f, false)
}

func (s *server) cleanFields(ctx context.Context, f *store.TaskFields, mustHaveProject bool) error {
	f.Title, f.Prompt, f.Model, f.DueDate = strings.TrimSpace(f.Title), strings.TrimSpace(f.Prompt), strings.TrimSpace(f.Model), strings.TrimSpace(f.DueDate)
	f.Effort = strings.ToLower(strings.TrimSpace(f.Effort))
	if f.Priority == "" {
		f.Priority = store.PriorityNormal
	}
	switch {
	case f.Title == "":
		return badRequest("Thiếu tiêu đề.")
	case utf8.RuneCountInString(f.Title) > maxTitleRunes:
		return badRequest("Tiêu đề dài quá " + strconv.Itoa(maxTitleRunes) + " ký tự.")
	case len(f.Prompt) > maxPromptLen:
		return badRequest("Nội dung giao việc quá dài.")
	case !store.ValidPriority(f.Priority):
		return badRequest("Độ ưu tiên phải là low, normal hoặc high.")
	case f.Assignee != store.AssigneeNone && f.Assignee != store.AssigneeMe && !store.Automated(f.Assignee):
		return badRequest("Người nhận phải là me, agent, crew hoặc để trống.")
	}
	if f.DueDate != "" {
		_, dayErr := time.Parse("2006-01-02", f.DueDate)
		_, timeErr := time.Parse("2006-01-02T15:04", f.DueDate)
		if dayErr != nil && timeErr != nil {
			return badRequest("Hạn chót phải có dạng YYYY-MM-DD hoặc YYYY-MM-DDTHH:MM.")
		}
	}
	if f.ProjectID != 0 {
		if _, err := s.store.GetProject(ctx, f.ProjectID); err != nil {
			return badRequest("Hãy chọn một project có sẵn.")
		}
	}
	if !store.Automated(f.Assignee) {
		f.ProviderID, f.CrewID, f.Model, f.Effort = 0, 0, "", ""
		f.AutoAccept, f.PlanFirst, f.MCP, f.MCPTools, f.Skills, f.SkillsMust = false, false, "", "", "", false
		return nil
	}
	// MCP server hoặc skill đã bị xóa thì bỏ khỏi task, để việc sửa các trường khác không bị chặn.
	var mcp []int64
	for _, id := range store.ParseIDs(f.MCP) {
		if _, err := s.store.GetMCPServer(ctx, id); err == nil {
			mcp = append(mcp, id)
		}
	}
	var names []string
	for _, name := range store.ParseNames(f.Skills) {
		if _, err := s.engine.Skills().Get(name); err == nil {
			names = append(names, name)
		}
	}
	mcp, tools, err := pickTools(mcp, store.ParseToolPick(f.MCPTools))
	if err != nil {
		return err
	}
	f.MCP, f.MCPTools, f.Skills = store.IDList(mcp), tools.String(), store.NameList(names)
	if f.Skills == "" {
		f.SkillsMust = false
	}
	if f.Assignee == store.AssigneeCrew {
		// Cụm có project chung thì task giao cho cụm tự lấy project đó, không theo project gửi lên: mọi agent của cụm
		// làm trong cùng một thư mục. Cụm tạo từ bản cũ chưa chọn project thì task tự chọn như trước.
		if crew, err := s.store.GetCrew(ctx, f.CrewID); err == nil && crew.ProjectID != 0 {
			f.ProjectID = crew.ProjectID
		}
	}
	if f.ProjectID == 0 && mustHaveProject {
		return projectError{"Giao cho agent hoặc cụm agent thì cần chọn project, là repo mà agent sẽ làm việc."}
	}
	if f.Assignee == store.AssigneeCrew {
		// Provider và model của task giao cho cụm nằm trong định nghĩa cụm. Cụm có quy trình riêng nên không có bước duyệt plan.
		f.ProviderID, f.Model, f.Effort, f.PlanFirst = 0, "", "", false
		if _, err := s.store.GetCrew(ctx, f.CrewID); err != nil {
			return badRequest("Hãy chọn một cụm agent có sẵn.")
		}
		return nil
	}
	f.CrewID = 0
	provider, err := s.store.GetProvider(ctx, f.ProviderID)
	if err != nil {
		return badRequest("Hãy chọn một provider có sẵn.")
	}
	if f.Model == "" && len(provider.Models) > 0 {
		f.Model = provider.Models[0]
	}
	if provider.Kind != store.KindClaudeCLI {
		f.MCP, f.MCPTools = "", "" // MCP server là tính năng của Claude Code
	}
	if f.Effort, err = pickEffort(provider, f.Effort); err != nil {
		return err
	}
	return nil
}

// keepSettledProject giữ nguyên project của một task giao cho cụm khi task đã không còn đi theo cụm được nữa: agent đã
// bắt đầu làm (phiên làm việc và thay đổi của task nằm trong thư mục cũ) hoặc task đã đóng. Cụm đổi project sau đó thì
// các trường khác của task vẫn sửa được như thường. Gọi sau cleanTask khi sửa một task có sẵn.
func keepSettledProject(t store.Task, f *store.TaskFields) {
	cur := t.Fields()
	settled := t.Worktree != "" || t.BaseSHA != "" || t.Closed()
	if settled && cur.ProjectID != 0 && f.Assignee == store.AssigneeCrew && cur.Assignee == store.AssigneeCrew && f.CrewID == cur.CrewID {
		f.ProjectID = cur.ProjectID
	}
}

// pickEffort kiểm mức effort đã chọn cho một agent chạy bằng provider p. Để trống thì lấy mức đứng đầu danh sách của
// provider. Provider không phải Claude Code, hoặc danh sách của nó rỗng, thì không có mức nào. Mức đã lưu từ trước mà
// nay không còn trong danh sách vẫn được giữ, như model.
func pickEffort(p store.Provider, effort string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch {
	case p.Kind != store.KindClaudeCLI || len(p.Efforts) == 0:
		return "", nil
	case effort == "":
		return p.Efforts[0], nil
	case !effortRe.MatchString(effort):
		return "", badRequest(fmt.Sprintf("Mức effort %q không hợp lệ. Hãy chọn một trong các mức: %s.", effort, strings.Join(p.Efforts, ", ")))
	}
	return effort, nil
}

func (s *server) createTask(r *http.Request) (any, error) {
	ctx := r.Context()
	// Task có thể kèm file (hình, PDF, file chữ, file Word) nên body được phép lớn như một lời trao đổi có hình.
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxChatBodyBytes+1))
	if err != nil {
		return nil, badRequest("Không đọc được task gửi lên.")
	}
	if len(raw) > maxChatBodyBytes {
		return nil, badRequest("Task và file đính kèm quá lớn.")
	}
	var req struct {
		taskReq
		// Files: file đính kèm theo đề bài, lưu thành lời trao đổi đầu tiên của task. Chỉ dùng khi tạo task.
		Files []struct{ Name, Data string } `json:"files"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, badRequest("body không phải JSON hợp lệ")
	}
	uploads, err := taskUploads(req.Files, true)
	if err != nil {
		return nil, err
	}
	var f store.TaskFields
	if err := req.apply(&f); err != nil {
		return nil, err
	}
	switch {
	case req.Assignee != nil:
	case f.CrewID != 0:
		f.Assignee = store.AssigneeCrew // có cụm mà không nói người nhận: hiểu là giao cho cụm
	case f.ProviderID != 0:
		f.Assignee = store.AssigneeAgent // có provider mà không nói người nhận: hiểu là giao cho agent
	}
	status := store.StatusTodo
	if req.Status != nil {
		status = *req.Status
	}
	var deps []int64
	if req.DependsOn != nil {
		deps = *req.DependsOn
	}
	var backlog []int64
	if req.BacklogIDs != nil {
		var err error
		if backlog, err = s.backlogIDs(ctx, *req.BacklogIDs); err != nil {
			return nil, err
		}
	}
	var continueFrom int64
	if req.ContinueFrom != nil {
		continueFrom = *req.ContinueFrom
	}
	task, err := s.newTaskWithFiles(ctx, f, status, req.Run, deps, continueFrom, req.ContinueCompact != nil && *req.ContinueCompact, uploads)
	if err != nil {
		return nil, err
	}
	if err := s.store.LinkBacklog(ctx, task.ID, backlog); err != nil {
		return nil, err
	}
	v, err := s.view(ctx, task)
	return created{v}, err
}

// newTask kiểm tra các trường rồi tạo task ở phase status; run là đưa vào hàng chờ ngay.
func (s *server) newTask(ctx context.Context, f store.TaskFields, status string, run bool, deps []int64) (store.Task, error) {
	return s.newLinkedTask(ctx, f, status, run, deps, 0, false)
}

// newLinkedTask là newTask kèm task mà task mới nối tiếp phiên làm việc (continueFrom, 0 = phiên mới). Task đó cũng
// được thêm vào danh sách chờ. compact: tóm gọn bản sao phiên đó trước khi làm.
func (s *server) newLinkedTask(ctx context.Context, f store.TaskFields, status string, run bool, deps []int64, continueFrom int64, compact bool) (store.Task, error) {
	return s.newTaskWithFiles(ctx, f, status, run, deps, continueFrom, compact, nil)
}

// newTaskWithFiles là newLinkedTask kèm các file đính kèm theo đề bài (uploads, đã qua taskUploads). File được lưu thành
// lời trao đổi đầu tiên của task trước khi task vào hàng chờ, để lần chạy đầu của agent đã thấy đủ file.
func (s *server) newTaskWithFiles(ctx context.Context, f store.TaskFields, status string, run bool, deps []int64, continueFrom int64, compact bool, uploads []chatUpload) (store.Task, error) {
	if err := s.cleanTask(ctx, &f); err != nil {
		return store.Task{}, err
	}
	if len(uploads) > 0 {
		who := store.Task{Assignee: f.Assignee}
		if f.ProviderID != 0 {
			who.ProviderID = &f.ProviderID
		}
		if f.CrewID != 0 {
			who.CrewID = &f.CrewID
		}
		reason, err := s.engine.NoImages(ctx, who)
		if err != nil {
			return store.Task{}, err
		}
		if reason != "" {
			return store.Task{}, badRequest(reason)
		}
	}
	if compact && continueFrom == 0 {
		return store.Task{}, badRequest("Chỉ task nối tiếp phiên của task khác mới tóm gọn trước khi làm được. Hãy chọn task để nối tiếp phiên trước.")
	}
	if continueFrom != 0 {
		if err := s.engine.CheckContinue(ctx, f, 0, continueFrom); err != nil {
			return store.Task{}, err
		}
		if !slices.Contains(deps, continueFrom) {
			deps = append(slices.Clone(deps), continueFrom)
		}
	}
	// Phase ban đầu. Task giao cho agent hoặc cụm agent chỉ nằm ở cần làm (chưa chạy) hoặc đang làm (chạy ngay).
	switch {
	case !manualStatus(status):
		return store.Task{}, badRequest("Phase phải là todo, doing, review hoặc done.")
	case store.Automated(f.Assignee) && status == store.StatusDoing:
		status, run = store.StatusTodo, true
	case store.Automated(f.Assignee) && status != store.StatusTodo:
		return store.Task{}, badRequest("Task giao cho agent hoặc cụm agent chỉ tạo được ở Cần làm (chưa chạy) hoặc Đang làm (chạy ngay). Chờ duyệt và Xong là kết quả của lần chạy.")
	case status == store.StatusDoing && f.Assignee == store.AssigneeNone:
		f.Assignee = store.AssigneeMe // bắt đầu làm một task chưa gán nghĩa là bạn nhận nó
	}
	statuses, err := s.store.TaskStatuses(ctx, deps)
	if err != nil {
		return store.Task{}, err
	}
	for _, dep := range deps {
		if _, ok := statuses[dep]; !ok {
			return store.Task{}, badRequest(fmt.Sprintf("Task phụ thuộc #%d không tồn tại.", dep))
		}
	}
	task, err := s.store.CreateTask(ctx, store.NewTask{TaskFields: f, Status: status, DependsOn: deps, ContinueFrom: continueFrom, ContinueCompact: compact})
	if err != nil {
		return store.Task{}, err
	}
	if len(uploads) > 0 {
		names, undo, err := s.saveTaskImages(task.ID, uploads)
		if err == nil {
			if _, err = s.store.AddCommentFiles(ctx, task.ID, store.AuthorUser, taskFilesNote, nil, names); err != nil {
				undo()
			}
		}
		if err != nil {
			// Không lưu được file thì bỏ luôn task vừa tạo: thà báo lỗi còn hơn để lại một task thiếu file mà bạn không biết.
			if derr := s.engine.Delete(context.WithoutCancel(ctx), task.ID); derr != nil {
				return store.Task{}, errors.Join(err, derr)
			}
			return store.Task{}, err
		}
	}
	s.note(ctx, "task.created", &task.ID, fmt.Sprintf("Tạo task %q.", task.Title))
	if continueFrom != 0 {
		s.note(ctx, "task.edited", &task.ID, fmt.Sprintf("Nối tiếp phiên của task #%d: agent sẽ bắt đầu với những gì đã làm ở task đó.", continueFrom))
	}
	if compact {
		s.note(ctx, "task.edited", &task.ID, fmt.Sprintf("Tóm gọn phiên của task #%d trước khi làm: agent bắt đầu với bản tóm tắt thay vì toàn bộ phiên đó.", continueFrom))
	}
	if run {
		if err := s.engine.Enqueue(ctx, task.ID, "manual"); err != nil {
			return store.Task{}, err
		}
		return s.store.GetTask(ctx, task.ID)
	}
	return task, nil
}

// CreateTask tạo một task theo đúng quy tắc của POST /api/tasks, cho kênh nhận lệnh khác ngoài HTTP (bot Telegram).
// run là đưa task vào hàng chờ ngay.
func CreateTask(ctx context.Context, st *store.Store, eng *engine.Engine, f store.TaskFields, run bool) (store.Task, error) {
	return (&server{store: st, engine: eng}).newTask(ctx, f, store.StatusTodo, run, nil)
}

// updateTask sửa thông tin task; kèm status để chuyển trạng thái task bạn tự làm, kèm run để giao luôn cho agent.
func (s *server) updateTask(r *http.Request) (any, error) {
	var req taskReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if st := req.Status; st != nil && !manualStatus(*st) {
		return nil, badRequest("Trạng thái chỉ đổi được sang todo, doing, review hoặc done.")
	}
	return s.taskAction(r, func(ctx context.Context, id int64) error {
		task, err := s.store.GetTask(ctx, id)
		if err != nil {
			return err
		}
		f := task.Fields()
		if err := req.apply(&f); err != nil {
			return err
		}
		if err := s.cleanTask(ctx, &f); err != nil {
			return err
		}
		keepSettledProject(task, &f)
		// Không sửa trường nào (chỉ đổi thứ tự, phiên nối tiếp, trạng thái hoặc cho chạy) thì bỏ qua bước sửa: bước đó
		// từ chối mọi task đang trong hàng chờ, trong khi nối phiên cho task đang chờ lượt là việc được phép.
		if f != task.Fields() {
			if err := s.engine.Edit(ctx, id, f); err != nil {
				return err
			}
		}
		if req.DependsOn != nil {
			if err := s.engine.SetDeps(ctx, id, *req.DependsOn); err != nil {
				return err
			}
		}
		if req.ContinueFrom != nil {
			if err := s.engine.SetContinue(ctx, id, *req.ContinueFrom); err != nil {
				return err
			}
		}
		if req.ContinueCompact != nil {
			if err := s.engine.SetContinueCompact(ctx, id, *req.ContinueCompact); err != nil {
				return err
			}
		}
		if req.Status != nil {
			if err := s.engine.Move(ctx, id, *req.Status); err != nil {
				return err
			}
		}
		if req.Run {
			return s.engine.Enqueue(ctx, id, "manual")
		}
		return nil
	})
}

func (s *server) deleteTask(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.engine.Delete(r.Context(), id)
}

// maxBulkDelete là số task tối đa xóa trong một lần gọi.
const maxBulkDelete = 500

// deleteFailure là một task không xóa được trong lần xóa nhiều task, kèm lý do để báo cho người dùng.
type deleteFailure struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// deleteTasks xóa nhiều task một lần, theo đúng quy tắc của xóa từng task. Task nào không xóa được thì để nguyên và
// được báo lại kèm lý do; các task còn lại vẫn được xóa.
func (s *server) deleteTasks(r *http.Request) (any, error) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	ids := []int64{}
	for _, id := range req.IDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	switch {
	case len(ids) == 0:
		return nil, badRequest("Chưa chọn task nào để xóa.")
	case len(ids) > maxBulkDelete:
		return nil, badRequest(fmt.Sprintf("Mỗi lần chỉ xóa được tối đa %d task.", maxBulkDelete))
	}
	ctx := r.Context()
	deleted := []int64{}
	failures := map[int64]deleteFailure{}
	// Xóa nhiều vòng: task đang được task khác chờ chỉ xóa được sau khi task chờ nó đã bị xóa, mà cả hai có thể cùng
	// nằm trong danh sách. Lặp tới khi một vòng không xóa thêm được task nào.
	for pending := ids; len(pending) > 0; {
		var next []int64
		for _, id := range pending {
			task, err := s.store.GetTask(ctx, id)
			if err == nil {
				err = s.engine.Delete(ctx, id)
			}
			var refused engine.Error
			switch {
			case err == nil:
				deleted = append(deleted, id)
				delete(failures, id)
			case errors.Is(err, store.ErrNotFound):
				failures[id] = deleteFailure{ID: id, Reason: "Task không còn tồn tại."}
			case errors.As(err, &refused):
				failures[id] = deleteFailure{ID: id, Title: task.Title, Reason: string(refused)}
				next = append(next, id)
			default:
				return nil, err
			}
		}
		if len(next) == len(pending) {
			break // không xóa thêm được gì
		}
		pending = next
	}
	failed := []deleteFailure{}
	for _, id := range ids {
		if f, ok := failures[id]; ok {
			failed = append(failed, f)
		}
	}
	return map[string]any{"deleted": deleted, "failed": failed}, nil
}

func (s *server) taskDetail(ctx context.Context, id int64) (any, error) {
	task, err := s.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, task)
	if err != nil {
		return nil, err
	}
	comments, err := s.store.ListComments(ctx, id, 0, "")
	if err != nil {
		return nil, err
	}
	runs, err := s.store.ListRuns(ctx, id)
	if err != nil {
		return nil, err
	}
	backlog, err := s.store.TaskBacklog(ctx, id)
	if err != nil {
		return nil, err
	}
	// noImages: lý do ô trao đổi của task không nhận hình (người nhận chỉ đọc được chữ); rỗng = nhận được.
	noImages, err := s.engine.NoImages(ctx, task)
	if err != nil {
		return nil, err
	}
	return map[string]any{"task": v, "comments": comments, "runs": runs, "backlog": backlog, "noImages": noImages}, nil
}

func (s *server) getTask(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.taskDetail(r.Context(), id)
}

// taskAction chạy một thao tác trên task rồi trả về chi tiết mới nhất của task.
func (s *server) taskAction(r *http.Request, action func(ctx context.Context, id int64) error) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	if err := action(r.Context(), id); err != nil {
		return nil, err
	}
	return s.taskDetail(r.Context(), id)
}

func (s *server) runTask(r *http.Request) (any, error) {
	return s.taskAction(r, func(ctx context.Context, id int64) error { return s.engine.Enqueue(ctx, id, "manual") })
}

// runTaskFresh là câu trả lời của người dùng khi phiên làm việc cũ của agent không còn (task.lostSession là "ask"):
// recap true thì tóm tắt cuộc trao đổi đã lưu rồi mới chạy phiên mới, false thì chạy phiên mới không tóm tắt. Chỉ có ở
// giao diện: cổng MCP và bot Telegram không trả lời câu hỏi này.
func (s *server) runTaskFresh(r *http.Request) (any, error) {
	var req struct {
		Recap bool `json:"recap"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.taskAction(r, func(ctx context.Context, id int64) error { return s.engine.RunFresh(ctx, id, req.Recap) })
}

func (s *server) cancelTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.Cancel)
}

// compactTask cho agent tóm gọn phiên làm việc của task: phần cũ của phiên được thay bằng một bản tóm tắt để các lần
// chạy sau tốn ít token hơn. Task tạm ở trạng thái đang chạy rồi về lại trạng thái cũ. Chỉ có ở giao diện: cổng MCP và
// bot Telegram không tóm gọn phiên.
func (s *server) compactTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.CompactTask)
}

func (s *server) approvePlan(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.ApprovePlan)
}

func (s *server) acceptTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.Accept)
}

// reopenTask đưa task của agent đã xong hoặc đã bỏ về lại chờ duyệt. Chỉ có ở giao diện: cổng MCP và bot Telegram không mở lại task.
func (s *server) reopenTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.Reopen)
}

// undoReopenTask đưa task vừa mở lại về xong như trước, cho lúc bạn lỡ tay.
func (s *server) undoReopenTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.UndoReopen)
}

func (s *server) discardTask(r *http.Request) (any, error) {
	return s.taskAction(r, s.engine.Discard)
}

func (s *server) taskDiff(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.engine.Diff(r.Context(), id)
}

// ---------- Log của lần chạy ----------

func (s *server) runEvents(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	run, err := s.store.GetRun(r.Context(), id)
	if err != nil {
		return nil, err
	}
	events, err := s.store.ListRunEvents(r.Context(), id, after, 1000)
	if err != nil {
		return nil, err
	}
	return map[string]any{"events": events, "done": run.Status != store.RunRunning && len(events) < 1000}, nil
}

// streamRun đẩy log của lần chạy qua SSE cho tới khi lần chạy kết thúc.
func (s *server) streamRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if _, err := s.store.GetRun(ctx, id); err != nil {
		writeError(w, r, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "kết nối không hỗ trợ streaming")
		return
	}
	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	for {
		// Đọc trạng thái trước log: lần chạy ghi log xong mới ghi trạng thái kết thúc, nên không sót dòng cuối.
		run, err := s.store.GetRun(ctx, id)
		if err != nil {
			return
		}
		events, err := s.store.ListRunEvents(ctx, id, after, 500)
		if err != nil {
			return
		}
		for _, ev := range events {
			data, _ := json.Marshal(ev)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.ID, data)
			after = ev.ID
		}
		if len(events) == 0 && run.Status != store.RunRunning {
			fmt.Fprint(w, "event: done\ndata: {}\n\n")
			flusher.Flush()
			return
		}
		flusher.Flush()
		if len(events) == 500 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// ---------- Lịch định kỳ ----------

type scheduleReq struct {
	Name       string   `json:"name"`
	Cron       string   `json:"cron"`
	ProjectID  int64    `json:"projectId"`
	ProviderID int64    `json:"providerId"`
	CrewID     int64    `json:"crewId"` // khác 0: giao cho cụm agent này, bỏ qua providerId và model
	Model      string   `json:"model"`
	Prompt     string   `json:"prompt"`
	Skills     []string `json:"skills"`
	SkillsMust bool     `json:"skillsRequired"`
	Enabled    bool     `json:"enabled"`
}

func (s *server) scheduleFrom(r *http.Request) (store.Schedule, error) {
	var req scheduleReq
	if err := decode(r, &req); err != nil {
		return store.Schedule{}, err
	}
	return s.cleanSchedule(r.Context(), req)
}

// cleanSchedule kiểm tra một lịch trước khi lưu và tính lần chạy kế tiếp.
func (s *server) cleanSchedule(ctx context.Context, req scheduleReq) (store.Schedule, error) {
	sc := store.Schedule{
		Name: strings.TrimSpace(req.Name), Cron: strings.TrimSpace(req.Cron),
		ProjectID: req.ProjectID, ProviderID: req.ProviderID, CrewID: req.CrewID,
		Model: strings.TrimSpace(req.Model), Prompt: strings.TrimSpace(req.Prompt), Enabled: req.Enabled,
	}
	switch {
	case sc.Name == "":
		return sc, badRequest("Thiếu tên lịch.")
	case sc.Prompt == "":
		return sc, badRequest("Thiếu nội dung giao việc.")
	case len(sc.Prompt) > maxPromptLen:
		return sc, badRequest("Nội dung giao việc quá dài.")
	}
	next, err := s.engine.NextRun(sc.Cron)
	if err != nil {
		return sc, badRequest(err.Error())
	}
	if sc.CrewID != 0 {
		// Cụm có project chung thì lịch giao cho cụm theo project đó, như mọi task giao cho cụm.
		if crew, err := s.store.GetCrew(ctx, sc.CrewID); err == nil && crew.ProjectID != 0 {
			sc.ProjectID = crew.ProjectID
		}
	}
	if _, err := s.store.GetProject(ctx, sc.ProjectID); err != nil {
		return sc, badRequest("Hãy chọn một project có sẵn.")
	}
	// Skill đã bị xóa khỏi thư viện thì bỏ khỏi lịch, để việc bật tắt một lịch cũ không bị chặn.
	sc.Skills = []string{}
	for _, name := range store.ParseNames(store.NameList(req.Skills)) {
		if _, err := s.engine.Skills().Get(name); err == nil {
			sc.Skills = append(sc.Skills, name)
		}
	}
	sc.SkillsMust = req.SkillsMust && len(sc.Skills) > 0
	if sc.CrewID != 0 {
		// Provider và model của task giao cho cụm nằm trong định nghĩa cụm.
		sc.ProviderID, sc.Model = 0, ""
		if _, err := s.store.GetCrew(ctx, sc.CrewID); err != nil {
			return sc, badRequest("Hãy chọn một cụm agent có sẵn.")
		}
	} else {
		provider, err := s.store.GetProvider(ctx, sc.ProviderID)
		if err != nil {
			return sc, badRequest("Hãy chọn một provider hoặc một cụm agent có sẵn.")
		}
		if sc.Model == "" && len(provider.Models) > 0 {
			sc.Model = provider.Models[0]
		}
	}
	if sc.Enabled {
		sc.NextRunAt = &next
	}
	return sc, nil
}

func (s *server) listSchedules(r *http.Request) (any, error) {
	schedules, err := s.store.ListSchedules(r.Context())
	return map[string]any{"schedules": schedules}, err
}

func (s *server) createSchedule(r *http.Request) (any, error) {
	sc, err := s.scheduleFrom(r)
	if err != nil {
		return nil, err
	}
	sc, err = s.store.CreateSchedule(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	s.note(r.Context(), "schedule.created", nil, fmt.Sprintf("Tạo lịch %q (%s).", sc.Name, sc.Cron))
	return created{sc}, nil
}

func (s *server) updateSchedule(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	sc, err := s.scheduleFrom(r)
	if err != nil {
		return nil, err
	}
	sc.ID = id
	return s.store.UpdateSchedule(r.Context(), sc)
}

func (s *server) deleteSchedule(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.store.DeleteSchedule(r.Context(), id)
}

func (s *server) runSchedule(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.engine.FireSchedule(r.Context(), id)
}

// ---------- Mức sử dụng ----------

type usageTotals struct {
	Runs         int     `json:"runs"`
	InputTokens  int64   `json:"inputTokens"`  // token vào không tính phần đọc từ cache
	CachedTokens int64   `json:"cachedTokens"` // token vào đọc từ cache
	OutputTokens int64   `json:"outputTokens"`
	Cost         float64 `json:"cost"`
}

func (t *usageTotals) add(u store.UsageRow) {
	t.Runs++
	t.InputTokens += u.InputTokens
	t.CachedTokens += u.CachedTokens
	t.OutputTokens += u.OutputTokens
	t.Cost += u.Cost
}

type usageGroup struct {
	Day      string `json:"day,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	TaskID   int64  `json:"taskId,omitempty"`
	ChatID   int64  `json:"chatId,omitempty"` // dòng "theo task" là một phiên chat chứ không phải task
	Title    string `json:"title,omitempty"`
	usageTotals
}

func (s *server) usage(r *http.Request) (any, error) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 1 || days > 365 {
		days = 14
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rows, err := s.store.UsageRows(r.Context(), today.AddDate(0, 0, -(days-1)))
	if err != nil {
		return nil, err
	}
	set, err := s.store.GetSettings(r.Context())
	if err != nil {
		return nil, err
	}
	var total, todayTotal usageTotals
	byDay, byModel, byTask := map[string]*usageGroup{}, map[string]*usageGroup{}, map[int64]*usageGroup{}
	for _, u := range rows {
		total.add(u)
		day := u.StartedAt.In(now.Location()).Format("2006-01-02")
		if !u.StartedAt.Before(today) {
			todayTotal.add(u)
		}
		if byDay[day] == nil {
			byDay[day] = &usageGroup{Day: day}
		}
		byDay[day].add(u)
		key := u.ProviderName + "\x00" + u.Model
		if byModel[key] == nil {
			byModel[key] = &usageGroup{Provider: u.ProviderName, Model: u.Model}
		}
		byModel[key].add(u)
		// Phiên chat đứng chung bảng với task; khóa âm để id phiên không trùng id task.
		source := u.TaskID
		if u.ChatID != 0 {
			source = -u.ChatID
		}
		if byTask[source] == nil {
			byTask[source] = &usageGroup{TaskID: u.TaskID, ChatID: u.ChatID, Title: u.TaskTitle}
		}
		byTask[source].add(u)
	}
	fresh := func(g *usageGroup) int64 { return g.InputTokens + g.OutputTokens }
	dayList := collect(byDay, func(a, b *usageGroup) bool { return a.Day > b.Day })
	modelList := collect(byModel, func(a, b *usageGroup) bool { return fresh(a) > fresh(b) })
	taskList := collect(byTask, func(a, b *usageGroup) bool { return fresh(a) > fresh(b) })
	if len(taskList) > 30 {
		taskList = taskList[:30]
	}
	return map[string]any{
		"days": days, "today": todayTotal, "total": total,
		"byDay": dayList, "byModel": modelList, "byTask": taskList,
		"dailyTokenCap": set.DailyTokenCap, "taskTokenCap": set.TaskTokenCap,
	}, nil
}

func collect[K comparable](m map[K]*usageGroup, less func(a, b *usageGroup) bool) []*usageGroup {
	out := make([]*usageGroup, 0, len(m))
	for _, g := range m {
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

// ---------- Nhật ký và cài đặt ----------

// activity trả về một trang nhật ký, mới nhất trước, kèm tổng số dòng.
func (s *server) activity(r *http.Request) (any, error) {
	page, size, err := pageParams(r.URL.Query())
	if err != nil {
		return nil, err
	}
	total, err := s.store.CountActivity(r.Context())
	if err != nil {
		return nil, err
	}
	page, pages := pageOf(total, page, size)
	items, err := s.store.ActivityPage(r.Context(), size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	return map[string]any{"activity": items, "total": total, "page": page, "pageSize": size, "pages": pages}, nil
}

func (s *server) getSettings(r *http.Request) (any, error) {
	return s.store.GetSettings(r.Context())
}

func (s *server) putSettings(r *http.Request) (any, error) {
	set, err := s.store.GetSettings(r.Context())
	if err != nil {
		return nil, err
	}
	old := set
	if err := decode(r, &set); err != nil {
		return nil, err
	}
	// Nhóm tool của cổng MCP chỉ đổi được qua đường dẫn riêng (putMCPGroups), để một lần lưu form cài đặt không vô tình
	// ghi đè lựa chọn đó.
	set.MCPGroups = old.MCPGroups
	return s.saveSettings(r.Context(), old, set, "Đổi cài đặt")
}

// saveSettings kiểm tra, lưu cài đặt mới và ghi nhật ký nếu có gì đổi. lead là đầu câu của dòng nhật ký, cho biết ai đổi.
func (s *server) saveSettings(ctx context.Context, old, set store.Settings, lead string) (store.Settings, error) {
	switch {
	case set.DailyTokenCap < 0 || set.TaskTokenCap < 0:
		return set, badRequest("Trần token không được âm (0 nghĩa là không giới hạn).")
	case set.MaxConcurrency < 1 || set.MaxConcurrency > 8:
		return set, badRequest("Số agent chạy cùng lúc phải từ 1 đến 8.")
	case set.MaxTurns < 1 || set.MaxTurns > 500:
		return set, badRequest("Số lượt tối đa phải từ 1 đến 500.")
	case len(set.ClaudeExtraTools) > 4000 || len(set.ClaudeDeniedTools) > 4000:
		return set, badRequest("Danh sách tool quá dài.")
	case set.StallMinutes < 0 || set.StallMinutes > 1440:
		return set, badRequest("Số phút im lặng trước khi cảnh báo phải từ 0 đến 1440 (0 là không cảnh báo).")
	case set.LoopRepeats < 0 || set.LoopRepeats == 1 || set.LoopRepeats > 100:
		return set, badRequest("Số lần lặp trước khi cảnh báo phải là 0 (không cảnh báo) hoặc từ 2 đến 100.")
	}
	set.ClaudeExtraTools = strings.Join(runner.SplitTools(set.ClaudeExtraTools), ", ")
	set.ClaudeDeniedTools = strings.Join(runner.SplitTools(set.ClaudeDeniedTools), ", ")
	// Model viết lại nội dung chỉ được soát khi nó đổi, để một provider vừa bị xóa không chặn việc lưu các cài đặt khác.
	set.RewriteModel = strings.TrimSpace(set.RewriteModel)
	if set.RewriteProviderID == 0 {
		set.RewriteModel = ""
	}
	if set.RewriteProviderID != old.RewriteProviderID || set.RewriteModel != old.RewriteModel {
		if err := s.checkRewriteTarget(ctx, set); err != nil {
			return set, err
		}
	}
	if err := s.store.SaveSettings(ctx, set); err != nil {
		return set, err
	}
	if set != old {
		rewriter := "chưa chọn được"
		if p, model, err := s.engine.RewriteTarget(ctx, set); err == nil {
			rewriter = p.Name + " · " + model
		}
		s.note(ctx, "settings.changed", nil, fmt.Sprintf(
			"%s: trần ngày %d, trần task %d, chạy cùng lúc %d, lượt tối đa %d, Claude Code được dùng mọi tool: %t, Claude Code được điều khiển Chrome: %t, tool Claude Code cấp thêm: %q, tool Claude Code bị cấm: %q, provider chuẩn OpenAI được chạy lệnh shell: %t, cảnh báo khi im lặng %d phút, cảnh báo khi lặp %d lần, viết lại nội dung bằng %s.",
			lead, set.DailyTokenCap, set.TaskTokenCap, set.MaxConcurrency, set.MaxTurns, set.ClaudeAllTools, set.ClaudeChrome, set.ClaudeExtraTools, set.ClaudeDeniedTools, set.AllowCommands,
			set.StallMinutes, set.LoopRepeats, rewriter))
	}
	s.engine.Wake()
	return set, nil
}

// checkRewriteTarget soát provider và model người dùng chọn cho nút "Viết lại": provider phải còn và gọi được model
// (Claude Code hoặc chuẩn OpenAI), model phải nằm trong danh sách của provider đó.
func (s *server) checkRewriteTarget(ctx context.Context, set store.Settings) error {
	if set.RewriteProviderID == 0 {
		return nil
	}
	p, err := s.store.GetProvider(ctx, set.RewriteProviderID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return badRequest("Provider chọn để viết lại nội dung không còn nữa. Hãy chọn provider khác.")
	case err != nil:
		return err
	case p.Kind != store.KindClaudeCLI && p.Kind != store.KindOpenAI:
		return badRequest(fmt.Sprintf("Provider %s không viết lại được nội dung. Hãy chọn provider khác.", p.Name))
	case set.RewriteModel == "":
		return badRequest(fmt.Sprintf("Hãy chọn model của %s dùng để viết lại nội dung.", p.Name))
	case !slices.Contains(p.Models, set.RewriteModel):
		return badRequest(fmt.Sprintf("Provider %s không có model %q. Hãy chọn một trong các model: %s.", p.Name, set.RewriteModel, strings.Join(p.Models, ", ")))
	}
	return nil
}

// rewrite viết lại nội dung người dùng đang gõ (đề bài, bình luận, tin nhắn chat) bằng model chọn ở Cài đặt và trả về
// bản mới. Không lưu gì ngoài mức dùng của lượt gọi.
func (s *server) rewrite(r *http.Request) (any, error) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.engine.Rewrite(r.Context(), req.Text)
}
