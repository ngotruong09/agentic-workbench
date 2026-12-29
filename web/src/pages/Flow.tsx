import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { api, type Task } from "../api";
import { ErrorText, StatusPill, assigneeLabel, message, usePoll, useStored } from "../ui";

const NODE_W = 228;
const NODE_H = 78;
const GAP_X = 68;
const GAP_Y = 18;
const PAD = 24;
const NO_FILTER = { project: 0, done: false };

/** Một đường nối: task `to` chờ task `from` xong; session là `to` còn nối tiếp phiên làm việc của `from`. */
interface Edge {
  from: number;
  to: number;
  session: boolean;
  /** Với đường nối phiên: bản sao phiên được tóm gọn trước khi task `to` làm. */
  compact: boolean;
}

interface Box {
  task: Task;
  x: number;
  y: number;
}

/**
 * Xếp các task thành cột từ trái sang phải theo thứ tự chạy: task không chờ ai ở cột đầu, task chờ task khác nằm ngay
 * sau cột của task nó chờ. Trong một cột, task được đặt ngang hàng với task đứng trước nó khi còn chỗ, để một dãy nối
 * tiếp nhau nằm trên một hàng.
 */
function layout(tasks: Task[], edges: Edge[]) {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  const parents = new Map<number, number[]>();
  const hasChild = new Set<number>();
  for (const e of edges) {
    parents.set(e.to, [...(parents.get(e.to) ?? []), e.from]);
    hasChild.add(e.from);
  }
  const level = new Map<number, number>();
  const walking = new Set<number>();
  const levelOf = (id: number): number => {
    const known = level.get(id);
    if (known !== undefined) return known;
    if (walking.has(id)) return 0; // không xảy ra: workbench không cho các task chờ vòng nhau
    walking.add(id);
    const lv = Math.max(-1, ...(parents.get(id) ?? []).map(levelOf)) + 1;
    walking.delete(id);
    level.set(id, lv);
    return lv;
  };
  const columns: Task[][] = [];
  for (const t of tasks) {
    const lv = levelOf(t.id);
    (columns[lv] ??= []).push(t);
  }
  const row = new Map<number, number>();
  let rows = 0;
  columns.forEach((column, lv) => {
    const wanted = (t: Task) => {
      const ps = parents.get(t.id) ?? [];
      return ps.length === 0 ? 0 : ps.reduce((sum, p) => sum + (row.get(p) ?? 0), 0) / ps.length;
    };
    if (lv === 0) {
      // Cột đầu: task mở đầu một dãy đứng trên, task chưa nối với ai đứng dưới; trong mỗi nhóm thì task cũ trước.
      column.sort((a, b) => Number(hasChild.has(b.id)) - Number(hasChild.has(a.id)) || a.id - b.id);
    } else {
      column.sort((a, b) => wanted(a) - wanted(b) || a.id - b.id);
    }
    let last = -1;
    for (const t of column) {
      const r = lv === 0 ? last + 1 : Math.max(Math.round(wanted(t)), last + 1);
      row.set(t.id, r);
      last = r;
      rows = Math.max(rows, r + 1);
    }
  });
  const boxes = new Map<number, Box>();
  for (const [id, lv] of level) {
    boxes.set(id, { task: byId.get(id)!, x: PAD + lv * (NODE_W + GAP_X), y: PAD + (row.get(id) ?? 0) * (NODE_H + GAP_Y) });
  }
  return {
    boxes,
    width: PAD * 2 + Math.max(1, columns.length) * (NODE_W + GAP_X) - GAP_X,
    height: PAD * 2 + Math.max(1, rows) * (NODE_H + GAP_Y) - GAP_Y,
  };
}

/** Đường cong từ mép phải của task trước tới mép trái của task sau. */
function curve(x1: number, y1: number, x2: number, y2: number) {
  const dx = Math.max(36, Math.abs(x2 - x1) / 2);
  return `M${x1} ${y1} C${x1 + dx} ${y1} ${x2 - dx} ${y2} ${x2} ${y2}`;
}

/** Agent đã bắt đầu làm task: từ đó task có phiên của riêng nó, đường nối phiên không đổi được nữa. */
const begun = (t: Task) => t.worktree !== "" || t.baseSha !== "";

