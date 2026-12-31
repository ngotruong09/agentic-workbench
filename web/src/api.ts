export type TaskStatus = "todo" | "doing" | "queued" | "running" | "review" | "waiting" | "done" | "failed" | "canceled" | "discarded";
/** Người nhận: "" là chưa gán, "me" là bạn tự làm, "agent" là giao cho agent của provider đã chọn, "crew" là giao cho một cụm agent. */
export type Assignee = "" | "me" | "agent" | "crew";
export type Priority = "low" | "normal" | "high";
/** Trạng thái mà bạn tự đổi được trên task không giao cho agent; cũng là các phase chọn được khi tạo task. */
export type ManualStatus = "todo" | "doing" | "review" | "done";

export interface Task {
  id: number;
  title: string;
  prompt: string;
  status: TaskStatus;
  /** Khi status là "waiting": agent chờ bạn duyệt plan hay trả lời câu hỏi. */
  waitingFor: "" | "plan" | "question";
  assignee: Assignee;
  priority: Priority;
  /** YYYY-MM-DD hoặc YYYY-MM-DDTHH:MM theo giờ máy, rỗng nếu không có hạn. */
  dueDate: string;
  /** Giờ bắt đầu (ISO): tới giờ thì task rời cột Cần làm. null = không hẹn. */
  startAt: string | null;
  autoAccept: boolean;
  planFirst: boolean;
  planApproved: boolean;
  mcpIds: number[];
  /** Tool được chọn của từng MCP server trong mcpIds; server không có ở đây thì agent dùng mọi tool của nó. */
  mcpTools: ToolPick;
  skills: string[];
  skillsRequired: boolean;
  /** Lần chạy đầu tiên bắt đầu và lần chạy cuối cùng kết thúc (null khi chưa chạy hoặc còn đang chạy). */
  runStartedAt: string | null;
  runEndedAt: string | null;
  projectId: number | null;
  projectName: string;
  providerId: number | null;
  providerName: string;
  crewId: number | null;
  crewName: string;
  model: string;
  /** Mức effort của Claude Code; rỗng = mức mặc định của provider. */
  effort: string;
  branch: string;
  /** Worktree riêng của task tạo từ bản workbench cũ; task mới chạy ngay trong thư mục dự án nên để trống. */
  worktree: string;
  /** Commit của dự án lúc task chạy lần đầu, mốc để xem thay đổi; rỗng nếu agent chưa chạy. */
  baseSha: string;
  error: string;
  /** Task vừa được mở lại từ Xong và agent chưa chạy thêm lần nào: còn hoàn tác được (kéo về Xong). */
  reopened: boolean;
  scheduleId: number | null;
  dependsOn: number[];
  /** Task mà task này nối tiếp phiên làm việc: lần chạy đầu, agent bắt đầu với bản sao phiên của task đó. null = phiên mới. */
  continueFrom: number | null;
  /** Tóm gọn bản sao phiên của task đó trước khi làm. Chỉ true khi continueFrom khác null. */
  continueCompact: boolean;
  /** Task đang giữ một phiên Claude Code, tức là có phiên để mở lại trong cửa sổ lệnh. */
  claudeSession: boolean;
  /** Agent của task đang giữ một phiên làm việc để nối tiếp, tức là có thứ để tóm gọn. */
  hasSession: boolean;
  /** Mức đầy ngữ cảnh của phiên đó ở lần gọi model gần nhất: số token agent đang mang theo và sức chứa. 0 = chưa biết. */
  contextTokens: number;
  contextLimit: number;
  blockedBy: number[];
  /** Tiến độ của lần chạy đang diễn ra; null khi task không chạy. */
  progress: TaskProgress | null;
  tokens: number;
  cost: number;
  createdAt: string;
  updatedAt: string;
  /**
   * "ask": lần chạy vừa rồi không nối lại được phiên cũ của agent, đang chờ bạn chọn tóm tắt rồi chạy tiếp hay chạy tiếp
   * không tóm tắt. "recap": bạn đã chọn tóm tắt, task đang chờ chạy. Rỗng: bình thường.
   */
  lostSession: "" | "ask" | "recap";
}

/** Tiến độ của một lần chạy đang diễn ra: để biết agent đang làm thật hay có vẻ kẹt. */
export interface TaskProgress {
  runId: number;
  startedAt: string;
  /** Lần cuối lần chạy có động tĩnh (một sự kiện trong log, hoặc runner báo mức dùng). */
  lastEventAt: string;
  /** Bước đang chạy của cụm agent; 0 nếu chưa vào bước nào hoặc task giao cho một agent. */
  step: number;
  /** Tổng số bước của cụm; 0 nếu task giao cho một agent. */
  steps: number;
  role: string;
  doing: string;
  turns: number;
  tokens: number;
  /** Đang im lặng quá ngưỡng trong Cài đặt. */
  stalled: boolean;
  /** Đang gọi y hệt một thao tác quá số lần trong Cài đặt. */
  looping: boolean;
  repeats: number;
  stallMinutes: number;
}

/** Kết quả xóa nhiều task một lần: task đã xóa, và task không xóa được kèm lý do. */
export interface BulkDeleteResult {
  deleted: number[];
  failed: { id: number; title: string; reason: string }[];
}

/** Một trang của danh sách task đã lọc và sắp xếp. */
export interface TaskPage {
  tasks: Task[];
  /** Tổng số task khớp bộ lọc, ở mọi trang. */
  total: number;
  page: number;
  pageSize: number;
  pages: number;
}

