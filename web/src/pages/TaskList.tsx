import { useEffect, useRef, useState } from "react";
import { api, type BulkDeleteResult, type ImportResult, type Priority, type TaskPage, type TaskStatus } from "../api";
import { BulkDeleteBar, BulkDeleteReport, useSelection } from "../BulkDelete";
import { ImportDialog } from "../ImportDialog";
import { ErrorText, Icon, PRIORITY_LABELS, STATUS_LABELS, StatusPill, assigneeLabel, dueInfo, num, toggle, usePoll, useStored, when } from "../ui";

/** Các trạng thái theo tiến trình của một task, để chọn lọc. */
const STATUSES: TaskStatus[] = ["todo", "doing", "queued", "running", "waiting", "review", "done", "failed", "canceled", "discarded"];

type SortKey = "id" | "title" | "status" | "assignee" | "project" | "priority" | "due" | "created" | "updated" | "tokens";

const COLUMNS: { key: SortKey; title: string; numeric?: boolean }[] = [
  { key: "id", title: "#" },
  { key: "title", title: "Tiêu đề" },
  { key: "status", title: "Trạng thái" },
  { key: "assignee", title: "Người nhận" },
  { key: "project", title: "Project" },
  { key: "priority", title: "Ưu tiên" },
  { key: "due", title: "Hạn chót" },
  { key: "created", title: "Tạo lúc" },
  { key: "updated", title: "Cập nhật" },
  { key: "tokens", title: "Token", numeric: true },
];

const PAGE_SIZES = [20, 50, 100, 200];

const NO_FILTER = {
  q: "",
  statuses: [] as TaskStatus[],
  project: 0,
  /** "" mọi người nhận; none, me, agent, crew; agent:<id provider>; crew:<id cụm>. */
  who: "",
  priority: "" as Priority | "",
  createdFrom: "",
  createdTo: "",
  dueFrom: "",
  dueTo: "",
};

const INITIAL = { ...NO_FILTER, sort: "id" as SortKey, dir: "desc" as "asc" | "desc", pageSize: 50, page: 1 };

type View = typeof INITIAL;

/** Phần query string chung của trang danh sách và file Excel: bộ lọc và cách sắp xếp. */
function filterQuery(v: View) {
  const p = new URLSearchParams();
  if (v.q.trim()) p.set("q", v.q.trim());
  if (v.statuses.length) p.set("status", v.statuses.join(","));
  if (v.project) p.set("project", String(v.project));
  if (v.who) p.set("who", v.who);
  if (v.priority) p.set("priority", v.priority);
  for (const key of ["createdFrom", "createdTo", "dueFrom", "dueTo"] as const) if (v[key]) p.set(key, v[key]);
  p.set("sort", v.sort);
  p.set("dir", v.dir);
  return p;
}

/** Trả về giá trị sau khi nó đứng yên một lúc, để không gọi API ở từng phím gõ. */
function useSettled<T>(value: T, ms: number) {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => setSettled(value), ms);
    return () => window.clearTimeout(timer);
  }, [value, ms]);
  return settled;
}

