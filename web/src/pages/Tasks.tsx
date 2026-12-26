import { useEffect, useState } from "react";
import { api, type ManualStatus, type Task, type TaskStatus } from "../api";
import { TaskDialog } from "../TaskDialog";
import { Avatar, ErrorText, Icon, PRIORITY_LABELS, StatusPill, assigneeLabel, automated, dueInfo, message, num, usePoll, when } from "../ui";

type ColumnKey = "todo" | "doing" | "review" | "done";

const COLUMNS: { key: ColumnKey; title: string; hint: string; statuses: TaskStatus[] }[] = [
  { key: "todo", title: "Cần làm", hint: "Chưa ai bắt đầu (agent chưa chạy), hoặc agent chạy lỗi, bị hủy.", statuses: ["todo", "failed", "canceled"] },
  { key: "doing", title: "Đang làm", hint: "Bạn đang làm, hoặc agent đang chờ lượt, đang chạy.", statuses: ["doing", "queued", "running"] },
  { key: "review", title: "Chờ duyệt", hint: "Việc đang chờ bạn: duyệt kết quả, duyệt plan, hoặc trả lời agent.", statuses: ["review", "waiting"] },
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
  | { kind: "assign" }
  | { kind: "deny"; reason: string };

function columnOf(task: Task): ColumnKey {
  return COLUMNS.find((c) => c.statuses.includes(task.status))?.key ?? "todo";
}

function dropAction(task: Task, column: ColumnKey): Drop {
  if (columnOf(task) === column) return { kind: "none" };
  const deny = (reason: string): Drop => ({ kind: "deny", reason });

  if (automated(task)) {
    if (task.status === "done" || task.status === "discarded") return deny("Task đã đóng.");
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

/** Giữ một giá trị trong sessionStorage để bộ lọc còn nguyên khi mở một task rồi quay lại bảng. */
function useStored<T>(key: string, initial: T) {
  const [value, setValue] = useState<T>(() => {
    try {
      const raw = sessionStorage.getItem(key);
      return raw === null ? initial : (JSON.parse(raw) as T);
    } catch {
      return initial;
    }
  });
  useEffect(() => {
    try {
      sessionStorage.setItem(key, JSON.stringify(value));
    } catch {
      // Không lưu được thì bộ lọc chỉ mất khi rời trang.
    }
  }, [key, value]);
  return [value, setValue] as const;
}

const NO_FILTER = { q: "", project: 0, who: "all", priority: "all", discarded: false };

export default function TasksPage() {
  const tasks = usePoll(api.tasks, 2500);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);

  const [filter, setFilter] = useStored("workbench.taskFilter", NO_FILTER);
  const [dialog, setDialog] = useState<{ task: Task | null; starting?: boolean } | null>(null);
  const [dragging, setDragging] = useState<Task | null>(null);
  const [over, setOver] = useState<ColumnKey | null>(null);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [doneShown, setDoneShown] = useState(DONE_PAGE);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 7000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const all = tasks.data ?? [];
  const q = filter.q.trim().toLowerCase();
  const visible = all.filter((t) => {
    if (t.status === "discarded" && !filter.discarded) return false;
    if (filter.project !== 0 && t.projectId !== filter.project) return false;
    if (filter.who !== "all" && t.assignee !== filter.who) return false;
    if (filter.priority !== "all" && t.priority !== filter.priority) return false;
    if (q && !`#${t.id} ${t.title} ${t.prompt}`.toLowerCase().includes(q)) return false;
    return true;
  });
  const filtered = JSON.stringify({ ...filter, discarded: false }) !== JSON.stringify(NO_FILTER);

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
    setDragging(null);
    setOver(null);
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
      <p className="muted small" role="status">
        {notice ||
          (tasks.data === null && !tasks.error
            ? "Đang tải…"
            : all.length === 0
              ? "Chưa có task nào. Bấm “Task mới” để thêm việc vào danh mục."
              : "Task ở cột “Cần làm” chưa chạy. Kéo task của agent sang “Đang làm” là cho agent chạy; task có giờ bắt đầu thì tự chuyển khi tới giờ. Bấm vào thẻ để xem chi tiết.")}
      </p>

      <div className="board">
        {COLUMNS.map((col) => {
          const list = cards(col.key);
          const shown = col.key === "done" ? list.slice(0, doneShown) : list;
          return (
            <section
              key={col.key}
              className={`col col-${col.key}${over === col.key ? " col-over" : ""}`}
              aria-labelledby={`col-${col.key}`}
              onDragOver={(e) => {
                if (!dragging) return;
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
                  {list.length}
                  <span className="sr-only"> task</span>
                </span>
              </h2>
              <ul className="list">
                {shown.map((task) => (
                  <li key={task.id}>
                    <TaskCard task={task} onDragStart={() => setDragging(task)} onDragEnd={() => (setDragging(null), setOver(null))} />
                  </li>
                ))}
              </ul>
              {list.length === 0 && (
                <p className="col-empty">{all.length > 0 && visible.length === 0 ? "Không có task khớp bộ lọc." : "Chưa có task nào ở đây."}</p>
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
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          openTasks={all.filter((t) => OPEN.has(t.status))}
          onClose={() => setDialog(null)}
          onSaved={() => void tasks.reload()}
        />
      )}
    </div>
  );
}

function TaskCard(props: { task: Task; onDragStart: () => void; onDragEnd: () => void }) {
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
      {task.error && <span className="error small tcard-error">{task.error}</span>}
    </a>
  );
}
