import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import type { Assignee, Priority, Task, TaskProgress, TaskStatus } from "./api";

const ICONS = {
  board: "M4 5h4v14H4zM10 5h4v8h-4zM16 5h4v11h-4z",
  calendar: "M8 3v3M16 3v3M4 10h16M6 5h12a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z",
  chart: "M3 20h18M7 20v-7M12 20V5M17 20v-10",
  activity: "M3 12h4l3-8 4 16 3-8h4",
  settings: "M4 7h9M17 7h3M4 17h3M11 17h9M15 4.5v5M9 14.5v5",
  plus: "M12 5v14M5 12h14",
  search: "M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20 20l-3.6-3.6",
  spark: "M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9zM19 16v4M17 18h4",
  user: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM5 20a7 7 0 0 1 14 0",
  team: "M9 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM3 19a6 6 0 0 1 12 0M16 5.2a3 3 0 0 1 0 5.6M17.5 14.3A6 6 0 0 1 21 19",
  up: "M12 19V5M6 11l6-6 6 6",
  down: "M12 5v14M6 13l6 6 6-6",
  clock: "M12 7v5l3 2M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z",
  back: "M15 6l-6 6 6 6",
  gantt: "M4 6h9M8 12h10M6 18h7M4 3v18",
  book: "M5 4h11a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3zM5 17a3 3 0 0 1 3-3h11M9 8h6",
  folder: "M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
  plug: "M9 3v5M15 3v5M7 8h10v3a5 5 0 0 1-10 0zM12 16v5",
  link: "M9 12h6M10 8H8a4 4 0 0 0 0 8h2M14 8h2a4 4 0 0 1 0 8h-2",
  table: "M4 5h16v14H4zM4 10h16M4 15h16M10 5v14",
  download: "M12 4v11M7 11l5 5 5-5M5 20h14",
  upload: "M12 16V5M7 9l5-5 5 5M5 20h14",
  chat: "M5 5h14a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-7l-5 4v-4H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z",
  clip: "M20 11.5l-7.8 7.8a5 5 0 0 1-7-7l8.4-8.5a3.3 3.3 0 0 1 4.7 4.7l-8.4 8.4a1.7 1.7 0 0 1-2.4-2.4l7.8-7.7",
  send: "M4 12l16-8-6 16-3-7z",
  stop: "M7 7h10v10H7z",
  check: "M5 12.5l4.5 4.5L19 7.5",
  report: "M7 3h7l4 4v14H7zM14 3v4h4M10 17v-3M13 17v-6M16 17v-2",
  copy: "M9 8h10v12H9zM15 8V4H5v12h4",
  code: "M8 7l-5 5 5 5M16 7l5 5-5 5M13.5 5l-3 14",
  terminal: "M4 5h16v14H4zM7.5 9.5l3 2.5-3 2.5M12.5 14.5h4",
  flow: "M3 5h7v5H3zM14 14h7v5h-7zM10 7.5h4.5a3 3 0 0 1 3 3V14M15 11.5l2.5 2.5 2.5-2.5",
  close: "M6 6l12 12M18 6L6 18",
  undo: "M9 14L4 9l5-5M4 9h10a6 6 0 0 1 0 12h-3",
  chevron: "M6 9l6 6 6-6",
  spinner: "M12 3a9 9 0 1 0 9 9",
} as const;

export type IconName = keyof typeof ICONS;

/** Biểu tượng nét mảnh, chỉ để trang trí: chữ đi kèm mới là nhãn. */
export function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg
      className="icon"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={ICONS[name]} />
    </svg>
  );
}

/** Hình tròn nhỏ cho biết ai nhận task; tên người nhận luôn được viết bên cạnh. */
export function Avatar({ assignee }: { assignee: Assignee }) {
  if (assignee === "agent") {
    return (
      <span className="avatar avatar-agent" aria-hidden="true">
        <Icon name="spark" size={13} />
      </span>
    );
  }
  if (assignee === "crew") {
    return (
      <span className="avatar avatar-agent" aria-hidden="true">
        <Icon name="team" size={13} />
      </span>
    );
  }
  if (assignee === "me") {
    return (
      <span className="avatar avatar-me" aria-hidden="true">
        <Icon name="user" size={13} />
      </span>
    );
  }
  return <span className="avatar avatar-none" aria-hidden="true" />;
}

