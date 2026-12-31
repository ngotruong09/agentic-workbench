package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"workbench/internal/runner"
	"workbench/internal/skills"
	"workbench/internal/store"
)

// Các tool của cổng MCP ngoài phần xem và quản lý task: cụm agent, skill, lịch, project, provider, MCP server, quyền
// của agent, và duyệt hoặc xóa task. Mỗi tool thuộc một nhóm mà người dùng bật tắt ở Cài đặt.
//
// Không tool nào ở đây nhận hay trả về bí mật (API key của provider, biến môi trường và header của MCP server): những
// thứ đó người dùng tự điền trong trang Cài đặt.

func init() { mcpTools = append(mcpTools, mcpMoreTools()...) }

func pObjects(desc string, props map[string]any, required ...string) map[string]any {
	return map[string]any{
		"type": "array", "description": desc,
		"items": map[string]any{"type": "object", "properties": props, "required": required},
	}
}

// Các trường của cụm agent mà create_crew và update_crew cùng nhận.
func crewProps() map[string]any {
	return map[string]any{
		"description": pStr("Mô tả ngắn: cụm này làm loại việc gì."),
		"provider":    pStr("Tên provider mà mọi agent trong cụm dùng (xem list_assignees): Claude Code hoặc một provider chuẩn OpenAI."),
		"model":       pStr("Model mặc định của cụm. Bỏ trống thì lấy model đầu tiên của provider."),
		"effort":      pStr("Mức effort mặc định của cụm khi chạy bằng Claude Code: một trong các mức ở trường efforts của get_crew. Chuỗi rỗng là mức mặc định của provider. Cụm chạy bằng provider chuẩn OpenAI không dùng trường này."),
		"project":     pStr("Tên project chung của cả cụm (xem list_projects): mọi task giao cho cụm làm trong project này, không theo project ghi ở task. Chuỗi rỗng là không chọn, khi đó mỗi task tự chọn project."),
		"agents": pObjects("Các agent trong cụm, tối đa 12.", map[string]any{
			"key":       pStr("Mã ngắn để các bước trỏ tới, duy nhất trong cụm: chỉ gồm chữ thường không dấu, số, gạch ngang, gạch dưới."),
			"role":      pStr("Vai trò, ví dụ “Lập trình viên backend”."),
			"goal":      pStr("Mục tiêu của agent."),
			"backstory": pStr("Mô tả thêm về agent: kinh nghiệm, cách làm việc."),
			"model":     pStr("Model riêng của agent. Bỏ trống thì dùng model của cụm."),
			"effort":    pStr("Mức effort riêng của agent khi cụm chạy bằng Claude Code, một trong các mức ở trường efforts của get_crew. Chuỗi rỗng là theo mức của cụm. Không gửi trường này thì agent cùng mã giữ mức đang có."),
			"tools":     pList("Quyền của agent: read (liệt kê, đọc, tìm trong file), write (tạo và sửa file), commands (chạy lệnh shell; chỉ có hiệu lực khi Cài đặt cho phép). Không ghi gì thì agent không đụng được tới file."),
		}, "key", "role"),
		"steps": pObjects("Các bước việc, chạy nối tiếp theo thứ tự, bước sau nhận kết quả bước trước. Tối đa 20. Muốn cụm lặp “sửa rồi chấm lại” tới khi đạt thì đặt rounds cho đúng một bước (bước chấm).", map[string]any{
			"agent":          pStr("Mã (key) của agent phụ trách bước này."),
			"description":    pStr("Việc cần làm ở bước này. Viết {yeu_cau} ở chỗ cần chèn nội dung giao việc của task."),
			"expectedOutput": pStr("Kết quả mong đợi của bước."),
			"fresh":          pBool("true: bước chạy bằng một phiên Claude Code riêng, agent chỉ nhận đề bài và kết quả các bước trước, không thấy các agent khác đã lập luận ra sao. Hợp với bước soát cần cái nhìn độc lập. Chỉ có hiệu lực với cụm chạy bằng Claude Code."),
			"rounds":         pInt("Lớn hơn 0 thì đây là bước chấm, với số vòng sửa tối đa (1 tới 5). Workbench tự dặn agent của bước mở đầu câu trả lời bằng ĐẠT hoặc CHƯA ĐẠT. ĐẠT thì cụm dừng; CHƯA ĐẠT thì các bước đứng sau bước này chạy (phần sửa) rồi bước này chạy lại. Chỉ một bước của cụm được đặt, và không phải bước cuối."),
		}, "agent", "description"),
		"calls": pList("Tên các cụm khác mà cụm này được giao việc sang."),
	}
}

// templateProps là các trường của một mẫu task, viết bằng tên như ở create_task. Mẫu không mang giờ hẹn hay hạn chót.
func templateProps(extra map[string]any) map[string]any {
	return with(map[string]any{
		"name":     pStr("Tên mẫu, để gọi lại sau này. Bỏ trống thì lấy tiêu đề. Không trùng tên mẫu đã có."),
		"title":    pStr("Tiêu đề của task sẽ tạo từ mẫu."),
		"prompt":   pStr("Nội dung giao việc của task sẽ tạo từ mẫu: mô tả đầy đủ việc cần làm, vì agent nhận task chỉ đọc được phần này."),
		"assignee": pStr(`Người nhận, đúng như trường assignee của list_assignees: "Tôi", "Cụm <tên cụm>", hoặc "<tên provider> · <model>". Chuỗi rỗng là chưa gán, chọn lúc tạo task.`),
		"project":  pStr("Tên project (xem list_projects). Để trống được, kể cả khi giao cho agent hoặc cụm agent: khi đó project được chọn lúc tạo task từ mẫu. Chuỗi rỗng là không gắn project."),
		"priority": pStr("Độ ưu tiên: high, normal hoặc low. Mặc định normal."),
		"skills":   pList("Tên các skill trong thư viện (xem list_skills) mà agent nhận task được dùng."),
	}, extra)
}

