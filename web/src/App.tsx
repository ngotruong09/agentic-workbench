import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api } from "./api";
import { TaskTabs, useTaskTabs, type TaskTab } from "./TaskTabs";
import { Icon, Meter, num, usePoll, useSavedFlag, type IconName } from "./ui";
import ActivityPage from "./pages/Activity";
import ChatPage from "./pages/Chat";
import CrewsPage from "./pages/Crews";
import FlowPage from "./pages/Flow";
import GanttPage from "./pages/Gantt";
import ReportsPage from "./pages/Reports";
import SchedulesPage from "./pages/Schedules";
import SettingsPage from "./pages/Settings";
import SkillsPage from "./pages/Skills";
import TaskDetailPage from "./pages/TaskDetail";
import TaskListPage from "./pages/TaskList";
import TemplatesPage from "./pages/Templates";
import TasksPage from "./pages/Tasks";
import UsagePage from "./pages/Usage";

const NAV: { path: string; label: string; icon: IconName; title: string; desc: string }[] = [
  {
    path: "/tasks",
    label: "Task",
    icon: "board",
    title: "Bảng task",
    desc: "Danh mục việc cần làm. Task giao cho agent hoặc một cụm agent chạy khi bạn chuyển nó sang Đang làm hoặc khi tới giờ bắt đầu; bạn duyệt kết quả trước khi task được coi là xong.",
  },
  {
    path: "/list",
    label: "Danh sách",
    icon: "table",
    title: "Danh sách task",
    desc: "Mọi task dạng lưới: lọc theo nhiều tiêu chí, sắp xếp theo cột, lật trang và xuất báo cáo Excel.",
  },
  {
    path: "/templates",
    label: "Mẫu task",
    icon: "copy",
    title: "Mẫu task",
    desc: "Soạn sẵn những task hay lặp lại. Khi cần thì bấm một lần là có task mới, không phải điền lại.",
  },
  {
    path: "/chat",
    label: "Chat",
    icon: "chat",
    title: "Chat với agent",
    desc: "Trao đổi với agent để làm rõ công việc, rồi chốt thành danh sách task.",
  },
  {
    path: "/gantt",
    label: "Gantt",
    icon: "gantt",
    title: "Biểu đồ Gantt",
    desc: "Các task theo thời gian: kế hoạch từ giờ bắt đầu tới hạn chót, thời gian agent thực chạy, và thứ tự giữa các task.",
  },
  {
    path: "/flow",
    label: "Sơ đồ",
    icon: "flow",
    title: "Sơ đồ nối task",
    desc: "Kéo từ task này thả sang task kia để nối hai task: task sau chờ task trước xong, và agent bắt đầu với những gì nó đã làm ở task trước (nối tiếp phiên).",
  },
  {
    path: "/crews",
    label: "Cụm agent",
    icon: "team",
    title: "Cụm agent",
    desc: "Dựng cụm nhiều agent chạy nối tiếp bằng CrewAI, ví dụ viết code rồi review rồi bàn giao. Mỗi cụm có tên riêng để giao task.",
  },
  {
    path: "/skills",
    label: "Skill",
    icon: "book",
    title: "Thư viện skill",
    desc: "Skill là bản hướng dẫn cách làm một loại việc. Thêm, sửa, xóa skill ở đây rồi chọn skill cho từng task trong hộp thoại task.",
  },
  {
    path: "/schedules",
    label: "Lịch",
    icon: "calendar",
    title: "Lịch định kỳ",
    desc: "Việc lặp lại theo giờ: tới giờ, lịch tạo một task mới và giao cho agent hoặc cụm agent.",
  },
  {
    path: "/usage",
    label: "Mức dùng",
    icon: "chart",
    title: "Mức dùng",
    desc: "Token và chi phí theo ngày, theo model và theo task.",
  },
  {
    path: "/reports",
    label: "Báo cáo",
    icon: "report",
    title: "Báo cáo",
    desc: "Kết quả công việc theo tuần, tháng hoặc năm: task tạo mới và task xong, lần chạy của agent, token và chi phí, task quá hạn và sự cố. Xuất được ra Excel.",
  },
  {
    path: "/activity",
    label: "Nhật ký",
    icon: "activity",
    title: "Nhật ký hoạt động",
    desc: "300 sự kiện gần nhất: ai chạy gì, lúc nào, kết quả ra sao, và các lần hàng chờ bị dừng vì chạm trần.",
  },
  {
    path: "/settings",
    label: "Cài đặt",
    icon: "settings",
    title: "Cài đặt",
    desc: "Project, provider, MCP server và các giới hạn dành cho agent.",
  },
];