/** Thanh mức dùng so với trần: đổi sang màu cảnh báo từ 80% và màu lỗi khi chạm trần. Con số luôn được viết bên cạnh. */
export function Meter({ used, cap, label }: { used: number; cap: number; label: string }) {
  const ratio = cap > 0 ? used / cap : 0;
  const level = ratio >= 1 ? " meter-danger" : ratio >= 0.8 ? " meter-warn" : "";
  return (
    <div className={`meter${level}`} role="img" aria-label={`${label}: ${Math.round(ratio * 100)}%`}>
      <span style={{ width: `${Math.min(100, ratio * 100)}%`, minWidth: ratio > 0 ? 4 : 0 }} />
    </div>
  );
}

export const STATUS_LABELS: Record<TaskStatus, string> = {
  todo: "Cần làm",
  doing: "Đang làm",
  queued: "Trong hàng chờ",
  running: "Agent đang chạy",
  review: "Chờ duyệt",
  waiting: "Chờ bạn",
  done: "Xong",
  failed: "Lỗi",
  canceled: "Đã hủy",
  discarded: "Đã bỏ",
};

export const PRIORITY_LABELS: Record<Priority, string> = { high: "Cao", normal: "Thường", low: "Thấp" };

/** Tên người nhận để hiển thị: bạn, chưa gán, agent kèm model, hoặc tên cụm agent. */
export function assigneeLabel(task: Pick<Task, "assignee" | "providerName" | "model" | "crewName">) {
  if (task.assignee === "me") return "Tôi";
  if (task.assignee === "agent") return `${task.providerName || "Agent"}${task.model ? ` · ${task.model}` : ""}`;
  if (task.assignee === "crew") return `Cụm ${task.crewName || "agent"}`;
  return "Chưa gán";
}

/** Bật hoặc tắt một phần tử trong danh sách. */
export function toggle<T>(list: T[], item: T, on: boolean) {
  return on ? [...list.filter((x) => x !== item), item] : list.filter((x) => x !== item);
}

/** Task do workbench chạy (giao cho agent hoặc cụm agent), không phải bạn tự làm. */
export const automated = (task: Pick<Task, "assignee">) => task.assignee === "agent" || task.assignee === "crew";

const pad2 = (n: number) => String(n).padStart(2, "0");

/** Một thời điểm theo giờ máy, dạng YYYY-MM-DDTHH:MM: đúng dạng của ô nhập ngày giờ và của hạn chót có giờ. */
export function localStamp(d: Date) {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

/** Ngày hôm nay theo giờ máy, dạng YYYY-MM-DD (cùng dạng với hạn chót không có giờ). */
export const today = () => localStamp(new Date()).slice(0, 10);

/** Thời điểm hạn chót hết hiệu lực: hạn không có giờ thì tính tới hết ngày đó. */
export function dueTime(dueDate: string): Date | null {
  if (!dueDate) return null;
  const d = new Date(dueDate.includes("T") ? dueDate : `${dueDate}T23:59:59`);
  return Number.isNaN(d.getTime()) ? null : d;
}

/** Hạn chót để hiển thị, kèm cờ quá hạn (chỉ tính khi task chưa đóng). */
export function dueInfo(task: Pick<Task, "dueDate" | "status">) {
  if (!task.dueDate) return null;
  const [date, time] = task.dueDate.split("T");
  const [y, m, d] = date.split("-");
  const closed = task.status === "done" || task.status === "discarded";
  const late = time ? task.dueDate < localStamp(new Date()) : date < today();
  return { text: `${d}/${m}/${y}${time ? ` ${time}` : ""}`, overdue: !closed && late };
}

/** Nhãn trạng thái của một task; task đang chờ bạn thì nói rõ chờ việc gì. */
export function statusLabel(task: Pick<Task, "status" | "waitingFor">) {
  if (task.status === "waiting") return task.waitingFor === "plan" ? "Chờ duyệt plan" : "Agent đang hỏi";
  return STATUS_LABELS[task.status] ?? task.status;
}

const numberFormat = new Intl.NumberFormat("vi-VN");
const timeFormat = new Intl.DateTimeFormat("vi-VN", { dateStyle: "short", timeStyle: "short" });
const clockFormat = new Intl.DateTimeFormat("vi-VN", { timeStyle: "medium" });

export const num = (n: number) => numberFormat.format(n);
export const when = (iso: string | null) => (iso ? timeFormat.format(new Date(iso)) : "chưa có");
export const clock = (iso: string) => clockFormat.format(new Date(iso));
export const money = (n: number) => (n === 0 ? "0" : n.toLocaleString("vi-VN", { maximumFractionDigits: 4 }));
export const message = (err: unknown) => (err instanceof Error ? err.message : String(err));

export function StatusPill({ status, waitingFor = "" }: { status: TaskStatus; waitingFor?: Task["waitingFor"] }) {
  return <span className={`pill pill-${status}`}>{statusLabel({ status, waitingFor })}</span>;
}

/** Khoảng thời gian viết gọn: 45 giây, 4 phút, 1 giờ 5 phút. */
export function span(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s} giây`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} phút`;
  const h = Math.floor(m / 60);
  return m % 60 === 0 ? `${h} giờ` : `${h} giờ ${m % 60} phút`;
}