func mcpMoreTools() []mcpTool {
	taskID := map[string]any{"id": pInt("Số của task.")}
	return []mcpTool{
		// ---------- Xem ----------
		{
			name: "list_templates", group: store.MCPGroupView, title: "Mẫu task",
			desc:  "Các mẫu task đã soạn cho những việc hay lặp lại (templates): tên mẫu, tiêu đề và nội dung giao việc của task sẽ tạo, người nhận, project. Kèm các chuỗi tuần tự (chains): mỗi chuỗi là dãy mẫu nối nhau, ghi rõ từng bước sẽ tạo task gì; dùng với create_tasks_from_chain. Nội dung giao việc dài bị cắt bớt; gửi name để lấy riêng một mẫu với nội dung đầy đủ. Mẫu hoặc chuỗi có problem khác rỗng thì chưa dùng được cho tới khi được sửa. needsProject là true nghĩa là mẫu (hoặc một bước của chuỗi) giao cho agent mà để trống project: vẫn dùng được, nhưng lúc tạo task phải gửi kèm project.",
			props: map[string]any{"name": pStr("Tên một mẫu: chỉ trả về mẫu đó, với nội dung giao việc đầy đủ. Bỏ trống thì trả mọi mẫu.")},
			run:   (*server).mcpTemplates,
		},
		{
			name: "get_crew", group: store.MCPGroupView, title: "Chi tiết cụm agent",
			desc:     "Định nghĩa đầy đủ của một cụm agent: provider, model, mức effort của cụm (effort) và các mức chọn được (efforts), từng agent (mã, vai trò, mục tiêu, quyền, mức effort riêng nếu có) và từng bước việc. Nên gọi trước khi sửa cụm.",
			props:    map[string]any{"name": pStr("Tên cụm (xem list_assignees).")},
			required: []string{"name"},
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				c, all, err := s.mcpCrewNamed(ctx, a.text("name"))
				if err != nil {
					return nil, 0, err
				}
				return s.mcpCrewView(ctx, c, all), 0, nil
			},
		},
		{
			name: "get_skill", group: store.MCPGroupView, title: "Nội dung skill",
			desc:     "Một skill đầy đủ: mô tả, nội dung hướng dẫn và tên các file đi kèm. Nên gọi trước khi sửa skill.",
			props:    map[string]any{"name": pStr("Tên skill (xem list_skills).")},
			required: []string{"name"},
			run: func(s *server, _ context.Context, a mcpArgs) (any, int64, error) {
				skill, err := s.mcpSkillNamed(a.text("name"))
				if err != nil {
					return nil, 0, err
				}
				return map[string]any{"name": skill.Name, "description": skill.Description, "body": skill.Body, "files": skill.Files}, 0, nil
			},
		},
		{
			name: "get_permissions", group: store.MCPGroupView, title: "Quyền của agent",
			desc: "Quyền mà agent chạy task đang có: Claude Code có được dùng mọi tool và điều khiển Chrome không, tool cấp thêm, tool cấm, và provider chuẩn OpenAI có được chạy lệnh shell không.",
			run: func(s *server, ctx context.Context, _ mcpArgs) (any, int64, error) {
				set, err := s.store.GetSettings(ctx)
				if err != nil {
					return nil, 0, err
				}
				return mcpPermissions(set), 0, nil
			},
		},

		// ---------- Task ----------
		{
			name: "create_tasks_from_chain", group: store.MCPGroupTask, title: "Tạo task từ chuỗi",
			desc: "Tạo cả dãy task ở cột Cần làm từ một chuỗi tuần tự (trường chains của list_templates): mỗi bước một task, và task sau tự được đặt chờ task trước xong, nên chúng chạy đúng thứ tự mà không cần đặt gì thêm. project, assignee, priority gửi kèm là lựa chọn chung cho cả chuỗi ở riêng lần này, thay cho lựa chọn chung đã lưu trong chuỗi: project và assignee chỉ điền vào bước còn trống thứ đó, priority áp cho mọi bước không chọn ưu tiên riêng. Mặc định các task chưa chạy; đặt run là true để đưa các bước của agent hoặc cụm agent vào hàng chờ, bước sau chỉ chạy khi bước trước xong (agent sẽ sửa file thật trong project).",
			props: map[string]any{
				"chain":    pStr("Tên chuỗi, đúng như trường name trong chains của list_templates."),
				"project":  pStr("Tên project chung cho các bước chưa có project (xem list_projects). Bỏ trống thì theo chuỗi; chuỗi có needsProject là true thì phải gửi."),
				"assignee": pStr(`Người nhận chung cho các bước chưa có người nhận, đúng như trường assignee của list_assignees: "Tôi", "Cụm <tên cụm>", hoặc "<tên provider> · <model>". Bỏ trống thì theo chuỗi.`),
				"priority": pStr("Độ ưu tiên chung: high, normal hoặc low. Bỏ trống thì theo chuỗi."),
				"run":      pBool("true: đưa các task của agent hoặc cụm agent vào hàng chờ ngay sau khi tạo."),
			},
			required: []string{"chain"},
			verb:     "tạo",
			run:      (*server).mcpCreateFromChain,
		},
		{
			name: "create_template", group: store.MCPGroupTask, title: "Soạn mẫu task",
			desc:     "Soạn một mẫu task mới cho việc hay lặp lại, để sau này tạo task bằng create_task_from_template hoặc ở trang Mẫu task. Chưa tạo task nào. Chỉ soạn khi người dùng bảo. Mẫu mới không bật tự nhận kết quả hay lập plan trước; hai tùy chọn đó người dùng chọn ở trang Mẫu task.",
			props:    templateProps(nil),
			required: []string{"title"},
			verb:     "tạo",
			run:      (*server).mcpCreateTemplate,
		},
		{
			name: "update_template", group: store.MCPGroupTask, title: "Sửa mẫu task",
			desc: "Sửa một mẫu task đã có. Chỉ những trường có gửi mới đổi; trường gửi lên thay toàn bộ giá trị cũ, nên trước khi sửa prompt hãy đọc nội dung đầy đủ bằng list_templates với name. Task đã tạo từ mẫu không đổi theo; chuỗi tuần tự dùng mẫu này thì theo bản mới. Chỉ sửa khi người dùng bảo.",
			props: templateProps(map[string]any{
				"template": pStr("Tên hiện tại của mẫu cần sửa, đúng như trường name của list_templates."),
				"name":     pStr("Tên mới của mẫu, nếu muốn đổi tên."),
			}),
			required: []string{"template"},
			verb:     "sửa",
			run:      (*server).mcpUpdateTemplate,
		},
		{
			name: "create_task_from_template", group: store.MCPGroupTask, title: "Tạo task từ mẫu",
			desc: "Tạo một task mới ở cột Cần làm từ một mẫu task (xem list_templates): người nhận, project, ưu tiên và các tùy chọn lấy theo mẫu, trừ thứ nào được chọn lại bằng assignee, project, priority cho riêng task này (mẫu không đổi). Mặc định task chưa chạy; đặt run là true để đưa ngay vào hàng chờ cho agent hoặc cụm agent làm (agent sẽ sửa file thật trong project).",
			props: map[string]any{
				"template": pStr("Tên mẫu, đúng như trường name của list_templates."),
				"title":    pStr("Tiêu đề riêng cho task này. Bỏ trống thì lấy tiêu đề của mẫu."),
				"prompt":   pStr("Nội dung giao việc riêng cho task này, thay cho nội dung của mẫu. Bỏ trống thì lấy nội dung của mẫu."),
				"assignee": pStr(`Người nhận riêng cho task này, đúng như trường assignee của list_assignees: "Tôi", "Cụm <tên cụm>", hoặc "<tên provider> · <model>". Bỏ trống thì theo mẫu.`),
				"project":  pStr("Tên project riêng cho task này (xem list_projects). Bỏ trống thì theo mẫu; mẫu có needsProject là true thì phải gửi."),
				"priority": pStr("Độ ưu tiên riêng cho task này: high, normal hoặc low. Bỏ trống thì theo mẫu."),
				"run":      pBool("true: đưa task vào hàng chờ chạy ngay sau khi tạo. Chỉ dùng khi task giao cho agent hoặc cụm agent."),
			},
			required: []string{"template"},
			verb:     "tạo",
			run:      (*server).mcpCreateFromTemplate,
		},
		// ---------- Duyệt và xóa task ----------
		{
			name: "delete_template", group: store.MCPGroupDecide, title: "Xóa mẫu task",
			desc:        "Xóa hẳn một mẫu task, không khôi phục được. Task đã tạo từ mẫu vẫn còn. Mẫu đang là một bước của chuỗi tuần tự thì không xóa được qua đây. Chỉ xóa khi người dùng bảo xóa đúng mẫu đó.",
			props:       map[string]any{"template": pStr("Tên của mẫu cần xóa, đúng như trường name của list_templates.")},
			required:    []string{"template"},
			verb:        "xóa",
			destructive: true,
			run:         (*server).mcpDeleteTemplate,
		},
		{
			name: "delete_crew", group: store.MCPGroupDecide, title: "Xóa cụm agent",
			desc:        "Xóa hẳn một cụm agent, không khôi phục được. Cụm còn task, lịch định kỳ hoặc mẫu task giao cho nó thì không xóa được qua đây: lời báo lỗi nói rõ thứ nào đang giữ. Cụm khác đang được giao việc sang cụm này thì mất đường giao đó (xem noLongerCalledBy trong kết quả). Chỉ xóa khi người dùng bảo xóa đúng cụm đó.",
			props:       map[string]any{"name": pStr("Tên của cụm cần xóa (xem list_assignees).")},
			required:    []string{"name"},
			verb:        "xóa cụm agent",
			destructive: true,
			run:         (*server).mcpDeleteCrew,
		},
		{
			name: "approve_plan", group: store.MCPGroupDecide, title: "Duyệt plan",
			desc:     "Duyệt plan của một task đang chờ duyệt plan (trạng thái waiting): task vào hàng chờ và agent bắt tay vào làm theo plan, sửa file thật trong project. Đọc plan bằng get_task trước.",
			props:    taskID,
			required: []string{"id"},
			verb:     "duyệt plan của",
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				return s.mcpTaskAction(ctx, a, s.engine.ApprovePlan)
			},
		},
		{
			name: "accept_task", group: store.MCPGroupDecide, title: "Nhận kết quả",
			desc:     "Nhận kết quả của một task đang chờ duyệt kết quả (trạng thái review): task chuyển sang done và các task chờ nó được chạy tiếp. Thay đổi của agent nằm sẵn trong thư mục project, workbench không commit.",
			props:    taskID,
			required: []string{"id"},
			verb:     "nhận kết quả",
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				return s.mcpTaskAction(ctx, a, s.engine.Accept)
			},
		},
		{
			name: "discard_task", group: store.MCPGroupDecide, title: "Bỏ task",
			desc:        "Bỏ một task giao cho agent hoặc cụm agent: task chuyển sang discarded và không chạy nữa. Không làm lại được. Phần agent đã sửa trong thư mục project vẫn nằm đó, workbench không hoàn tác. Task đang chạy phải dừng trước.",
			props:       taskID,
			required:    []string{"id"},
			verb:        "bỏ",
			destructive: true,
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				return s.mcpTaskAction(ctx, a, s.engine.Discard)
			},
		},
		{
			name: "delete_task", group: store.MCPGroupDecide, title: "Xóa task",
			desc:        "Xóa hẳn một task, không khôi phục được. Chỉ xóa được task chưa từng chạy, không nằm trong hàng chờ và không có task khác đang chờ nó; task đã chạy thì dùng discard_task.",
			props:       taskID,
			required:    []string{"id"},
			verb:        "xóa",
			destructive: true,
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				id, err := a.taskID()
				if err != nil {
					return nil, 0, err
				}
				task, err := s.store.GetTask(ctx, id)
				if err != nil {
					return nil, 0, err
				}
				if err := s.engine.Delete(ctx, id); err != nil {
					return nil, 0, err
				}
				// Task không còn nên dòng nhật ký không gắn vào task nào.
				s.mcpNote(ctx, "delete_task", nil, fmt.Sprintf("xóa task #%d %q.", id, task.Title))
				return map[string]any{"deleted": id, "title": task.Title}, 0, nil
			},
		},

		// ---------- Cụm agent ----------
		{
			name: "create_crew", group: store.MCPGroupCrew, title: "Tạo cụm agent",
			desc: "Tạo một cụm agent: nhiều agent, mỗi agent một vai trò, làm nối tiếp theo các bước. Tạo xong thì giao task cho cụm bằng assignee “Cụm <tên>”.",
			props: with(crewProps(), map[string]any{
				"name": pStr("Tên cụm, không trùng cụm khác, tối đa 60 ký tự."),
			}),
			required: []string{"name", "provider", "agents", "steps"},
			verb:     "tạo cụm agent",
			run:      (*server).mcpCreateCrew,
		},
		{
			name: "update_crew", group: store.MCPGroupCrew, title: "Sửa cụm agent",
			desc: "Sửa một cụm agent có sẵn. Chỉ gửi những trường cần đổi. agents và steps là cả danh sách: gửi trường nào thì danh sách đó được thay toàn bộ, nên hãy đọc bản hiện tại bằng get_crew, sửa rồi gửi lại đủ.",
			props: with(crewProps(), map[string]any{
				"name":    pStr("Tên hiện tại của cụm cần sửa."),
				"newName": pStr("Tên mới, nếu muốn đổi tên cụm."),
			}),
			required: []string{"name"},
			verb:     "sửa cụm agent",
			run:      (*server).mcpUpdateCrew,
		},

		// ---------- Skill ----------
		{
			name: "create_skill", group: store.MCPGroupSkill, title: "Tạo skill",
			desc: "Thêm một skill vào thư viện. Skill là bản hướng dẫn cách làm một loại việc; gắn vào task hoặc lịch thì agent nhận việc được dùng nó.",
			props: map[string]any{
				"name":        pStr("Tên skill: chữ thường không dấu, số và gạch ngang, bắt đầu bằng chữ hoặc số, tối đa 64 ký tự. Ví dụ viet-api."),
				"description": pStr("Mô tả ngắn skill làm gì và khi nào nên dùng: agent dựa vào đây để quyết định dùng skill."),
				"body":        pStr("Nội dung hướng dẫn, viết bằng Markdown."),
			},
			required: []string{"name", "description", "body"},
			verb:     "tạo skill",
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				return s.mcpSaveSkill(ctx, "create_skill", skillReq{Name: a.text("name"), Description: a.text("description"), Body: a.text("body")}, true)
			},
		},
		{
			name: "update_skill", group: store.MCPGroupSkill, title: "Sửa skill",
			desc: "Sửa mô tả hoặc nội dung của một skill có sẵn. Trường không gửi thì giữ nguyên; body gửi lên thay toàn bộ nội dung cũ, nên hãy đọc bằng get_skill trước.",
			props: map[string]any{
				"name":        pStr("Tên skill cần sửa (xem list_skills)."),
				"description": pStr("Mô tả mới."),
				"body":        pStr("Nội dung hướng dẫn mới, thay toàn bộ nội dung cũ."),
			},
			required: []string{"name"},
			verb:     "sửa skill",
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				current, err := s.mcpSkillNamed(a.text("name"))
				if err != nil {
					return nil, 0, err
				}
				req := skillReq{Name: current.Name, Description: current.Description, Body: current.Body}
				if !a.has("description") && !a.has("body") {
					return nil, 0, badRequest("Chưa gửi gì để sửa: hãy gửi description hoặc body.")
				}
				if a.has("description") {
					req.Description = a.text("description")
				}
				if a.has("body") {
					req.Body = a.text("body")
				}
				return s.mcpSaveSkill(ctx, "update_skill", req, false)
			},
		},

		// ---------- Lịch định kỳ ----------
		{
			name: "create_schedule", group: store.MCPGroupSchedule, title: "Tạo lịch định kỳ",
			desc: "Tạo một lịch định kỳ: mỗi lần tới giờ, lịch tạo một task mới với nội dung giao việc đã ghi và cho agent hoặc cụm agent chạy ngay, sửa file thật trong project.",
			props: map[string]any{
				"name":           pStr("Tên lịch; cũng là tiêu đề của các task mà lịch tạo ra."),
				"cron":           pStr("Khi nào chạy, theo giờ của máy chạy workbench: biểu thức cron 5 trường “phút giờ ngày tháng thứ” (ví dụ “5 14 * * 1-5” là 14 giờ 05 từ thứ Hai tới thứ Sáu), hoặc dạng @daily, @hourly, @every 2h."),
				"project":        pStr("Tên project mà task của lịch làm việc trong đó (xem list_projects). Lịch giao cho một cụm đã có project chung thì task theo project của cụm."),
				"assignee":       pStr(`Ai làm, đúng như trường assignee của list_assignees: "Cụm <tên cụm>" hoặc "<tên provider> · <model>".`),
				"prompt":         pStr("Nội dung giao việc của mỗi task mà lịch tạo ra."),
				"skills":         pList("Tên các skill trong thư viện mà task của lịch được dùng."),
				"skillsRequired": pBool("true: agent bắt buộc dùng các skill đã chọn, thay vì tự quyết định."),
				"enabled":        pBool("false: tạo lịch nhưng chưa bật. Mặc định true."),
			},
			required: []string{"name", "cron", "project", "assignee", "prompt"},
			verb:     "tạo lịch",
			run:      (*server).mcpCreateSchedule,
		},

		// ---------- Project ----------
		{
			name: "create_project", group: store.MCPGroupProject, title: "Thêm project",
			desc: "Thêm một project trỏ tới một thư mục đã có trên máy chạy workbench. Agent nhận task của project sẽ đọc và sửa file trong thư mục đó. Thư mục không cần dùng git; thư mục có git thì người dùng xem được thay đổi của agent ngay trong workbench.",
			props: map[string]any{
				"repoPath": pStr("Đường dẫn đầy đủ tới thư mục trên máy, ví dụ D:\\GITHUB\\ten-du-an. Thư mục nằm trong một git repo thì project trỏ tới gốc của repo đó."),
				"name":     pStr("Tên project. Bỏ trống thì lấy tên thư mục."),
			},
			required: []string{"repoPath"},
			verb:     "thêm project",
			run: func(s *server, ctx context.Context, a mcpArgs) (any, int64, error) {
				p, err := s.addProject(ctx, a.text("name"), a.text("repoPath"), true)
				if err != nil {
					return nil, 0, err
				}
				s.mcpNote(ctx, "create_project", nil, fmt.Sprintf("thêm project %q (%s).", p.Name, p.RepoPath))
				return map[string]any{"name": p.Name, "repoPath": p.RepoPath}, 0, nil
			},
		},

		// ---------- Provider ----------
		{
			name: "create_provider", group: store.MCPGroupProvider, title: "Thêm provider",
			desc: "Thêm một provider chuẩn OpenAI (một địa chỉ phục vụ model theo giao thức chat completions). Tool này không nhận API key: provider được tạo chưa có key, người dùng tự điền key ở trang Cài đặt, mục Provider. Đừng hỏi người dùng API key trong cuộc trò chuyện.",
			props: map[string]any{
				"name":         pStr("Tên provider, không trùng provider khác."),
				"baseUrl":      pStr("Địa chỉ gốc của API, dạng http(s)://máy-chủ/v1."),
				"models":       pList("Tên các model mà provider phục vụ, ít nhất một."),
				"priceIn":      map[string]any{"type": "number", "description": "Giá mỗi 1 triệu token vào (USD), để tính chi phí. Mặc định 0."},
				"priceOut":     map[string]any{"type": "number", "description": "Giá mỗi 1 triệu token ra (USD). Mặc định 0."},
				"contextLimit": pInt("Giới hạn ngữ cảnh của model, tính bằng token, từ 8000 trở lên. Bỏ trống thì dùng mặc định 100000."),
			},
			required: []string{"name", "baseUrl", "models"},
			verb:     "thêm provider",
			run:      (*server).mcpCreateProvider,
		},

		// ---------- MCP server cho agent ----------
		{
			name: "list_mcp_servers", group: store.MCPGroupMCP, title: "MCP server của agent",
			desc: "Các MCP server đã khai báo để cấp thêm tool cho agent Claude Code khi chạy task: tên, loại, lệnh hoặc URL, và tên (không kèm giá trị) của các biến môi trường hoặc header.",
			run: func(s *server, ctx context.Context, _ mcpArgs) (any, int64, error) {
				servers, err := s.store.ListMCPServers(ctx)
				if err != nil {
					return nil, 0, err
				}
				out := make([]map[string]any, 0, len(servers))
				for _, m := range servers {
					out = append(out, mcpServerView(m))
				}
				return map[string]any{"servers": out}, 0, nil
			},
		},
		{
			name: "create_mcp_server", group: store.MCPGroupMCP, title: "Khai báo MCP server",
			desc: "Khai báo một MCP server để cấp thêm tool cho agent Claude Code. Khai báo xong, người dùng chọn server cho từng task trong hộp thoại task; task nào chọn thì agent của task đó mới dùng được. Tool này không nhận biến môi trường hay header (thường là token): người dùng tự điền ở trang Cài đặt, mục MCP server. Đừng đưa token hay mật khẩu vào args hoặc url.",
			props: map[string]any{
				"name":    pStr("Tên server: chữ không dấu, số, gạch ngang, gạch dưới, tối đa 40 ký tự. Tool của server sẽ có tên mcp__<tên>__<tool>."),
				"kind":    pStr("stdio (chạy một lệnh trên máy này), http hoặc sse (server từ xa). Bỏ trống: có url thì là http, không thì stdio."),
				"command": pStr("Với stdio: lệnh chạy server, ví dụ npx."),
				"args":    pList("Với stdio: các tham số của lệnh, mỗi tham số một phần tử."),
				"url":     pStr("Với http và sse: địa chỉ server, dạng http(s)://máy-chủ/đường-dẫn."),
			},
			required: []string{"name"},
			verb:     "khai báo MCP server",
			run:      (*server).mcpCreateMCPServer,
		},

		// ---------- Quyền của agent ----------
		{
			name: "update_permissions", group: store.MCPGroupPermission, title: "Đổi quyền của agent",
			desc: "Mở hoặc đóng quyền của agent chạy task. Chỉ gửi những trường cần đổi; xem quyền hiện tại bằng get_permissions. Thay đổi áp dụng cho mọi task chạy sau đó.",
			props: map[string]any{
				"claudeAllTools":    pBool("true: Claude Code được cấp sẵn mọi tool (lệnh shell, tra cứu web, agent con…). false: chỉ có tool đọc, sửa file và các tool cấp thêm."),
				"claudeChrome":      pBool("true: Claude Code được điều khiển Chrome của người dùng qua extension Claude in Chrome, bằng chính các phiên đăng nhập của họ."),
				"allowCommands":     pBool("true: agent của provider chuẩn OpenAI có thêm tool chạy lệnh shell tùy ý trên máy. false: chỉ đọc, ghi, sửa và tìm file trong thư mục project."),
				"claudeExtraTools":  pList(`Tool cấp thêm cho Claude Code, đúng cú pháp quyền của Claude Code, ví dụ "Bash(git log *)". Danh sách gửi lên thay toàn bộ danh sách cũ; mảng rỗng là bỏ hết.`),
				"claudeDeniedTools": pList(`Tool cấm với Claude Code, luôn bị từ chối kể cả khi được dùng mọi tool, ví dụ "WebSearch". Danh sách gửi lên thay toàn bộ danh sách cũ; mảng rỗng là bỏ hết.`),
			},
			verb: "đổi quyền của agent",
			run:  (*server).mcpUpdatePermissions,
		},
	}
}

