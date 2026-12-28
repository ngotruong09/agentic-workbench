import { useState, type KeyboardEvent } from "react";
import { api, type BacklogItem, type Project } from "./api";
import { fold, useSelection } from "./BulkDelete";
import { ConfirmButton, ErrorText, STATUS_LABELS, useAction, useStored } from "./ui";

/** Nội dung dài hơn chừng này thì thẻ thu gọn lại, bấm "Xem hết" để mở. */
const LONG_CHARS = 320;
const LONG_LINES = 7;

function isLong(content: string) {
  return content.length > LONG_CHARS || content.split("\n").length > LONG_LINES;
}

function searchText(item: BacklogItem) {
  return fold(`${item.id} ${item.content} ${item.projectName} ${item.tasks.map((t) => `#${t.id} ${t.title}`).join(" ")}`);
}

/**
 * Cột Backlog của bảng Task: nơi ghi ý tưởng, user story chưa thành task. Mỗi mục là chữ tự do, có thể gắn project.
 * Mục không phải task: muốn thành task thì bấm "Tạo task" (hoặc kéo sang Cần làm, Đang làm) để mở hộp thoại task điền
 * sẵn nội dung. Tạo task xong mục vẫn ở lại cho tới khi bạn bấm "Đã xong" hoặc xóa.
 */
export function BacklogColumn(props: {
  /** null: đang tải. */
  items: BacklogItem[] | null;
  error: string | null;
  projects: Project[];
  /** Bộ lọc chung của bảng: project (0 = tất cả) và chữ đang tìm. */
  projectFilter: number;
  q: string;
  /** Đang kéo một thẻ task qua cột này. */
  over: boolean;
  onOver: (over: boolean) => void;
  /** Có thẻ task đang được kéo: cột nhận thả để báo rằng task không về backlog được. */
  taskDragging: boolean;
  onTaskDropped: () => void;
  /** Bắt đầu (hoặc thôi) kéo các mục này sang cột khác. */
  onDrag: (items: BacklogItem[] | null) => void;
  /** Mở hộp thoại tạo task từ các mục này. */
  onMakeTask: (items: BacklogItem[]) => void;
  onChanged: () => void;
}) {
  const { projects } = props;
  const all = props.items ?? [];
  const [view, setView] = useStored("workbench.backlogView", { done: false, q: "" });
  const showDone = view.done;
  const query = view.q;
  const [text, setText] = useState("");
  const [projectId, setProjectId] = useState(0);
  const [editing, setEditing] = useState<number | null>(null);
  const selection = useSelection();
  const add = useAction();

  const q = props.q.trim().toLowerCase();
  const visible = all.filter((i) => {
    if (i.done && !showDone) return false;
    if (props.projectFilter !== 0 && i.projectId !== props.projectFilter) return false;
    if (q && !i.content.toLowerCase().includes(q)) return false;
    return true;
  });
  const words = fold(query).split(/\s+/).filter(Boolean);
  // Mục còn mở đứng trước, mục đã xong xuống cuối; trong mỗi nhóm thì mục mới ghi đứng trước.
  const list = (words.length === 0 ? visible : visible.filter((i) => words.every((w) => searchText(i).includes(w)))).sort(
    (a, b) => Number(a.done) - Number(b.done) || b.id - a.id,
  );
  const doneCount = all.filter((i) => i.done).length;
  // Mục đã tick vẫn được tính dù đang bị bộ lọc ẩn đi; mục đã xóa thì tự rời danh sách chọn.
  const chosen = all.filter((i) => selection.ids.has(i.id));
  const picked = list.filter((i) => selection.ids.has(i.id)).length;
  // Ô project của phần ghi nhanh đi theo bộ lọc project của bảng, trừ khi bạn đã tự chọn.
  const addProject = projectId !== 0 ? projectId : props.projectFilter;

  async function submit() {
    if (text.trim() === "" || add.busy) return;
    const ok = await add.run(() => api.createBacklogItem(text, addProject));
    if (ok) {
      setText("");
      props.onChanged();
    }
  }

  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      void submit();
    }
  }

  return (
    <section
      className={`col col-backlog${props.over ? " col-over" : ""}`}
      aria-labelledby="col-backlog"
      onDragOver={(e) => {
        if (!props.taskDragging) return;
        e.preventDefault();
        props.onOver(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) props.onOver(false);
      }}
      onDrop={(e) => {
        e.preventDefault();
        props.onTaskDropped();
      }}
    >
      <h2 id="col-backlog" title="Ý tưởng, user story chưa thành task. Mục ở đây không chạy và không tính vào danh sách task, Gantt hay báo cáo.">
        <span className="col-dot" aria-hidden="true" />
        Backlog
        <span className="count">
          {list.length < visible.length ? `${list.length} / ${visible.length}` : visible.length}
          <span className="sr-only"> mục</span>
        </span>
      </h2>
      <div className="col-tools">
        <input
          type="search"
          className="col-search"
          value={query}
          onChange={(e) => setView({ ...view, q: e.target.value })}
          placeholder="Tìm trong cột"
          aria-label="Tìm trong cột Backlog"
          title="Tìm theo nội dung, project, task đã tạo. Gõ không dấu cũng được."
        />
        <label className="col-all" title="Chọn hoặc bỏ chọn mọi mục đang hiện trong cột này">
          <input
            type="checkbox"
            checked={list.length > 0 && picked === list.length}
            ref={(el) => {
              if (el) el.indeterminate = picked > 0 && picked < list.length;
            }}
            disabled={list.length === 0}
            onChange={(e) =>
              selection.set(
                list.map((i) => i.id),
                e.target.checked,
              )
            }
          />
          <span className="sr-only">Chọn mọi mục đang hiện trong cột Backlog</span>
        </label>
      </div>

      <form
        className="bl-add"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKey}
          rows={text.includes("\n") || text.length > 60 ? 4 : 2}
          maxLength={20000}
          placeholder="Ghi một ý tưởng, user story…"
          aria-label="Nội dung mục backlog mới"
          title="Ctrl+Enter để ghi"
        />
        <div className="bl-add-row">
          <select value={addProject} onChange={(e) => setProjectId(Number(e.target.value))} aria-label="Project của mục mới" title="Project của mục mới (không bắt buộc)">
            <option value={0}>Không project</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <button type="submit" disabled={text.trim() === "" || add.busy}>
            {add.busy ? "Đang ghi…" : "Ghi"}
          </button>
        </div>
        <ErrorText>{add.error}</ErrorText>
      </form>

      {chosen.length > 0 && (
        <div className="bl-picked" role="region" aria-label="Mục backlog đang chọn">
          <strong>Đã chọn {chosen.length} mục</strong>
          <button
            type="button"
            title="Mở hộp thoại task với nội dung của các mục đang chọn; task tạo ra được ghi là sinh từ các mục này."
            onClick={() => props.onMakeTask([...chosen].reverse())}
          >
            Tạo một task
          </button>
          <button type="button" className="ghost" onClick={selection.clear}>
            Bỏ chọn
          </button>
        </div>
      )}

      <ErrorText>{props.error}</ErrorText>
      <ul className="list">
        {list.map((item) => (
          <li key={item.id}>
            <BacklogCard
              item={item}
              projects={projects}
              selected={selection.ids.has(item.id)}
              editing={editing === item.id}
              onEdit={(on) => setEditing(on ? item.id : null)}
              onSelect={(on) => selection.set([item.id], on)}
              // Kéo một mục đang tick thì kéo theo mọi mục đang tick.
              onDragStart={() => props.onDrag(selection.ids.has(item.id) && chosen.length > 1 ? [...chosen].reverse() : [item])}
              onDragEnd={() => props.onDrag(null)}
              onMakeTask={() => props.onMakeTask([item])}
              onChanged={props.onChanged}
            />
          </li>
        ))}
      </ul>
      {list.length === 0 && (
        <p className="col-empty">
          {props.items === null && !props.error
            ? "Đang tải…"
            : visible.length > 0
              ? "Không có mục khớp chữ đang tìm trong cột này."
              : all.some((i) => !i.done || showDone)
                ? "Không có mục khớp bộ lọc."
                : "Chưa có mục nào. Ghi ý tưởng vào ô phía trên; khi cần thì bấm “Tạo task” trên mục."}
        </p>
      )}
      {(doneCount > 0 || showDone) && (
        <label className="check small bl-done-toggle">
          <input type="checkbox" checked={showDone} onChange={(e) => setView({ ...view, done: e.target.checked })} />
          Hiện mục đã xong ({doneCount})
        </label>
      )}
    </section>
  );
}

