// Package store lưu dữ liệu của workbench trong một file SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound trả về khi không có bản ghi khớp.
var ErrNotFound = errors.New("không tìm thấy")

// Trạng thái của task.
const (
	StatusTodo      = "todo"      // cần làm: chưa ai bắt đầu
	StatusDoing     = "doing"     // người đang tự làm (task không giao cho agent)
	StatusQueued    = "queued"    // chờ tới lượt chạy
	StatusRunning   = "running"   // agent đang chạy
	StatusReview    = "review"    // agent chạy xong (hoặc bạn dừng agent giữa chừng), chờ bạn duyệt diff; hoặc bạn làm xong, chờ duyệt
	StatusWaiting   = "waiting"   // agent dừng lại chờ bạn: duyệt plan hoặc trả lời câu hỏi (xem Task.WaitingFor)
	StatusDone      = "done"      // xong: đã nhận kết quả của agent (merge vào repo), hoặc người tự đánh dấu xong
	StatusFailed    = "failed"    // lần chạy gần nhất lỗi hoặc bị dừng vì chạm trần
	StatusCanceled  = "canceled"  // bạn rút task khỏi hàng chờ trước khi nó chạy
	StatusDiscarded = "discarded" // bạn bỏ kết quả
)

// Lý do task ở trạng thái waiting.
const (
	WaitPlan     = "plan"     // agent đã lập plan, chờ bạn duyệt rồi mới làm
	WaitQuestion = "question" // agent cần bạn trả lời hoặc quyết định
)

// Người nhận task.
const (
	AssigneeNone  = ""      // chưa gán: task chỉ nằm trong danh mục
	AssigneeMe    = "me"    // người dùng tự làm
	AssigneeAgent = "agent" // agent làm, theo provider và model của task
	AssigneeCrew  = "crew"  // một cụm agent làm, theo định nghĩa của cụm
)

// Automated cho biết người nhận là agent hoặc cụm agent: task do workbench chạy, không phải người tự làm.
func Automated(assignee string) bool {
	return assignee == AssigneeAgent || assignee == AssigneeCrew
}

// Độ ưu tiên của task. Hàng chờ chạy task ưu tiên cao trước.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

var priorityRank = map[string]int{PriorityLow: 0, PriorityNormal: 1, PriorityHigh: 2}

// ValidPriority cho biết p có phải một độ ưu tiên hợp lệ.
func ValidPriority(p string) bool {
	_, ok := priorityRank[p]
	return ok
}

func rankOf(priority string) int {
	if rank, ok := priorityRank[priority]; ok {
		return rank
	}
	return priorityRank[PriorityNormal]
}

func priorityName(rank int) string {
	for name, r := range priorityRank {
		if r == rank {
			return name
		}
	}
	return PriorityNormal
}

// Trạng thái của một lần chạy.
const (
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
	RunCanceled  = "canceled"
)

// Loại provider.
const (
	KindClaudeCLI = "claude_cli"
	KindOpenAI    = "openai"
)

// KindCrew là cách chạy của task giao cho một cụm agent. Đây không phải loại provider: cụm dùng một provider chuẩn OpenAI.
const KindCrew = "crew"

type Store struct {
	db *sql.DB
}