// mcpTaskAction chạy một thao tác duyệt trên task rồi trả về task sau thao tác.
func (s *server) mcpTaskAction(ctx context.Context, a mcpArgs, action func(context.Context, int64) error) (any, int64, error) {
	id, err := a.taskID()
	if err != nil {
		return nil, 0, err
	}
	if err := action(ctx, id); err != nil {
		return nil, 0, err
	}
	out, err := s.mcpTaskDetail(ctx, id)
	return out, id, err
}

// ---------- Cụm agent ----------

func crewName(c store.Crew) string { return c.Name }

// mcpCrewNamed tìm cụm theo tên; nhận cả dạng "Cụm <tên>" của trường assignee. Trả về kèm mọi cụm đang có.
func (s *server) mcpCrewNamed(ctx context.Context, name string) (store.Crew, []store.Crew, error) {
	all, err := s.store.ListCrews(ctx)
	if err != nil {
		return store.Crew{}, nil, err
	}
	if name == "" {
		return store.Crew{}, all, badRequest("Thiếu tên cụm.")
	}
	c, n := named(all, name, crewName)
	if n == 0 {
		for _, prefix := range []string{"cụm ", "cum "} {
			if strings.HasPrefix(fold(name), prefix) {
				c, n = named(all, name[strings.Index(name, " ")+1:], crewName)
			}
		}
	}
	switch n {
	case 0:
		return c, all, badRequest(fmt.Sprintf("Không có cụm agent tên %q. Gọi list_assignees để xem các cụm đang có.", name))
	case 1:
		return c, all, nil
	}
	return c, all, badRequest(fmt.Sprintf("Có %d cụm cùng tên %q.", n, name))
}

