package api

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"workbench/internal/runner"
	"workbench/internal/store"
)

const (
	maxCrewNameRunes = 60
	maxCrewAgents    = 12
	maxCrewSteps     = 20
	maxCrewRounds    = 5 // số vòng sửa tối đa của bước chấm
	maxCrewTextLen   = 20_000
)

var (
	crewKeyRe      = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	crewToolGroups = []string{store.CrewToolRead, store.CrewToolWrite, store.CrewToolCommands}
)

type crewReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ProviderID  int64  `json:"providerId"`
	Model       string `json:"model"`
	Effort      string `json:"effort"` // mức effort mặc định của cụm khi chạy bằng Claude Code
	// ProjectID: project chung của cả cụm, task giao cho cụm tự lấy project này. 0 = không chọn, task tự chọn project.
	ProjectID int64             `json:"projectId"`
	Agents    []store.CrewAgent `json:"agents"`
	Steps     []store.CrewStep  `json:"steps"`
	Calls     []int64           `json:"calls"`
}

// cleanCrew chuẩn hóa và kiểm tra định nghĩa cụm trước khi lưu. id là cụm đang sửa, 0 khi tạo mới.
func (s *server) cleanCrew(ctx context.Context, id int64, q crewReq) (store.Crew, error) {
	c := store.Crew{
		ID: id, Name: strings.TrimSpace(q.Name), Description: strings.TrimSpace(q.Description),
		ProviderID: q.ProviderID, Model: strings.TrimSpace(q.Model), ProjectID: q.ProjectID,
		Agents: []store.CrewAgent{}, Steps: []store.CrewStep{}, Calls: []int64{},
	}
	switch {
	case c.Name == "":
		return c, badRequest("Thiếu tên cụm.")
	case utf8.RuneCountInString(c.Name) > maxCrewNameRunes:
		return c, badRequest(fmt.Sprintf("Tên cụm dài quá %d ký tự.", maxCrewNameRunes))
	case len(c.Description) > maxCrewTextLen:
		return c, badRequest("Mô tả cụm quá dài.")
	}
	taken, err := s.store.CrewNameTaken(ctx, c.Name, id)
	if err != nil {
		return c, err
	}
	if taken {
		return c, badRequest(fmt.Sprintf("Đã có cụm tên %q. Mỗi cụm cần một tên riêng.", c.Name))
	}
	provider, err := s.store.GetProvider(ctx, c.ProviderID)
	if err != nil {
		return c, badRequest("Hãy chọn một provider có sẵn cho cụm.")
	}
	if provider.Kind != store.KindOpenAI && provider.Kind != store.KindClaudeCLI {
		return c, badRequest("Cụm agent chạy bằng Claude Code hoặc một provider chuẩn OpenAI. Hãy chọn một provider thuộc hai loại đó.")
	}
	if c.Model == "" && len(provider.Models) > 0 {
		c.Model = provider.Models[0]
	}
	if c.Effort, err = pickEffort(provider, q.Effort); err != nil {
		return c, err
	}
	if c.ProjectID != 0 {
		if _, err := s.store.GetProject(ctx, c.ProjectID); err != nil {
			return c, badRequest("Hãy chọn một project có sẵn cho cụm.")
		}
	}

	if len(q.Agents) == 0 {
		return c, badRequest("Cụm cần ít nhất một agent.")
	}
	if len(q.Agents) > maxCrewAgents {
		return c, badRequest(fmt.Sprintf("Một cụm có tối đa %d agent.", maxCrewAgents))
	}
	keys := map[string]bool{}
	for i, a := range q.Agents {
		a.Key, a.Role, a.Goal = strings.TrimSpace(a.Key), strings.TrimSpace(a.Role), strings.TrimSpace(a.Goal)
		a.Backstory, a.Model = strings.TrimSpace(a.Backstory), strings.TrimSpace(a.Model)
		// Agent để trống mức effort là theo mức của cụm. Cụm không có mức nào thì agent cũng không có.
		if a.Effort = strings.ToLower(strings.TrimSpace(a.Effort)); a.Effort != "" {
			if a.Effort, err = pickEffort(provider, a.Effort); err != nil {
				return c, err
			}
		}
		switch {
		case !crewKeyRe.MatchString(a.Key):
			return c, badRequest(fmt.Sprintf("Agent thứ %d có mã không hợp lệ (chỉ gồm chữ thường, số, gạch ngang, gạch dưới).", i+1))
		case keys[a.Key]:
			return c, badRequest(fmt.Sprintf("Mã agent %q bị trùng trong cụm.", a.Key))
		case a.Role == "":
			return c, badRequest(fmt.Sprintf("Agent thứ %d chưa có vai trò.", i+1))
		case utf8.RuneCountInString(a.Role) > 100:
			return c, badRequest(fmt.Sprintf("Vai trò của agent thứ %d dài quá 100 ký tự.", i+1))
		case len(a.Goal) > maxCrewTextLen || len(a.Backstory) > maxCrewTextLen:
			return c, badRequest(fmt.Sprintf("Mục tiêu hoặc mô tả của agent %q quá dài.", a.Role))
		}
		keys[a.Key] = true
		for _, group := range a.Tools {
			if !slices.Contains(crewToolGroups, group) {
				return c, badRequest(fmt.Sprintf("Agent %q có quyền không hợp lệ. Quyền chỉ gồm read, write, commands.", a.Role))
			}
		}
		tools := []string{} // ghi lại theo thứ tự cố định, bỏ trùng
		for _, group := range crewToolGroups {
			if slices.Contains(a.Tools, group) {
				tools = append(tools, group)
			}
		}
		a.Tools = tools
		c.Agents = append(c.Agents, a)
	}

	if len(q.Steps) == 0 {
		return c, badRequest("Cụm cần ít nhất một bước.")
	}
	if len(q.Steps) > maxCrewSteps {
		return c, badRequest(fmt.Sprintf("Một cụm có tối đa %d bước.", maxCrewSteps))
	}
	checks := 0
	for i, st := range q.Steps {
		st.Agent, st.Description, st.ExpectedOutput = strings.TrimSpace(st.Agent), strings.TrimSpace(st.Description), strings.TrimSpace(st.ExpectedOutput)
		if st.Rounds != 0 {
			checks++
		}
		switch {
		case st.Rounds < 0 || st.Rounds > maxCrewRounds:
			return c, badRequest(fmt.Sprintf("Số vòng sửa của bước chấm (bước %d) phải từ 1 tới %d.", i+1, maxCrewRounds))
		case checks > 1:
			return c, badRequest("Một cụm chỉ có một bước chấm. Hãy bỏ bớt, chỉ giữ một bước.")
		case st.Rounds > 0 && i == len(q.Steps)-1:
			return c, badRequest("Bước chấm cần ít nhất một bước đứng sau nó để sửa theo nhận xét.")
		case !keys[st.Agent]:
			return c, badRequest(fmt.Sprintf("Bước %d chưa chọn agent phụ trách.", i+1))
		case st.Description == "":
			return c, badRequest(fmt.Sprintf("Bước %d chưa có mô tả việc cần làm.", i+1))
		case len(st.Description) > maxCrewTextLen || len(st.ExpectedOutput) > maxCrewTextLen:
			return c, badRequest(fmt.Sprintf("Mô tả của bước %d quá dài.", i+1))
		}
		// Phiên riêng chỉ có với Claude Code: cụm chạy bằng provider chuẩn OpenAI vốn không có phiên chung nào.
		st.Fresh = st.Fresh && provider.Kind == store.KindClaudeCLI
		c.Steps = append(c.Steps, st)
	}

	for _, callee := range q.Calls {
		if callee == id && id != 0 {
			return c, badRequest("Cụm không tự gọi chính nó được.")
		}
		if slices.Contains(c.Calls, callee) {
			continue
		}
		if _, err := s.store.GetCrew(ctx, callee); err != nil {
			return c, badRequest("Cụm được gọi không tồn tại.")
		}
		c.Calls = append(c.Calls, callee)
	}
	return c, nil
}