/** Giờ hiện tại, tự cập nhật mỗi giây, để các dòng "x giây trước" tự chạy. */
export function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
}

/**
 * Tình trạng của lần chạy đang diễn ra: bước, đã chạy bao lâu, lần cuối có động tĩnh, đang làm gì. compact là bản gọn
 * cho thẻ task trên bảng.
 */
export function RunProgress({ progress, compact = false }: { progress: TaskProgress; compact?: boolean }) {
  const now = useNow();
  const running = span(now - Date.parse(progress.startedAt));
  const quiet = span(now - Date.parse(progress.lastEventAt));
  const step =
    progress.steps === 0
      ? ""
      : progress.step === 0
        ? `Chưa vào bước nào (${progress.steps} bước)`
        : `Bước ${progress.step}/${progress.steps}${progress.role ? ` · ${progress.role}` : ""}`;
  const warning = progress.looping
    ? `Có thể đang lặp: cùng một thao tác ${progress.repeats} lần liên tiếp`
    : progress.stalled
      ? `Có thể đang kẹt: im lặng ${quiet}`
      : "";
  return (
    <span className={`run-progress${compact ? " run-progress-compact" : ""}${warning ? " run-progress-warn" : ""}`}>
      {warning && <span className="run-progress-alert">{warning}</span>}
      {step && <span className="run-progress-step">{step}</span>}
      <span>
        Chạy {running} · động tĩnh cuối {quiet} trước
        {!compact && ` · ${num(progress.turns)} lượt · ${num(progress.tokens)} token`}
      </span>
      <span className="run-progress-doing" title={progress.doing}>
        Đang: {progress.doing}
      </span>
    </span>
  );
}

export function ErrorText({ children }: { children: ReactNode }) {
  if (!children) return null;
  return (
    <p className="error" role="alert">
      {children}
    </p>
  );
}

export const PAGE_SIZES = [20, 50, 100, 200];