func (s *server) mcpCrewView(ctx context.Context, c store.Crew, all []store.Crew) map[string]any {
	// efforts: các mức agent được chọn cho cụm này. Provider chuẩn OpenAI, hoặc provider chưa khai mức nào, thì rỗng.
	efforts := []string{}
	if p, err := s.store.GetProvider(ctx, c.ProviderID); err == nil && p.Kind == store.KindClaudeCLI && p.Efforts != nil {
		efforts = p.Efforts
	}
	calls := []string{}
	for _, id := range c.Calls {
		for _, other := range all {
			if other.ID == id {
				calls = append(calls, other.Name)
			}
		}
	}
	return map[string]any{
		"name": c.Name, "assignee": "Cụm " + c.Name, "description": c.Description, "provider": c.ProviderName, "model": c.Model,
		"effort": c.Effort, "efforts": efforts, "project": c.ProjectName, "agents": c.Agents, "steps": c.Steps, "calls": calls,
	}
}

// mcpEffort kiểm tra một mức effort do agent gửi lên. Trên giao diện người dùng chọn từ đúng danh sách mức của provider;
// agent thì gõ tự do, nên ở đây phải đối chiếu với danh sách đó. whose nói mức này của ai, để ghi vào lời báo lỗi.
func mcpEffort(p store.Provider, effort, whose string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch {
	case effort == "":
		return "", nil
	case p.Kind != store.KindClaudeCLI || len(p.Efforts) == 0:
		return "", badRequest(fmt.Sprintf("Provider %q không có mức effort nào để chọn: chỉ provider Claude Code có, và các mức do người dùng khai ở trang Cài đặt. Hãy bỏ trường effort %s.", p.Name, whose))
	case !slices.Contains(p.Efforts, effort):
		return "", badRequest(fmt.Sprintf("Không có mức effort %q (%s). Chọn một trong các mức: %s.", effort, whose, strings.Join(p.Efforts, ", ")))
	}
	return effort, nil
}