export default function TaskListPage() {
  const [view, setView] = useStored("workbench.taskList", INITIAL);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);
  const [importing, setImporting] = useState(false);
  const [imported, setImported] = useState<ImportResult | null>(null);
  // Task đã tick được giữ khi lật trang hoặc đổi bộ lọc, nên có thể chọn ở nhiều trang rồi xóa một lần.
  const selection = useSelection();
  const [deleted, setDeleted] = useState<BulkDeleteResult | null>(null);

  const filters = filterQuery(view).toString();
  const wanted = `${filters}&page=${view.page}&pageSize=${view.pageSize}`;
  const query = useSettled(wanted, 250);
  const result = usePoll(() => api.searchTasks(query).then((data) => ({ data, query })), 5000, [query]);
  // Giữ trang vừa xem trong lúc tải trang mới, để bảng không nháy về "Đang tải".
  const last = useRef<TaskPage | null>(null);
  if (result.data) last.current = result.data.data;
  const page = result.data?.data ?? last.current;
  // Bộ lọc thu hẹp làm trang đang xem không còn: server trả về trang cuối, ghi lại số trang đó. Chỉ làm khi phản hồi
  // đúng là của yêu cầu hiện tại, nếu không một phản hồi cũ sẽ kéo ngược lần bấm lật trang vừa rồi.
  const answered = result.data?.query === wanted ? result.data.data.page : null;
  useEffect(() => {
    if (answered !== null && answered !== view.page) setView((v) => ({ ...v, page: answered }));
  }, [answered, view.page, setView]);

  /** Đổi bộ lọc thì quay về trang đầu. */
  const filter = (patch: Partial<typeof NO_FILTER>) => setView((v) => ({ ...v, ...patch, page: 1 }));
  const filtered = JSON.stringify({ ...NO_FILTER, ...Object.fromEntries(Object.keys(NO_FILTER).map((k) => [k, view[k as keyof View]])) }) !== JSON.stringify(NO_FILTER);

  function sortBy(key: SortKey) {
    setView((v) => {
      // Bấm lại cột đang sắp xếp thì đảo chiều; cột mới thì bắt đầu từ chiều hay dùng: thời gian và số thì lớn trước.
      const first = key === "id" || key === "created" || key === "updated" || key === "tokens" || key === "priority" ? "desc" : "asc";
      return { ...v, sort: key, dir: v.sort === key ? (v.dir === "asc" ? "desc" : "asc") : first, page: 1 };
    });
  }

  const total = page?.total ?? 0;
  const onPage = page?.tasks.map((t) => t.id) ?? [];
  const picked = onPage.filter((id) => selection.ids.has(id)).length;
  const from = page && total > 0 ? (page.page - 1) * page.pageSize + 1 : 0;
  const to = page ? Math.min(page.page * page.pageSize, total) : 0;

  return (
    <div className="stack">
      <div className="toolbar">
        <label className="search">
          <span className="sr-only">Tìm task</span>
          <Icon name="search" size={16} />
          <input type="search" value={view.q} onChange={(e) => filter({ q: e.target.value })} placeholder="Tìm theo tiêu đề, nội dung hoặc #số" />
        </label>
        <label className="inline">
          Project
          <select value={view.project} onChange={(e) => filter({ project: Number(e.target.value) })}>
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
          <select value={view.who} onChange={(e) => filter({ who: e.target.value })}>
            <option value="">Tất cả</option>
            <option value="none">Chưa gán</option>
            <option value="me">Tôi</option>
            <option value="agent">Agent (bất kỳ)</option>
            {providers.data?.map((p) => (
              <option key={p.id} value={`agent:${p.id}`}>
                Agent: {p.name}
              </option>
            ))}
            <option value="crew">Cụm agent (bất kỳ)</option>
            {crews.data?.crews.map((c) => (
              <option key={c.id} value={`crew:${c.id}`}>
                Cụm: {c.name}
              </option>
            ))}
          </select>
        </label>
        <label className="inline">
          Ưu tiên
          <select value={view.priority} onChange={(e) => filter({ priority: e.target.value as Priority | "" })}>
            <option value="">Tất cả</option>
            {(["high", "normal", "low"] as const).map((p) => (
              <option key={p} value={p}>
                {PRIORITY_LABELS[p]}
              </option>
            ))}
          </select>
        </label>
        <div className="toolbar-row">
          <span className="toolbar-label" id="list-status-label">
            Trạng thái
          </span>
          <div className="chips" role="group" aria-labelledby="list-status-label">
            {STATUSES.map((s) => (
              <button
                key={s}
                type="button"
                className="preset"
                aria-pressed={view.statuses.includes(s)}
                onClick={() => filter({ statuses: toggle(view.statuses, s, !view.statuses.includes(s)) })}
              >
                {STATUS_LABELS[s]}
              </button>
            ))}
          </div>
        </div>
        <div className="toolbar-row">
          <label className="inline">
            Tạo từ
            <input type="date" value={view.createdFrom} max={view.createdTo || undefined} onChange={(e) => filter({ createdFrom: e.target.value })} />
          </label>
          <label className="inline">
            đến
            <input type="date" value={view.createdTo} min={view.createdFrom || undefined} onChange={(e) => filter({ createdTo: e.target.value })} />
          </label>
          <label className="inline">
            Hạn chót từ
            <input type="date" value={view.dueFrom} max={view.dueTo || undefined} onChange={(e) => filter({ dueFrom: e.target.value })} />
          </label>
          <label className="inline">
            đến
            <input type="date" value={view.dueTo} min={view.dueFrom || undefined} onChange={(e) => filter({ dueTo: e.target.value })} />
          </label>
          {filtered && (
            <button type="button" className="ghost" onClick={() => filter(NO_FILTER)}>
              Xóa bộ lọc
            </button>
          )}
          <button type="button" className="ghost toolbar-end" title="Tạo nhiều task một lúc từ file .xlsx; có file mẫu để tải về" onClick={() => setImporting(true)}>
            <Icon name="upload" size={16} />
            Nhập Excel
          </button>
          <button
            type="button"
            className="ghost"
            disabled={total === 0}
            title="Tải file .xlsx gồm mọi task khớp bộ lọc, theo thứ tự đang sắp xếp"
            onClick={() => {
              // Phản hồi là file đính kèm nên trình duyệt tải về, trang vẫn ở nguyên chỗ.
              window.location.assign(api.exportTasksUrl(filters));
            }}
          >
            <Icon name="download" size={16} />
            Xuất Excel{total > 0 ? ` (${num(total)} task)` : ""}
          </button>
        </div>
      </div>

      {imported && (
        <p className="banner banner-info" role="status">
          Đã tạo {num(imported.created)} task ở cột Cần làm
          {imported.created > 0 && ` (#${imported.firstId}${imported.lastId !== imported.firstId ? `–#${imported.lastId}` : ""})`}
          {imported.file && ` từ file ${imported.file}`}.{" "}
          <button type="button" className="link" onClick={() => setImported(null)}>
            Ẩn
          </button>
        </p>
      )}
      <ErrorText>{result.error}</ErrorText>
      <BulkDeleteReport result={deleted} onClose={() => setDeleted(null)} />
      <BulkDeleteBar
        ids={[...selection.ids]}
        onClear={selection.clear}
        onDone={(done) => {
          setDeleted(done);
          selection.clear();
          void result.reload();
        }}
      />

      <div className="table-wrap">
        <table className="grid">
          <thead>
            <tr>
              <th className="pick">
                <input
                  type="checkbox"
                  checked={onPage.length > 0 && picked === onPage.length}
                  ref={(el) => {
                    if (el) el.indeterminate = picked > 0 && picked < onPage.length;
                  }}
                  disabled={onPage.length === 0}
                  onChange={(e) => selection.set(onPage, e.target.checked)}
                  aria-label="Chọn mọi task của trang này"
                  title="Chọn hoặc bỏ chọn mọi task của trang này"
                />
              </th>
              {COLUMNS.map((c) => (
                <th key={c.key} className={c.numeric ? "num" : undefined} aria-sort={view.sort === c.key ? (view.dir === "asc" ? "ascending" : "descending") : undefined}>
                  <button type="button" className="sort" onClick={() => sortBy(c.key)} title={`Sắp xếp theo ${c.title === "#" ? "số task" : c.title.toLowerCase()}`}>
                    {c.title}
                    {view.sort === c.key && <Icon name={view.dir === "asc" ? "up" : "down"} size={13} />}
                  </button>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {page?.tasks.map((t) => {
              const due = dueInfo(t);
              return (
                <tr key={t.id}>
                  <td className="pick">
                    <input
                      type="checkbox"
                      checked={selection.ids.has(t.id)}
                      onChange={(e) => selection.set([t.id], e.target.checked)}
                      aria-label={`Chọn task #${t.id} ${t.title}`}
                    />
                  </td>
                  <td className="muted">#{t.id}</td>
                  <td className="grid-title">
                    <a href={`#/list/${t.id}`}>{t.title}</a>
                  </td>
                  <td>
                    <StatusPill status={t.status} waitingFor={t.waitingFor} />
                  </td>
                  <td>{assigneeLabel(t)}</td>
                  <td>{t.projectName}</td>
                  <td>{PRIORITY_LABELS[t.priority]}</td>
                  <td className={due?.overdue ? "nowrap late" : "nowrap"}>{due ? `${due.text}${due.overdue ? " · quá hạn" : ""}` : ""}</td>
                  <td className="nowrap">{when(t.createdAt)}</td>
                  <td className="nowrap">{when(t.updatedAt)}</td>
                  <td className="num">{t.tokens > 0 ? num(t.tokens) : ""}</td>
                </tr>
              );
            })}
            {page && page.tasks.length === 0 && (
              <tr>
                <td colSpan={COLUMNS.length + 1} className="muted grid-empty">
                  {filtered ? "Không có task nào khớp bộ lọc." : "Chưa có task nào."}
                </td>
              </tr>
            )}
            {!page && !result.error && (
              <tr>
                <td colSpan={COLUMNS.length + 1} className="muted grid-empty">
                  Đang tải…
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      <nav className="pager" aria-label="Phân trang">
        <span className="muted small" role="status">
          {total > 0 ? `Hiện ${num(from)}–${num(to)} trong ${num(total)} task` : "0 task"}
        </span>
        <label className="inline">
          Mỗi trang
          <select value={view.pageSize} onChange={(e) => setView((v) => ({ ...v, pageSize: Number(e.target.value), page: 1 }))}>
            {PAGE_SIZES.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </label>
        <span className="pager-buttons">
          <button type="button" className="ghost" disabled={!page || page.page <= 1} onClick={() => setView((v) => ({ ...v, page: 1 }))}>
            Đầu
          </button>
          <button type="button" className="ghost" disabled={!page || page.page <= 1} onClick={() => setView((v) => ({ ...v, page: v.page - 1 }))}>
            Trước
          </button>
          <span className="small">
            Trang {page?.page ?? 1} / {page?.pages ?? 1}
          </span>
          <button type="button" className="ghost" disabled={!page || page.page >= page.pages} onClick={() => setView((v) => ({ ...v, page: v.page + 1 }))}>
            Sau
          </button>
          <button type="button" className="ghost" disabled={!page || page.page >= page.pages} onClick={() => setView((v) => ({ ...v, page: page?.pages ?? 1 }))}>
            Cuối
          </button>
        </span>
      </nav>

      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onImported={(done) => {
            setImported(done);
            void result.reload();
          }}
        />
      )}
    </div>
  );
}