// migrations chạy theo thứ tự; PRAGMA user_version ghi số migration đã áp dụng.
// Chỉ thêm vào cuối, không sửa migration đã phát hành.
var migrations = []string{
	`CREATE TABLE tasks (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		title      TEXT    NOT NULL,
		prompt     TEXT    NOT NULL DEFAULT '',
		status     TEXT    NOT NULL DEFAULT 'todo',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE TABLE projects (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL,
		repo_path  TEXT    NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE providers (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL,
		kind       TEXT    NOT NULL,
		base_url   TEXT    NOT NULL DEFAULT '',
		api_key    TEXT    NOT NULL DEFAULT '',
		models     TEXT    NOT NULL DEFAULT '',
		price_in   REAL    NOT NULL DEFAULT 0,
		price_out  REAL    NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	INSERT INTO providers (name, kind, models, created_at)
		VALUES ('Claude Code (CLI)', 'claude_cli', 'sonnet,haiku,opus', CAST(strftime('%s','now') AS INTEGER) * 1000);
	ALTER TABLE tasks ADD COLUMN project_id   INTEGER REFERENCES projects(id);
	ALTER TABLE tasks ADD COLUMN provider_id  INTEGER REFERENCES providers(id);
	ALTER TABLE tasks ADD COLUMN model        TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN branch       TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN worktree     TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN base_sha     TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN session_id   TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN session_data TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN queued_at    INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN error        TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN schedule_id  INTEGER;
	CREATE TABLE task_deps (
		task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		depends_on INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		PRIMARY KEY (task_id, depends_on)
	);
	CREATE TABLE comments (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		author     TEXT    NOT NULL,
		body       TEXT    NOT NULL,
		run_id     INTEGER,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX comments_task ON comments(task_id, id);
	CREATE TABLE runs (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id         INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		provider_name   TEXT    NOT NULL DEFAULT '',
		model           TEXT    NOT NULL DEFAULT '',
		cause           TEXT    NOT NULL DEFAULT '',
		status          TEXT    NOT NULL,
		error           TEXT    NOT NULL DEFAULT '',
		input_tokens    INTEGER NOT NULL DEFAULT 0,
		cached_tokens   INTEGER NOT NULL DEFAULT 0,
		output_tokens   INTEGER NOT NULL DEFAULT 0,
		cost            REAL    NOT NULL DEFAULT 0,
		turns           INTEGER NOT NULL DEFAULT 0,
		upto_comment_id INTEGER NOT NULL DEFAULT 0,
		started_at      INTEGER NOT NULL,
		finished_at     INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX runs_task ON runs(task_id, id);
	CREATE INDEX runs_started ON runs(started_at);
	CREATE TABLE run_events (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id     INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
		kind       TEXT    NOT NULL,
		content    TEXT    NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX run_events_run ON run_events(run_id, id);
	CREATE TABLE schedules (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL,
		cron        TEXT    NOT NULL,
		project_id  INTEGER NOT NULL REFERENCES projects(id),
		provider_id INTEGER NOT NULL REFERENCES providers(id),
		model       TEXT    NOT NULL DEFAULT '',
		prompt      TEXT    NOT NULL DEFAULT '',
		enabled     INTEGER NOT NULL DEFAULT 1,
		next_run_at INTEGER NOT NULL DEFAULT 0,
		last_run_at INTEGER NOT NULL DEFAULT 0,
		created_at  INTEGER NOT NULL
	);
	CREATE TABLE activity (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		kind       TEXT    NOT NULL,
		task_id    INTEGER,
		message    TEXT    NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	// Danh mục task: người nhận, độ ưu tiên, hạn chót. Task cũ đều do agent làm.
	`ALTER TABLE tasks ADD COLUMN assignee TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN priority INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE tasks ADD COLUMN due_date TEXT    NOT NULL DEFAULT '';
	UPDATE tasks SET assignee = 'agent' WHERE provider_id IS NOT NULL`,
	// Cụm agent: nhiều agent chạy nối tiếp trên một provider chuẩn OpenAI. Task có thể giao cho một cụm.
	`CREATE TABLE crews (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL COLLATE NOCASE UNIQUE,
		description TEXT    NOT NULL DEFAULT '',
		provider_id INTEGER NOT NULL REFERENCES providers(id),
		model       TEXT    NOT NULL DEFAULT '',
		definition  TEXT    NOT NULL DEFAULT '{}',
		created_at  INTEGER NOT NULL,
		updated_at  INTEGER NOT NULL
	);
	CREATE TABLE crew_calls (
		crew_id   INTEGER NOT NULL REFERENCES crews(id) ON DELETE CASCADE,
		callee_id INTEGER NOT NULL REFERENCES crews(id) ON DELETE CASCADE,
		PRIMARY KEY (crew_id, callee_id)
	);
	ALTER TABLE tasks ADD COLUMN crew_id INTEGER REFERENCES crews(id)`,
	// Giờ bắt đầu, duyệt plan, tự nhận kết quả, MCP server và skill cho từng task.
	`ALTER TABLE tasks ADD COLUMN start_at        INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN start_fired     INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN auto_accept     INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN plan_first      INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN plan_approved   INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN waiting_for     TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN mcp_ids         TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN skills          TEXT    NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN skills_required INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE mcp_servers (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL COLLATE NOCASE UNIQUE,
		kind       TEXT    NOT NULL,
		command    TEXT    NOT NULL DEFAULT '',
		args       TEXT    NOT NULL DEFAULT '[]',
		url        TEXT    NOT NULL DEFAULT '',
		vars       TEXT    NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL
	)`,
	// Lịch giao được cho cụm agent và mang theo skill. Lịch giao cho cụm không có provider nên provider_id phải bỏ NOT NULL,
	// tức là dựng lại bảng. Bộ đếm id được giữ nguyên để id của lịch đã xóa không bị cấp lại: task cũ còn ghi schedule_id.
	`CREATE TABLE schedules_new (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		name            TEXT    NOT NULL,
		cron            TEXT    NOT NULL,
		project_id      INTEGER NOT NULL REFERENCES projects(id),
		provider_id     INTEGER REFERENCES providers(id),
		crew_id         INTEGER REFERENCES crews(id),
		model           TEXT    NOT NULL DEFAULT '',
		prompt          TEXT    NOT NULL DEFAULT '',
		skills          TEXT    NOT NULL DEFAULT '',
		skills_required INTEGER NOT NULL DEFAULT 0,
		enabled         INTEGER NOT NULL DEFAULT 1,
		next_run_at     INTEGER NOT NULL DEFAULT 0,
		last_run_at     INTEGER NOT NULL DEFAULT 0,
		created_at      INTEGER NOT NULL
	);
	INSERT INTO schedules_new (id, name, cron, project_id, provider_id, model, prompt, enabled, next_run_at, last_run_at, created_at)
		SELECT id, name, cron, project_id, provider_id, model, prompt, enabled, next_run_at, last_run_at, created_at FROM schedules;
	DELETE FROM sqlite_sequence WHERE name = 'schedules_new';
	INSERT INTO sqlite_sequence (name, seq) SELECT 'schedules_new', seq FROM sqlite_sequence WHERE name = 'schedules';
	DROP TABLE schedules;
	ALTER TABLE schedules_new RENAME TO schedules`,
	// Phiên chat với một agent. Xóa provider hay project thì phiên vẫn còn để đọc lại (cột tên giữ bản chụp), chỉ không
	// nhắn tiếp được. chat_turns ghi mức dùng của từng lượt trả lời, tính vào trần ngày như một lần chạy của task.
	`CREATE TABLE chats (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		title         TEXT    NOT NULL DEFAULT '',
		provider_id   INTEGER REFERENCES providers(id) ON DELETE SET NULL,
		provider_name TEXT    NOT NULL DEFAULT '',
		model         TEXT    NOT NULL DEFAULT '',
		project_id    INTEGER REFERENCES projects(id) ON DELETE SET NULL,
		project_name  TEXT    NOT NULL DEFAULT '',
		session_id    TEXT    NOT NULL DEFAULT '',
		session_data  TEXT    NOT NULL DEFAULT '',
		status        TEXT    NOT NULL DEFAULT 'idle',
		error         TEXT    NOT NULL DEFAULT '',
		created_at    INTEGER NOT NULL,
		updated_at    INTEGER NOT NULL
	);
	CREATE TABLE chat_messages (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		chat_id    INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
		kind       TEXT    NOT NULL,
		content    TEXT    NOT NULL DEFAULT '',
		files      TEXT    NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE INDEX chat_messages_chat ON chat_messages(chat_id, id);
	CREATE TABLE chat_turns (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		chat_id       INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
		provider_name TEXT    NOT NULL DEFAULT '',
		model         TEXT    NOT NULL DEFAULT '',
		input_tokens  INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cost          REAL    NOT NULL DEFAULT 0,
		started_at    INTEGER NOT NULL,
		finished_at   INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX chat_turns_chat ON chat_turns(chat_id, id);
	CREATE INDEX chat_turns_started ON chat_turns(started_at)`,
	// Tóm gọn ngữ cảnh. providers.context_limit: giới hạn ngữ cảnh (token) của provider chuẩn OpenAI, 0 = mặc định.
	// chats.context_tokens / context_limit: mức đầy ngữ cảnh của phiên ở lần gọi model gần nhất, 0 = chưa biết.
	`ALTER TABLE providers ADD COLUMN context_limit INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE chats ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE chats ADD COLUMN context_limit  INTEGER NOT NULL DEFAULT 0`,
	// Báo cáo theo kỳ cần biết task xong (hoặc bị bỏ) lúc nào. tasks.status_at: lúc task vào trạng thái hiện tại; trigger
	// ghi lại mỗi lần status đổi, ở bất cứ chỗ nào trong mã. Task cũ lấy giờ của dòng nhật ký tương ứng, không có thì lấy
	// lần sửa cuối.
	`ALTER TABLE tasks ADD COLUMN status_at INTEGER NOT NULL DEFAULT 0;
	UPDATE tasks SET status_at = CASE
		WHEN status = 'done' THEN COALESCE((SELECT MAX(a.created_at) FROM activity a
			WHERE a.task_id = tasks.id AND a.kind IN ('task.accepted', 'task.moved')), updated_at)
		WHEN status = 'discarded' THEN COALESCE((SELECT MAX(a.created_at) FROM activity a
			WHERE a.task_id = tasks.id AND a.kind = 'task.discarded'), updated_at)
		ELSE updated_at END;
	CREATE TRIGGER tasks_status_at AFTER UPDATE OF status ON tasks WHEN NEW.status <> OLD.status
	BEGIN
		UPDATE tasks SET status_at = CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER) WHERE id = NEW.id;
	END`,
	// chats.mcp_ids: các MCP server bạn chọn cho phiên chat, viết như tasks.mcp_ids. Chỉ phiên chạy bằng Claude Code dùng.
	`ALTER TABLE chats ADD COLUMN mcp_ids TEXT NOT NULL DEFAULT ''`,
	// Thêm model fable vào cuối danh sách của provider Claude Code nếu chưa có; model mặc định (đứng đầu) giữ nguyên.
	// Chỉ chạy một lần: sau đó danh sách là của bạn, sửa ở Cài đặt, bỏ fable đi thì nó không tự quay lại.
	`UPDATE providers SET models = CASE WHEN TRIM(models) = '' THEN 'fable' ELSE models || ',fable' END
		WHERE kind = 'claude_cli' AND (',' || REPLACE(LOWER(models), ' ', '') || ',') NOT LIKE '%,fable,%'`,
	// chats.workbench_mcp: phiên chat có được dùng tool của chính workbench hay không. Phiên cũ giữ như trước: có.
	// chats.workbench_told: điều agent của phiên đang biết về việc đó, để báo cho nó khi bạn đổi giữa chừng.
	`ALTER TABLE chats ADD COLUMN workbench_mcp INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE chats ADD COLUMN workbench_told INTEGER NOT NULL DEFAULT 1`,
	// task_templates: task mẫu để tạo nhanh những task hay lặp lại. Các cột giống phần người dùng nhập của tasks, trừ
	// thời gian. Không khóa ngoại: project, provider hay cụm bị xóa thì mẫu vẫn còn, và báo là cần sửa.
	`CREATE TABLE task_templates (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		prompt TEXT NOT NULL DEFAULT '',
		assignee TEXT NOT NULL DEFAULT '',
		priority TEXT NOT NULL DEFAULT 'normal',
		project_id INTEGER NOT NULL DEFAULT 0,
		provider_id INTEGER NOT NULL DEFAULT 0,
		crew_id INTEGER NOT NULL DEFAULT 0,
		model TEXT NOT NULL DEFAULT '',
		auto_accept INTEGER NOT NULL DEFAULT 0,
		plan_first INTEGER NOT NULL DEFAULT 0,
		mcp_ids TEXT NOT NULL DEFAULT '',
		skills TEXT NOT NULL DEFAULT '',
		skills_required INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	// task_chains: chuỗi task tuần tự, là một dãy mẫu task nối đuôi nhau. steps là mảng JSON id của các mẫu theo đúng
	// thứ tự chạy (một mẫu có thể xuất hiện nhiều lần). Mẫu bị xóa thì chuỗi vẫn còn, và báo là cần sửa.
	`CREATE TABLE task_chains (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		steps TEXT NOT NULL DEFAULT '[]',
		auto_accept INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	// task_chains.choice: project, người nhận và ưu tiên chọn chung cho cả chuỗi (JSON của TaskChoice).
	// task_chains.step_choices: phần chọn riêng của từng bước, mảng JSON cùng thứ tự với steps.
	`ALTER TABLE task_chains ADD COLUMN choice TEXT NOT NULL DEFAULT '{}';
	ALTER TABLE task_chains ADD COLUMN step_choices TEXT NOT NULL DEFAULT '[]'`,
	// mcp_servers.tools: danh sách tool của server ở lần hỏi gần nhất (mảng JSON tên và mô tả), tools_at là lúc hỏi.
	// mcp_tools ở task, mẫu task và phiên chat: tool được chọn của từng MCP server (xem ToolPick); rỗng = mọi tool.
	`ALTER TABLE mcp_servers ADD COLUMN tools TEXT NOT NULL DEFAULT '[]';
	ALTER TABLE mcp_servers ADD COLUMN tools_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN mcp_tools TEXT NOT NULL DEFAULT '';
	ALTER TABLE task_templates ADD COLUMN mcp_tools TEXT NOT NULL DEFAULT '';
	ALTER TABLE chats ADD COLUMN mcp_tools TEXT NOT NULL DEFAULT ''`,
	// backlog_items: các ý tưởng, user story bạn ghi lại để sau này phân tích thành task; done_at khác 0 là đã đánh
	// dấu xong. Project bị xóa thì mục còn lại, chỉ không gắn project nào nữa.
	// backlog_tasks: task nào được tạo từ mục nào (nhiều - nhiều). Xóa mục hoặc xóa task thì mối liên hệ mất theo.
	`CREATE TABLE backlog_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		content TEXT NOT NULL,
		project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
		done_at INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE backlog_tasks (
		item_id INTEGER NOT NULL REFERENCES backlog_items(id) ON DELETE CASCADE,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		PRIMARY KEY (item_id, task_id)
	);
	CREATE INDEX backlog_tasks_task ON backlog_tasks(task_id)`,
	// Mở lại task đã xong rồi đổi ý thì hoàn tác được. tasks.reopened_from: giờ xong cũ của task vừa được mở lại, 0 là
	// không có gì để hoàn tác. Trigger xóa dấu này ngay khi task rời trạng thái chờ duyệt bằng bất cứ đường nào (agent
	// chạy tiếp, nhận kết quả, bỏ task), nên chỉ task vừa mở lại mà chưa có gì xảy ra mới còn dấu.
	`ALTER TABLE tasks ADD COLUMN reopened_from INTEGER NOT NULL DEFAULT 0;
	CREATE TRIGGER tasks_reopen_lapsed AFTER UPDATE OF status ON tasks
		WHEN NEW.status <> OLD.status AND OLD.reopened_from > 0 AND NEW.reopened_from = OLD.reopened_from
	BEGIN
		UPDATE tasks SET reopened_from = 0 WHERE id = NEW.id;
	END`,
	// Effort: mức suy nghĩ của agent chạy bằng Claude Code (low, medium, high, ...). providers.efforts là danh sách mức
	// được chọn, viết như providers.models: mức đứng đầu là mặc định, danh sách rỗng là không gửi mức nào và Claude Code
	// tự quyết như trước. Provider Claude Code có sẵn năm mức, high đứng đầu. Cột effort ở task, mẫu task, phiên chat và
	// cụm agent là mức đã chọn; rỗng = mức mặc định của provider.
	`ALTER TABLE providers ADD COLUMN efforts TEXT NOT NULL DEFAULT '';
	UPDATE providers SET efforts = 'high,low,medium,xhigh,max' WHERE kind = 'claude_cli';
	ALTER TABLE tasks ADD COLUMN effort TEXT NOT NULL DEFAULT '';
	ALTER TABLE task_templates ADD COLUMN effort TEXT NOT NULL DEFAULT '';
	ALTER TABLE chats ADD COLUMN effort TEXT NOT NULL DEFAULT '';
	ALTER TABLE crews ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
	// Nối tiếp phiên. tasks.continue_from: task mà task này chép phiên làm việc ở lần chạy đầu, để agent bắt đầu với
	// trí nhớ của task đó; NULL = phiên mới như trước. task_chains.share_session: task tạo từ chuỗi nối tiếp phiên của
	// bước đứng trước nó.
	`ALTER TABLE tasks ADD COLUMN continue_from INTEGER REFERENCES tasks(id) ON DELETE SET NULL;
	ALTER TABLE task_chains ADD COLUMN share_session INTEGER NOT NULL DEFAULT 0`,
	// tasks.continue_compact: task nối tiếp phiên thì tóm gọn bản sao phiên trước khi làm, để agent nhận bản tóm tắt
	// thay vì cả cuộc trò chuyện của task kia. Chỉ có nghĩa khi continue_from khác NULL.
	`ALTER TABLE tasks ADD COLUMN continue_compact INTEGER NOT NULL DEFAULT 0`,
	// task_chains.compact_session: chuỗi nối tiếp phiên thì task của mỗi bước tóm gọn bản sao phiên của bước trước rồi
	// mới làm. Chỉ có nghĩa khi share_session bật.
	`ALTER TABLE task_chains ADD COLUMN compact_session INTEGER NOT NULL DEFAULT 0`,
	// comments.files: tên các hình bạn đính kèm theo một lời trao đổi, dạng mảng JSON; rỗng = không có hình. File hình
	// nằm trong thư mục dữ liệu của task, không nằm trong database.
	`ALTER TABLE comments ADD COLUMN files TEXT NOT NULL DEFAULT ''`,
	// tasks.session_skills: các skill (kèm dấu ! khi bắt buộc dùng) mà phiên làm việc của task đã được báo. Bạn đổi skill
	// giữa chừng thì lần chạy nối tiếp phiên báo lại cho agent, vì lần đó agent không đọc lại đề bài. Task đang giữ phiên
	// thì coi như đã được báo các skill hiện có.
	`ALTER TABLE tasks ADD COLUMN session_skills TEXT NOT NULL DEFAULT '';
	UPDATE tasks SET session_skills = skills || CASE WHEN skills_required THEN '!' ELSE '' END WHERE session_id != '' OR session_data != ''`,
	// tasks.lost_session: phiên làm việc cũ của agent không còn (ví dụ Claude Code đã dọn) và người dùng chưa chọn cách
	// chạy tiếp. Rỗng = bình thường; 'ask' = đang chờ người dùng chọn; 'recap' = người dùng chọn tóm tắt cuộc trao đổi
	// đã lưu rồi mới chạy, lần chạy kế tiếp sẽ làm việc đó.
	`ALTER TABLE tasks ADD COLUMN lost_session TEXT NOT NULL DEFAULT ''`,
	// tasks.context_tokens / context_limit: mức đầy ngữ cảnh của phiên làm việc của task ở lần gọi model gần nhất (số
	// token agent đang mang theo và sức chứa), 0 = chưa biết. Trang task hiện con số này cạnh nút tóm gọn phiên.
	`ALTER TABLE tasks ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN context_limit  INTEGER NOT NULL DEFAULT 0`,
	// crews.project_id: project chung của cả cụm. Task giao cho cụm tự lấy project này, để mọi agent của cụm làm trong
	// cùng một thư mục và nối tiếp được phiên của nhau. NULL = cụm tạo từ bản cũ, task tự chọn project như trước.
	`ALTER TABLE crews ADD COLUMN project_id INTEGER REFERENCES projects(id)`,
	// rewrites: mức dùng của từng lần bấm "Viết lại" ở các ô nhập nội dung. Chỉ lưu con số, không lưu nội dung; tính
	// vào trần ngày và trang Mức dùng như một lượt chat.
	`CREATE TABLE rewrites (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		provider_name TEXT    NOT NULL DEFAULT '',
		model         TEXT    NOT NULL DEFAULT '',
		input_tokens  INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cost          REAL    NOT NULL DEFAULT 0,
		started_at    INTEGER NOT NULL
	);
	CREATE INDEX rewrites_started ON rewrites(started_at)`,
}

// Open mở (hoặc tạo) database tại path và áp dụng các migration còn thiếu.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("tạo thư mục dữ liệu: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func dsn(path string) string {
	p := filepath.ToSlash(path)
	p = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(p)
	// _txlock=immediate: transaction lấy khóa ghi ngay từ đầu nên nhiều agent ghi cùng lúc sẽ chờ nhau thay vì báo SQLITE_BUSY.
	return "file:" + p + "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("đọc phiên bản schema: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("database ở phiên bản schema %d, mới hơn bản workbench này (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func nowMs() int64 { return time.Now().UnixMilli() }

func fromMs(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func optTime(ms int64) *time.Time {
	if ms == 0 {
		return nil
	}
	t := fromMs(ms)
	return &t
}

// nullID đổi id 0 (không có) thành NULL để không vi phạm khóa ngoại.
func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func optID(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

type scanner interface{ Scan(...any) error }

// ---------- Task ----------

type Task struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Prompt       string     `json:"prompt"`
	Status       string     `json:"status"`
	WaitingFor   string     `json:"waitingFor"` // plan hoặc question khi status là waiting, ngoài ra rỗng
	Assignee     string     `json:"assignee"`
	Priority     string     `json:"priority"`
	DueDate      string     `json:"dueDate"` // YYYY-MM-DD hoặc YYYY-MM-DDTHH:MM (giờ máy), rỗng nếu không có hạn
	StartAt      *time.Time `json:"startAt"` // giờ bắt đầu: tới giờ thì task rời cột cần làm; nil = không hẹn
	AutoAccept   bool       `json:"autoAccept"`
	PlanFirst    bool       `json:"planFirst"`
	PlanApproved bool       `json:"planApproved"`
	MCPIDs       []int64    `json:"mcpIds"`
	MCPTools     ToolPick   `json:"mcpTools"` // tool được chọn của từng MCP server; server không có ở đây thì dùng mọi tool
	Skills       []string   `json:"skills"`
	SkillsMust   bool       `json:"skillsRequired"`
	ProjectID    *int64     `json:"projectId"`
	ProjectName  string     `json:"projectName"`
	ProviderID   *int64     `json:"providerId"`
	ProviderName string     `json:"providerName"`
	CrewID       *int64     `json:"crewId"`
	CrewName     string     `json:"crewName"`
	Model        string     `json:"model"`
	Effort       string     `json:"effort"` // mức effort của Claude Code; rỗng = mức mặc định của provider
	Branch       string     `json:"branch"`
	Worktree     string     `json:"worktree"`
	BaseSHA      string     `json:"baseSha"`
	Error        string     `json:"error"`
	ScheduleID   *int64     `json:"scheduleId"`
	DependsOn    []int64    `json:"dependsOn"`
	ContinueFrom *int64     `json:"continueFrom"` // task mà task này nối tiếp phiên làm việc; nil = phiên mới
	// ContinueCompact: tóm gọn bản sao phiên của task kia trước khi làm. Chỉ true khi ContinueFrom khác nil.
	ContinueCompact bool `json:"continueCompact"`
	// ClaudeSession: task đang giữ một phiên Claude Code, tức là có phiên để mở lại trong cửa sổ lệnh.
	ClaudeSession bool `json:"claudeSession"`
	// HasSession: agent của task đang giữ một phiên làm việc để nối tiếp (Claude Code hay provider chuẩn OpenAI), tức là
	// có thứ để tóm gọn.
	HasSession bool `json:"hasSession"`
	// ContextTokens, ContextLimit: mức đầy ngữ cảnh của phiên đó ở lần gọi model gần nhất; 0 = chưa biết.
	ContextTokens int64 `json:"contextTokens"`
	ContextLimit  int64 `json:"contextLimit"`
	// LostSession: phiên cũ của agent không còn. LostAsk = chờ bạn chọn cách chạy tiếp, LostRecap = bạn đã chọn tóm tắt
	// cuộc trao đổi rồi chạy; rỗng = bình thường.
	LostSession  string     `json:"lostSession"`
	Tokens       int64      `json:"tokens"` // token mới (vào + ra) của mọi lần chạy
	Cost         float64    `json:"cost"`
	QueuedAt     *time.Time `json:"queuedAt"`
	RunStartedAt *time.Time `json:"runStartedAt"` // lần chạy đầu tiên bắt đầu
	RunEndedAt   *time.Time `json:"runEndedAt"`   // lần chạy cuối cùng kết thúc; nil khi chưa chạy hoặc còn đang chạy
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	StatusAt     time.Time  `json:"statusAt"` // lúc task vào trạng thái hiện tại; với task đã xong là lúc xong
	Reopened     bool       `json:"reopened"` // vừa được mở lại từ Xong và chưa có gì xảy ra sau đó: còn hoàn tác được
}

// Closed cho biết task đã đóng: đã xong hoặc đã bỏ (cột Xong của bảng task).
func (t Task) Closed() bool { return t.Status == StatusDone || t.Status == StatusDiscarded }

// TaskFields là phần của task mà người dùng nhập. ProjectID, ProviderID và CrewID bằng 0 nghĩa là không có.
type TaskFields struct {
	Title      string
	Prompt     string
	Assignee   string
	Priority   string // rỗng = thường
	DueDate    string
	ProjectID  int64
	ProviderID int64
	CrewID     int64
	Model      string
	Effort     string // mức effort của Claude Code; rỗng = mức mặc định của provider
	StartAt    int64  // giờ bắt đầu (ms), 0 = không hẹn
	AutoAccept bool   // agent chạy xong thì tự nhận kết quả (merge), không chờ duyệt
	PlanFirst  bool   // agent lập plan trước, bạn duyệt rồi mới làm
	MCP        string // id các MCP server được dùng, dạng "1,3" (xem IDList)
	MCPTools   string // tool được chọn của từng MCP server (xem ToolPick.String); rỗng = mọi tool của mọi server
	Skills     string // tên các skill được dùng, dạng "a,b" (xem NameList)
	SkillsMust bool   // bắt buộc dùng các skill đã chọn, thay vì để agent tự chọn
}

// Fields trả về phần người dùng nhập của task, để sửa rồi ghi lại bằng UpdateTask.
func (t Task) Fields() TaskFields {
	f := TaskFields{Title: t.Title, Prompt: t.Prompt, Assignee: t.Assignee, Priority: t.Priority, DueDate: t.DueDate, Model: t.Model, Effort: t.Effort,
		AutoAccept: t.AutoAccept, PlanFirst: t.PlanFirst, MCP: IDList(t.MCPIDs), MCPTools: t.MCPTools.String(),
		Skills: NameList(t.Skills), SkillsMust: t.SkillsMust}
	if t.StartAt != nil {
		f.StartAt = t.StartAt.UnixMilli()
	}
	if t.ProjectID != nil {
		f.ProjectID = *t.ProjectID
	}
	if t.ProviderID != nil {
		f.ProviderID = *t.ProviderID
	}
	if t.CrewID != nil {
		f.CrewID = *t.CrewID
	}
	return f
}

type NewTask struct {
	TaskFields
	Status       string // rỗng = cần làm
	DependsOn    []int64
	ContinueFrom int64 // task mà task này nối tiếp phiên làm việc; 0 = phiên mới
	// ContinueCompact: tóm gọn bản sao phiên đó trước khi làm; bỏ qua khi ContinueFrom bằng 0.
	ContinueCompact bool
	ScheduleID      *int64
}

// IDList viết danh sách id thành chuỗi "1,3": tăng dần, không trùng.
func IDList(ids []int64) string {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	parts := []string{}
	for _, id := range slices.Compact(sorted) {
		if id > 0 {
			parts = append(parts, strconv.FormatInt(id, 10))
		}
	}
	return strings.Join(parts, ",")
}

// ParseIDs đọc lại chuỗi do IDList viết; kết quả không bao giờ là nil.
func ParseIDs(s string) []int64 {
	out := []int64{}
	for _, part := range strings.Split(s, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// NameList viết danh sách tên thành chuỗi "a,b": theo thứ tự chữ cái, không trùng, bỏ tên rỗng.
func NameList(names []string) string {
	sorted := []string{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" && !strings.Contains(n, ",") {
			sorted = append(sorted, n)
		}
	}
	slices.Sort(sorted)
	return strings.Join(slices.Compact(sorted), ",")
}

// ParseNames đọc lại chuỗi do NameList viết; kết quả không bao giờ là nil.
func ParseNames(s string) []string { return splitList(s) }

const taskSelect = `SELECT t.id, t.title, t.prompt, t.status, t.assignee, t.priority, t.due_date, t.project_id, COALESCE(p.name, ''), t.provider_id, COALESCE(pr.name, ''),
	t.crew_id, COALESCE(c.name, ''), t.model, t.effort, t.branch, t.worktree, t.base_sha, t.error, t.schedule_id,
	t.start_at, t.auto_accept, t.plan_first, t.plan_approved, t.waiting_for, t.mcp_ids, t.mcp_tools, t.skills, t.skills_required,
	COALESCE((SELECT MIN(r.started_at) FROM runs r WHERE r.task_id = t.id), 0),
	COALESCE((SELECT CASE WHEN MIN(r.finished_at) = 0 THEN 0 ELSE MAX(r.finished_at) END FROM runs r WHERE r.task_id = t.id), 0),
	COALESCE((SELECT group_concat(d.depends_on) FROM task_deps d WHERE d.task_id = t.id), ''),
	COALESCE((SELECT SUM(r.input_tokens + r.output_tokens) FROM runs r WHERE r.task_id = t.id), 0),
	COALESCE((SELECT SUM(r.cost) FROM runs r WHERE r.task_id = t.id), 0),
	t.queued_at, t.created_at, t.updated_at, t.status_at, t.reopened_from > 0, t.continue_from, t.continue_compact, t.session_id <> '', t.lost_session,
	t.session_id <> '' OR t.session_data <> '', t.context_tokens, t.context_limit
	FROM tasks t LEFT JOIN projects p ON p.id = t.project_id LEFT JOIN providers pr ON pr.id = t.provider_id
	LEFT JOIN crews c ON c.id = t.crew_id`

func scanTask(row scanner) (Task, error) {
	var t Task
	var projectID, providerID, crewID, scheduleID, continueFrom sql.NullInt64
	var deps, mcp, mcpTools, skills string
	var queued, created, updated, statusAt, startAt, runStart, runEnd int64
	var priority int
	err := row.Scan(&t.ID, &t.Title, &t.Prompt, &t.Status, &t.Assignee, &priority, &t.DueDate, &projectID, &t.ProjectName, &providerID, &t.ProviderName,
		&crewID, &t.CrewName, &t.Model, &t.Effort, &t.Branch, &t.Worktree, &t.BaseSHA, &t.Error, &scheduleID,
		&startAt, &t.AutoAccept, &t.PlanFirst, &t.PlanApproved, &t.WaitingFor, &mcp, &mcpTools, &skills, &t.SkillsMust, &runStart, &runEnd,
		&deps, &t.Tokens, &t.Cost, &queued, &created, &updated, &statusAt, &t.Reopened, &continueFrom, &t.ContinueCompact, &t.ClaudeSession, &t.LostSession,
		&t.HasSession, &t.ContextTokens, &t.ContextLimit)
	if err != nil {
		return Task{}, err
	}
	if t.Status != StatusWaiting {
		t.WaitingFor = ""
	}
	t.StartAt, t.RunStartedAt, t.RunEndedAt = optTime(startAt), optTime(runStart), optTime(runEnd)
	t.MCPIDs, t.MCPTools, t.Skills = ParseIDs(mcp), ParseToolPick(mcpTools), ParseNames(skills)
	t.Priority = priorityName(priority)
	t.ProjectID, t.ProviderID, t.CrewID, t.ScheduleID = optID(projectID), optID(providerID), optID(crewID), optID(scheduleID)
	t.ContinueFrom = optID(continueFrom)
	t.ContinueCompact = t.ContinueCompact && t.ContinueFrom != nil // task kia bị xóa thì không còn gì để tóm gọn
	t.DependsOn = []int64{}
	for _, part := range strings.Split(deps, ",") {
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			t.DependsOn = append(t.DependsOn, id)
		}
	}
	t.QueuedAt, t.CreatedAt, t.UpdatedAt, t.StatusAt = optTime(queued), fromMs(created), fromMs(updated), fromMs(statusAt)
	return t, nil
}

func (s *Store) CreateTask(ctx context.Context, n NewTask) (Task, error) {
	ids, err := s.CreateTasks(ctx, []NewTask{n})
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, ids[0])
}

// CreateTasks tạo nhiều task trong một giao dịch: hoặc tạo được tất cả, hoặc không tạo task nào. Trả về id theo đúng
// thứ tự của list.
func (s *Store) CreateTasks(ctx context.Context, list []NewTask) ([]int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := nowMs()
	ids := make([]int64, 0, len(list))
	for _, n := range list {
		status := n.Status
		if status == "" {
			status = StatusTodo
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO tasks (title, prompt, status, assignee, priority, due_date, project_id, provider_id, crew_id, model, effort, schedule_id,
			 continue_from, continue_compact, start_at, auto_accept, plan_first, mcp_ids, mcp_tools, skills, skills_required, created_at, updated_at, status_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			n.Title, n.Prompt, status, n.Assignee, rankOf(n.Priority), n.DueDate, nullID(n.ProjectID), nullID(n.ProviderID), nullID(n.CrewID), n.Model, n.Effort, n.ScheduleID,
			nullID(n.ContinueFrom), n.ContinueCompact && n.ContinueFrom != 0, n.StartAt, n.AutoAccept, n.PlanFirst, n.MCP, n.MCPTools, n.Skills, n.SkillsMust, now, now, now)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		for _, dep := range n.DependsOn {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO task_deps (task_id, depends_on) VALUES (?, ?)`, id, dep); err != nil {
				return nil, err
			}
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ListTasks trả về mọi task, mới nhất trước.
func (s *Store) ListTasks(ctx context.Context) ([]Task, error) {
	return s.queryTasks(ctx, taskSelect+` ORDER BY t.id DESC`)
}

// QueuedTasks trả về task đang xếp hàng: ưu tiên cao trước, cùng độ ưu tiên thì vào hàng trước đứng trước.
func (s *Store) QueuedTasks(ctx context.Context) ([]Task, error) {
	return s.queryTasks(ctx, taskSelect+` WHERE t.status = ? ORDER BY t.priority DESC, t.queued_at, t.id`, StatusQueued)
}

func (s *Store) queryTasks(ctx context.Context, query string, args ...any) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) GetTask(ctx context.Context, id int64) (Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, taskSelect+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// TaskStatuses trả về trạng thái của các task theo id (bỏ qua id không tồn tại).
func (s *Store) TaskStatuses(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		var status string
		err := s.db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = status
	}
	return out, nil
}

// TaskCounts trả về số task theo từng trạng thái.
func (s *Store) TaskCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM tasks GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

// UpdateTask ghi lại các trường người dùng nhập và trạng thái của task. Đổi giờ bắt đầu thì giờ mới có hiệu lực trở lại.
func (s *Store) UpdateTask(ctx context.Context, id int64, f TaskFields, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET title = ?, prompt = ?, assignee = ?, priority = ?, due_date = ?, project_id = ?, provider_id = ?, crew_id = ?, model = ?, effort = ?,
		 start_fired = CASE WHEN start_at = ? THEN start_fired ELSE 0 END, start_at = ?,
		 auto_accept = ?, plan_first = ?, mcp_ids = ?, mcp_tools = ?, skills = ?, skills_required = ?,
		 status = ?, error = CASE WHEN status = ? THEN error ELSE '' END, updated_at = ? WHERE id = ?`,
		f.Title, f.Prompt, f.Assignee, rankOf(f.Priority), f.DueDate, nullID(f.ProjectID), nullID(f.ProviderID), nullID(f.CrewID), f.Model, f.Effort,
		f.StartAt, f.StartAt, f.AutoAccept, f.PlanFirst, f.MCP, f.MCPTools, f.Skills, f.SkillsMust,
		status, status, nowMs(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTask xóa task cùng bình luận, lần chạy và quan hệ phụ thuộc của nó.
func (s *Store) DeleteTask(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// OpenDependents trả về id các task chưa đóng đang phụ thuộc vào task này.
func (s *Store) OpenDependents(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT d.task_id FROM task_deps d JOIN tasks t ON t.id = d.task_id
		 WHERE d.depends_on = ? AND t.status NOT IN (?, ?) ORDER BY d.task_id`, id, StatusDone, StatusDiscarded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var dep int64
		if err := rows.Scan(&dep); err != nil {
			return nil, err
		}
		out = append(out, dep)
	}
	return out, rows.Err()
}

func (s *Store) SetTaskStatus(ctx context.Context, id int64, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ?, waiting_for = '', error = ?, updated_at = ? WHERE id = ?`, status, errMsg, nowMs(), id)
	return err
}

// ReopenTask đưa task đã xong về chờ duyệt và nhớ lại giờ xong cũ để còn hoàn tác được. Trả về false nếu task không
// còn ở trạng thái xong.
func (s *Store) ReopenTask(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET status = ?, waiting_for = '', error = '', reopened_from = MAX(status_at, 1), updated_at = ? WHERE id = ? AND status = ?`,
		StatusReview, nowMs(), id, StatusDone)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReopenDiscarded đưa task đã bỏ về chờ duyệt. Không ghi dấu để hoàn tác: đổi ý thì bỏ task lần nữa. Trả về false nếu
// task không còn ở trạng thái đã bỏ.
func (s *Store) ReopenDiscarded(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET status = ?, waiting_for = '', error = '', updated_at = ? WHERE id = ? AND status = ?`,
		StatusReview, nowMs(), id, StatusDiscarded)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// UndoReopen hoàn tác việc mở lại: task về xong với đúng giờ xong cũ, như chưa từng mở lại. Trả về false nếu task không
// còn hoàn tác được (không phải vừa mở lại, hoặc đã có gì đó xảy ra sau khi mở lại).
func (s *Store) UndoReopen(ctx context.Context, id int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var doneAt int64
	err = tx.QueryRowContext(ctx, `SELECT reopened_from FROM tasks WHERE id = ? AND status = ? AND reopened_from > 0`, id, StatusReview).Scan(&doneAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, error = '', updated_at = ? WHERE id = ?`, StatusDone, nowMs(), id); err != nil {
		return false, err
	}
	// Trigger vừa ghi giờ xong là bây giờ: đặt lại giờ xong cũ để báo cáo không đổi.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status_at = ?, reopened_from = 0 WHERE id = ?`, doneAt, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// SetTaskWaiting chuyển task sang trạng thái chờ bạn; kind là WaitPlan hoặc WaitQuestion.
func (s *Store) SetTaskWaiting(ctx context.Context, id int64, kind string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ?, waiting_for = ?, error = '', updated_at = ? WHERE id = ?`, StatusWaiting, kind, nowMs(), id)
	return err
}

// SetPlanApproved ghi lại việc bạn đã duyệt plan của task: các lần chạy sau agent được làm thật.
func (s *Store) SetPlanApproved(ctx context.Context, id int64, approved bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET plan_approved = ?, updated_at = ? WHERE id = ?`, approved, nowMs(), id)
	return err
}

// DueToStart trả về task còn ở cột cần làm mà giờ bắt đầu đã tới và chưa được kích hoạt, giờ sớm trước.
func (s *Store) DueToStart(ctx context.Context, now time.Time) ([]Task, error) {
	return s.queryTasks(ctx, taskSelect+` WHERE t.status = ? AND t.start_at > 0 AND t.start_at <= ? AND t.start_fired = 0 ORDER BY t.start_at, t.id`,
		StatusTodo, now.UnixMilli())
}

// MarkStartFired ghi lại rằng giờ bắt đầu của task đã được kích hoạt, để task quay về cần làm không tự chạy lại.
func (s *Store) MarkStartFired(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET start_fired = 1 WHERE id = ?`, id)
	return err
}

// SetTaskDeps thay toàn bộ danh sách task mà task này phải chờ.
func (s *Store) SetTaskDeps(ctx context.Context, id int64, deps []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_deps WHERE task_id = ?`, id); err != nil {
		return err
	}
	for _, dep := range deps {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO task_deps (task_id, depends_on) VALUES (?, ?)`, id, dep); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetTaskContinue ghi task mà task này nối tiếp phiên làm việc; from bằng 0 là bỏ, task chạy bằng phiên mới (và
// lựa chọn tóm gọn trước khi làm cũng bị bỏ theo).
func (s *Store) SetTaskContinue(ctx context.Context, id, from int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET continue_from = ?1, continue_compact = CASE WHEN ?1 IS NULL THEN 0 ELSE continue_compact END, updated_at = ?2 WHERE id = ?3`,
		nullID(from), nowMs(), id)
	return err
}

// SetTaskContinueCompact bật hoặc tắt việc tóm gọn bản sao phiên trước khi làm, cho task đang nối tiếp phiên của task khác.
func (s *Store) SetTaskContinueCompact(ctx context.Context, id int64, on bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET continue_compact = ?, updated_at = ? WHERE id = ? AND continue_from IS NOT NULL`, on, nowMs(), id)
	return err
}

// AllDeps trả về quan hệ phụ thuộc của mọi task: id task → các task nó phải chờ.
func (s *Store) AllDeps(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, depends_on FROM task_deps`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var id, dep int64
		if err := rows.Scan(&id, &dep); err != nil {
			return nil, err
		}
		out[id] = append(out[id], dep)
	}
	return out, rows.Err()
}

func (s *Store) QueueTask(ctx context.Context, id int64) error {
	now := nowMs()
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ?, error = '', queued_at = ?, updated_at = ? WHERE id = ?`, StatusQueued, now, now, id)
	return err
}

func (s *Store) SetTaskWorktree(ctx context.Context, id int64, branch, worktree, baseSHA string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET branch = ?, worktree = ?, base_sha = ?, updated_at = ? WHERE id = ?`,
		branch, worktree, baseSHA, nowMs(), id)
	return err
}

// TaskSession trả về phiên hội thoại đã lưu của task: id phiên Claude Code và lịch sử tin nhắn (runner OpenAI).
func (s *Store) TaskSession(ctx context.Context, id int64) (sessionID, sessionData string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT session_id, session_data FROM tasks WHERE id = ?`, id).Scan(&sessionID, &sessionData)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// SetTaskSession lưu phiên làm việc của agent của task. Bỏ phiên (cả hai rỗng) thì mức đầy ngữ cảnh cũng về 0.
func (s *Store) SetTaskSession(ctx context.Context, id int64, sessionID, sessionData string) error {
	query := `UPDATE tasks SET session_id = ?, session_data = ? WHERE id = ?`
	if sessionID == "" && sessionData == "" {
		query = `UPDATE tasks SET session_id = ?, session_data = ?, context_tokens = 0, context_limit = 0 WHERE id = ?`
	}
	_, err := s.db.ExecContext(ctx, query, sessionID, sessionData, id)
	return err
}

// SetTaskContext ghi mức đầy ngữ cảnh của phiên làm việc của task. limit bằng 0 nghĩa là chưa biết sức chứa: giữ con
// số đang có.
func (s *Store) SetTaskContext(ctx context.Context, id, tokens, limit int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET context_tokens = ?, context_limit = CASE WHEN ? > 0 THEN ? ELSE context_limit END WHERE id = ?`, tokens, limit, limit, id)
	return err
}

// RestoreTask đưa task về đúng trạng thái nó có trước một lượt tóm gọn phiên (xem StartSideRun): trạng thái, điều đang
// chờ, lỗi đang mang và lúc vào trạng thái đó, như thể lượt tóm gọn chưa từng làm task đổi cột.
func (s *Store) RestoreTask(ctx context.Context, before Task) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, waiting_for = ?, error = ?, updated_at = ? WHERE id = ?`,
		before.Status, before.WaitingFor, before.Error, nowMs(), before.ID); err != nil {
		return err
	}
	// Trigger vừa ghi giờ vào trạng thái là bây giờ: đặt lại giờ cũ.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status_at = ? WHERE id = ?`, before.StatusAt.UnixMilli(), before.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Các giá trị của Task.LostSession.
const (
	LostAsk   = "ask"   // phiên cũ không còn, chờ người dùng chọn cách chạy tiếp
	LostRecap = "recap" // người dùng chọn tóm tắt cuộc trao đổi đã lưu rồi mới chạy
)

// SetLostSession ghi tình trạng "phiên cũ không còn" của task: LostAsk, LostRecap, hoặc rỗng khi đã xử lý xong.
func (s *Store) SetLostSession(ctx context.Context, id int64, state string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET lost_session = ? WHERE id = ?`, state, id)
	return err
}

// SessionSkills trả về các skill mà phiên làm việc của task đã được báo, theo dạng của SkillsMark.
func (s *Store) SessionSkills(ctx context.Context, id int64) (mark string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT session_skills FROM tasks WHERE id = ?`, id).Scan(&mark)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// SetSessionSkills ghi lại các skill mà phiên làm việc của task vừa được báo.
func (s *Store) SetSessionSkills(ctx context.Context, id int64, mark string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET session_skills = ? WHERE id = ?`, mark, id)
	return err
}

// SkillsMark gói các skill của task và việc có bắt buộc dùng hay không thành một chuỗi, để biết phiên làm việc đã được
// báo đúng các skill này chưa.
func (t Task) SkillsMark() string {
	mark := NameList(t.Skills)
	if t.SkillsMust {
		mark += "!"
	}
	return mark
}

// ---------- Project ----------

type Project struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	RepoPath  string    `json:"repoPath"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) CreateProject(ctx context.Context, name, repoPath string) (Project, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO projects (name, repo_path, created_at) VALUES (?, ?, ?)`, name, repoPath, nowMs())
	if err != nil {
		return Project{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetProject(ctx, id)
}

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, repo_path, created_at FROM projects ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var created int64
		if err := rows.Scan(&p.ID, &p.Name, &p.RepoPath, &created); err != nil {
			return nil, err
		}
		p.CreatedAt = fromMs(created)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProject(ctx context.Context, id int64) (Project, error) {
	var p Project
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, repo_path, created_at FROM projects WHERE id = ?`, id).
		Scan(&p.ID, &p.Name, &p.RepoPath, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	p.CreatedAt = fromMs(created)
	return p, err
}

// ErrInUse trả về khi xóa một bản ghi còn được task, lịch hoặc cụm agent tham chiếu.
var ErrInUse = errors.New("đang được task, lịch hoặc cụm agent sử dụng")

func (s *Store) deleteReferenced(ctx context.Context, table string, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ?`, id)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return ErrInUse
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	return s.deleteReferenced(ctx, "projects", id)
}

// ---------- Provider ----------

type Provider struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	BaseURL string   `json:"baseUrl"`
	APIKey  string   `json:"-"` // không bao giờ trả về giao diện
	HasKey  bool     `json:"hasKey"`
	Models  []string `json:"models"`
	// Các mức effort chọn được cho agent chạy bằng Claude Code, mức đứng đầu là mặc định. Rỗng = không gửi mức nào,
	// Claude Code tự quyết. Provider chuẩn OpenAI không dùng.
	Efforts  []string `json:"efforts"`
	PriceIn  float64  `json:"priceIn"`  // giá mỗi 1 triệu token vào
	PriceOut float64  `json:"priceOut"` // giá mỗi 1 triệu token ra
	// Giới hạn ngữ cảnh (token) của provider chuẩn OpenAI: lịch sử gửi đi vượt khoảng 70% con số này thì workbench tự
	// tóm gọn phần cũ. 0 = dùng mặc định của runner. Claude Code tự lo ngữ cảnh nên không dùng.
	ContextLimit int64     `json:"contextLimit"`
	CreatedAt    time.Time `json:"createdAt"`
}

// EffortFor trả về mức effort gửi cho Claude Code khi người dùng đã chọn chosen: để trống thì lấy mức đứng đầu danh
// sách của provider. Provider không phải Claude Code, hoặc danh sách rỗng, thì không gửi mức nào.
func (p Provider) EffortFor(chosen string) string {
	if p.Kind != KindClaudeCLI || len(p.Efforts) == 0 {
		return ""
	}
	if chosen == "" {
		return p.Efforts[0]
	}
	return chosen
}

const providerSelect = `SELECT id, name, kind, base_url, api_key, models, efforts, price_in, price_out, context_limit, created_at FROM providers`

func scanProvider(row scanner) (Provider, error) {
	var p Provider
	var models, efforts string
	var created int64
	if err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.APIKey, &models, &efforts, &p.PriceIn, &p.PriceOut, &p.ContextLimit, &created); err != nil {
		return Provider{}, err
	}
	p.HasKey = p.APIKey != ""
	p.Models, p.Efforts = splitList(models), splitList(efforts)
	p.CreatedAt = fromMs(created)
	return p, nil
}

func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func (s *Store) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, providerSelect+` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProvider(ctx context.Context, id int64) (Provider, error) {
	p, err := scanProvider(s.db.QueryRowContext(ctx, providerSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	return p, err
}

func (s *Store) CreateProvider(ctx context.Context, p Provider) (Provider, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO providers (name, kind, base_url, api_key, models, efforts, price_in, price_out, context_limit, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Kind, p.BaseURL, p.APIKey, strings.Join(p.Models, ","), strings.Join(p.Efforts, ","), p.PriceIn, p.PriceOut, p.ContextLimit, nowMs())
	if err != nil {
		return Provider{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetProvider(ctx, id)
}

// UpdateProvider ghi lại mọi trường trừ kind; APIKey rỗng nghĩa là giữ key cũ.
func (s *Store) UpdateProvider(ctx context.Context, p Provider) (Provider, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE providers SET name = ?, base_url = ?, models = ?, efforts = ?, price_in = ?, price_out = ?, context_limit = ?,
		 api_key = CASE WHEN ? = '' THEN api_key ELSE ? END WHERE id = ?`,
		p.Name, p.BaseURL, strings.Join(p.Models, ","), strings.Join(p.Efforts, ","), p.PriceIn, p.PriceOut, p.ContextLimit, p.APIKey, p.APIKey, p.ID)
	if err != nil {
		return Provider{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Provider{}, ErrNotFound
	}
	return s.GetProvider(ctx, p.ID)
}

func (s *Store) DeleteProvider(ctx context.Context, id int64) error {
	return s.deleteReferenced(ctx, "providers", id)
}