// mcpCrewFields chép các trường agent gửi lên vào q; trường không gửi thì q giữ nguyên.
func (s *server) mcpCrewFields(ctx context.Context, a mcpArgs, q *crewReq, all []store.Crew) error {
	if a.has("description") {
		q.Description = a.text("description")
	}
	if a.has("provider") {
		providers, err := s.store.ListProviders(ctx)
		if err != nil {
			return err
		}
		name := a.text("provider")
		p, n := named(providers, name, func(p store.Provider) string { return p.Name })
		switch {
		case n == 0:
			return badRequest(fmt.Sprintf("Không có provider tên %q. Gọi list_assignees để xem các provider đang có.", name))
		case n > 1:
			return badRequest(fmt.Sprintf("Có %d provider cùng tên %q.", n, name))
		}
		if p.ID != q.ProviderID {
			q.ProviderID, q.Model, q.Effort = p.ID, "", "" // model và mức effort cũ thuộc provider cũ
		}
	}
	if a.has("model") {
		q.Model = a.text("model")
	}
	if a.has("project") {
		q.ProjectID = 0
		if name := a.text("project"); name != "" {
			projects, err := s.store.ListProjects(ctx)
			if err != nil {
				return err
			}
			p, n := named(projects, name, func(p store.Project) string { return p.Name })
			switch {
			case n == 0:
				return badRequest(fmt.Sprintf("Không có project tên %q. Gọi list_projects để xem các project đang có.", name))
			case n > 1:
				return badRequest(fmt.Sprintf("Có %d project cùng tên %q.", n, name))
			}
			q.ProjectID = p.ID
		}
	}
	if a.has("effort") {
		q.Effort = a.text("effort")
	}
	// sentEffort: vị trí các agent mà bên gọi có gửi mức effort, để kiểm tra riêng những mức đó ở cuối hàm.
	var sentEffort []int
	if a.has("agents") {
		// Effort là con trỏ để phân biệt "không gửi" (giữ mức đang có) với "gửi chuỗi rỗng" (theo mức của cụm).
		var sent []struct {
			store.CrewAgent
			Effort *string `json:"effort"`
		}
		if err := a.decode("agents", &sent); err != nil {
			return badRequest("agents phải là một mảng các đối tượng {key, role, goal, backstory, model, effort, tools}, trong đó tools là mảng chuỗi.")
		}
		agents := make([]store.CrewAgent, 0, len(sent))
		for i, in := range sent {
			ag := in.CrewAgent
			if in.Effort != nil {
				ag.Effort = *in.Effort
				sentEffort = append(sentEffort, i)
			} else {
				// Không nói mức thì giữ mức đang có của agent cùng mã: mức đó có thể do người dùng chọn trên giao diện.
				for _, old := range q.Agents {
					if old.Key == strings.TrimSpace(ag.Key) {
						ag.Effort = old.Effort
					}
				}
			}
			agents = append(agents, ag)
		}
		q.Agents = agents
	}
	if a.has("effort") || len(sentEffort) > 0 {
		// Provider không có thật thì để cleanCrew báo, ở đây chỉ soát mức effort.
		if p, err := s.store.GetProvider(ctx, q.ProviderID); err == nil {
			if a.has("effort") {
				if q.Effort, err = mcpEffort(p, q.Effort, "của cụm"); err != nil {
					return err
				}
			}
			for _, i := range sentEffort {
				ag := &q.Agents[i]
				if ag.Effort, err = mcpEffort(p, ag.Effort, fmt.Sprintf("của agent %q", strings.TrimSpace(ag.Key))); err != nil {
					return err
				}
			}
		}
	}
	if a.has("steps") {
		var steps []store.CrewStep
		if err := a.decode("steps", &steps); err != nil {
			return badRequest("steps phải là một mảng các đối tượng {agent, description, expectedOutput, fresh, rounds}.")
		}
		q.Steps = steps
	}
	if a.has("calls") {
		q.Calls = []int64{}
		for _, name := range a.list("calls", ",;\n") {
			callee, n := named(all, name, crewName)
			if n != 1 {
				return badRequest(fmt.Sprintf("Không tìm được đúng một cụm tên %q để giao việc sang.", name))
			}
			q.Calls = append(q.Calls, callee.ID)
		}
	}
	return nil
}