/** Các trường bạn nhập cho một task. projectId, providerId và crewId bằng 0 nghĩa là không có. */
export interface TaskInput {
  title: string;
  prompt: string;
  assignee: Assignee;
  priority: Priority;
  dueDate: string;
  projectId: number;
  providerId: number;
  crewId: number;
  model: string;
  /** Mức effort của Claude Code; không gửi hoặc rỗng = mức mặc định của provider. */
  effort?: string;
  /** Giờ bắt đầu dạng ISO, rỗng = không hẹn. */
  startAt: string;
  autoAccept: boolean;
  planFirst: boolean;
  mcpIds: number[];
  mcpTools?: ToolPick;
  skills: string[];
  skillsRequired: boolean;
}

/** Phần của một task mà mẫu task giữ lại: đề bài và cách giao việc, không có thời gian. Id bằng 0 là không có. */
export interface TemplateFields {
  title: string;
  prompt: string;
  assignee: Assignee;
  priority: Priority;
  projectId: number;
  providerId: number;
  crewId: number;
  model: string;
  effort: string;
  autoAccept: boolean;
  planFirst: boolean;
  mcpIds: number[];
  mcpTools: ToolPick;
  skills: string[];
  skillsRequired: boolean;
}

/** Task mẫu để tạo nhanh những task hay lặp lại. */
export interface TaskTemplate extends TemplateFields {
  id: number;
  name: string;
  /** Lý do mẫu chưa dùng được (project, agent hoặc cụm của mẫu đã bị xóa); rỗng là dùng được. */
  problem: string;
  /** Mẫu giao cho agent hoặc cụm agent mà để trống project: không hỏng, nhưng tạo task từ nó thì phải chọn project. */
  needsProject: boolean;
  createdAt: string;
  updatedAt: string;
}

/** Phần chọn lại khi dùng một mẫu task: project, người nhận và ưu tiên. Giá trị rỗng (0, "") là không chọn. */
export interface TaskChoice {
  projectId: number;
  assignee: Assignee;
  providerId: number;
  crewId: number;
  model: string;
  priority: Priority | "";
}

/** Chuỗi task tuần tự: một dãy mẫu task nối đuôi nhau. Tạo từ chuỗi là tạo mỗi bước một task, task sau chờ task trước. */
export interface TaskChain {
  id: number;
  name: string;
  /** Id các mẫu task theo thứ tự chạy; một mẫu có thể lặp lại. */
  steps: number[];
  /** Chạy liền mạch: các bước trước bước cuối tự nhận kết quả, không chờ bạn duyệt. */
  autoAccept: boolean;
  /** Nối tiếp phiên: task của mỗi bước bắt đầu với phiên của bước gần nhất trước nó có cùng agent và cùng project. */
  shareSession: boolean;
  /** Bước nào nối tiếp phiên thì tóm gọn bản sao phiên của bước trước rồi mới làm; chỉ bật được cùng shareSession. */
  compactSession: boolean;
  /** Chọn chung cho cả chuỗi: project và người nhận chỉ điền vào bước còn trống, ưu tiên áp cho bước không chọn riêng. */
  choice: TaskChoice;
  /** Chọn riêng của từng bước, cùng thứ tự với steps; thứ đã chọn thì đè lên mẫu của bước. */
  stepChoices: TaskChoice[];
  /** Lý do chuỗi chưa dùng được (một bước trỏ tới mẫu đã xóa hoặc mẫu đang hỏng); rỗng là dùng được. */
  problem: string;
  /** Có bước giao cho agent mà chưa có project, kể cả sau khi điền project chung: tạo task thì phải chọn project chung. */
  needsProject: boolean;
  createdAt: string;
  updatedAt: string;
}

export type ChainInput = Pick<TaskChain, "name" | "steps" | "autoAccept" | "shareSession" | "compactSession" | "choice" | "stepChoices">;

export interface Comment {
  id: number;
  /** "system": lời do workbench ghi vào, ví dụ bản tóm tắt gửi cho agent khi phiên làm việc cũ không còn. */
  author: "user" | "agent" | "system";
  /** Rỗng khi lời đó chỉ có hình. */
  body: string;
  runId: number | null;
  /** Tên các hình bạn đính kèm theo lời này. */
  files: string[];
  createdAt: string;
}

export interface Run {
  id: number;
  providerName: string;
  model: string;
  cause: string;
  status: "running" | "succeeded" | "failed" | "canceled";
  error: string;
  inputTokens: number;
  cachedTokens: number;
  outputTokens: number;
  cost: number;
  turns: number;
  startedAt: string;
  finishedAt: string | null;
}

export interface RunEvent {
  id: number;
  /** compact: ngữ cảnh của agent vừa được tóm gọn; dòng đầu là lời báo, sau một dòng trống là bản tóm tắt. */
  kind: "text" | "tool" | "tool_result" | "system" | "step" | "error" | "compact";
  content: string;
  createdAt: string;
}

export interface TaskDetail {
  task: Task;
  comments: Comment[];
  runs: Run[];
  /** Các mục backlog mà task này được tạo ra từ đó. */
  backlog: { id: number; content: string; done: boolean }[];
  /** Lý do ô trao đổi của task không nhận hình (người nhận chỉ đọc được chữ); rỗng là nhận được. */
  noImages: string;
}