/** Thanh phân trang dưới một bảng: đang hiện dòng nào trong tổng số, cỡ trang, và các nút lật trang. */
export function Pager(props: {
  /** Trang đang xem, tính từ 1. */
  page: number;
  pages: number;
  pageSize: number;
  total: number;
  /** Tên của một dòng, ví dụ "task". */
  unit: string;
  onPage: (page: number) => void;
  onPageSize: (size: number) => void;
}) {
  const { page, pages, pageSize, total } = props;
  const from = total > 0 ? (page - 1) * pageSize + 1 : 0;
  const to = Math.min(page * pageSize, total);
  return (
    <nav className="pager" aria-label="Phân trang">
      <span className="muted small" role="status">
        {total > 0 ? `Hiện ${num(from)}–${num(to)} trong ${num(total)} ${props.unit}` : `0 ${props.unit}`}
      </span>
      <label className="inline">
        Mỗi trang
        <select value={pageSize} onChange={(e) => props.onPageSize(Number(e.target.value))}>
          {PAGE_SIZES.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </label>
      <span className="pager-buttons">
        <button type="button" className="ghost" disabled={page <= 1} onClick={() => props.onPage(1)}>
          Đầu
        </button>
        <button type="button" className="ghost" disabled={page <= 1} onClick={() => props.onPage(page - 1)}>
          Trước
        </button>
        <span className="small">
          Trang {num(page)} / {num(pages)}
        </span>
        <button type="button" className="ghost" disabled={page >= pages} onClick={() => props.onPage(page + 1)}>
          Sau
        </button>
        <button type="button" className="ghost" disabled={page >= pages} onClick={() => props.onPage(pages)}>
          Cuối
        </button>
      </span>
    </nav>
  );
}

/**
 * Tải dữ liệu rồi tải lại định kỳ; kết quả của lần gọi cũ bị bỏ qua nếu có lần gọi mới hơn. skip (nếu có) được hỏi trước
 * mỗi lần tải lại định kỳ: trả về true thì bỏ qua lần đó, dùng cho phần đang bị che (như một tab task không được xem).
 */
export function usePoll<T>(load: () => Promise<T>, intervalMs: number, deps: unknown[] = [], skip?: () => boolean) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  const skipRef = useRef(skip);
  skipRef.current = skip;
  const seq = useRef(0);

  const reload = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const result = await loadRef.current();
      if (mine === seq.current) {
        setData(result);
        setError(null);
      }
    } catch (err) {
      if (mine === seq.current) setError(message(err));
    }
  }, []);

  useEffect(() => {
    setData(null);
    void reload();
    const timer = window.setInterval(() => {
      if (!document.hidden && !skipRef.current?.()) void reload();
    }, intervalMs);
    return () => {
      seq.current++;
      window.clearInterval(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reload, intervalMs, ...deps]);

  return { data, error, reload, setData };
}

/** Giữ một giá trị trong sessionStorage để bộ lọc còn nguyên khi mở một task rồi quay lại trang. */
export function useStored<T>(key: string, initial: T) {
  const [value, setValue] = useState<T>(() => {
    try {
      const raw = sessionStorage.getItem(key);
      return raw === null ? initial : { ...initial, ...(JSON.parse(raw) as T) };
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

/** Một lựa chọn bật/tắt của giao diện (ví dụ thu gọn một khung), nhớ trong trình duyệt cho những lần mở sau. */
export function useSavedFlag(key: string) {
  const [on, setOn] = useState(() => {
    try {
      return localStorage.getItem(key) === "1";
    } catch {
      return false;
    }
  });
  const flip = () =>
    setOn((was) => {
      try {
        localStorage.setItem(key, was ? "0" : "1");
      } catch {
        // Không lưu được thì lựa chọn chỉ giữ tới khi tải lại trang.
      }
      return !was;
    });
  return [on, flip] as const;
}

/** Chạy một thao tác bất đồng bộ, giữ trạng thái đang chạy và lỗi để hiển thị. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = useCallback(async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      return true;
    } catch (err) {
      setError(message(err));
      return false;
    } finally {
      setBusy(false);
    }
  }, []);
  return { busy, error, run, setError };
}

/** Nút cho thao tác khó hoàn tác: bấm lần đầu để hỏi lại, bấm lần hai mới thực hiện. */
export function ConfirmButton(props: {
  label: string;
  confirmLabel: string;
  onConfirm: () => void;
  disabled?: boolean;
  className?: string;
}) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const timer = window.setTimeout(() => setArmed(false), 8000);
    return () => window.clearTimeout(timer);
  }, [armed]);
  if (!armed) {
    return (
      <button type="button" className={props.className} disabled={props.disabled} onClick={() => setArmed(true)}>
        {props.label}
      </button>
    );
  }
  return (
    <span className="confirm">
      <button
        type="button"
        className="danger"
        disabled={props.disabled}
        onClick={() => {
          setArmed(false);
          props.onConfirm();
        }}
      >
        {props.confirmLabel}
      </button>
      <button type="button" className="ghost" onClick={() => setArmed(false)}>
        Thôi
      </button>
    </span>
  );
}