// mcpSaveCrew kiểm tra và lưu cụm (id là 0 khi tạo mới) rồi trả về bản vừa lưu cho agent.
func (s *server) mcpSaveCrew(ctx context.Context, tool string, id int64, q crewReq) (any, int64, error) {
	c, err := s.cleanCrew(ctx, id, q)
	if err != nil {
		return nil, 0, err
	}
	var old store.Crew
	if id != 0 {
		if old, err = s.store.GetCrew(ctx, id); err != nil {
			return nil, 0, err
		}
	}
	if c, err = s.store.SaveCrew(ctx, c); err != nil {
		return nil, 0, err
	}
	if id == 0 {
		s.mcpNote(ctx, tool, nil, fmt.Sprintf("tạo cụm agent %q (%d agent, %d bước).", c.Name, len(c.Agents), len(c.Steps)))
	} else {
		s.mcpNote(ctx, tool, nil, fmt.Sprintf("sửa cụm agent %q.", c.Name))
		if err := s.followCrewProject(ctx, old, c); err != nil {
			return nil, 0, err
		}
	}
	saved, all, err := s.mcpCrewNamed(ctx, c.Name)
	if err != nil {
		return nil, 0, err
	}
	return s.mcpCrewView(ctx, saved, all), 0, nil
}

// mcpDeleteCrew xóa một cụm theo tên. Cụm còn được task, lịch hoặc mẫu task dùng thì từ chối và nói rõ thứ nào đang giữ,
// để agent báo lại cho người dùng thay vì để lại lịch hay mẫu trỏ vào cụm đã mất.
func (s *server) mcpDeleteCrew(ctx context.Context, a mcpArgs) (any, int64, error) {
	c, all, err := s.mcpCrewNamed(ctx, a.text("name"))
	if err != nil {
		return nil, 0, err
	}
	tasks, err := s.store.ListTasks(ctx)
	if err != nil {
		return nil, 0, err
	}
	schedules, err := s.store.ListSchedules(ctx)
	if err != nil {
		return nil, 0, err
	}
	templates, err := s.store.ListTaskTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}
	var held []string
	var ids []string
	for _, t := range tasks {
		if t.CrewID != nil && *t.CrewID == c.ID {
			ids = append(ids, fmt.Sprintf("#%d", t.ID))
		}
	}
	if n := len(ids); n > 0 {
		const shown = 10
		list := strings.Join(ids[:min(n, shown)], ", ")
		if n > shown {
			list += fmt.Sprintf(" và %d task khác", n-shown)
		}
		held = append(held, fmt.Sprintf("%d task (%s)", n, list))
	}
	var names []string
	for _, sc := range schedules {
		if sc.CrewID == c.ID {
			names = append(names, fmt.Sprintf("%q", sc.Name))
		}
	}
	if len(names) > 0 {
		held = append(held, "lịch định kỳ "+strings.Join(names, ", "))
	}
	names = nil
	for _, t := range templates {
		if t.CrewID == c.ID {
			names = append(names, fmt.Sprintf("%q", t.Name))
		}
	}
	if len(names) > 0 {
		held = append(held, "mẫu task "+strings.Join(names, ", "))
	}
	if len(held) > 0 {
		return nil, 0, badRequest(fmt.Sprintf("Cụm %q chưa xóa được vì còn được dùng: %s. Task thì phải xóa (delete_task, chỉ với task chưa chạy) hoặc giao cho người nhận khác (update_task); mẫu task thì đổi người nhận bằng update_template; lịch thì người dùng sửa hoặc xóa ở trang Lịch. Task đã chạy không đổi được người nhận thì cụm phải giữ lại.", c.Name, strings.Join(held, "; ")))
	}
	callers := []string{}
	for _, other := range all {
		if slices.Contains(other.Calls, c.ID) {
			callers = append(callers, other.Name)
		}
	}
	if err := s.store.DeleteCrew(ctx, c.ID); err != nil {
		if errors.Is(err, store.ErrInUse) {
			return nil, 0, badRequest(fmt.Sprintf("Cụm %q chưa xóa được vì còn task hoặc lịch định kỳ giao cho nó.", c.Name))
		}
		return nil, 0, err
	}
	s.mcpNote(ctx, "delete_crew", nil, fmt.Sprintf("xóa cụm agent %q.", c.Name))
	return map[string]any{"deleted": c.Name, "noLongerCalledBy": callers}, 0, nil
}