/**
 * Một mục trong backlog: ý tưởng hay user story ghi lại để sau này phân tích thành task. Không phải task: không có
 * người nhận, không chạy. Một mục có thể sinh ra nhiều task và nhiều mục có thể gộp thành một task.
 */
export interface BacklogItem {
  id: number;
  content: string;
  projectId: number | null;
  projectName: string;
  /** Bạn đã đánh dấu ý tưởng này xử lý xong. */
  done: boolean;
  doneAt: string | null;
  /** Các task đã tạo từ mục này. */
  tasks: { id: number; title: string; status: TaskStatus }[];
  createdAt: string;
  updatedAt: string;
}

export interface Diff {
  /** Agent làm ngay trong thư mục dự án: diff là mọi thay đổi trong thư mục đó kể từ lần chạy đầu của task. */
  direct: boolean;
  /** Thư mục dự án không dùng git: workbench không liệt kê được thay đổi, stat và patch để trống. */
  noGit: boolean;
  /** Task cũ còn worktree và nhánh riêng: diff là phần đã commit trên nhánh đó. */
  hasWorktree: boolean;
  stat: string;
  patch: string;
  truncated: boolean;
  branch: string;
  targetBranch: string;
}

export interface Project {
  id: number;
  name: string;
  repoPath: string;
}

export interface Provider {
  id: number;
  name: string;
  kind: "claude_cli" | "openai";
  baseUrl: string;
  hasKey: boolean;
  models: string[];
  /** Các mức effort chọn được cho agent chạy bằng Claude Code, mức đầu là mặc định. Rỗng = không có ô chọn effort. */
  efforts: string[];
  priceIn: number;
  priceOut: number;
  /** Giới hạn ngữ cảnh (token) của provider chuẩn OpenAI; 0 = mặc định 100.000. */
  contextLimit: number;
}

export interface ProviderInput {
  name: string;
  baseUrl: string;
  apiKey: string;
  models: string[];
  efforts: string[];
  priceIn: number;
  priceOut: number;
  contextLimit: number;
}

/** Nhóm quyền của một agent trong cụm: đọc file, sửa file, chạy lệnh shell. */
export type CrewTool = "read" | "write" | "commands";

export interface CrewAgent {
  /** Mã ngắn để các bước trỏ tới, duy nhất trong cụm. */
  key: string;
  role: string;
  goal: string;
  backstory: string;
  /** Rỗng = model mặc định của cụm. */
  model: string;
  /** Mức effort khi cụm chạy bằng Claude Code; không có hoặc rỗng = mức của cụm. */
  effort?: string;
  tools: CrewTool[];
}

export interface CrewStep {
  /** Mã của agent phụ trách. */
  agent: string;
  description: string;
  expectedOutput: string;
  /** Bước chạy bằng một phiên Claude Code riêng, không nối vào phiên chung của cụm. Chỉ có nghĩa với cụm chạy bằng Claude Code. */
  fresh?: boolean;
  /** Lớn hơn 0: bước chấm của cụm, với số vòng sửa tối đa. Chưa đạt thì các bước sau nó chạy rồi bước này chấm lại. */
  rounds?: number;
}

export interface CrewInput {
  name: string;
  description: string;
  providerId: number;
  model: string;
  /** Mức effort mặc định của cụm khi chạy bằng Claude Code; rỗng = mức mặc định của provider. */
  effort: string;
  /** Project chung của cả cụm: task giao cho cụm tự lấy project này. 0 = cụm cũ chưa chọn, task tự chọn project. */
  projectId: number;
  agents: CrewAgent[];
  steps: CrewStep[];
  /** Id các cụm mà cụm này được giao việc sang. */
  calls: number[];
}

export interface Crew extends CrewInput {
  id: number;
  providerName: string;
  projectName: string;
}

/** Môi trường chạy cụm (Python và CrewAI) trên máy đang chạy workbench. */
export interface CrewRuntime {
  ready: boolean;
  /** Vì sao chưa sẵn sàng và cách khắc phục. */
  message: string;
  /** workbench đang chạy uv sync. */
  installing: boolean;
  /** Bấm cài được: máy có uv và thư mục crew có mã nguồn. */
  canInstall: boolean;
  uvMissing: boolean;
  /** Lỗi của lần cài gần nhất, rỗng nếu không có. */
  failed: string;
  /** Phần cuối những gì uv in ra ở lần cài gần nhất. */
  log: string;
}

export interface CrewList {
  crews: Crew[];
  runtime: CrewRuntime;
}

export type McpKind = "stdio" | "http" | "sse";

/** Cách nối một agent ngoài vào MCP server của chính workbench. */
export interface McpInfo {
  name: string;
  url: string;
  /** Lệnh và tham số chạy cầu nối stdio, cho agent chỉ nối MCP bằng cách chạy một lệnh. */
  command: string;
  args: string[];
  /** Tên các tool mà agent đang thấy: tool của những nhóm đang bật. */
  tools: string[];
  groups: McpGroup[];
}

/** Một nhóm tool của MCP server của workbench. Nhóm tắt thì agent không thấy và không gọi được tool của nhóm đó. */
export interface McpGroup {
  key: string;
  label: string;
  description: string;
  /** Nhóm xóa dữ liệu hoặc mở thêm quyền cho agent. */
  risky: boolean;
  enabled: boolean;
  tools: string[];
}