function BacklogCard(props: {
  item: BacklogItem;
  projects: Project[];
  selected: boolean;
  editing: boolean;
  onEdit: (on: boolean) => void;
  onSelect: (on: boolean) => void;
  onDragStart: () => void;
  onDragEnd: () => void;
  onMakeTask: () => void;
  onChanged: () => void;
}) {
  const { item } = props;
  const action = useAction();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState(item.content);
  const [projectId, setProjectId] = useState(item.projectId ?? 0);
  const long = isLong(item.content);

  const act = async (fn: () => Promise<unknown>) => {
    if (await action.run(fn)) props.onChanged();
  };

  if (props.editing) {
    const save = async () => {
      if (text.trim() === "") return;
      if (await action.run(() => api.updateBacklogItem(item.id, { content: text, projectId }))) {
        props.onEdit(false);
        props.onChanged();
      }
    };
    return (
      <form
        className="bcard bcard-edit"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
              e.preventDefault();
              void save();
            }
          }}
          rows={Math.min(14, Math.max(4, text.split("\n").length + 1))}
          maxLength={20000}
          aria-label={`Nội dung mục ${item.id}`}
          autoFocus
        />
        <select value={projectId} onChange={(e) => setProjectId(Number(e.target.value))} aria-label="Project của mục">
          <option value={0}>Không gắn project</option>
          {props.projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <ErrorText>{action.error}</ErrorText>
        <div className="bcard-actions">
          <button type="submit" disabled={text.trim() === "" || action.busy}>
            {action.busy ? "Đang lưu…" : "Lưu"}
          </button>
          <button type="button" className="ghost" onClick={() => props.onEdit(false)}>
            Thôi
          </button>
        </div>
      </form>
    );
  }

  return (
    <div className={props.selected ? "tcard-box tcard-selected" : "tcard-box"}>
      <input
        type="checkbox"
        className="tcard-check"
        checked={props.selected}
        onChange={(e) => props.onSelect(e.target.checked)}
        aria-label={`Chọn mục ${item.id}`}
        title="Chọn mục này, để gộp nhiều mục thành một task"
      />
      <div
        className={item.done ? "tcard bcard bcard-done" : "tcard bcard"}
        draggable
        title="Kéo sang Cần làm hoặc Đang làm để tạo task từ mục này"
        onDragStart={(e) => {
          e.dataTransfer.effectAllowed = "copy";
          e.dataTransfer.setData("text/plain", item.content);
          props.onDragStart();
        }}
        onDragEnd={props.onDragEnd}
      >
        <span className="tcard-top">
          <span className="tcard-id">Mục {item.id}</span>
          {item.done && <span className="pill pill-done">Đã xong</span>}
        </span>
        <p className={long && !open ? "bcard-text bcard-clamp" : "bcard-text"}>{item.content}</p>
        {long && (
          <button type="button" className="link small bcard-more" onClick={() => setOpen(!open)}>
            {open ? "Thu gọn" : "Xem hết"}
          </button>
        )}
        {item.projectName && (
          <span className="chips">
            <span className="chip">{item.projectName}</span>
          </span>
        )}
        {item.tasks.length > 0 && (
          <span className="small bcard-tasks">
            <span className="muted">Đã tạo:</span>{" "}
            {item.tasks.map((t, i) => (
              <span key={t.id}>
                {i > 0 && ", "}
                <a href={`#/tasks/${t.id}`} title={`${t.title} · ${STATUS_LABELS[t.status]}`}>
                  #{t.id}
                </a>
              </span>
            ))}
          </span>
        )}
        <ErrorText>{action.error}</ErrorText>
        <span className="bcard-actions">
          {!item.done && (
            <button type="button" className="link small" onClick={props.onMakeTask} title="Mở hộp thoại task điền sẵn nội dung mục này. Mục vẫn ở lại backlog.">
              Tạo task
            </button>
          )}
          <button
            type="button"
            className="link small"
            onClick={() => {
              setText(item.content);
              setProjectId(item.projectId ?? 0);
              props.onEdit(true);
            }}
          >
            Sửa
          </button>
          <button
            type="button"
            className="link small"
            disabled={action.busy}
            title={item.done ? "Đưa mục trở lại danh sách đang mở" : "Ý tưởng này đã xử lý xong: ẩn mục đi, vẫn xem lại được"}
            onClick={() => void act(() => api.updateBacklogItem(item.id, { done: !item.done }))}
          >
            {item.done ? "Mở lại" : "Đã xong"}
          </button>
          <ConfirmButton className="link small" label="Xóa" confirmLabel="Xóa hẳn" disabled={action.busy} onConfirm={() => void act(() => api.deleteBacklogItem(item.id))} />
        </span>
      </div>
    </div>
  );
}
