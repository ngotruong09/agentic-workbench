import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api, type Report, type ReportPeriod, type ReportRow, type ReportTask } from "../api";
import { ErrorText, Icon, StatusPill, dueInfo, money, num, usePoll, useStored, when } from "../ui";

const PERIODS: { key: ReportPeriod; label: string; prev: string; step: string }[] = [
  { key: "week", label: "Tuần", prev: "tuần trước", step: "ngày" },
  { key: "month", label: "Tháng", prev: "tháng trước", step: "ngày" },
  { key: "year", label: "Năm", prev: "năm trước", step: "tháng" },
];

/** Số dòng tối đa của một danh sách trên trang; phần còn lại có đủ trong file Excel. */
const LIST_LIMIT = 100;

const one = new Intl.NumberFormat("vi-VN", { maximumFractionDigits: 1 });

/** Khoảng thời gian dài viết gọn: 40 phút, 5,5 giờ, 2,3 ngày. */
function long(seconds: number): string {
  if (seconds < 3600) return `${Math.round(seconds / 60)} phút`;
  if (seconds < 86400) return `${one.format(seconds / 3600)} giờ`;
  return `${one.format(seconds / 86400)} ngày`;
}

/** Thời gian agent chạy: luôn tính bằng phút hoặc giờ, để cộng và so sánh được giữa các dòng. */
function worked(seconds: number): string {
  return seconds < 3600 ? `${Math.round(seconds / 60)} phút` : `${one.format(seconds / 3600)} giờ`;
}

const rate = (r: ReportRow) => (r.runsOk + r.runsFailed > 0 ? Math.round((r.runsOk * 100) / (r.runsOk + r.runsFailed)) : null);
const problems = (r: ReportRow) => r.runsFailed + r.stalled + r.looping + r.caps;

