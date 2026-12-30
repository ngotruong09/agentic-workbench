import { useEffect, useState } from "react";
import { api, type BacklogItem, type BulkDeleteResult, type ManualStatus, type Task, type TaskStatus } from "../api";
import { BacklogColumn } from "../Backlog";
import { OpenSession } from "../OpenSession";
import { BulkDeleteBar, BulkDeleteReport, fold, useSelection } from "../BulkDelete";
import { TaskDialog } from "../TaskDialog";
import {
  Avatar,
  ErrorText,
  Icon,
  PRIORITY_LABELS,
  STATUS_LABELS,
  StatusPill,
  assigneeLabel,
  automated,
  dueInfo,
  message,
  num,
  RunProgress,
  usePoll,
  useStored,
  when,
} from "../ui";

type ColumnKey = "todo" | "doing" | "review" | "done";

const COLUMNS: { key: ColumnKey; title: string; hint: string; statuses: TaskStatus[] }[] = [
  { key: "todo", title: "Cần làm", hint: "Chưa ai bắt đầu (agent chưa chạy), agent chạy lỗi, hoặc task bị rút khỏi hàng chờ.", statuses: ["todo", "failed", "canceled"] },
  { key: "doing", title: "Đang làm", hint: "Bạn đang làm, hoặc agent đang chờ lượt, đang chạy.", statuses: ["doing", "queued", "running"] },
  { key: "review", title: "Chờ duyệt", hint: "Việc đang chờ bạn: duyệt kết quả, duyệt plan, trả lời agent, hoặc agent vừa bị bạn dừng.", statuses: ["review", "waiting"] },
  { key: "done", title: "Xong", hint: "", statuses: ["done", "discarded"] },
];

const OPEN = new Set<TaskStatus>(["todo", "doing", "queued", "running", "review", "waiting"]);
const RANK = { high: 2, normal: 1, low: 0 };
const DONE_PAGE = 15;

/** Việc sẽ xảy ra khi thả một thẻ vào một cột. */
type Drop =
  | { kind: "none" }
  | { kind: "status"; status: ManualStatus }
  | { kind: "run" }
  | { kind: "cancel" }
  | { kind: "reopen" }
  | { kind: "undo-reopen" }
  | { kind: "assign" }
  | { kind: "deny"; reason: string };

function columnOf(task: Task): ColumnKey {
  return COLUMNS.find((c) => c.statuses.includes(task.status))?.key ?? "todo";
}

function dropAction(task: Task, column: ColumnKey): Drop {
  if (columnOf(task) === column) return { kind: "none" };
  const deny = (reason: string): Drop => ({ kind: "deny", reason });

  if (automated(task)) {
    // Task đã bỏ cũng chỉ đi được một đường: về Chờ duyệt, cho lúc bỏ nhầm hoặc đổi ý.
    if (task.status === "discarded") {
      return column === "review" ? { kind: "reopen" } : deny("Task đã bỏ. Kéo về “Chờ duyệt” nếu muốn mở lại.");
    }
    if (task.status === "done") {
      // Task đã xong chỉ đi được một đường: về Chờ duyệt, để xem lại hoặc nhờ agent sửa thêm rồi nhận kết quả lần nữa.
      return column === "review" ? { kind: "reopen" } : deny("Task đã xong. Kéo về “Chờ duyệt” nếu muốn mở lại.");
    }
    if (task.status === "waiting") {
      return deny(task.waitingFor === "plan" ? "Mở task để duyệt plan hoặc góp ý cho agent." : "Mở task để trả lời câu hỏi của agent.");
    }
    switch (column) {
      case "doing":
        return { kind: "run" };
      case "todo":
        if (task.status === "queued") return { kind: "cancel" };
        if (task.status === "running") return deny("Agent đang chạy. Mở task để dừng agent.");
        return deny("Mở task để bỏ kết quả, hoặc viết bình luận để agent sửa thêm.");
      case "review":
        return deny("Task tự vào cột này khi agent chạy xong.");
      case "done":
        // Task vừa mở lại mà agent chưa chạy thêm: kéo về Xong là hoàn tác, vì không có kết quả mới nào cần xem.
        if (task.status === "review" && task.reopened) return { kind: "undo-reopen" };
        return deny(
          task.status === "review" ? "Mở task để xem diff rồi nhận kết quả." : "Task của agent chỉ xong khi bạn nhận kết quả của nó.",
        );
    }
  }

  if (!["todo", "doing", "review", "done"].includes(task.status)) return deny("Task ở trạng thái cũ, không chuyển được. Mở task để xem.");
  switch (column) {
    case "todo":
      return { kind: "status", status: "todo" };
    case "doing":
      return task.assignee === "" ? { kind: "assign" } : { kind: "status", status: "doing" };
    case "review":
      return { kind: "status", status: "review" };
    case "done":
      return { kind: "status", status: "done" };
  }
}