func (s *server) mcpCreateCrew(ctx context.Context, a mcpArgs) (any, int64, error) {
	all, err := s.store.ListCrews(ctx)
	if err != nil {
		return nil, 0, err
	}
	q := crewReq{Name: a.text("name")}
	if !a.has("provider") {
		return nil, 0, badRequest("Thiếu provider của cụm. Gọi list_assignees để xem các provider đang có.")
	}
	if err := s.mcpCrewFields(ctx, a, &q, all); err != nil {
		return nil, 0, err
	}
	return s.mcpSaveCrew(ctx, "create_crew", 0, q)
}

func (s *server) mcpUpdateCrew(ctx context.Context, a mcpArgs) (any, int64, error) {
	c, all, err := s.mcpCrewNamed(ctx, a.text("name"))
	if err != nil {
		return nil, 0, err
	}
	q := crewReq{
		Name: c.Name, Description: c.Description, ProviderID: c.ProviderID, Model: c.Model, Effort: c.Effort, ProjectID: c.ProjectID,
		Agents: c.Agents, Steps: c.Steps, Calls: c.Calls,
	}
	if name := a.text("newName"); name != "" {
		q.Name = name
	}
	if err := s.mcpCrewFields(ctx, a, &q, all); err != nil {
		return nil, 0, err
	}
	return s.mcpSaveCrew(ctx, "update_crew", c.ID, q)
}

// ---------- Skill ----------

func (s *server) mcpSkillNamed(name string) (skills.Skill, error) {
	if name == "" {
		return skills.Skill{}, badRequest("Thiếu tên skill.")
	}
	skill, err := s.engine.Skills().Get(strings.ToLower(name))
	if err != nil {
		if errors.Is(err, skills.ErrNotFound) || errors.Is(err, skills.ErrName) {
			return skills.Skill{}, badRequest(fmt.Sprintf("Không có skill %q trong thư viện. Gọi list_skills để xem các skill đang có.", name))
		}
		return skills.Skill{}, err
	}
	if skill.Files == nil {
		skill.Files = []string{}
	}
	return skill, nil
}

func (s *server) mcpSaveSkill(ctx context.Context, tool string, req skillReq, create bool) (any, int64, error) {
	if err := req.clean(); err != nil {
		return nil, 0, err
	}
	skill, err := s.engine.Skills().Save(req.Name, req.Description, req.Body, create)
	if err != nil {
		return nil, 0, skillErr(err)
	}
	if create {
		s.mcpNote(ctx, tool, nil, fmt.Sprintf("thêm skill %q.", skill.Name))
	} else {
		s.mcpNote(ctx, tool, nil, fmt.Sprintf("sửa skill %q.", skill.Name))
	}
	return map[string]any{"name": skill.Name, "description": skill.Description, "saved": true}, 0, nil
}

// ---------- Lịch định kỳ ----------

func mcpScheduleView(sc store.Schedule) map[string]any {
	assignee := sc.ProviderName
	if sc.Model != "" {
		assignee += " · " + sc.Model
	}
	if sc.CrewID != 0 {
		assignee = "Cụm " + sc.CrewName
	}
	return map[string]any{
		"name": sc.Name, "cron": sc.Cron, "enabled": sc.Enabled, "assignee": assignee, "project": sc.ProjectName,
		"skills": sc.Skills, "prompt": clip(sc.Prompt, 500), "nextRunAt": mcpTime(sc.NextRunAt), "lastRunAt": mcpTime(sc.LastRunAt),
	}
}