// crewRuntime báo môi trường chạy cụm (Python và CrewAI) đã sẵn sàng chưa, để giao diện nhắc cài và theo dõi lần cài.
func (s *server) crewRuntime() runner.CrewStatus {
	if s.crewEnv == nil {
		return runner.CrewStatus{Ready: true}
	}
	return s.crewEnv.Status()
}

func (s *server) getCrewRuntime(*http.Request) (any, error) { return s.crewRuntime(), nil }

// installCrewRuntime bắt đầu cài môi trường ở nền rồi trả về tình trạng; giao diện hỏi lại định kỳ để theo dõi.
func (s *server) installCrewRuntime(*http.Request) (any, error) {
	if s.crewEnv == nil {
		return s.crewRuntime(), nil
	}
	if err := s.crewEnv.Install(); err != nil {
		return nil, badRequest(err.Error())
	}
	return s.crewRuntime(), nil
}

func (s *server) listCrews(r *http.Request) (any, error) {
	crews, err := s.store.ListCrews(r.Context())
	return map[string]any{"crews": crews, "runtime": s.crewRuntime()}, err
}

func (s *server) createCrew(r *http.Request) (any, error) {
	var req crewReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	c, err := s.cleanCrew(r.Context(), 0, req)
	if err != nil {
		return nil, err
	}
	if c, err = s.store.SaveCrew(r.Context(), c); err != nil {
		return nil, err
	}
	s.note(r.Context(), "crew.created", nil, fmt.Sprintf("Tạo cụm agent %q (%d agent, %d bước).", c.Name, len(c.Agents), len(c.Steps)))
	return created{c}, nil
}

func (s *server) updateCrew(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	old, err := s.store.GetCrew(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var req crewReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	c, err := s.cleanCrew(r.Context(), id, req)
	if err != nil {
		return nil, err
	}
	if c, err = s.store.SaveCrew(r.Context(), c); err != nil {
		return nil, err
	}
	s.note(r.Context(), "crew.updated", nil, fmt.Sprintf("Sửa cụm agent %q.", c.Name))
	return c, s.followCrewProject(r.Context(), old, c)
}

// followCrewProject chuyển các task chưa chạy của cụm sang project mới khi cụm vừa đổi project, để task giao cho cụm
// luôn theo project của cụm. Task agent đã bắt đầu làm thì ở lại project cũ: phiên làm việc và thay đổi của nó nằm ở đó.
func (s *server) followCrewProject(ctx context.Context, old, c store.Crew) error {
	if c.ProjectID == 0 || c.ProjectID == old.ProjectID {
		return nil
	}
	n, err := s.store.MoveCrewTasks(ctx, c.ID, c.ProjectID)
	if err != nil {
		return err
	}
	if n > 0 {
		s.note(ctx, "crew.updated", nil, fmt.Sprintf("Cụm agent %q đổi sang project %s: %d task chưa chạy của cụm chuyển theo.", c.Name, c.ProjectName, n))
	}
	return nil
}

func (s *server) deleteCrew(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	c, err := s.store.GetCrew(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteCrew(r.Context(), id); err != nil {
		return nil, err
	}
	s.note(r.Context(), "crew.deleted", nil, fmt.Sprintf("Xóa cụm agent %q.", c.Name))
	return map[string]bool{"ok": true}, nil
}