const NO_FILTER = { q: "", project: 0, who: "all", priority: "all", discarded: false, running: false };
const NO_COLUMN_SEARCH: Record<ColumnKey, string> = { todo: "", doing: "", review: "", done: "" };

/** Mọi chữ của một thẻ task mà ô tìm trong cột dò tới, đã bỏ dấu và viết thường. */
function searchText(t: Task) {
  return fold(`#${t.id} ${t.title} ${t.prompt} ${assigneeLabel(t)} ${t.projectName} ${STATUS_LABELS[t.status]} ${PRIORITY_LABELS[t.priority]} ${t.skills.join(" ")}`);
}

/** Lọc task theo chữ gõ ở ô tìm của cột: mọi từ đã gõ đều phải có trong thẻ, không phân biệt dấu và hoa thường. */
function searchIn(list: Task[], query: string) {
  const words = fold(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return list;
  return list.filter((t) => {
    const text = searchText(t);
    return words.every((w) => text.includes(w));
  });
}

export default function TasksPage() {
  const tasks = usePoll(api.tasks, 2500);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);

  const [filter, setFilter] = useStored("workbench.taskFilter", NO_FILTER);
  const backlog = usePoll(api.backlog, 5000);
  const [dialog, setDialog] = useState<{ task: Task | null; starting?: boolean; backlog?: { items: BacklogItem[]; phase: ManualStatus } } | null>(null);
  const [dragging, setDragging] = useState<Task | null>(null);
  /** Các mục backlog đang được kéo sang một cột task. */
  const [draggingItems, setDraggingItems] = useState<BacklogItem[] | null>(null);
  const [over, setOver] = useState<ColumnKey | "backlog" | null>(null);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [doneShown, setDoneShown] = useState(DONE_PAGE);
  const [columnSearch, setColumnSearch] = useStored("workbench.taskColumnSearch", NO_COLUMN_SEARCH);
  const selection = useSelection();
  const [deleted, setDeleted] = useState<BulkDeleteResult | null>(null);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 7000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const all = tasks.data ?? [];
  const q = filter.q.trim().toLowerCase();
  const matched = all.filter((t) => {
    if (t.status === "discarded" && !filter.discarded) return false;
    if (filter.project !== 0 && t.projectId !== filter.project) return false;
    if (filter.who !== "all" && t.assignee !== filter.who) return false;
    if (filter.priority !== "all" && t.priority !== filter.priority) return false;
    if (q && !`#${t.id} ${t.title} ${t.prompt}`.toLowerCase().includes(q)) return false;
    return true;
  });
  // Nút "Agent đang chạy" đếm trong các task khớp những bộ lọc còn lại, nên số trên nút đúng bằng số thẻ sẽ hiện khi bấm.
  const running = matched.filter((t) => t.status === "running");
  const visible = filter.running ? running : matched;
  const filtered = JSON.stringify({ ...filter, discarded: false }) !== JSON.stringify(NO_FILTER);
  // Task đã tick vẫn được tính dù đang bị bộ lọc ẩn đi; task không còn tồn tại thì tự rời danh sách chọn.
  const chosen = all.filter((t) => selection.ids.has(t.id)).map((t) => t.id);

  function cards(column: ColumnKey) {
    const list = visible.filter((t) => columnOf(t) === column);
    const recent = (a: Task, b: Task) => b.updatedAt.localeCompare(a.updatedAt);
    if (column === "done") return list.sort(recent);
    // Ưu tiên cao trước; rồi task có hạn (hạn gần trước); rồi task vừa cập nhật.
    return list.sort(
      (a, b) => RANK[b.priority] - RANK[a.priority] || (a.dueDate || "9999").localeCompare(b.dueDate || "9999") || recent(a, b),
    );
  }

  async function drop(column: ColumnKey) {
    const task = dragging;
    const items = draggingItems;
    setDragging(null);
    setDraggingItems(null);
    setOver(null);
    if (items) {
      // Mục backlog không tự thành task: thả vào Cần làm hoặc Đang làm là mở hộp thoại task điền sẵn nội dung.
      setError("");
      if (column === "todo" || column === "doing") {
        setNotice("");
        setDialog({ task: null, backlog: { items, phase: column } });
      } else {
        setNotice("Mục backlog chỉ kéo được sang “Cần làm” hoặc “Đang làm” để tạo task. “Chờ duyệt” và “Xong” là kết quả của việc làm task.");
      }
      return;
    }
    if (!task) return;
    const action = dropAction(task, column);
    setError("");
    setNotice("");
    try {
      switch (action.kind) {
        case "none":
          return;
        case "deny":
          setNotice(`#${task.id}: ${action.reason}`);
          return;
        case "assign":
          setDialog({ task, starting: true });
          return;
        case "status":
          await api.updateTask(task.id, { status: action.status });
          break;
        case "run":
          await api.runTask(task.id);
          break;
        case "cancel":
          await api.cancelTask(task.id);
          break;
        case "reopen":
          await api.reopenTask(task.id);
          await tasks.reload();
          setNotice(
            task.status === "discarded"
              ? `#${task.id}: Đã mở lại task đã bỏ, task về “Chờ duyệt”. Agent chưa chạy gì.`
              : `#${task.id}: Đã mở lại. Agent chưa chạy gì: mở task, viết bình luận rồi bấm “Gửi và chạy tiếp” nếu muốn agent sửa thêm. Lỡ tay thì kéo thẻ về lại “Xong”.`,
          );
          return;
        case "undo-reopen":
          await api.undoReopenTask(task.id);
          await tasks.reload();
          setNotice(`#${task.id}: Đã đưa về “Xong” như trước khi mở lại.`);
          return;
      }
      await tasks.reload();
    } catch (err) {
      setError(`#${task.id}: ${message(err)}`);
    }
  }

  return (
    <div className="stack">
      <div className="toolbar">
        <button type="button" onClick={() => setDialog({ task: null })}>
          <Icon name="plus" size={16} />
          Task mới
        </button>
        <label className="search">
          <span className="sr-only">Tìm task</span>
          <Icon name="search" size={16} />
          <input
            type="search"
            value={filter.q}
            onChange={(e) => setFilter({ ...filter, q: e.target.value })}
            placeholder="Tìm theo tiêu đề, nội dung hoặc #số"
          />
        </label>
        <label className="inline">
          Project
          <select value={filter.project} onChange={(e) => setFilter({ ...filter, project: Number(e.target.value) })}>
            <option value={0}>Tất cả</option>
            {projects.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label className="inline">
          Người nhận
          <select value={filter.who} onChange={(e) => setFilter({ ...filter, who: e.target.value })}>
            <option value="all">Tất cả</option>
            <option value="">Chưa gán</option>
            <option value="me">Tôi</option>
            <option value="agent">Agent</option>
            <option value="crew">Cụm agent</option>
          </select>
        </label>
        <label className="inline">
          Ưu tiên
          <select value={filter.priority} onChange={(e) => setFilter({ ...filter, priority: e.target.value })}>
            <option value="all">Tất cả</option>
            {(["high", "normal", "low"] as const).map((p) => (
              <option key={p} value={p}>
                {PRIORITY_LABELS[p]}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          className="preset"
          aria-pressed={filter.running}
          title={filter.running ? "Đang chỉ hiện task mà agent đang chạy. Bấm để hiện lại mọi task." : "Chỉ hiện các task mà agent đang chạy"}
          onClick={() => setFilter({ ...filter, running: !filter.running })}
        >
          <span className={running.length > 0 ? "dot dot-live" : "dot"} aria-hidden="true" />
          Agent đang chạy ({running.length})
        </button>
        <label className="check">
          <input type="checkbox" checked={filter.discarded} onChange={(e) => setFilter({ ...filter, discarded: e.target.checked })} />
          Hiện task đã bỏ
        </label>
        {filtered && (
          <button type="button" className="ghost" onClick={() => setFilter({ ...NO_FILTER, discarded: filter.discarded })}>
            Xóa bộ lọc
          </button>
        )}
      </div>

      <ErrorText>{tasks.error || error}</ErrorText>
      <BulkDeleteReport result={deleted} onClose={() => setDeleted(null)} />
      <BulkDeleteBar
        ids={chosen}
        onClear={selection.clear}
        onDone={(result) => {
          setDeleted(result);
          selection.clear();
          void tasks.reload();
        }}
      />
      <p className="muted small" role="status">
        {notice ||
          (tasks.data === null && !tasks.error
            ? "Đang tải…"
            : all.length === 0
              ? "Chưa có task nào. Bấm “Task mới” để thêm việc vào danh mục, hoặc ghi ý tưởng vào cột Backlog trước."
              : "Backlog là nơi ghi ý tưởng chưa thành task. Task ở cột “Cần làm” chưa chạy. Kéo task của agent sang “Đang làm” là cho agent chạy; task có giờ bắt đầu thì tự chuyển khi tới giờ. Bấm vào thẻ để xem chi tiết.")}
      </p>

      <div className="board">
        <BacklogColumn
          items={backlog.data}
          error={backlog.error}
          projects={projects.data ?? []}
          projectFilter={filter.project}
          q={filter.q}
          over={over === "backlog"}
          onOver={(on) => setOver(on ? "backlog" : null)}
          taskDragging={dragging !== null}
          onTaskDropped={() => {
            const task = dragging;
            setDragging(null);
            setOver(null);
            if (task) setNotice(`#${task.id}: task không kéo về Backlog được. Backlog chỉ chứa ý tưởng chưa thành task; muốn bỏ task thì mở task ra.`);
          }}
          onDrag={setDraggingItems}
          onMakeTask={(items) => setDialog({ task: null, backlog: { items, phase: "todo" } })}
          onChanged={() => void backlog.reload()}
        />
        {COLUMNS.map((col) => {
          const inColumn = cards(col.key);
          const query = columnSearch[col.key] ?? "";
          const list = searchIn(inColumn, query);
          const shown = col.key === "done" ? list.slice(0, doneShown) : list;
          const picked = shown.filter((t) => selection.ids.has(t.id)).length;
          return (
            <section
              key={col.key}
              className={`col col-${col.key}${over === col.key ? " col-over" : ""}`}
              aria-labelledby={`col-${col.key}`}
              onDragOver={(e) => {
                if (!dragging && !draggingItems) return;
                e.preventDefault();
                setOver(col.key);
              }}
              onDragLeave={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(null);
              }}
              onDrop={(e) => {
                e.preventDefault();
                void drop(col.key);
              }}
            >
              <h2 id={`col-${col.key}`} title={col.hint}>
                <span className="col-dot" aria-hidden="true" />
                {col.title}
                <span className="count">
                  {list.length < inColumn.length ? `${list.length} / ${inColumn.length}` : inColumn.length}
                  <span className="sr-only"> task</span>
                </span>
              </h2>
              <div className="col-tools">
                <input
                  type="search"
                  className="col-search"
                  value={query}
                  onChange={(e) => setColumnSearch({ ...columnSearch, [col.key]: e.target.value })}
                  placeholder="Tìm trong cột"
                  aria-label={`Tìm trong cột ${col.title}`}
                  title="Tìm theo số task, tiêu đề, nội dung, người nhận, project. Gõ không dấu cũng được."
                />
                <label className="col-all" title="Chọn hoặc bỏ chọn mọi task đang hiện trong cột này">
                  <input
                    type="checkbox"
                    checked={shown.length > 0 && picked === shown.length}
                    ref={(el) => {
                      if (el) el.indeterminate = picked > 0 && picked < shown.length;
                    }}
                    disabled={shown.length === 0}
                    onChange={(e) =>
                      selection.set(
                        shown.map((t) => t.id),
                        e.target.checked,
                      )
                    }
                  />
                  <span className="sr-only">Chọn mọi task đang hiện trong cột {col.title}</span>
                </label>
              </div>
              <ul className="list">
                {shown.map((task) => (
                  <li key={task.id}>
                    <TaskCard
                      task={task}
                      selected={selection.ids.has(task.id)}
                      onSelect={(on) => selection.set([task.id], on)}
                      onDragStart={() => setDragging(task)}
                      onDragEnd={() => (setDragging(null), setOver(null))}
                      onNote={(ok, text) => (ok ? (setError(""), setNotice(`#${task.id}: ${text}`)) : (setNotice(""), setError(`#${task.id}: ${text}`)))}
                    />
                  </li>
                ))}
              </ul>
              {list.length === 0 && (
                <p className="col-empty">
                  {inColumn.length > 0
                    ? "Không có task khớp chữ đang tìm trong cột này."
                    : all.length > 0 && visible.length === 0
                      ? "Không có task khớp bộ lọc."
                      : "Chưa có task nào ở đây."}
                </p>
              )}
              {shown.length < list.length && (
                <button type="button" className="ghost" onClick={() => setDoneShown(doneShown + 50)}>
                  Hiện thêm {Math.min(50, list.length - shown.length)} task
                </button>
              )}
            </section>
          );
        })}
      </div>

      {dialog && (
        <TaskDialog
          key={dialog.task?.id ?? "new"}
          task={dialog.task}
          starting={dialog.starting}
          backlog={dialog.backlog}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          openTasks={all.filter((t) => OPEN.has(t.status))}
          allTasks={all}
          onClose={() => setDialog(null)}
          onSaved={() => {
            void tasks.reload();
            void backlog.reload();
          }}
        />
      )}
    </div>
  );
}

function TaskCard(props: {
  task: Task;
  selected: boolean;
  onSelect: (on: boolean) => void;
  onDragStart: () => void;
  onDragEnd: () => void;
  onNote: (ok: boolean, text: string) => void;
}) {
  const { task } = props;
  // Task của agent Claude Code đã chạy thì có phiên để mở lại trong cửa sổ lệnh.
  const session = task.assignee === "agent" && task.claudeSession;
  return (
    <div className={`tcard-box${props.selected ? " tcard-selected" : ""}${session ? " tcard-has-session" : ""}`}>
      {/* Ô tick nằm ngoài đường dẫn của thẻ, để bấm chọn không mở trang chi tiết. */}
      <input
        type="checkbox"
        className="tcard-check"
        checked={props.selected}
        onChange={(e) => props.onSelect(e.target.checked)}
        aria-label={`Chọn task #${task.id} ${task.title}`}
        title="Chọn task này"
      />
      {/* Nút mở phiên cũng nằm ngoài đường dẫn của thẻ, cạnh ô tick. */}
      {session && (
        <OpenSession
          open={() => api.openTaskSession(task.id)}
          disabled={task.status === "queued" || task.status === "running"}
          why="Agent đang chạy task này. Chờ agent chạy xong rồi mở phiên."
          onNote={props.onNote}
        />
      )}
      <TaskCardLink task={task} onDragStart={props.onDragStart} onDragEnd={props.onDragEnd} />
    </div>
  );
}

function TaskCardLink(props: { task: Task; onDragStart: () => void; onDragEnd: () => void }) {
  const { task } = props;
  const due = dueInfo(task);
  // Cột đã nói lên trạng thái; chỉ hiện nhãn khi nó cho biết thêm điều gì.
  const showPill = ["queued", "running", "waiting", "failed", "canceled", "discarded"].includes(task.status);
  // Giờ bắt đầu chỉ còn ý nghĩa khi task chưa bắt đầu.
  const start = task.status === "todo" && task.startAt ? when(task.startAt) : null;
  const chips = task.projectName !== "" || task.priority !== "normal" || due !== null || start !== null || task.tokens > 0;
  const waitsFor = (task.status === "todo" || task.status === "queued") && task.blockedBy.length > 0;
  return (
    <a
      className="tcard"
      href={`#/tasks/${task.id}`}
      draggable
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", `#${task.id} ${task.title}`);
        props.onDragStart();
      }}
      onDragEnd={props.onDragEnd}
    >
      <span className="tcard-top">
        <span className="tcard-id">#{task.id}</span>
        {showPill && <StatusPill status={task.status} waitingFor={task.waitingFor} />}
      </span>
      <span className="tcard-title">{task.title}</span>
      <span className="tcard-who">
        <Avatar assignee={task.assignee} />
        <span className={task.assignee === "" ? "muted" : undefined}>{assigneeLabel(task)}</span>
      </span>
      {chips && (
        <span className="chips">
          {task.projectName && <span className="chip">{task.projectName}</span>}
          {task.priority === "high" && (
            <span className="chip chip-high">
              <Icon name="up" size={11} />
              Ưu tiên cao
            </span>
          )}
          {task.priority === "low" && (
            <span className="chip">
              <Icon name="down" size={11} />
              Ưu tiên thấp
            </span>
          )}
          {start && (
            <span className="chip">
              <Icon name="calendar" size={11} />
              Bắt đầu {start}
            </span>
          )}
          {due && (
            <span className={due.overdue ? "chip chip-danger" : "chip"}>
              <Icon name="clock" size={11} />
              {due.overdue ? `Quá hạn ${due.text}` : `Hạn ${due.text}`}
            </span>
          )}
          {task.tokens > 0 && <span className="chip chip-plain">{num(task.tokens)} token</span>}
        </span>
      )}
      {waitsFor && <span className="muted small">Chạy sau task {task.blockedBy.map((id) => `#${id}`).join(", ")}</span>}
      {task.progress && <RunProgress progress={task.progress} compact />}
      {task.error && <span className="error small tcard-error">{task.error}</span>}
    </a>
  );
}