export default function ReportsPage() {
  const [view, setView] = useStored("reports", { period: "week" as ReportPeriod, date: "", project: 0 });
  const projects = usePoll(api.projects, 60000);
  const report = usePoll(() => api.report(view.period, view.date, view.project), 30000, [view.period, view.date, view.project]);
  // Giữ báo cáo đang hiện trong lúc tải kỳ khác, để trang không nháy về trạng thái trống.
  const [shown, setShown] = useState<Report | null>(null);
  useEffect(() => {
    if (report.data) setShown(report.data);
  }, [report.data]);

  const r = shown;
  const period = PERIODS.find((p) => p.key === view.period) ?? PERIODS[0];
  const loading = !report.data && !report.error;

  return (
    <div className="stack">
      <div className="toolbar">
        <div className="seg" role="group" aria-label="Loại kỳ báo cáo">
          {PERIODS.map((p) => (
            <button key={p.key} type="button" className="ghost" aria-pressed={view.period === p.key} onClick={() => setView({ ...view, period: p.key, date: "" })}>
              {p.label}
            </button>
          ))}
        </div>
        <div className="report-nav">
          <button type="button" className="ghost" disabled={!r} aria-label="Kỳ trước" title="Kỳ trước" onClick={() => r && setView({ ...view, date: r.period.prev })}>
            <Icon name="back" size={16} />
          </button>
          <strong className="report-period">{r ? r.period.label : "…"}</strong>
          <button type="button" className="ghost report-next" disabled={!r} aria-label="Kỳ sau" title="Kỳ sau" onClick={() => r && setView({ ...view, date: r.period.next })}>
            <Icon name="back" size={16} />
          </button>
          <button type="button" className="ghost" disabled={!r || r.period.current} onClick={() => setView({ ...view, date: "" })}>
            Kỳ này
          </button>
        </div>
        <label className="inline">
          Project
          <select value={view.project} onChange={(e) => setView({ ...view, project: Number(e.target.value) })}>
            <option value={0}>Tất cả</option>
            {projects.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          className="ghost toolbar-end"
          disabled={!r}
          title="Tải file .xlsx của kỳ đang xem: tổng quan, theo thời gian, theo project, theo người nhận, theo model, task xong, task quá hạn, sự cố"
          onClick={() => {
            // Phản hồi là file đính kèm nên trình duyệt tải về, trang vẫn ở nguyên chỗ.
            window.location.assign(api.exportReportUrl(view.period, view.date, view.project));
          }}
        >
          <Icon name="download" size={16} />
          Xuất Excel
        </button>
      </div>
      <ErrorText>{report.error}</ErrorText>
      {!r && loading && <p className="muted">Đang tải…</p>}
      {r && (
        <div className={`stack${loading ? " report-loading" : ""}`}>
          <Summary r={r} prev={period.prev} />
          <div className="report-charts">
            <Chart
              title="Task tạo mới và task xong"
              rows={r.buckets}
              series={[
                { name: "Tạo mới", value: (b) => b.created },
                { name: "Xong", value: (b) => b.done },
              ]}
            />
            <Chart title="Token mới" rows={r.buckets} series={[{ name: "Token mới", value: (b) => b.tokens }]} />
          </div>
          <details className="report-details">
            <summary>Bảng số liệu theo {period.step}</summary>
            <RowTable caption="" first="Thời gian" rows={r.buckets} cell={(b) => b.name ?? b.key} columns={TIME_COLUMNS} total={r.summary} />
          </details>
          <RowTable caption="Theo project" first="Project" rows={r.projects} cell={(g) => g.key} columns={GROUP_COLUMNS} empty="Chưa có task hay lần chạy nào trong kỳ này." />
          <RowTable caption="Theo người nhận" first="Người nhận" rows={r.assignees} cell={(g) => g.key} columns={GROUP_COLUMNS} empty="Chưa có task hay lần chạy nào trong kỳ này." />
          <RowTable caption="Theo model" first="Provider · model" rows={r.models} cell={(g) => g.key} columns={MODEL_COLUMNS} empty="Chưa có lần chạy nào trong kỳ này." />
          <DoneTable tasks={r.doneTasks} />
          <OverdueTable tasks={r.overdueTasks} current={r.period.current} />
          <ProblemTable report={r} />
          <p className="muted small">
            Tuần tính từ thứ hai tới chủ nhật, theo giờ của máy. “Còn mở” và “quá hạn” tính ở {r.period.current ? "lúc lập báo cáo" : "cuối kỳ"} (
            {when(r.asOf)}). Task đã xóa không còn trong báo cáo. “Token mới” là token vào không lấy từ cache cộng token ra, gồm cả lượt trả lời trong
            trang Chat. Tỷ lệ thành công tính trên các lần chạy có kết quả, không tính lần bạn bấm dừng.
          </p>
        </div>
      )}
    </div>
  );
}

// ---------- Ô số tổng quan ----------

/** Mức thay đổi so với kỳ trước. good cho biết tăng là tốt, giảm là tốt, hay không tốt không xấu. */
function Delta(props: { cur: number; prev: number; than: string; good?: "up" | "down"; format?: (n: number) => string }) {
  const diff = props.cur - props.prev;
  const format = props.format ?? num;
  if (Math.abs(diff) < 1e-9) return <span className="tile-note">Bằng {props.than}</span>;
  const tone = !props.good ? "" : (diff > 0) === (props.good === "up") ? " delta-good" : " delta-bad";
  return (
    <span className={`tile-note delta${tone}`}>
      <span aria-hidden="true">{diff > 0 ? "▲" : "▼"}</span> {diff > 0 ? "Tăng" : "Giảm"} {format(Math.abs(diff))} so với {props.than}
    </span>
  );
}

function Tile(props: { label: string; value: ReactNode; children?: ReactNode }) {
  return (
    <div className="tile">
      <span className="tile-label">{props.label}</span>
      <span className="tile-value">{props.value}</span>
      {props.children}
    </div>
  );
}

function Summary({ r, prev }: { r: Report; prev: string }) {
  const s = r.summary;
  const p = r.previous;
  const ok = rate(s);
  return (
    <div className="tiles">
      <Tile label="Task xong" value={num(s.done)}>
        <Delta cur={s.done} prev={p.done} than={prev} good="up" />
        <span className="tile-note">
          {s.doneOnTime + s.doneLate > 0 ? `Đúng hạn ${num(s.doneOnTime)} · trễ hạn ${num(s.doneLate)}` : "Không task nào có hạn chót"}
          {s.done > 0 && ` · trung bình ${long(s.leadSeconds)} mỗi task`}
        </span>
      </Tile>
      <Tile label="Task tạo mới" value={num(s.created)}>
        <Delta cur={s.created} prev={p.created} than={prev} />
        <span className="tile-note">{s.discarded > 0 ? `${num(s.discarded)} task bị bỏ trong kỳ` : "Không task nào bị bỏ"}</span>
      </Tile>
      <Tile label={r.period.current ? "Task còn mở lúc này" : "Task còn mở cuối kỳ"} value={num(s.open)}>
        <Delta cur={s.open} prev={p.open} than={`cuối ${prev}`} />
        <span className="tile-note">{s.overdue > 0 ? `${num(s.overdue)} task đã quá hạn` : "Không task nào quá hạn"}</span>
      </Tile>
      <Tile label="Lần chạy của agent" value={num(s.runs)}>
        <Delta cur={s.runs} prev={p.runs} than={prev} />
        <span className="tile-note">
          {ok === null ? "Chưa có lần chạy nào có kết quả" : `Thành công ${ok}% · lỗi ${num(s.runsFailed)}`}
          {s.chatTurns > 0 && ` · ${num(s.chatTurns)} lượt chat`}
        </span>
      </Tile>
      <Tile label="Token mới" value={num(s.tokens)}>
        <Delta cur={s.tokens} prev={p.tokens} than={prev} />
        <span className="tile-note">{num(s.cachedTokens)} token đọc từ cache</span>
      </Tile>
      <Tile label="Chi phí (USD)" value={money(s.cost)}>
        <Delta cur={s.cost} prev={p.cost} than={prev} format={money} />
        <span className="tile-note">Agent chạy tổng cộng {worked(s.runSeconds)}</span>
      </Tile>
      <Tile label="Sự cố" value={num(problems(s))}>
        <Delta cur={problems(s)} prev={problems(p)} than={prev} good="down" />
        <span className="tile-note">
          Lỗi {num(s.runsFailed)} · im lặng {num(s.stalled)} · lặp {num(s.looping)} · chạm trần {num(s.caps)}
        </span>
      </Tile>
      <Tile label="Lần agent cần bạn" value={num(s.questions + s.plans)}>
        <Delta cur={s.questions + s.plans} prev={p.questions + p.plans} than={prev} />
        <span className="tile-note">
          Hỏi lại {num(s.questions)} · plan chờ duyệt {num(s.plans)}
        </span>
      </Tile>
    </div>
  );
}

// ---------- Biểu đồ cột ----------

interface Series {
  name: string;
  value: (row: ReportRow) => number;
}

/** Số lớn viết gọn cho trục dọc: 200K, 1,5M. */
const compact = (v: number) => (v >= 1e6 ? `${one.format(v / 1e6)}M` : v >= 1000 ? `${one.format(v / 1000)}K` : num(v));

/** Mốc trên cùng của trục dọc: số tròn nhỏ nhất không thấp hơn max, chia được thành 4 khoảng đều. */
function niceTop(max: number): number {
  if (max <= 4) return 4;
  const unit = 10 ** Math.floor(Math.log10(max / 4));
  for (const m of [1, 2, 2.5, 5, 10]) {
    if (unit * m * 4 >= max) return unit * m * 4;
  }
  return unit * 40;
}

/** Cột bo tròn ở đầu số liệu, vuông ở chân. */
function column(x: number, y: number, w: number, h: number): string {
  const r = Math.min(4, w / 2, h);
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}

/** Biểu đồ cột theo thời gian. Mọi giá trị cũng có trong bảng số liệu bên dưới, nên chú giải khi rê chuột chỉ là tiện thêm. */
function Chart({ title, rows, series }: { title: string; rows: ReportRow[]; series: Series[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [hover, setHover] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => setWidth(el.clientWidth);
    measure();
    const watch = new ResizeObserver(measure);
    watch.observe(el);
    return () => watch.disconnect();
  }, []);

  const values = rows.map((row) => series.map((s) => s.value(row)));
  const max = Math.max(0, ...values.flat());
  const top = niceTop(max);
  const ticks = [0, 1, 2, 3, 4].map((i) => (top / 4) * i);
  const tick = (v: number) => (top >= 10000 ? compact(v) : num(v));

  const height = 220;
  const pad = { left: 14 + Math.max(...ticks.map((v) => tick(v).length)) * 7, right: 8, top: 10, bottom: 26 };
  const plotW = Math.max(0, width - pad.left - pad.right);
  const plotH = height - pad.top - pad.bottom;
  const band = rows.length > 0 ? plotW / rows.length : 0;
  const gap = 2;
  const barW = Math.max(1, Math.min(24, (band - gap * (series.length - 1) - Math.min(8, band * 0.3)) / series.length));
  const groupW = barW * series.length + gap * (series.length - 1);
  const y = (v: number) => pad.top + plotH - (v / top) * plotH;
  // Nhãn trục ngang: bỏ bớt cho khỏi đè nhau khi cột hẹp.
  const labelW = Math.max(...rows.map((row) => row.key.length), 1) * 6.6 + 10;
  const every = band > 0 ? Math.max(1, Math.ceil(labelW / band)) : 1;
  const tipLeft = hover === null ? 0 : Math.max(0, Math.min(pad.left + band * hover + band / 2 - 90, width - 180));

  return (
    <section className="chart card">
      <header className="chart-head">
        <h3>{title}</h3>
        {series.length > 1 && (
          <div className="chart-legend">
            {series.map((s, i) => (
              <span key={s.name} className="chart-key">
                <span className={`chart-swatch chart-s${i + 1}`} aria-hidden="true" />
                {s.name}
              </span>
            ))}
          </div>
        )}
      </header>
      <div className="chart-box" ref={box} onPointerLeave={() => setHover(null)}>
        {max === 0 ? (
          <p className="chart-empty muted">Chưa có số liệu trong kỳ này.</p>
        ) : (
          width > 0 && (
            <svg width={width} height={height} role="img" aria-label={`${title}: biểu đồ cột theo thời gian. Số liệu có trong bảng bên dưới.`}>
              {ticks.map((v) => (
                <g key={v}>
                  <line className={v === 0 ? "chart-base" : "chart-grid"} x1={pad.left} x2={width - pad.right} y1={y(v)} y2={y(v)} />
                  <text className="chart-tick" x={pad.left - 8} y={y(v) + 4} textAnchor="end">
                    {tick(v)}
                  </text>
                </g>
              ))}
              {rows.map((row, i) => {
                const x0 = pad.left + band * i;
                return (
                  <g key={row.key}>
                    {hover === i && <rect className="chart-hover" x={x0} y={pad.top} width={band} height={plotH} />}
                    {values[i].map((v, k) =>
                      v > 0 ? (
                        <path key={k} className={`chart-bar chart-s${k + 1}`} d={column(x0 + (band - groupW) / 2 + k * (barW + gap), y(v), barW, pad.top + plotH - y(v))} />
                      ) : null,
                    )}
                    {i % every === 0 && (
                      <text className="chart-tick" x={x0 + band / 2} y={height - 8} textAnchor="middle">
                        {row.key}
                      </text>
                    )}
                    <rect className="chart-hit" x={x0} y={pad.top} width={band} height={plotH + pad.bottom} onPointerEnter={() => setHover(i)} onPointerMove={() => setHover(i)} />
                  </g>
                );
              })}
            </svg>
          )
        )}
        {hover !== null && max > 0 && rows[hover] && (
          <div className="chart-tip" style={{ left: tipLeft }} role="status">
            <span className="chart-tip-title">{rows[hover].name ?? rows[hover].key}</span>
            {series.map((s, k) => (
              <span key={s.name} className="chart-tip-row">
                <span className={`chart-line chart-s${k + 1}`} aria-hidden="true" />
                <strong>{num(values[hover][k])}</strong>
                <span>{s.name}</span>
              </span>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}

// ---------- Bảng ----------

interface Column {
  title: string;
  cell: (row: ReportRow) => ReactNode;
}

const percent = (row: ReportRow) => {
  const v = rate(row);
  return v === null ? "–" : `${v}%`;
};

const TIME_COLUMNS: Column[] = [
  { title: "Tạo mới", cell: (r) => num(r.created) },
  { title: "Xong", cell: (r) => num(r.done) },
  { title: "Bị bỏ", cell: (r) => num(r.discarded) },
  { title: "Lần chạy", cell: (r) => num(r.runs) },
  { title: "Lỗi", cell: (r) => num(r.runsFailed) },
  { title: "Lượt chat", cell: (r) => num(r.chatTurns) },
  { title: "Token mới", cell: (r) => num(r.tokens) },
  { title: "Chi phí", cell: (r) => money(r.cost) },
];

const GROUP_COLUMNS: Column[] = [
  { title: "Tạo mới", cell: (r) => num(r.created) },
  { title: "Xong", cell: (r) => num(r.done) },
  { title: "Trễ hạn", cell: (r) => num(r.doneLate) },
  { title: "Còn mở", cell: (r) => num(r.open) },
  { title: "Quá hạn", cell: (r) => num(r.overdue) },
  { title: "Lần chạy", cell: (r) => num(r.runs) },
  { title: "Thành công", cell: percent },
  { title: "Lượt chat", cell: (r) => num(r.chatTurns) },
  { title: "Token mới", cell: (r) => num(r.tokens) },
  { title: "Chi phí", cell: (r) => money(r.cost) },
  { title: "Agent chạy", cell: (r) => (r.runSeconds > 0 ? worked(r.runSeconds) : "–") },
];

const MODEL_COLUMNS: Column[] = [
  { title: "Lần chạy", cell: (r) => num(r.runs) },
  { title: "Lượt chat", cell: (r) => num(r.chatTurns) },
  { title: "Token mới", cell: (r) => num(r.tokens) },
  { title: "Vào", cell: (r) => num(r.inputTokens) },
  { title: "Ra", cell: (r) => num(r.outputTokens) },
  { title: "Từ cache", cell: (r) => num(r.cachedTokens) },
  { title: "Chi phí", cell: (r) => money(r.cost) },
];

function RowTable(props: { caption: string; first: string; rows: ReportRow[]; cell: (row: ReportRow) => ReactNode; columns: Column[]; empty?: string; total?: ReportRow }) {
  return (
    <div className="table-wrap">
      <table>
        {props.caption && <caption>{props.caption}</caption>}
        <thead>
          <tr>
            <th>{props.first}</th>
            {props.columns.map((c) => (
              <th key={c.title} className="n">
                {c.title}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.rows.length === 0 && (
            <tr>
              <td colSpan={props.columns.length + 1} className="muted">
                {props.empty}
              </td>
            </tr>
          )}
          {props.rows.map((row) => (
            <tr key={row.key}>
              <td>{props.cell(row)}</td>
              {props.columns.map((c) => (
                <td key={c.title} className="n">
                  {c.cell(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
        {props.total && (
          <tfoot>
            <tr>
              <th>Cả kỳ</th>
              {props.columns.map((c) => (
                <td key={c.title} className="n">
                  {c.cell(props.total!)}
                </td>
              ))}
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}

const TaskLink = ({ task }: { task: ReportTask }) => (
  <a href={`#/reports/${task.id}`}>
    #{task.id} {task.title}
  </a>
);

function More({ shown, total, columns }: { shown: number; total: number; columns: number }) {
  if (total <= shown) return null;
  return (
    <tfoot>
      <tr>
        <td colSpan={columns} className="muted">
          Còn {num(total - shown)} dòng nữa; file Excel có đủ.
        </td>
      </tr>
    </tfoot>
  );
}

function DoneTable({ tasks }: { tasks: ReportTask[] }) {
  const list = tasks.slice(0, LIST_LIMIT);
  return (
    <div className="table-wrap">
      <table>
        <caption>Task xong trong kỳ ({num(tasks.length)})</caption>
        <thead>
          <tr>
            <th>Task</th>
            <th>Project</th>
            <th>Người nhận</th>
            <th>Xong lúc</th>
            <th className="n">Mất bao lâu</th>
            <th>Hạn chót</th>
            <th className="n">Token</th>
          </tr>
        </thead>
        <tbody>
          {list.length === 0 && (
            <tr>
              <td colSpan={7} className="muted">
                Chưa có task nào xong trong kỳ này.
              </td>
            </tr>
          )}
          {list.map((t) => (
            <tr key={t.id}>
              <td>
                <TaskLink task={t} />
              </td>
              <td>{t.project || "–"}</td>
              <td>{t.assignee}</td>
              <td>{when(t.doneAt)}</td>
              <td className="n">{long(t.leadSeconds)}</td>
              <td>{t.dueDate ? `${dueInfo(t)?.text} · ${t.late ? "trễ hạn" : "đúng hạn"}` : "–"}</td>
              <td className="n">{num(t.tokens)}</td>
            </tr>
          ))}
        </tbody>
        <More shown={list.length} total={tasks.length} columns={7} />
      </table>
    </div>
  );
}

function OverdueTable({ tasks, current }: { tasks: ReportTask[]; current: boolean }) {
  const list = tasks.slice(0, LIST_LIMIT);
  return (
    <div className="table-wrap">
      <table>
        <caption>
          Task quá hạn chưa xong {current ? "lúc này" : "ở cuối kỳ"} ({num(tasks.length)})
        </caption>
        <thead>
          <tr>
            <th>Task</th>
            <th>Project</th>
            <th>Người nhận</th>
            <th>Trạng thái hiện tại</th>
            <th>Hạn chót</th>
            <th className="n">Đã trễ</th>
          </tr>
        </thead>
        <tbody>
          {list.length === 0 && (
            <tr>
              <td colSpan={6} className="muted">
                Không có task nào quá hạn.
              </td>
            </tr>
          )}
          {list.map((t) => (
            <tr key={t.id}>
              <td>
                <TaskLink task={t} />
              </td>
              <td>{t.project || "–"}</td>
              <td>{t.assignee}</td>
              <td>
                <StatusPill status={t.status} waitingFor={t.waitingFor} />
              </td>
              <td>{dueInfo(t)?.text}</td>
              <td className="n">{t.daysLate > 0 ? `${num(t.daysLate)} ngày` : "dưới 1 ngày"}</td>
            </tr>
          ))}
        </tbody>
        <More shown={list.length} total={tasks.length} columns={6} />
      </table>
    </div>
  );
}

function ProblemTable({ report }: { report: Report }) {
  const list = report.problems.slice(0, LIST_LIMIT);
  return (
    <div className="table-wrap">
      <table>
        <caption>Sự cố trong kỳ ({num(report.problems.length)})</caption>
        <thead>
          <tr>
            <th>Lúc</th>
            <th>Loại</th>
            <th>Task</th>
            <th>Chi tiết</th>
          </tr>
        </thead>
        <tbody>
          {list.length === 0 && (
            <tr>
              <td colSpan={4} className="muted">
                Không có sự cố nào: không lần chạy lỗi, không cảnh báo agent kẹt, không lần chạm trần token.
              </td>
            </tr>
          )}
          {list.map((p, i) => (
            <tr key={i}>
              <td className="nowrap">{when(p.at)}</td>
              <td className="nowrap">{p.label}</td>
              <td className="report-task">{p.taskId === null ? "–" : p.title ? <a href={`#/reports/${p.taskId}`}>#{p.taskId} {p.title}</a> : `#${p.taskId} (đã xóa)`}</td>
              <td className="report-message">{p.message}</td>
            </tr>
          ))}
        </tbody>
        <More shown={list.length} total={report.problems.length} columns={4} />
      </table>
    </div>
  );
}