export interface McpServer {
  id: number;
  name: string;
  kind: McpKind;
  command: string;
  args: string[];
  url: string;
  /** Tên các biến môi trường (stdio) hoặc header (http, sse) đang lưu; giá trị không bao giờ được trả về. */
  varKeys: string[];
  /** Các tool của server ở lần hỏi gần nhất (toolsAt); rỗng và null nếu chưa hỏi hoặc cách nối tới server vừa được sửa. */
  tools: McpTool[];
  toolsAt: string | null;
}

export interface McpTool {
  name: string;
  description: string;
}

/** Tool được chọn của từng MCP server: id server → tên các tool. Server không có ở đây thì dùng mọi tool của nó. */
export type ToolPick = Record<number, string[]>;

export interface McpInput {
  name: string;
  kind: McpKind;
  command: string;
  args: string[];
  url: string;
  /** Khi sửa, khóa có giá trị rỗng nghĩa là giữ giá trị đang lưu; khóa không gửi lên thì bị xóa. */
  vars: Record<string, string>;
}

export interface Skill {
  name: string;
  description: string;
  /** Nội dung hướng dẫn; chỉ có khi đọc một skill. */
  body: string;
  /** Các file khác đi kèm skill (script, tài liệu). */
  files: string[];
  /** Với skill có thể nhập: thư viện đã có skill cùng tên. */
  imported: boolean;
}

export interface ProbeResult {
  ok: boolean;
  toolCalling: boolean;
  message: string;
}

export interface Schedule {
  id: number;
  name: string;
  cron: string;
  projectId: number;
  projectName: string;
  /** 0 khi lịch giao cho một cụm agent. */
  providerId: number;
  providerName: string;
  /** Khác 0: task của lịch giao cho cụm agent này. */
  crewId: number;
  crewName: string;
  model: string;
  prompt: string;
  skills: string[];
  skillsRequired: boolean;
  enabled: boolean;
  nextRunAt: string | null;
  lastRunAt: string | null;
}

export interface ScheduleInput {
  name: string;
  cron: string;
  projectId: number;
  /** Giao cho agent đơn: provider và model. Bị bỏ qua khi có crewId. */
  providerId: number;
  model: string;
  /** Khác 0: giao cho cụm agent này. */
  crewId: number;
  prompt: string;
  skills: string[];
  skillsRequired: boolean;
  enabled: boolean;
}

export interface Settings {
  dailyTokenCap: number;
  taskTokenCap: number;
  maxConcurrency: number;
  maxTurns: number;
  allowCommands: boolean;
  claudeAllTools: boolean;
  claudeChrome: boolean;
  claudeExtraTools: string;
  claudeDeniedTools: string;
  /** Cảnh báo khi một lần chạy im lặng quá số phút này; 0 = không cảnh báo. */
  stallMinutes: number;
  /** Cảnh báo khi agent gọi y hệt một thao tác quá số lần liên tiếp này; 0 = không cảnh báo. */
  loopRepeats: number;
  /** Provider nhận việc viết lại nội dung (nút viết lại ở các ô nhập); 0 = mặc định: Claude Code với model haiku. */
  rewriteProviderId: number;
  /** Model viết lại nội dung; chỉ có nghĩa khi đã chọn provider. */
  rewriteModel: string;
}

/** Kết nối tới bot Telegram. Token không bao giờ được backend trả về. */
export interface Telegram {
  enabled: boolean;
  hasToken: boolean;
  /** Gửi kèm nội dung: plan, câu hỏi, trả lời của agent, diff. */
  details: boolean;
  /** Báo cả khi agent tự bắt đầu chạy: theo lịch, tới giờ hẹn, tới lượt sau task khác. */
  starts: boolean;
  /** Giờ gửi tóm tắt trong ngày, dạng HH:MM theo giờ máy; rỗng là không gửi. */
  digestAt: string;
  botName: string;
  paired: boolean;
  userName: string;
  state: "off" | "connecting" | "ok" | "error";
  error: string;
  /** Mã ghép đôi đang chờ bạn gửi cho bot; null khi không có. */
  pairing: { code: string; link: string; expiresAt: string } | null;
}

export interface Status {
  running: number;
  queued: number;
  review: number;
  paused: string;
  tokensToday: number;
  dailyTokenCap: number;
}


export type ReportPeriod = "week" | "month" | "year";

/** Một dòng số liệu của báo cáo: cả kỳ, một ngày hoặc tháng trong kỳ, một project, một người nhận hoặc một model. */
export interface ReportRow {
  key: string;
  /** Tên đầy đủ của khoảng thời gian; chỉ có ở các dòng theo thời gian. */
  name?: string;
  created: number;
  done: number;
  doneOnTime: number;
  doneLate: number;
  discarded: number;
  /** Task còn mở ở cuối kỳ, hoặc lúc lập báo cáo nếu kỳ chưa hết. */
  open: number;
  overdue: number;
  /** Trung bình số giây từ lúc tạo tới lúc xong của các task xong trong kỳ. */
  leadSeconds: number;
  runs: number;
  runsOk: number;
  runsFailed: number;
  runsCanceled: number;
  chatTurns: number;
  inputTokens: number;
  outputTokens: number;
  cachedTokens: number;
  /** Token mới: vào (không tính cache) cộng ra. */
  tokens: number;
  cost: number;
  runSeconds: number;
  questions: number;
  plans: number;
  stalled: number;
  looping: number;
  caps: number;
}