const MINI_KEY = "workbench.sidebarMini";

function useRoute() {
  const read = () => window.location.hash.replace(/^#/, "") || "/tasks";
  const [route, setRoute] = useState(read);
  useEffect(() => {
    const onChange = () => setRoute(read());
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return route;
}

export default function App() {
  const route = useRoute();
  const status = usePoll(api.status, 3000);
  // Thanh bên thu gọn (chỉ còn biểu tượng) hay mở rộng; lựa chọn được nhớ cho lần mở sau.
  const [mini, toggleMini] = useSavedFlag(MINI_KEY);
  const section = "/" + (route.split("/")[1] ?? "");
  // Trang chi tiết task nằm dưới trang đã mở nó (#/tasks/12, #/list/12, #/gantt/12, …), để nút quay về trả đúng chỗ.
  const taskId = route.match(/^\/(?:tasks|list|gantt|flow|usage|reports|activity)\/(\d+)$/)?.[1];
  const current = NAV.find((item) => item.path === section) ?? NAV[0];
  // #/chat là phiên mới, #/chat/7 là phiên số 7.
  const chat = current.path === "/chat";
  const chatId = chat ? route.match(/^\/chat\/(\d+)$/)?.[1] : undefined;
  const s = status.data;

  // Mỗi task đang mở là một tab. Trang của mọi tab được giữ nguyên (chỉ ẩn đi) khi bạn sang tab khác hoặc sang trang
  // khác, để chữ đang gõ trong ô bình luận và log đang mở không mất.
  const { tabs, open, close, note } = useTaskTabs();
  const activeId = taskId ? Number(taskId) : null;
  /** Tab đang xem vừa bị đóng: trong lúc chờ chuyển sang trang khác thì không mở lại nó. */
  const closing = useRef<number | null>(null);
  if (closing.current !== activeId) closing.current = null;
  const fromPath = current.path;
  useEffect(() => {
    if (activeId !== null && closing.current !== activeId) open(activeId, fromPath);
  }, [activeId, fromPath, open]);
  // Task vừa mở có tab ngay trong lần vẽ này, không chờ tới lúc danh sách tab được cập nhật.
  const shownTabs: TaskTab[] =
    activeId !== null && closing.current !== activeId && !tabs.some((t) => t.id === activeId)
      ? [...tabs, { id: activeId, from: fromPath, title: "", status: "", waitingFor: "" }]
      : tabs;
  // Mỗi tab nhớ chỗ đang cuộn tới, để quay lại là thấy đúng chỗ đang đọc dở.
  const scrolls = useRef(new Map<number, number>());
  const viewing = useRef<number | null>(null);
  useEffect(() => {
    const onScroll = () => {
      if (viewing.current !== null) scrolls.current.set(viewing.current, window.scrollY);
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);
  useLayoutEffect(() => {
    viewing.current = activeId;
    if (activeId !== null) window.scrollTo(0, scrolls.current.get(activeId) ?? 0);
  }, [activeId]);
  /** Đóng một tab. Đóng tab đang xem thì sang tab bên cạnh; hết tab (hoặc task vừa bị xóa) thì về trang đã mở nó. */
  const closeTab = (id: number, deleted = false) => {
    const i = shownTabs.findIndex((t) => t.id === id);
    if (i < 0) return;
    scrolls.current.delete(id);
    if (id === activeId) {
      closing.current = id;
      const next = deleted ? undefined : (shownTabs[i + 1] ?? shownTabs[i - 1]);
      window.location.hash = next ? `#${next.from}/${next.id}` : `#${shownTabs[i].from}`;
    }
    close(id);
  };

  // Bảng task và màn hình chat vừa khít chiều cao màn hình (bên trong tự cuộn); bảng, chat, Gantt và danh sách task dùng hết chiều ngang.
  const fit = !taskId && (current.path === "/tasks" || chat);
  const wide = !taskId && ["/tasks", "/chat", "/gantt", "/flow", "/list", "/templates"].includes(current.path);

  return (
    <div className={mini ? "shell shell-mini" : "shell"}>
      <aside className="sidebar">
        <div className="side-head">
          <a className="brand" href="#/tasks" title="Workbench">
            <span className="brand-mark" aria-hidden="true">
              W
            </span>
            <span className="brand-name">Workbench</span>
          </a>
          <button
            type="button"
            className="side-toggle"
            onClick={toggleMini}
            aria-expanded={!mini}
            aria-label={mini ? "Mở rộng menu" : "Thu gọn menu"}
            title={mini ? "Mở rộng menu" : "Thu gọn menu, chỉ để lại biểu tượng"}
          >
            <Icon name="back" size={16} />
          </button>
        </div>
        <nav className="nav" aria-label="Điều hướng chính">
          {NAV.map((item) => (
            <a
              key={item.path}
              className="nav-item"
              href={`#${item.path}`}
              aria-current={current.path === item.path ? "page" : undefined}
              title={mini ? item.label : undefined}
            >
              <Icon name={item.icon} />
              <span className="nav-label">{item.label}</span>
              {item.path === "/tasks" && s && s.review > 0 && (
                <span className="nav-badge">
                  {s.review}
                  <span className="sr-only"> task chờ duyệt</span>
                </span>
              )}
            </a>
          ))}
        </nav>
        {s && (
          <div className="side-status">
            <span className="live">
              <span className={s.running > 0 ? "dot dot-live" : "dot"} aria-hidden="true" />
              {s.running} đang chạy · {s.queued} chờ
            </span>
            <span className="side-label">Token mới hôm nay</span>
            <span className="side-value">{num(s.tokensToday)}</span>
            {s.dailyTokenCap > 0 ? (
              <>
                <Meter used={s.tokensToday} cap={s.dailyTokenCap} label="Token hôm nay so với trần ngày" />
                <span className="side-note">
                  {Math.round((s.tokensToday / s.dailyTokenCap) * 100)}% của trần {num(s.dailyTokenCap)}
                </span>
              </>
            ) : (
              <span className="side-note">Không đặt trần ngày</span>
            )}
            {/* Bản rút gọn, chỉ hiện khi thanh bên thu lại. */}
            <span className="side-mini" title={`${s.running} đang chạy · ${s.queued} chờ · ${num(s.tokensToday)} token mới hôm nay`}>
              <span className={s.running > 0 ? "dot dot-live" : "dot"} aria-hidden="true" />
              <span className="side-mini-count">{s.running}</span>
              {s.dailyTokenCap > 0 && <span className="side-note">{Math.round((s.tokensToday / s.dailyTokenCap) * 100)}%</span>}
            </span>
          </div>
        )}
      </aside>
      <main className={`main${wide ? " main-wide" : ""}${fit ? " main-fit" : ""}`}>
        <TaskTabs tabs={shownTabs} active={activeId} onClose={closeTab} />
        <div className="main-inner">
          {status.error && <p className="banner banner-error">{status.error}</p>}
          {s?.paused && <p className="banner banner-warn">{s.paused}</p>}
          {chat ? (
            <h1 className="sr-only">{current.title}</h1>
          ) : (
            !taskId && (
              <header className="page-head">
                <h1>{current.title}</h1>
                <p>{current.desc}</p>
              </header>
            )
          )}
          {shownTabs.map((tab) => {
            const on = tab.id === activeId;
            const from = on ? fromPath : tab.from;
            return (
              <div key={tab.id} hidden={!on}>
                <TaskDetailPage
                  id={tab.id}
                  from={from}
                  fromTitle={(NAV.find((item) => item.path === from) ?? NAV[0]).title}
                  active={on}
                  onInfo={(info) => note(tab.id, info)}
                  onDeleted={() => closeTab(tab.id, true)}
                />
              </div>
            );
          })}
          {taskId ? null : chat ? (
            <ChatPage id={chatId ? Number(chatId) : null} />
          ) : current.path === "/list" ? (
            <TaskListPage />
          ) : current.path === "/templates" ? (
            <TemplatesPage />
          ) : current.path === "/gantt" ? (
            <GanttPage />
          ) : current.path === "/flow" ? (
            <FlowPage />
          ) : current.path === "/crews" ? (
            <CrewsPage />
          ) : current.path === "/skills" ? (
            <SkillsPage />
          ) : current.path === "/schedules" ? (
            <SchedulesPage />
          ) : current.path === "/usage" ? (
            <UsagePage />
          ) : current.path === "/reports" ? (
            <ReportsPage />
          ) : current.path === "/activity" ? (
            <ActivityPage />
          ) : current.path === "/settings" ? (
            <SettingsPage />
          ) : (
            <TasksPage />
          )}
        </div>
      </main>
    </div>
  );
}