func (s *server) mcpCreateSchedule(ctx context.Context, a mcpArgs) (any, int64, error) {
	im, err := s.newImporter(ctx)
	if err != nil {
		return nil, 0, err
	}
	var f store.TaskFields
	if _, problem := im.assignee(a.text("assignee"), &f); problem != "" {
		return nil, 0, badRequest(problem)
	}
	if !store.Automated(f.Assignee) {
		return nil, 0, badRequest(`Lịch phải giao cho một agent hoặc một cụm agent: ghi assignee như trong list_assignees, dạng "Cụm <tên cụm>" hoặc "<tên provider> · <model>".`)
	}
	projectName := a.text("project")
	project, n := named(im.projects, projectName, func(p store.Project) string { return p.Name })
	switch {
	case projectName == "":
		return nil, 0, badRequest("Thiếu project của lịch. Gọi list_projects để xem các project đang có.")
	case n == 0:
		return nil, 0, badRequest(fmt.Sprintf("Không có project tên %q. Gọi list_projects để xem các project đang có.", projectName))
	case n > 1:
		return nil, 0, badRequest(fmt.Sprintf("Có %d project cùng tên %q.", n, projectName))
	}
	skills := []string{}
	for _, name := range a.list("skills", ",;\n") {
		known, ok := im.skills[strings.ToLower(name)]
		if !ok {
			return nil, 0, badRequest(fmt.Sprintf("Không có skill %q trong thư viện.", name))
		}
		skills = append(skills, known)
	}
	sc, err := s.cleanSchedule(ctx, scheduleReq{
		Name: a.text("name"), Cron: a.text("cron"), ProjectID: project.ID, ProviderID: f.ProviderID, CrewID: f.CrewID, Model: f.Model,
		Prompt: a.text("prompt"), Skills: skills, SkillsMust: a.flag("skillsRequired"), Enabled: !a.has("enabled") || a.flag("enabled"),
	})
	if err != nil {
		return nil, 0, err
	}
	if sc, err = s.store.CreateSchedule(ctx, sc); err != nil {
		return nil, 0, err
	}
	s.mcpNote(ctx, "create_schedule", nil, fmt.Sprintf("tạo lịch %q (%s).", sc.Name, sc.Cron))
	return mcpScheduleView(sc), 0, nil
}

// ---------- Provider ----------

func (s *server) mcpCreateProvider(ctx context.Context, a mcpArgs) (any, int64, error) {
	req := providerReq{Name: a.text("name"), BaseURL: a.text("baseUrl"), Models: a.list("models", ",;\n")}
	var err error
	if req.PriceIn, _, err = a.float("priceIn"); err != nil {
		return nil, 0, err
	}
	if req.PriceOut, _, err = a.float("priceOut"); err != nil {
		return nil, 0, err
	}
	if req.ContextLimit, _, err = a.number("contextLimit"); err != nil {
		return nil, 0, err
	}
	if err := req.clean(store.KindOpenAI); err != nil {
		return nil, 0, err
	}
	providers, err := s.store.ListProviders(ctx)
	if err != nil {
		return nil, 0, err
	}
	if _, n := named(providers, req.Name, func(p store.Provider) string { return p.Name }); n > 0 {
		return nil, 0, badRequest(fmt.Sprintf("Đã có provider tên %q. Hãy chọn tên khác.", req.Name))
	}
	p, err := s.store.CreateProvider(ctx, store.Provider{
		Name: req.Name, Kind: store.KindOpenAI, BaseURL: req.BaseURL, Models: req.Models,
		PriceIn: req.PriceIn, PriceOut: req.PriceOut, ContextLimit: req.ContextLimit,
	})
	if err != nil {
		return nil, 0, err
	}
	s.mcpNote(ctx, "create_provider", nil, fmt.Sprintf("thêm provider %q (%s), chưa có API key.", p.Name, p.BaseURL))
	return map[string]any{
		"name": p.Name, "kind": p.Kind, "baseUrl": p.BaseURL, "models": p.Models, "hasKey": false,
		"next": "Provider chưa có API key. Nếu dịch vụ cần key, người dùng tự điền ở trang Cài đặt, mục Provider; đừng hỏi key trong cuộc trò chuyện.",
	}, 0, nil
}

// ---------- MCP server cho agent ----------

func mcpServerView(m store.MCPServer) map[string]any {
	out := map[string]any{"name": m.Name, "kind": m.Kind, "variables": m.VarKeys}
	if m.Kind == store.MCPStdio {
		out["command"], out["args"] = m.Command, m.Args
	} else {
		out["url"] = m.URL
	}
	return out
}

func (s *server) mcpCreateMCPServer(ctx context.Context, a mcpArgs) (any, int64, error) {
	req := mcpReq{
		Name: a.text("name"), Kind: strings.ToLower(a.text("kind")), Command: a.text("command"),
		Args: a.list("args", "\n"), URL: a.text("url"),
	}
	if req.Kind == "" {
		if req.Kind = store.MCPStdio; req.URL != "" {
			req.Kind = store.MCPHTTP
		}
	}
	m, err := req.clean(nil)
	if err != nil {
		return nil, 0, err
	}
	if m, err = s.store.CreateMCPServer(ctx, m); err != nil {
		return nil, 0, err
	}
	s.mcpNote(ctx, "create_mcp_server", nil, fmt.Sprintf("khai báo MCP server %q (%s).", m.Name, m.Kind))
	out := mcpServerView(m)
	out["next"] = "Server đã được khai báo. Nếu nó cần biến môi trường hoặc header (ví dụ token), người dùng tự điền ở trang Cài đặt, mục MCP server. Người dùng chọn server này cho từng task trong hộp thoại task."
	return out, 0, nil
}

// ---------- Quyền của agent ----------

func mcpPermissions(set store.Settings) map[string]any {
	return map[string]any{
		"claudeAllTools":    set.ClaudeAllTools,
		"claudeChrome":      set.ClaudeChrome,
		"claudeExtraTools":  runner.SplitTools(set.ClaudeExtraTools),
		"claudeDeniedTools": runner.SplitTools(set.ClaudeDeniedTools),
		"allowCommands":     set.AllowCommands,
	}
}

func (s *server) mcpUpdatePermissions(ctx context.Context, a mcpArgs) (any, int64, error) {
	set, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, 0, err
	}
	old, changed := set, false
	for key, field := range map[string]*bool{"claudeAllTools": &set.ClaudeAllTools, "claudeChrome": &set.ClaudeChrome, "allowCommands": &set.AllowCommands} {
		if a.has(key) {
			switch strings.ToLower(a.text(key)) {
			case "true":
				*field = true
			case "false":
				*field = false
			default:
				return nil, 0, badRequest(key + " phải là true hoặc false.")
			}
			changed = true
		}
	}
	for key, field := range map[string]*string{"claudeExtraTools": &set.ClaudeExtraTools, "claudeDeniedTools": &set.ClaudeDeniedTools} {
		if a.has(key) {
			*field, changed = strings.Join(a.list(key, "\n"), ", "), true
		}
	}
	if !changed {
		return nil, 0, badRequest("Chưa gửi quyền nào để đổi. Xem quyền hiện tại bằng get_permissions.")
	}
	source, _ := ctx.Value(mcpSourceKey{}).(string)
	if set, err = s.saveSettings(ctx, old, set, source+" đổi quyền của agent"); err != nil {
		return nil, 0, err
	}
	return mcpPermissions(set), 0, nil
}