export interface ReportTask {
  id: number;
  title: string;
  project: string;
  assignee: string;
  priority: Priority;
  status: TaskStatus;
  waitingFor: Task["waitingFor"];
  dueDate: string;
  createdAt: string;
  doneAt: string | null;
  leadSeconds: number;
  /** Xong sau hạn chót. */
  late: boolean;
  /** Số ngày đã quá hạn, với task chưa xong. */
  daysLate: number;
  tokens: number;
  cost: number;
}

export interface ReportProblem {
  at: string;
  kind: string;
  label: string;
  taskId: number | null;
  title: string;
  message: string;
}

export interface Report {
  period: {
    kind: ReportPeriod;
    label: string;
    /** Ngày đầu kỳ, YYYY-MM-DD. */
    date: string;
    from: string;
    to: string;
    /** Ngày đầu của kỳ liền trước và kỳ liền sau. */
    prev: string;
    next: string;
    /** Kỳ đang diễn ra. */
    current: boolean;
    prevLabel: string;
  };
  projectId: number;
  projectName: string;
  generatedAt: string;
  /** Thời điểm tính "còn mở" và "quá hạn". */
  asOf: string;
  summary: ReportRow;
  previous: ReportRow;
  buckets: ReportRow[];
  projects: ReportRow[];
  assignees: ReportRow[];
  models: ReportRow[];
  doneTasks: ReportTask[];
  overdueTasks: ReportTask[];
  problems: ReportProblem[];
}

export interface UsageTotals {
  runs: number;
  inputTokens: number;
  cachedTokens: number;
  outputTokens: number;
  cost: number;
}

export interface UsageGroup extends UsageTotals {
  day?: string;
  provider?: string;
  model?: string;
  taskId?: number;
  /** Dòng này là một phiên chat chứ không phải task. */
  chatId?: number;
  title?: string;
}

export interface Usage {
  days: number;
  today: UsageTotals;
  total: UsageTotals;
  byDay: UsageGroup[];
  byModel: UsageGroup[];
  byTask: UsageGroup[];
  dailyTokenCap: number;
  taskTokenCap: number;
}

export interface Activity {
  id: number;
  kind: string;
  taskId: number | null;
  message: string;
  createdAt: string;
}

/** Một trang nhật ký, mới nhất trước. */
export interface ActivityPage {
  activity: Activity[];
  /** Tổng số dòng nhật ký, ở mọi trang. */
  total: number;
  page: number;
  pageSize: number;
  pages: number;
}

/** Một dòng task của file Excel đang nhập: phần đã hiểu được và các lỗi của dòng. */
export interface ImportRow {
  /** Số dòng trong Excel. */
  line: number;
  title: string;
  /** Nội dung giao việc, đã cắt ngắn. */
  prompt: string;
  /** Nhãn người nhận; rỗng là chưa gán. */
  assignee: string;
  project: string;
  priority: Priority | "";
  startAt: string | null;
  dueDate: string;
  skills: string[];
  /** Giao cho agent hoặc cụm agent: kèm giờ bắt đầu thì tới giờ task tự chạy. */
  automated: boolean;
  errors: string[];
  /** Số các mục backlog mà task này được tạo ra từ đó; chỉ có ở task do agent đề xuất trong Chat. */
  backlog?: number[];
}

export interface ImportResult {
  file: string;
  sheet: string;
  rows: ImportRow[];
  valid: number;
  invalid: number;
  /** Cột có trong file mà workbench không nhập. */
  ignoredColumns: string[];
  /** Số task đã tạo; 0 khi chỉ xem trước. */
  created: number;
  firstId: number;
  lastId: number;
}

/** Một phiên chat với agent. */
export interface Chat {
  id: number;
  title: string;
  /** null: provider của phiên đã bị xóa, không nhắn tiếp được. */
  providerId: number | null;
  providerName: string;
  providerKind: Provider["kind"] | "";
  model: string;
  /** Mức effort của Claude Code; rỗng = mức mặc định của provider. */
  effort: string;
  projectId: number | null;
  projectName: string;
  /** Phiên được dùng tool của chính workbench (xem và làm việc với task, project…), trong các nhóm đang bật ở Cài đặt. */
  workbenchMcp: boolean;
  /** MCP server bạn chọn cho phiên, dùng bên cạnh tool của workbench. Có thể còn id của server đã bị xóa. */
  mcpIds: number[];
  /** Tool được chọn của từng server trong mcpIds; server không có ở đây thì phiên dùng mọi tool của nó. */
  mcpTools: ToolPick;
  status: "idle" | "running";
  /** Lỗi của lượt trả lời gần nhất; rỗng nếu lượt đó xong bình thường. */
  error: string;
  tokens: number;
  cost: number;
  /** Mức đầy ngữ cảnh của agent ở lần gọi model gần nhất: số token đang mang theo và sức chứa. 0 = chưa biết. */
  contextTokens: number;
  contextLimit: number;
  /** Agent đang giữ một phiên làm việc để nối tiếp, tức là có thứ để tóm gọn. */
  hasSession: boolean;
  createdAt: string;
  updatedAt: string;
}

/** Danh sách task agent đề xuất trong một tin nhắn, đã kiểm theo đúng quy tắc của nhập Excel. */
export interface ChatProposal {
  /** line là số thứ tự của task trong danh sách, tính từ 1. */
  rows: ImportRow[];
  valid: number;
  invalid: number;
  /** Khác rỗng: agent đưa danh sách không đọc được. */
  error: string;
}

