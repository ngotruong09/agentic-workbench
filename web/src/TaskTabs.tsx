import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Task, TaskStatus } from "./api";
import { Icon, statusLabel } from "./ui";

/**
 * Một task đang mở thành tab. from là trang đã mở nó (ví dụ "/list"): nút quay về của task trả về đó. Tên và trạng thái
 * được nhớ kèm để dải tab hiện ngay khi mở lại workbench, trước khi trang của task kịp tải.
 */
export interface TaskTab {
  id: number;
  from: string;
  title: string;
  /** Rỗng khi chưa biết, hoặc khi task không mở được. */
  status: TaskStatus | "";
  waitingFor: Task["waitingFor"];
}

const KEY = "workbench.taskTabs";

function read(): TaskTab[] {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    if (!Array.isArray(raw)) return [];
    const seen = new Set<number>();
    return raw.flatMap((x: Partial<TaskTab> | null) => {
      const id = Number(x?.id);
      if (!Number.isInteger(id) || id <= 0 || seen.has(id) || typeof x?.from !== "string" || !/^\/[a-z]+$/.test(x.from)) return [];
      seen.add(id);
      return [{ id, from: x.from, title: typeof x.title === "string" ? x.title : "", status: x.status ?? "", waitingFor: x.waitingFor ?? "" }];
    });
  } catch {
    return [];
  }
}

/** Các task đang mở thành tab; được nhớ trong trình duyệt để còn nguyên khi tải lại trang hoặc mở lại workbench. */
export function useTaskTabs() {
  const [tabs, setTabs] = useState(read);
  useEffect(() => {
    try {
      localStorage.setItem(KEY, JSON.stringify(tabs));
    } catch {
      // Không lưu được thì các tab chỉ giữ tới khi tải lại trang.
    }
  }, [tabs]);

  /** Mở task thành tab ở cuối dải; task đã có tab thì chỉ ghi lại trang vừa mở nó. */
  const open = useCallback((id: number, from: string) => {
    setTabs((prev) => {
      const tab = prev.find((t) => t.id === id);
      if (!tab) return [...prev, { id, from, title: "", status: "", waitingFor: "" }];
      return tab.from === from ? prev : prev.map((t) => (t.id === id ? { ...t, from } : t));
    });
  }, []);
  const close = useCallback((id: number) => setTabs((prev) => prev.filter((t) => t.id !== id)), []);
  /** Ghi tên và trạng thái mới nhất của task vào tab của nó. */
  const note = useCallback((id: number, info: Pick<TaskTab, "title" | "status" | "waitingFor">) => {
    setTabs((prev) => {
      const tab = prev.find((t) => t.id === id);
      if (!tab || (tab.title === info.title && tab.status === info.status && tab.waitingFor === info.waitingFor)) return prev;
      return prev.map((t) => (t.id === id ? { ...t, ...info } : t));
    });
  }, []);
  return { tabs, open, close, note };
}

/**
 * Dải tab các task đang mở, hiện ở đầu mọi trang. Bấm một tab để sang task đó; bấm dấu × (hoặc bấm nút giữa của chuột
 * vào tab) để đóng. Chấm màu cho biết trạng thái, để đang làm task này vẫn thấy agent của task kia đã xong chưa.
 */
export function TaskTabs(props: { tabs: TaskTab[]; active: number | null; onClose: (id: number) => void }) {
  const current = useRef<HTMLLIElement>(null);
  // Nhiều tab thì dải tự cuộn ngang; tab đang xem luôn được đưa vào tầm nhìn.
  useEffect(() => {
    current.current?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [props.active]);
  // Thanh nút của trang task dính ngay dưới dải tab, nên cần biết dải cao bao nhiêu (dải cao thêm khi có thanh cuộn ngang).
  const strip = useRef<HTMLElement>(null);
  const some = props.tabs.length > 0;
  useLayoutEffect(() => {
    const el = strip.current;
    const root = document.documentElement;
    if (!el) return;
    const set = () => root.style.setProperty("--task-tabs-h", `${el.offsetHeight}px`);
    set();
    const watch = new ResizeObserver(set);
    watch.observe(el);
    return () => {
      watch.disconnect();
      root.style.removeProperty("--task-tabs-h");
    };
  }, [some]);
  if (!some) return null;
  return (
    <nav className="task-tabs" aria-label="Task đang mở" ref={strip}>
      <ul>
        {props.tabs.map((t) => {
          const on = t.id === props.active;
          const state = t.status ? statusLabel({ status: t.status, waitingFor: t.waitingFor }) : "";
          return (
            <li key={t.id} ref={on ? current : undefined} className={on ? "task-tab task-tab-on" : "task-tab"}>
              <a
                href={`#${t.from}/${t.id}`}
                aria-current={on ? "page" : undefined}
                title={`#${t.id} ${t.title}${state ? ` · ${state}` : ""}`}
                onAuxClick={(e) => {
                  if (e.button !== 1) return;
                  e.preventDefault();
                  props.onClose(t.id);
                }}
              >
                <span className="task-tab-dot" data-status={t.status} aria-hidden="true" />
                <span className="task-tab-id">#{t.id}</span>
                <span className="task-tab-title">{t.title || "Đang tải…"}</span>
                {state && <span className="sr-only"> ({state})</span>}
              </a>
              <button type="button" className="task-tab-close" aria-label={`Đóng tab task #${t.id}`} title="Đóng tab" onClick={() => props.onClose(t.id)}>
                <Icon name="close" size={13} />
              </button>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
