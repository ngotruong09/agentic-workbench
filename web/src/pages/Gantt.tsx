import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type Task } from "../api";
import { ErrorText, assigneeLabel, dueInfo, dueTime, statusLabel, usePoll, useStored, when } from "../ui";

type Scale = "hour" | "day" | "week";
/** Nhóm trạng thái quyết định màu của thanh; trạng thái cụ thể luôn được viết bằng chữ ở cột bên trái. */
type Group = "todo" | "doing" | "wait" | "done" | "fail";

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
/** Số pixel cho một giờ ở từng thang thời gian. */
const PX: Record<Scale, number> = { hour: 40, day: 5, week: 1 };
const SCALES: { key: Scale; label: string }[] = [
  { key: "hour", label: "Giờ" },
  { key: "day", label: "Ngày" },
  { key: "week", label: "Tuần" },
];
const LEGEND: { group: Group; label: string }[] = [
  { group: "todo", label: "Cần làm" },
  { group: "doing", label: "Đang làm" },
  { group: "wait", label: "Chờ bạn" },
  { group: "done", label: "Xong" },
  { group: "fail", label: "Lỗi, hủy, bỏ" },
];

const LABEL_W = 300;
const ROW_H = 44;
const GROUP_H = 30;
const NO_FILTER = { project: 0, done: false, scale: "" as Scale | "" };

function groupOf(task: Task): Group {
  switch (task.status) {
    case "todo":
      return "todo";
    case "doing":
    case "queued":
    case "running":
      return "doing";
    case "review":
    case "waiting":
      return "wait";
    case "done":
      return "done";
    default:
      return "fail";
  }
}

/** Các mốc thời gian của một task trên biểu đồ (ms). */
interface Span {
  task: Task;
  start: number | null; // giờ bắt đầu theo kế hoạch
  due: number | null; // hạn chót
  runStart: number | null; // agent bắt đầu chạy
  runEnd: number | null; // agent chạy xong; đang chạy thì là bây giờ
  from: number;
  to: number;
}

function spanOf(task: Task, now: number): Span | null {
  const start = task.startAt ? new Date(task.startAt).getTime() : null;
  const due = dueTime(task.dueDate)?.getTime() ?? null;
  const runStart = task.runStartedAt ? new Date(task.runStartedAt).getTime() : null;
  const runEnd = runStart === null ? null : task.runEndedAt ? new Date(task.runEndedAt).getTime() : now;
  const points = [start, due, runStart, runEnd].filter((t): t is number => t !== null);
  if (points.length === 0) return null;
  return { task, start, due, runStart, runEnd, from: Math.min(...points), to: Math.max(...points) };
}

const startOfDay = (t: number) => {
  const d = new Date(t);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
};

const pad = (n: number) => String(n).padStart(2, "0");
const WEEKDAYS = ["CN", "T2", "T3", "T4", "T5", "T6", "T7"];
const dayLabel = (t: number) => {
  const d = new Date(t);
  return `${WEEKDAYS[d.getDay()]} ${pad(d.getDate())}/${pad(d.getMonth() + 1)}`;
};

interface Cell {
  x: number;
  w: number;
  label: string;
}

/** Hai hàng tiêu đề của trục thời gian: hàng trên là khoảng lớn (ngày hoặc tháng), hàng dưới là từng ô lưới. */
function axis(t0: number, t1: number, scale: Scale) {
  const px = PX[scale];
  const x = (t: number) => ((t - t0) / HOUR) * px;
  const top: Cell[] = [];
  const bottom: Cell[] = [];
  if (scale === "hour") {
    for (let t = t0; t < t1; t += DAY) top.push({ x: x(t), w: 24 * px, label: dayLabel(t) });
    for (let t = t0; t < t1; t += HOUR) bottom.push({ x: x(t), w: px, label: pad(new Date(t).getHours()) });
    return { top, bottom, cell: px };
  }
  const step = scale === "day" ? DAY : 7 * DAY;
  for (let t = t0; t < t1; t += step) {
    const d = new Date(t);
    bottom.push({ x: x(t), w: (step / HOUR) * px, label: scale === "day" ? dayLabel(t) : `${pad(d.getDate())}/${pad(d.getMonth() + 1)}` });
  }
  // Hàng trên: mỗi tháng một ô, cắt theo phạm vi đang vẽ.
  for (let d = new Date(t0); d.getTime() < t1; ) {
    const next = new Date(d.getFullYear(), d.getMonth() + 1, 1).getTime();
    const from = d.getTime();
    const to = Math.min(next, t1);
    top.push({ x: x(from), w: x(to) - x(from), label: `Tháng ${d.getMonth() + 1}/${d.getFullYear()}` });
    d = new Date(next);
  }
  return { top, bottom, cell: (step / HOUR) * px };
}