export interface ChatCreated {
  /** Tin nhắn chứa danh sách đề xuất mà các task này được tạo từ đó. */
  messageId: number;
  tasks: { line: number; id: number; title: string }[];
}

export interface ChatMessage {
  id: number;
  chatId: number;
  kind: "user" | "text" | "tool" | "tool_result" | "system" | "error" | "tasks_created" | "compact";
  content: string;
  /** Tên các file đính kèm (tin nhắn của bạn). */
  files: string[];
  createdAt: string;
  proposal?: ChatProposal;
  created?: ChatCreated;
}

export interface ChatFile {
  name: string;
  /** Nội dung file dạng base64. */
  data: string;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    // Backend chỉ nhận thay đổi dạng JSON (chống request giả từ trang web khác), nên luôn gửi body JSON.
    res = await fetch(path, method === "GET" ? undefined : {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body ?? {}),
    });
  } catch {
    throw new Error("Không kết nối được tới backend workbench.");
  }
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    throw new Error(data?.error ?? `Lỗi ${res.status}`);
  }
  return data as T;
}

const get = <T,>(path: string) => request<T>("GET", path);

const reportQuery = (period: ReportPeriod, date: string, project: number) =>
  new URLSearchParams({ period, ...(date ? { date } : {}), ...(project ? { project: String(project) } : {}) }).toString();