export default function FlowPage() {
  const tasks = usePoll(api.tasks, 5000);
  const projects = usePoll(api.projects, 30000);
  const [filter, setFilter] = useStored("workbench.flowFilter", NO_FILTER);
  /** Đang kéo từ nút nối của một task: vị trí con trỏ trên sơ đồ và task đang nằm dưới con trỏ. */
  const [drag, setDrag] = useState<{ from: number; x: number; y: number; over: number | null; moved: boolean } | null>(null);
  /** Đã bấm nút nối của một task (không kéo): bấm tiếp vào task khác để nối. */
  const [picking, setPicking] = useState<number | null>(null);
  const [menu, setMenu] = useState<{ edge: Edge; x: number; y: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const canvas = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setDrag(null);
      setPicking(null);
      setMenu(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  useEffect(() => {
    if (!menu) return;
    const close = (e: PointerEvent) => {
      if (!(e.target instanceof Element) || !e.target.closest(".flow-menu, .flow-hit")) setMenu(null);
    };
    document.addEventListener("pointerdown", close);
    return () => document.removeEventListener("pointerdown", close);
  }, [menu]);

  const all = tasks.data ?? [];
  const inProject = all.filter((t) => t.status !== "discarded" && (filter.project === 0 || t.projectId === filter.project));
  // Task đã xong ẩn sẵn, trừ task mà một task còn mở đang nối tới: thiếu nó thì không thấy task kia bắt đầu từ đâu.
  const needed = new Set<number>();
  for (const t of inProject) {
    if (t.status === "done") continue;
    for (const d of t.dependsOn) needed.add(d);
    if (t.continueFrom !== null) needed.add(t.continueFrom);
  }
  const shown = inProject.filter((t) => filter.done || t.status !== "done" || needed.has(t.id));
  const ids = new Set(shown.map((t) => t.id));
  const edges: Edge[] = [];
  for (const t of shown) {
    const froms = new Set(t.dependsOn);
    if (t.continueFrom !== null) froms.add(t.continueFrom);
    for (const from of froms) if (ids.has(from)) edges.push({ from, to: t.id, session: t.continueFrom === from, compact: t.continueFrom === from && t.continueCompact });
  }
  const { boxes, width, height } = layout(shown, edges);
  const hiddenDone = inProject.length - shown.length;

  async function act(fn: () => Promise<unknown>, done: string, failed = "") {
    setBusy(true);
    setError(null);
    setNote(null);
    setMenu(null);
    setPicking(null);
    try {
      await fn();
      setNote(done);
      await tasks.reload();
    } catch (err) {
      setError(failed + message(err));
    } finally {
      setBusy(false);
    }
  }
  const link = (from: number, to: number) =>
    act(
      () => api.updateTask(to, { continueFrom: from }),
      `Đã nối: task #${to} chờ task #${from} xong rồi chạy, bắt đầu với phiên của task #${from}.`,
      `Không nối được task #${to} vào sau task #${from}. `,
    );
  /** Mở bảng lựa chọn của một đường nối ngay dưới chỗ bấm, không để tràn khỏi phần sơ đồ đang nhìn thấy. */
  function openMenu(edge: Edge, e: { clientX: number; clientY: number }) {
    const p = point(e);
    const view = canvas.current?.parentElement;
    const right = view ? view.scrollLeft + view.clientWidth : width;
    const bottom = view ? view.scrollTop + view.clientHeight : height;
    setMenu({ edge, x: Math.max(8, Math.min(p.x, right - 284)), y: Math.max(8, Math.min(p.y + 10, bottom - 216)) });
  }

  const point = (e: { clientX: number; clientY: number }) => {
    const r = canvas.current?.getBoundingClientRect();
    return { x: e.clientX - (r?.left ?? 0), y: e.clientY - (r?.top ?? 0) };
  };
  const taskAt = (e: { clientX: number; clientY: number }) => {
    const el = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-task]");
    return el ? Number(el.dataset.task) : null;
  };
  function startDrag(from: number, e: ReactPointerEvent<HTMLButtonElement>) {
    if (busy || e.button !== 0) return;
    e.preventDefault();
    try {
      // Giữ con trỏ ở nút nối để vẫn nhận được vị trí khi kéo ra ngoài nút.
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // Không giữ được thì vẫn kéo được trong phạm vi nút; cách bấm rồi bấm vẫn dùng được.
    }
    setMenu(null);
    setDrag({ from, ...point(e), over: null, moved: false });
  }
  function moveDrag(e: ReactPointerEvent<HTMLButtonElement>) {
    if (!drag) return;
    const p = point(e);
    const over = taskAt(e);
    setDrag({ ...drag, ...p, over: over === drag.from ? null : over, moved: drag.moved || Math.hypot(p.x - drag.x, p.y - drag.y) > 4 });
  }
  function endDrag(e: ReactPointerEvent<HTMLButtonElement>) {
    const d = drag;
    setDrag(null);
    if (!d) return;
    if (!d.moved) {
      // Bấm mà không kéo: chuyển sang cách "bấm task nguồn, rồi bấm task đích", tiện khi hai task ở xa nhau.
      setPicking((was) => (was === d.from ? null : d.from));
      return;
    }
    const to = taskAt(e);
    if (to !== null && to !== d.from) void link(d.from, to);
  }

  const source = drag?.from ?? picking;
  const menuTask = menu ? boxes.get(menu.edge.to)?.task : undefined;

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
        <label className="check">
          <input type="checkbox" checked={filter.done} onChange={(e) => setFilter({ ...filter, done: e.target.checked })} />
          Hiện task đã xong{!filter.done && hiddenDone > 0 ? ` (đang ẩn ${hiddenDone})` : ""}
        </label>
        <span className="flow-legend" aria-label="Chú giải">
          <span className="flow-key">
            <span className="flow-sample flow-sample-session" aria-hidden="true" />
            Chờ và nối tiếp phiên
          </span>
          <span className="flow-key">
            <span className="flow-sample" aria-hidden="true" />
            Chỉ chờ
          </span>
        </span>
      </div>
      <p className="muted small flow-help">
        Kéo nút tròn ở mép phải của một task rồi thả vào task khác: task được thả vào sẽ chờ task kia xong, và agent bắt đầu với một bản sao những
        gì nó đã làm ở task kia. Chỉ nối phiên được giữa hai task cùng một agent và cùng project. Bấm vào một đường nối để đổi kiểu hoặc xóa. Mọi
        thay đổi ở đây được lưu ngay trên task, và cũng sửa được trong hộp thoại sửa task.
      </p>
      {picking !== null && (
        <p className="banner banner-info" role="status">
          Đang nối từ task #{picking}: bấm vào task sẽ chạy tiếp sau nó. Bấm Esc, hoặc bấm lại nút tròn của task #{picking}, để thôi.
        </p>
      )}
      {note && !error && (
        <p className="muted small" role="status">
          {note}
        </p>
      )}
      <ErrorText>{error ?? tasks.error}</ErrorText>

      {tasks.data !== null && shown.length === 0 ? (
        <p className="muted">
          {inProject.length === 0 ? "Chưa có task nào để nối. Hãy tạo task ở trang Task." : "Mọi task ở đây đã xong. Tick “Hiện task đã xong” để xem lại."}
        </p>
      ) : (
        <div className={`flow${source !== null ? " flow-linking" : ""}`}>
          <div ref={canvas} className="flow-canvas" style={{ width, height }}>
            <svg className="flow-links" width={width} height={height} aria-hidden="true">
              <defs>
                <marker id="flow-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                  <path d="M0 0L10 5L0 10z" />
                </marker>
                <marker id="flow-arrow-session" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                  <path d="M0 0L10 5L0 10z" />
                </marker>
              </defs>
              {edges.map((e) => {
                const a = boxes.get(e.from)!;
                const b = boxes.get(e.to)!;
                const d = curve(a.x + NODE_W, a.y + NODE_H / 2, b.x - 3, b.y + NODE_H / 2);
                const chosen = menu?.edge.from === e.from && menu.edge.to === e.to;
                return (
                  <g key={`${e.from}-${e.to}`} className={`flow-edge${e.session ? " flow-edge-session" : ""}${chosen ? " flow-edge-chosen" : ""}`}>
                    <path className="flow-line" d={d} markerEnd={`url(#flow-arrow${e.session ? "-session" : ""})`} />
                    <path className="flow-hit" d={d} onClick={(ev) => openMenu(e, ev)}>
                      <title>
                        #{e.to} chờ #{e.from}
                        {e.session ? (e.compact ? " và nối tiếp phiên của nó (tóm gọn trước khi làm)" : " và nối tiếp phiên của nó") : ""}. Bấm để đổi hoặc xóa.
                      </title>
                    </path>
                  </g>
                );
              })}
            </svg>
            {[...boxes.values()].map(({ task: t, x, y }) => (
              <div
                key={t.id}
                data-task={t.id}
                className={
                  "flow-node" +
                  (t.status === "done" ? " flow-done" : "") +
                  (source === t.id ? " flow-source" : "") +
                  (drag?.over === t.id ? " flow-over" : "") +
                  (picking !== null && picking !== t.id ? " flow-pick" : "")
                }
                style={{ left: x, top: y, width: NODE_W, height: NODE_H }}
                onClick={() => {
                  if (picking !== null && picking !== t.id && !busy) void link(picking, t.id);
                }}
              >
                <a className="flow-title" href={`#/flow/${t.id}`} title={t.title} onClick={(e) => picking !== null && e.preventDefault()}>
                  <span className="flow-id">#{t.id}</span> {t.title}
                </a>
                <div className="flow-meta">
                  <StatusPill status={t.status} waitingFor={t.waitingFor} />
                  <span className="flow-who" title={`${assigneeLabel(t)}${t.projectName ? ` · ${t.projectName}` : ""}`}>
                    {assigneeLabel(t)}
                    {filter.project === 0 && t.projectName ? ` · ${t.projectName}` : ""}
                  </span>
                </div>
                <button
                  type="button"
                  className="flow-handle"
                  aria-label={`Nối một task khác vào sau task #${t.id}`}
                  aria-pressed={picking === t.id}
                  title="Kéo sang task khác để task đó chạy tiếp sau task này và nối tiếp phiên của nó. Hoặc bấm vào đây rồi bấm task kia."
                  disabled={busy}
                  onPointerDown={(e) => startDrag(t.id, e)}
                  onPointerMove={moveDrag}
                  onPointerUp={endDrag}
                  onPointerCancel={() => setDrag(null)}
                  onClick={(e) => {
                    e.stopPropagation();
                    // Bấm bằng chuột đã được xử lý lúc nhả nút; ở đây chỉ còn bấm bằng bàn phím.
                    if (e.detail === 0) setPicking((was) => (was === t.id ? null : t.id));
                  }}
                />
              </div>
            ))}
            {drag?.moved && boxes.get(drag.from) && (
              <svg className="flow-links flow-links-top" width={width} height={height} aria-hidden="true">
                <path className="flow-dragline" d={curve(boxes.get(drag.from)!.x + NODE_W, boxes.get(drag.from)!.y + NODE_H / 2, drag.x, drag.y)} />
              </svg>
            )}
            {menu && menuTask && (
              <div className="flow-menu" role="dialog" aria-label="Đường nối" style={{ left: menu.x, top: menu.y }}>
                <strong>
                  #{menu.edge.to} chờ #{menu.edge.from}
                  {menu.edge.session ? " và nối tiếp phiên của nó" : ", chạy phiên mới"}
                  {menu.edge.compact && " (tóm gọn trước khi làm)"}
                </strong>
                {menuTask.status === "done" ? (
                  <span className="muted small">Task #{menu.edge.to} đã xong nên đường nối này không đổi được.</span>
                ) : menu.edge.session && begun(menuTask) ? (
                  <span className="muted small">
                    Agent đã bắt đầu làm task #{menu.edge.to} và đã chép phiên của task #{menu.edge.from}, nên đường nối này không đổi được.
                  </span>
                ) : (
                  <>
                    {menu.edge.session && (
                      <button
                        type="button"
                        className="ghost"
                        disabled={busy}
                        onClick={() =>
                          act(
                            () => api.updateTask(menu.edge.to, { continueCompact: !menu.edge.compact }),
                            menu.edge.compact
                              ? `Task #${menu.edge.to} bắt đầu với toàn bộ phiên của task #${menu.edge.from}, không tóm gọn.`
                              : `Task #${menu.edge.to} sẽ tóm gọn bản sao phiên của task #${menu.edge.from} rồi mới làm. Phiên của task #${menu.edge.from} giữ nguyên.`,
                          )
                        }
                      >
                        {menu.edge.compact ? "Thôi tóm gọn, dùng cả phiên" : "Tóm gọn phiên trước khi làm"}
                      </button>
                    )}
                    {menu.edge.session ? (
                      <button
                        type="button"
                        className="ghost"
                        disabled={busy}
                        onClick={() =>
                          act(
                            () => api.updateTask(menu.edge.to, { continueFrom: 0 }),
                            `Task #${menu.edge.to} vẫn chờ task #${menu.edge.from} xong, nhưng chạy bằng phiên mới.`,
                          )
                        }
                      >
                        Chỉ chờ, không nối phiên
                      </button>
                    ) : (
                      !begun(menuTask) && (
                        <button type="button" className="ghost" disabled={busy} onClick={() => link(menu.edge.from, menu.edge.to)}>
                          Nối tiếp phiên của #{menu.edge.from}
                        </button>
                      )
                    )}
                    <button
                      type="button"
                      className="ghost"
                      disabled={busy}
                      onClick={() =>
                        act(
                          () => api.updateTask(menu.edge.to, { dependsOn: menuTask.dependsOn.filter((d) => d !== menu.edge.from) }),
                          `Đã xóa đường nối: task #${menu.edge.to} không còn chờ task #${menu.edge.from}.`,
                        )
                      }
                    >
                      Xóa đường nối
                    </button>
                  </>
                )}
                <button type="button" className="ghost" onClick={() => setMenu(null)}>
                  Đóng
                </button>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