type Row = { kind: "group"; name: string; y: number } | { kind: "task"; span: Span; y: number };

export default function GanttPage() {
  const tasks = usePoll(api.tasks, 5000);
  const projects = usePoll(api.projects, 30000);
  const [filter, setFilter] = useStored("workbench.ganttFilter", NO_FILTER);
  const [tip, setTip] = useState<{ span: Span; left: number; top: number } | null>(null);
  const scroller = useRef<HTMLDivElement>(null);

  const now = Date.now();
  const all = tasks.data ?? [];
  const visible = all.filter((t) => {
    if (t.status === "discarded") return false;
    if (t.status === "done" && !filter.done) return false;
    return filter.project === 0 || t.projectId === filter.project;
  });
  const spans = visible.map((t) => spanOf(t, now)).filter((s): s is Span => s !== null);
  const unscheduled = visible.filter((t) => spanOf(t, now) === null);

  // Phạm vi vẽ: trọn ngày, luôn chứa thời điểm hiện tại, thừa mỗi bên một ngày để thanh không dính mép.
  const lo = Math.min(now, ...spans.map((s) => s.from));
  const hi = Math.max(now, ...spans.map((s) => s.to));
  // Chưa chọn thang thì lấy thang vừa với phạm vi: vài ngày xem theo giờ, vài tuần theo ngày, dài hơn theo tuần.
  const days = (hi - lo) / DAY;
  const scale: Scale = filter.scale || (days <= 3 ? "hour" : days <= 45 ? "day" : "week");
  let t0 = startOfDay(lo) - (scale === "hour" ? 0 : DAY);
  if (scale === "week") t0 -= ((new Date(t0).getDay() + 6) % 7) * DAY; // lùi về thứ Hai
  const t1 = startOfDay(hi) + (scale === "hour" ? DAY : scale === "day" ? 2 * DAY : 8 * DAY);
  const px = PX[scale];
  const x = (t: number) => ((t - t0) / HOUR) * px;
  const width = x(t1);
  const { top, bottom, cell } = axis(t0, t1, scale);

  // Xếp hàng: theo project, trong mỗi project theo thời điểm sớm nhất của task.
  const byProject = new Map<string, Span[]>();
  for (const s of spans) {
    const name = s.task.projectName || "Không có project";
    byProject.set(name, [...(byProject.get(name) ?? []), s]);
  }
  const rows: Row[] = [];
  let y = 0;
  for (const name of [...byProject.keys()].sort((a, b) => a.localeCompare(b, "vi"))) {
    if (byProject.size > 1) {
      rows.push({ kind: "group", name, y });
      y += GROUP_H;
    }
    for (const span of byProject.get(name)!.sort((a, b) => a.from - b.from || a.task.id - b.task.id)) {
      rows.push({ kind: "task", span, y });
      y += ROW_H;
    }
  }
  const height = y;
  const placed = new Map<number, { from: number; to: number; y: number }>();
  for (const r of rows) if (r.kind === "task") placed.set(r.span.task.id, { from: x(r.span.from), to: x(r.span.to), y: r.y + ROW_H / 2 });

  // Mũi tên thứ tự: từ cuối task phải xong trước tới đầu task chạy sau.
  const arrows: { key: string; d: string }[] = [];
  for (const r of rows) {
    if (r.kind !== "task") continue;
    const to = placed.get(r.span.task.id)!;
    for (const dep of r.span.task.dependsOn) {
      const from = placed.get(dep);
      if (!from) continue;
      const x1 = from.to + 4;
      const x2 = to.from - 6;
      const d =
        x2 >= x1 + 12
          ? `M${x1} ${from.y} H${x1 + 8} V${to.y} H${x2}`
          : // Task sau bắt đầu trước khi task trước kết thúc: vòng qua khe giữa hai hàng.
            `M${x1} ${from.y} H${x1 + 8} V${(from.y + to.y) / 2} H${x2 - 8} V${to.y} H${x2}`;
      arrows.push({ key: `${dep}-${r.span.task.id}`, d });
    }
  }

  // Mở trang hoặc đổi thang thì cuộn tới hiện tại, để phần đang diễn ra nằm trong tầm nhìn.
  const ready = tasks.data !== null;
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el) el.scrollLeft = Math.max(0, ((Date.now() - t0) / HOUR) * px - (el.clientWidth - LABEL_W) / 3);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scale, ready, filter.project]);
  useEffect(() => {
    const hide = () => setTip(null);
    window.addEventListener("scroll", hide, true);
    return () => window.removeEventListener("scroll", hide, true);
  }, []);

  const show = (span: Span, el: HTMLElement) => {
    const rect = el.getBoundingClientRect();
    setTip({ span, left: Math.max(8, Math.min(rect.left, window.innerWidth - 348)), top: rect.bottom + 8 });
  };

  return (
    <div className="stack">
      <div className="toolbar">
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
        <div className="seg" role="group" aria-label="Thang thời gian">
          {SCALES.map((s) => (
            <button key={s.key} type="button" className="ghost" aria-pressed={scale === s.key} onClick={() => setFilter({ ...filter, scale: s.key })}>
              {s.label}
            </button>
          ))}
        </div>
        <label className="check">
          <input type="checkbox" checked={filter.done} onChange={(e) => setFilter({ ...filter, done: e.target.checked })} />
          Hiện task đã xong
        </label>
      </div>
      <ErrorText>{tasks.error}</ErrorText>

      <div className="gantt-legend" aria-label="Chú giải">
        {LEGEND.map((l) => (
          <span key={l.group} className="gantt-key">
            <span className={`gantt-swatch g-${l.group}`} aria-hidden="true" />
            {l.label}
          </span>
        ))}
        <span className="gantt-key">
          <span className="gantt-sample gantt-sample-plan" aria-hidden="true" />
          Kế hoạch: giờ bắt đầu tới hạn chót
        </span>
        <span className="gantt-key">
          <span className="gantt-sample gantt-sample-actual" aria-hidden="true" />
          Thực tế: agent chạy
        </span>
        <span className="gantt-key">
          <span className="gantt-sample gantt-sample-mark" aria-hidden="true" />
          Chỉ có một mốc
        </span>
      </div>

      {tasks.data === null && !tasks.error ? (
        <p className="muted">Đang tải…</p>
      ) : spans.length === 0 ? (
        <p className="muted">
          Chưa có task nào có thời gian để vẽ. Đặt giờ bắt đầu hoặc hạn chót cho task (trong hộp thoại task), hoặc cho agent chạy: thời gian chạy
          thực tế cũng được vẽ lên đây.
        </p>
      ) : (
        <div className="gantt" ref={scroller} onMouseLeave={() => setTip(null)}>
          <div className="gantt-inner" style={{ width: LABEL_W + width }}>
            <div className="gantt-head">
              <div className="gantt-corner" style={{ width: LABEL_W }}>
                Task
              </div>
              <div className="gantt-axis" style={{ width }}>
                <div className="gantt-axis-row">
                  {top.map((c) => (
                    <span key={c.x} className="gantt-tick gantt-tick-top" style={{ left: c.x, width: c.w }}>
                      <span>{c.label}</span>
                    </span>
                  ))}
                </div>
                <div className="gantt-axis-row">
                  {bottom.map((c) => (
                    <span key={c.x} className="gantt-tick" style={{ left: c.x, width: c.w }}>
                      {c.label}
                    </span>
                  ))}
                </div>
                <span className="gantt-now-label" style={{ left: x(now) }}>
                  Bây giờ
                </span>
              </div>
            </div>
            <div className="gantt-body" style={{ height }}>
              <svg className="gantt-links" style={{ left: LABEL_W }} width={width} height={height} aria-hidden="true">
                <defs>
                  <marker id="gantt-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
                    <path d="M0 0.5 L7 4 L0 7.5 z" />
                  </marker>
                </defs>
                {arrows.map((a) => (
                  <path key={a.key} d={a.d} markerEnd="url(#gantt-arrow)" />
                ))}
              </svg>
              <span className="gantt-now" style={{ left: LABEL_W + x(now), height }} aria-hidden="true" />
              {rows.map((r) =>
                r.kind === "group" ? (
                  <div key={`g-${r.name}`} className="gantt-group" style={{ top: r.y, height: GROUP_H }}>
                    <span style={{ width: LABEL_W }}>{r.name}</span>
                  </div>
                ) : (
                  <GanttRow key={r.span.task.id} span={r.span} y={r.y} x={x} width={width} cell={cell} onShow={show} onHide={() => setTip(null)} />
                ),
              )}
            </div>
          </div>
        </div>
      )}

      {tip && <Tip span={tip.span} left={tip.left} top={tip.top} />}

      {unscheduled.length > 0 && (
        <section className="card" aria-labelledby="unscheduled-heading">
          <h3 id="unscheduled-heading">Chưa có thời gian ({unscheduled.length})</h3>
          <p className="muted small">Các task này chưa có giờ bắt đầu, hạn chót hay lần chạy nào nên chưa vẽ được lên biểu đồ.</p>
          <ul className="list">
            {unscheduled.map((t) => (
              <li key={t.id} className="row row-inline">
                <a href={`#/tasks/${t.id}`}>
                  #{t.id} {t.title}
                </a>
                <span className="muted small">
                  {statusLabel(t)} · {assigneeLabel(t)}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

/** Nội dung mô tả các mốc thời gian của một task, dùng cho cả chú thích khi rê chuột và nhãn cho trình đọc màn hình. */
function describe(span: Span) {
  const { task } = span;
  const due = dueInfo(task);
  const lines = [`${statusLabel(task)} · ${assigneeLabel(task)}`];
  if (span.start !== null) lines.push(`Giờ bắt đầu: ${when(task.startAt)}`);
  if (due) lines.push(`Hạn chót: ${due.text}${due.overdue ? " (quá hạn)" : ""}`);
  if (span.runStart !== null) {
    lines.push(`Agent chạy: ${when(task.runStartedAt)} → ${task.runEndedAt ? when(task.runEndedAt) : "đang chạy"}`);
  }
  if (task.dependsOn.length > 0) lines.push(`Chạy sau: ${task.dependsOn.map((d) => `#${d}`).join(", ")}`);
  return lines;
}

function GanttRow(props: {
  span: Span;
  y: number;
  x: (t: number) => number;
  width: number;
  cell: number;
  onShow: (span: Span, el: HTMLElement) => void;
  onHide: () => void;
}) {
  const { span, x } = props;
  const { task } = span;
  const group = groupOf(task);
  const left = x(span.from);
  // Vùng bấm rộng hơn nét vẽ để một mốc đơn lẻ vẫn dễ trỏ vào.
  const itemLeft = left - 8;
  const itemWidth = Math.max(x(span.to) - left, 0) + 16;
  const rel = (t: number) => x(t) - itemLeft;
  const hasPlan = span.start !== null && span.due !== null && span.due > span.start;

  return (
    <div className="gantt-row" style={{ top: props.y, height: ROW_H }}>
      <div className="gantt-label" style={{ width: LABEL_W }}>
        <a href={`#/tasks/${task.id}`} title={task.title}>
          <span className="muted">#{task.id}</span> {task.title}
        </a>
        <span className="gantt-state">
          <span className={`gantt-swatch g-${group}`} aria-hidden="true" />
          {statusLabel(task)} · {assigneeLabel(task)}
        </span>
      </div>
      <div className="gantt-track" style={{ width: props.width, backgroundSize: `${props.cell}px 100%` }}>
        <a
          className={`gantt-item g-${group}`}
          href={`#/tasks/${task.id}`}
          style={{ left: itemLeft, width: itemWidth }}
          aria-label={`#${task.id} ${task.title}. ${describe(span).join(". ")}`}
          onMouseEnter={(e) => props.onShow(span, e.currentTarget)}
          onMouseLeave={props.onHide}
          onFocus={(e) => props.onShow(span, e.currentTarget)}
          onBlur={props.onHide}
        >
          {hasPlan && <span className="gantt-plan" style={{ left: rel(span.start!), width: Math.max(6, x(span.due!) - x(span.start!)) }} />}
          {!hasPlan && span.start !== null && <span className="gantt-mark gantt-mark-start" style={{ left: rel(span.start) }} />}
          {!hasPlan && span.due !== null && <span className="gantt-mark gantt-mark-due" style={{ left: rel(span.due) }} />}
          {span.runStart !== null && (
            <span className="gantt-actual" style={{ left: rel(span.runStart), width: Math.max(4, x(span.runEnd!) - x(span.runStart)) }} />
          )}
        </a>
      </div>
    </div>
  );
}

function Tip({ span, left, top }: { span: Span; left: number; top: number }) {
  // Sát đáy màn hình thì lật chú thích lên trên thanh.
  const flip = top > window.innerHeight - 190;
  return (
    <div className="gantt-tip" role="status" style={flip ? { left, bottom: window.innerHeight - top + ROW_H } : { left, top }}>
      <strong>
        #{span.task.id} {span.task.title}
      </strong>
      {describe(span).map((line) => (
        <span key={line}>{line}</span>
      ))}
    </div>
  );
}