export const api = {
  status: () => get<Status>("/api/status"),

  tasks: () => get<{ tasks: Task[] }>("/api/tasks").then((d) => d.tasks),
  /** Một trang task theo bộ lọc; query là query string gồm bộ lọc, sort, dir, page, pageSize. */
  searchTasks: (query: string) => get<TaskPage>(`/api/tasks/search?${query}`),
  /** Địa chỉ tải file Excel gồm mọi task khớp bộ lọc. */
  exportTasksUrl: (query: string) => `/api/tasks/export?${query}`,
  /** Địa chỉ tải file Excel mẫu để điền task rồi nhập vào. */
  importTemplateUrl: "/api/tasks/import-template",
  /** Nhập task từ file Excel; data là nội dung file dạng base64. dryRun là chỉ kiểm tra để xem trước, chưa tạo task. */
  importTasks: (file: { name: string; data: string }, dryRun: boolean) => request<ImportResult>("POST", "/api/tasks/import", { ...file, dryRun }),
  /** limit phiên vừa hoạt động nhất, kèm tổng số phiên đang có. */
  chats: (limit: number) => get<{ chats: Chat[]; total: number }>(`/api/chats?limit=${limit}`),
  createChat: (input: { providerId: number; model: string; effort: string; projectId: number; workbenchMcp: boolean; mcpIds: number[]; mcpTools: ToolPick }) =>
    request<Chat>("POST", "/api/chats", input),
  /** Phiên và các tin nhắn có id lớn hơn after. */
  chat: (id: number, after = 0) => get<{ chat: Chat; messages: ChatMessage[] }>(`/api/chats/${id}?after=${after}`),
  updateChat: (id: number, patch: { title?: string; model?: string; effort?: string; workbenchMcp?: boolean; mcpIds?: number[]; mcpTools?: ToolPick }) =>
    request<Chat>("PATCH", `/api/chats/${id}`, patch),
  deleteChat: (id: number) => request<{ ok: boolean }>("DELETE", `/api/chats/${id}`),
  /** Gửi tin nhắn; finalize là nhờ agent chốt danh sách task theo mẫu của workbench. */
  sendChat: (id: number, input: { text: string; files: ChatFile[]; finalize?: boolean }) =>
    request<ChatMessage>("POST", `/api/chats/${id}/messages`, input),
  stopChat: (id: number) => request<{ stopped: boolean }>("POST", `/api/chats/${id}/stop`),
  /** Nhờ agent tóm gọn ngữ cảnh của phiên; chạy ở nền như một lượt trả lời. */
  compactChat: (id: number) => request<Chat>("POST", `/api/chats/${id}/compact`),
  /** Tạo các task được chọn (theo số thứ tự) từ danh sách đề xuất ở một tin nhắn. */
  createChatTasks: (id: number, messageId: number, lines: number[]) => request<ChatMessage>("POST", `/api/chats/${id}/tasks`, { messageId, lines }),
  chatFileUrl: (id: number, name: string) => `/api/chats/${id}/files/${encodeURIComponent(name)}`,
  task: (id: number) => get<TaskDetail>(`/api/tasks/${id}`),
  /** Tạo task ở phase status. Với task giao cho agent hoặc cụm agent: "todo" là chưa chạy, "doing" là chạy ngay. */
  /** files: hình, PDF, file .txt, file Word .docx đính kèm theo đề bài; lưu thành lời trao đổi đầu tiên của task. */
  createTask: (
    input: TaskInput & { dependsOn: number[]; continueFrom?: number; continueCompact?: boolean; status: ManualStatus; backlogIds?: number[]; files?: ChatFile[] },
  ) => request<Task>("POST", "/api/tasks", input),
  /** Sửa task. Kèm status để chuyển trạng thái task bạn tự làm; kèm run để giao luôn cho agent. */
  /**
   * continueFrom: task mà task này nối tiếp phiên (0 = phiên mới); task đó tự được thêm vào dependsOn.
   * continueCompact: tóm gọn bản sao phiên đó trước khi làm; chỉ bật được khi đang nối tiếp phiên.
   */
  updateTask: (
    id: number,
    patch: Partial<TaskInput> & { status?: ManualStatus; run?: boolean; dependsOn?: number[]; continueFrom?: number; continueCompact?: boolean },
  ) =>
    request<TaskDetail>("PATCH", `/api/tasks/${id}`, patch),
  approvePlan: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/approve-plan`),
  /** Mở thư mục của task bằng trình quản lý file của máy: thư mục dự án, hoặc worktree riêng mà task cũ còn giữ. */
  openTaskFolder: (id: number, worktree: boolean) => request<{ path: string }>("POST", `/api/tasks/${id}/open`, { worktree }),
  deleteTask: (id: number) => request<unknown>("DELETE", `/api/tasks/${id}`),
  /** Xóa nhiều task một lần; task không xóa được thì để nguyên và được báo lại. */
  deleteTasks: (ids: number[]) => request<BulkDeleteResult>("POST", "/api/tasks/delete", { ids }),
  runTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/run`),
  /** Chạy tiếp bằng phiên mới sau khi phiên cũ của agent không còn; recap = tóm tắt cuộc trao đổi đã lưu trước khi chạy. */
  runFresh: (id: number, recap: boolean) => request<TaskDetail>("POST", `/api/tasks/${id}/run-fresh`, { recap }),
  cancelTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/cancel`),
  /** Nhờ agent tóm gọn phiên làm việc của task; task tạm ở trạng thái đang chạy rồi về lại trạng thái cũ. */
  compactTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/compact`),
  acceptTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/accept`),
  reopenTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/reopen`),
  undoReopenTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/undo-reopen`),
  discardTask: (id: number) => request<TaskDetail>("POST", `/api/tasks/${id}/discard`),
  comment: (id: number, body: string, run: boolean, files: ChatFile[] = []) =>
    request<TaskDetail>("POST", `/api/tasks/${id}/comments`, { body, run, files }),
  taskFileUrl: (id: number, name: string) => `/api/tasks/${id}/files/${encodeURIComponent(name)}`,
  diff: (id: number) => get<Diff>(`/api/tasks/${id}/diff`),

  /** Mọi mục backlog, kể cả mục đã đánh dấu xong; mục mới ghi đứng trước. */
  backlog: () => get<{ items: BacklogItem[] }>("/api/backlog?done=1").then((d) => d.items),
  /** Ghi một mục mới; projectId bằng 0 là không gắn project. */
  createBacklogItem: (content: string, projectId: number) => request<BacklogItem>("POST", "/api/backlog", { content, projectId }),
  updateBacklogItem: (id: number, patch: { content?: string; projectId?: number; done?: boolean }) => request<BacklogItem>("PATCH", `/api/backlog/${id}`, patch),
  deleteBacklogItem: (id: number) => request<unknown>("DELETE", `/api/backlog/${id}`),

  projects: () => get<{ projects: Project[] }>("/api/projects").then((d) => d.projects),
  createProject: (input: { name: string; repoPath: string }) => request<Project>("POST", "/api/projects", input),
  deleteProject: (id: number) => request<unknown>("DELETE", `/api/projects/${id}`),
  openProjectFolder: (id: number) => request<{ path: string }>("POST", `/api/projects/${id}/open`),
  openProjectInVSCode: (id: number) => request<{ path: string }>("POST", `/api/projects/${id}/open-vscode`),
  /** Mở phiên Claude Code của task (hoặc của phiên chat) trong một cửa sổ lệnh trên máy; trả về thư mục đã mở. */
  openTaskSession: (id: number) => request<{ path: string }>("POST", `/api/tasks/${id}/open-session`),
  openChatSession: (id: number) => request<{ path: string }>("POST", `/api/chats/${id}/open-session`),
  openLogFolder: () => request<{ path: string }>("POST", "/api/logs/open"),

  mcpInfo: () => get<McpInfo>("/api/mcp-info"),
  setMcpGroups: (groups: string[]) => request<McpInfo>("PUT", "/api/mcp-groups", { groups }),
  mcpServers: () => get<{ servers: McpServer[] }>("/api/mcp-servers").then((d) => d.servers),
  createMcp: (input: McpInput) => request<McpServer>("POST", "/api/mcp-servers", input),
  updateMcp: (id: number, input: McpInput) => request<McpServer>("PUT", `/api/mcp-servers/${id}`, input),
  deleteMcp: (id: number) => request<unknown>("DELETE", `/api/mcp-servers/${id}`),
  /** Workbench nối tới server, hỏi nó có những tool nào và nhớ lại danh sách. */
  refreshMcpTools: (id: number) => request<McpServer>("POST", `/api/mcp-servers/${id}/tools`),

  skills: () => get<{ skills: Skill[] }>("/api/skills").then((d) => d.skills),
  skill: (name: string) => get<Skill>(`/api/skills/${name}`),
  createSkill: (input: { name: string; description: string; body: string }) => request<Skill>("POST", "/api/skills", input),
  updateSkill: (name: string, input: { description: string; body: string }) => request<Skill>("PUT", `/api/skills/${name}`, input),
  deleteSkill: (name: string) => request<unknown>("DELETE", `/api/skills/${name}`),
  /** Skill cá nhân của Claude Code trên máy này mà thư viện có thể nhập. */
  skillImports: () => get<{ skills: Skill[]; source: string }>("/api/skill-imports"),
  importSkills: (names: string[]) => request<{ skills: Skill[] }>("POST", "/api/skill-imports", { names }),

  providers: () => get<{ providers: Provider[] }>("/api/providers").then((d) => d.providers),
  createProvider: (input: ProviderInput) => request<Provider>("POST", "/api/providers", input),
  updateProvider: (id: number, input: ProviderInput) => request<Provider>("PUT", `/api/providers/${id}`, input),
  deleteProvider: (id: number) => request<unknown>("DELETE", `/api/providers/${id}`),
  testProvider: (id: number, model: string) => request<ProbeResult>("POST", `/api/providers/${id}/test`, { model }),

  crews: () => get<CrewList>("/api/crews"),
  crewRuntime: () => get<CrewRuntime>("/api/crews/runtime"),
  installCrewRuntime: () => request<CrewRuntime>("POST", "/api/crews/runtime/install"),
  createCrew: (input: CrewInput) => request<Crew>("POST", "/api/crews", input),
  updateCrew: (id: number, input: CrewInput) => request<Crew>("PUT", `/api/crews/${id}`, input),
  deleteCrew: (id: number) => request<unknown>("DELETE", `/api/crews/${id}`),

  taskTemplates: () => get<{ templates: TaskTemplate[] }>("/api/task-templates").then((d) => d.templates),
  createTaskTemplate: (input: TemplateFields & { name: string }) => request<TaskTemplate>("POST", "/api/task-templates", input),
  updateTaskTemplate: (id: number, input: TemplateFields & { name: string }) => request<TaskTemplate>("PUT", `/api/task-templates/${id}`, input),
  deleteTaskTemplate: (id: number) => request<unknown>("DELETE", `/api/task-templates/${id}`),
  /** Tạo một task mới từ mẫu, ở Cần làm. choice thay cho project, người nhận, ưu tiên của mẫu; run là cho chạy luôn. */
  createTaskFromTemplate: (id: number, choice?: TaskChoice, run = false) => request<Task>("POST", `/api/task-templates/${id}/tasks`, { ...choice, run }),
  taskChains: () => get<{ chains: TaskChain[] }>("/api/task-chains").then((d) => d.chains),
  createTaskChain: (input: ChainInput) => request<TaskChain>("POST", "/api/task-chains", input),
  updateTaskChain: (id: number, input: ChainInput) => request<TaskChain>("PUT", `/api/task-chains/${id}`, input),
  deleteTaskChain: (id: number) => request<unknown>("DELETE", `/api/task-chains/${id}`),
  /** Tạo mỗi bước của chuỗi một task ở Cần làm; run là cho chạy luôn (bước sau tự chạy khi bước trước xong). choice
   * thay cho lựa chọn chung đã lưu trong chuỗi, chỉ ở lần tạo này. */
  createTasksFromChain: (id: number, run: boolean, choice?: TaskChoice) =>
    request<{ tasks: Task[] }>("POST", `/api/task-chains/${id}/tasks`, { ...choice, run }).then((d) => d.tasks),
  schedules: () => get<{ schedules: Schedule[] }>("/api/schedules").then((d) => d.schedules),
  createSchedule: (input: ScheduleInput) => request<Schedule>("POST", "/api/schedules", input),
  updateSchedule: (id: number, input: ScheduleInput) => request<Schedule>("PUT", `/api/schedules/${id}`, input),
  deleteSchedule: (id: number) => request<unknown>("DELETE", `/api/schedules/${id}`),
  runSchedule: (id: number) => request<Task>("POST", `/api/schedules/${id}/run`),

  usage: (days: number) => get<Usage>(`/api/usage?days=${days}`),
  /** Báo cáo của một kỳ. date là một ngày bất kỳ trong kỳ (YYYY-MM-DD), rỗng là kỳ đang diễn ra; project 0 là mọi project. */
  report: (period: ReportPeriod, date: string, project: number) => get<Report>(`/api/reports?${reportQuery(period, date, project)}`),
  /** Địa chỉ tải báo cáo của kỳ dưới dạng file Excel, mỗi phần một sheet. */
  exportReportUrl: (period: ReportPeriod, date: string, project: number) => `/api/reports/export?${reportQuery(period, date, project)}`,
  activity: (page: number, pageSize: number) => get<ActivityPage>(`/api/activity?page=${page}&pageSize=${pageSize}`),
  telegram: () => get<Telegram>("/api/telegram"),
  /** Token rỗng là giữ token đang lưu. */
  saveTelegram: (input: { token: string; enabled: boolean; details: boolean; starts: boolean; digestAt: string }) => request<Telegram>("PUT", "/api/telegram", input),
  removeTelegram: () => request<Telegram>("DELETE", "/api/telegram"),
  pairTelegram: () => request<Telegram>("POST", "/api/telegram/pair"),
  unpairTelegram: () => request<Telegram>("POST", "/api/telegram/unpair"),
  testTelegram: () => request<Telegram>("POST", "/api/telegram/test"),
  settings: () => get<Settings>("/api/settings"),
  saveSettings: (input: Settings) => request<Settings>("PUT", "/api/settings", input),
  /** Viết lại một đoạn nội dung đang gõ cho rõ, gọn bằng model chọn ở Cài đặt. */
  rewrite: (text: string) => request<{ text: string; provider: string; model: string }>("POST", "/api/rewrite", { text }),
};
