import { useEffect, useRef, useState } from "react";
import { api, type Diff, type ManualStatus, type Run, type RunEvent, type Task, type TaskDetail } from "../api";
import { IMAGE, MAX_FILES, MAX_FILE_BYTES, attachmentName, readAttachment, type Attachment } from "../attach";
import { Markdown } from "../Markdown";
import { OpenSession } from "../OpenSession";
import { RewriteButton } from "../Rewrite";
import { TaskDialog, templateFields } from "../TaskDialog";
import { TaskTools } from "../TaskTools";
import {
  ConfirmButton,
  ErrorText,
  Icon,
  PAGE_SIZES,
  PRIORITY_LABELS,
  Pager,
  StatusPill,
  assigneeLabel,
  automated,
  clock,
  dueInfo,
  message,
  money,
  num,
  RunProgress,
  span,
  useAction,
  useNow,
  usePoll,
  useSavedFlag,
  when,
} from "../ui";

const RUN_STATUS: Record<Run["status"], string> = {
  running: "đang chạy",
  succeeded: "xong",
  failed: "lỗi",
  canceled: "bạn dừng",
};

/** Lời workbench ghi vào cuộc trao đổi ở chỗ bạn dừng agent; phải trùng với store.StopNote ở internal/store/records.go. */
const STOP_NOTE = "Bạn đã dừng agent ở đây.";

const CAUSE: Record<string, string> = {
  manual: "bạn bấm chạy",
  comment: "sau bình luận",
  schedule: "theo lịch",
  start: "tới giờ bắt đầu",
  plan: "sau khi duyệt plan",
  compact: "tóm gọn phiên",
};

const OPEN_STATUSES = ["todo", "doing", "queued", "running", "review", "waiting"];

/** Câu nhắc hay dùng khi bình luận cho agent: bấm nhãn để thêm vào ô bình luận, bấm lần nữa để bỏ. */
const QUICK_PROMPTS = ["Trả lời ngắn nhất có thể", "Tóm tắt nội dung", "Giải thích chi tiết"];

/** Điều dải tab cần biết về task của một tab; status rỗng khi task không mở được. */
export type TaskInfo = { title: string; status: Task["status"] | ""; waitingFor: Task["waitingFor"] };

/**
 * from là trang đã mở task này (ví dụ "/list") và fromTitle là tên trang đó: nút quay về và việc xóa task trả về đó.
 *
 * Mỗi task đang mở là một tab và trang của nó được giữ nguyên khi bạn sang tab khác, để chữ đang gõ và log đang mở không
 * mất. active: tab này đang được xem; tab bị che thì tải lại thưa hơn. onInfo báo tên và trạng thái cho dải tab; onDeleted
 * được gọi khi task vừa bị xóa.
 */
export default function TaskDetailPage(props: {
  id: number;
  from: string;
  fromTitle: string;
  active: boolean;
  onInfo: (info: TaskInfo) => void;
  onDeleted: () => void;
}) {
  const { id, from, fromTitle, active } = props;
  const shown = useRef(active);
  shown.current = active;
  /** Tab bị che: chỉ tải lại một trong bốn lần, đủ để dải tab biết agent đã xong chưa. */
  const idle = useRef(0);
  const hidden = () => !shown.current;
  const detail = usePoll(() => api.task(id), 2000, [id], () => !shown.current && ++idle.current % 4 !== 0);
  const projects = usePoll(api.projects, 30000, [], hidden);
  const providers = usePoll(api.providers, 30000, [], hidden);
  const crews = usePoll(api.crews, 30000, [], hidden);
  const tasks = usePoll(api.tasks, 30000, [], hidden);
  // Vừa quay lại tab: lấy ngay bản mới nhất, không chờ tới lượt tải lại.
  const reload = detail.reload;
  const first = useRef(true);
  useEffect(() => {
    if (active && !first.current) void reload();
    first.current = false;
  }, [active, reload]);
  const seen = detail.data?.task;
  const report = useRef(props.onInfo);
  report.current = props.onInfo;
  // Task không mở được (thường là đã bị xóa): tab nói rõ, để bạn biết mà đóng.
  const broken = detail.error !== null && !detail.data;
  useEffect(() => {
    if (seen) report.current({ title: seen.title, status: seen.status, waitingFor: seen.waitingFor });
    else if (broken) report.current({ title: "không mở được", status: "", waitingFor: "" });
  }, [seen?.title, seen?.status, seen?.waitingFor, broken]);
  const action = useAction();
  // Log chỉ mở khi bạn bấm vào một lần chạy; mặc định không lần nào mở.
  const [openRun, setOpenRun] = useState<number | null>(null);
  // Phần Lần chạy thu gọn được như phần Thay đổi; lựa chọn được nhớ cho mọi task.
  const [runsShut, flipRuns] = useSavedFlag("workbench.runsClosed");
  /** Mở log của một lần chạy từ chỗ khác trên trang (một tin nhắn, khung đang chạy): phần Lần chạy đang thu gọn thì mở ra. */
  // Bảng Lần chạy chia trang ngay trên trình duyệt (mọi lần chạy đã có sẵn trong dữ liệu của task). runPage là trang
  // đang xem; null là bám theo trang cuối, nơi có lần chạy mới nhất.
  const [runPage, setRunPage] = useState<number | null>(null);
  const [runSize, setRunSize] = useState(PAGE_SIZES[0]);
  const showLog = (runId: number | null) => {
    if (runId !== null && runsShut) flipRuns();
    setOpenRun(runId);
    // Lần chạy cần xem có thể nằm ở trang khác: lật tới trang có nó.
    const at = runId === null ? -1 : (detail.data?.runs ?? []).findIndex((r) => r.id === runId);
    if (at >= 0) setRunPage(Math.floor(at / runSize) + 1);
  };
  const [editing, setEditing] = useState(false);
  /** Hộp thoại lưu task này thành mẫu: đang mở, hoặc vừa lưu xong. */
  const [templating, setTemplating] = useState<"open" | "saved" | null>(null);
  // Rời tab (ví dụ bấm nút lùi của trình duyệt) trong lúc một hộp thoại đang mở: đóng hộp thoại, để nó không che trang khác.
  useEffect(() => {
    if (active) return;
    setEditing(false);
    setTemplating((v) => (v === "open" ? null : v));
  }, [active]);

  if (detail.error && !detail.data) {
    return (
      <>
        <p>
          <a className="back" href={`#${from}`}>
            <Icon name="back" size={15} />
            {fromTitle}
          </a>
        </p>
        <ErrorText>{detail.error}</ErrorText>
      </>
    );
  }
  if (!detail.data) return <p className="muted">Đang tải…</p>;

  const { task, comments, runs } = detail.data;
  const fromBacklog = detail.data.backlog ?? [];
  const latestRun = runs.length > 0 ? runs[runs.length - 1] : null;
  // Task đang ở chờ duyệt mà chưa có kết quả trọn vẹn để duyệt: lần chạy gần nhất là lần bạn dừng agent, hoặc task chưa
  // chạy lần nào (task đã bỏ từ trước khi chạy, vừa được mở lại). Khi đó có nút cho agent chạy mà không cần viết bình luận.
  // Lượt tóm gọn phiên không phải lần agent làm việc nên không tính ở đây.
  const worked = runs.filter((r) => r.cause !== "compact");
  const lastWork = worked.length > 0 ? worked[worked.length - 1] : null;
  const resume = task.status !== "review" ? "" : lastWork === null ? "Chạy" : lastWork.status === "canceled" ? "Chạy tiếp" : "";
  /** Các lần chạy chỉ tóm gọn phiên: lời workbench ghi ở các lần đó hiện khác bản tóm tắt khi mất phiên. */
  const compactRuns = new Set(runs.filter((r) => r.cause === "compact").map((r) => r.id));
  const compacting = latestRun !== null && latestRun.cause === "compact" && latestRun.status === "running";
  const shownRun = runs.find((r) => r.id === openRun) ?? null;
  const runPages = Math.max(1, Math.ceil(runs.length / runSize));
  const runPageNow = runPage === null ? runPages : Math.min(Math.max(runPage, 1), runPages);
  const pageRuns = runs.slice((runPageNow - 1) * runSize, runPageNow * runSize);
  // Dòng tổng cộng mọi lần chạy của task, không chỉ trang đang xem.
  const runSum = runs.reduce(
    (sum, r) => ({
      turns: sum.turns + r.turns,
      input: sum.input + r.inputTokens,
      cached: sum.cached + r.cachedTokens,
      output: sum.output + r.outputTokens,
      cost: sum.cost + r.cost,
    }),
    { turns: 0, input: 0, cached: 0, output: 0, cost: 0 },
  );
  const act = (fn: () => Promise<TaskDetail>) => action.run(async () => detail.setData(await fn()));
  const byAgent = automated(task);
  // Phần Trao đổi xếp kiểu hội thoại khi có agent tham gia; task bạn tự làm thì vẫn là một danh sách ghi chú.
  const talk = byAgent || comments.some((c) => c.author === "agent");
  const agentName = task.assignee === "crew" ? "Cụm agent" : "Agent";
  const busyWithAgent = task.status === "queued" || task.status === "running";
  const closed = task.status === "done" || task.status === "discarded";
  const due = dueInfo(task);
  const extras = [
    task.planFirst && (task.planApproved ? "plan đã duyệt" : "duyệt plan trước khi làm"),
    task.autoAccept && "tự nhận kết quả",
    task.mcpIds.length > 0 && `${task.mcpIds.length} MCP server${Object.keys(task.mcpTools).length > 0 ? " (chọn riêng tool)" : ""}`,
    task.skills.length > 0 && `skill ${task.skills.join(", ")}${task.skillsRequired ? " (bắt buộc)" : ""}`,
  ].filter(Boolean);
  const remove = () =>
    action.run(async () => {
      await api.deleteTask(task.id);
      props.onDeleted();
    });

  return (
    <div className="detail">
      <p>
        <a className="back" href={`#${from}`}>
          <Icon name="back" size={15} />
          {fromTitle}
        </a>
      </p>
      <div className="detail-head">
        <h1>
          <span className="muted">#{task.id}</span> {task.title}
        </h1>
        <StatusPill status={task.status} waitingFor={task.waitingFor} />
      </div>
      <dl className="meta">
        <div>
          <dt>Người nhận</dt>
          <dd>{assigneeLabel(task)}</dd>
        </div>
        <div>
          <dt>Ưu tiên</dt>
          <dd>{PRIORITY_LABELS[task.priority]}</dd>
        </div>
        {task.startAt && (
          <div>
            <dt>Giờ bắt đầu</dt>
            <dd>{when(task.startAt)}</dd>
          </div>
        )}
        {due && (
          <div>
            <dt>Hạn chót</dt>
            <dd className={due.overdue ? "error" : undefined}>{due.overdue ? `${due.text} (quá hạn)` : due.text}</dd>
          </div>
        )}
        {task.projectName && (
          <div>
            <dt>Project</dt>
            <dd>
              {task.projectName} <OpenFolder taskId={task.id} worktree={false} label="Mở thư mục" />
            </dd>
          </div>
        )}
        {(byAgent || task.tokens > 0) && (
          <div>
            <dt>Token mới</dt>
            <dd>{num(task.tokens)}</dd>
          </div>
        )}
        {task.cost > 0 && (
          <div>
            <dt>Chi phí</dt>
            <dd>{money(task.cost)}</dd>
          </div>
        )}
        {task.branch && (
          <div>
            <dt>Nhánh</dt>
            <dd>
              <span className="path">{task.branch}</span>{" "}
              {task.worktree && <OpenFolder taskId={task.id} worktree label="Mở thư mục làm việc" />}
            </dd>
          </div>
        )}
        {extras.length > 0 && (
          <div>
            <dt>Tùy chọn</dt>
            <dd>{extras.join(" · ")}</dd>
          </div>
        )}
      </dl>
      {task.dependsOn.length > 0 && (
        <p className="muted small">
          Chạy sau:{" "}
          {task.dependsOn.map((dep, i) => (
            <span key={dep}>
              {i > 0 && ", "}
              <a href={`#${from}/${dep}`}>#{dep}</a>
            </span>
          ))}
          {task.blockedBy.length > 0 && ` — còn chờ ${task.blockedBy.map((d) => `#${d}`).join(", ")} xong`}
        </p>
      )}
      {task.continueFrom !== null && (
        <p className="muted small">
          Nối tiếp phiên của <a href={`#${from}/${task.continueFrom}`}>#{task.continueFrom}</a>: ở lần chạy đầu, agent bắt đầu với một bản sao những
          gì nó đã làm ở task đó.{task.continueCompact && " Bản sao đó được tóm gọn trước khi agent làm."}
        </p>
      )}
      {task.error && <p className="banner banner-error">{task.error}</p>}
      {/* Tiến độ thường của lần chạy nằm ở cuối phần Trao đổi (LiveRun); ở đây chỉ còn cảnh báo, vì cần thấy ngay. */}
      {task.progress && (task.progress.stalled || task.progress.looping) && (
        <p className="banner banner-warn">
          <RunProgress progress={task.progress} />
          <span className="small run-progress-hint">
            {task.progress.stalled
              ? "Workbench không tự dừng agent: một lệnh dài như build hay test cũng im lặng như vậy. Xem log bên dưới rồi bấm Dừng nếu cần."
              : "Workbench không tự dừng agent. Xem log bên dưới rồi bấm Dừng nếu cần."}
          </span>
        </p>
      )}
      {task.status === "waiting" && task.waitingFor === "plan" && (
        <p className="banner banner-info">
          Agent đã lập plan và đang chờ bạn duyệt, chưa sửa gì.
        </p>
      )}
      {task.status === "waiting" && task.waitingFor === "question" && (
        <p className="banner banner-info">
          Agent dừng lại vì cần bạn trả lời.
        </p>
      )}

      {/* Thanh thao tác: dính ở đầu trang khi cuộn, để đang đọc cuối một cuộc trao đổi dài vẫn bấm được nút và đổi được
          model, effort, MCP server, skill mà không phải kéo ngược lên. */}
      <div className="task-bar">
        <div className="actions">
          {byAgent ? (
            <AgentActions task={task} resume={resume} busy={action.busy} act={act} />
          ) : (
            <OwnActions task={task} busy={action.busy} act={act} />
          )}
          <button type="button" className="ghost" disabled={action.busy || busyWithAgent} onClick={() => setEditing(true)}>
            Sửa
          </button>
          <button
            type="button"
            className="ghost"
            disabled={action.busy}
            onClick={() => setTemplating("open")}
            title="Lưu đề bài và cách giao việc của task này thành một mẫu, để lần sau tạo task giống vậy bằng một lần bấm."
          >
            Lưu thành mẫu
          </button>
          {runs.length === 0 && !busyWithAgent && (
            <ConfirmButton className="ghost" label="Xóa" confirmLabel="Xóa hẳn task này" disabled={action.busy} onConfirm={() => void remove()} />
          )}
          {/* Cùng việc với liên kết quay về ở đầu trang, đặt cạnh các nút để xong việc là quay về ngay. */}
          <button
            type="button"
            className="ghost"
            title={`Quay về trang ${fromTitle}`}
            onClick={() => {
              window.location.hash = `#${from}`;
            }}
          >
            <Icon name="back" size={15} />
            Quay về
          </button>
        </div>
        {byAgent && !closed && (
          <TaskTools task={task} providers={providers.data ?? []} crews={crews.data?.crews ?? []} onDone={(d) => detail.setData(d)} />
        )}
        <ErrorText>{action.error}</ErrorText>
      </div>
      {templating === "saved" && (
        <p className="banner banner-info" role="status">
          Đã lưu thành mẫu. Xem và dùng ở trang <a href="#/templates">Mẫu task</a>.
        </p>
      )}
      {templating === "open" && (
        <TaskDialog
          task={null}
          template={{ id: null, name: task.title, fields: templateFields(task) }}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          onClose={() => setTemplating((v) => (v === "open" ? null : v))}
          onSaved={() => setTemplating("saved")}
        />
      )}
      {editing && (
        <TaskDialog
          task={task}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          openTasks={(tasks.data ?? []).filter((t) => OPEN_STATUSES.includes(t.status))}
          allTasks={tasks.data ?? []}
          onClose={() => setEditing(false)}
          onSaved={() => void detail.reload()}
        />
      )}

      {fromBacklog.length > 0 && (
        <section aria-labelledby={`backlog-heading-${task.id}`}>
          <h3 id={`backlog-heading-${task.id}`}>Từ backlog</h3>
          <ul className="from-backlog">
            {fromBacklog.map((b) => (
              <li key={b.id}>
                <span className="muted small">
                  Mục {b.id}
                  {b.done ? " · đã xong" : ""}
                </span>
                <p>{b.content}</p>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section id={`thread-${task.id}`} aria-labelledby={`thread-heading-${task.id}`}>
        <div className="thread-head">
          <h3 id={`thread-heading-${task.id}`}>{byAgent ? "Trao đổi" : "Nội dung và ghi chú"}</h3>
          {byAgent && task.claudeSession && (
            <OpenSession
              open={() => api.openTaskSession(task.id)}
              disabled={busyWithAgent}
              why="Agent đang chạy task này. Chờ agent chạy xong rồi mở phiên."
            />
          )}
        </div>
        {/* Có agent tham gia thì xếp như một cuộc trò chuyện hai người: bạn bên phải, agent bên trái, cả vùng nằm trong một khung. */}
        <div className={talk ? "thread-frame" : undefined}>
          <ol className={talk ? "thread thread-chat" : "thread"}>
            <li className="msg msg-user">
              <span className="msg-meta">
                {byAgent ? "Bạn giao việc" : "Nội dung"} · {when(task.createdAt)}
              </span>
              <div className="msg-body">{task.prompt || task.title}</div>
            </li>
            {comments.map((c) => (
              <li key={c.id} className={`msg msg-${c.author}`}>
                <span className="msg-meta">
                  {c.author === "agent" ? agentName : c.author === "system" ? "Workbench" : "Bạn"} · {when(c.createdAt)}
                  {c.runId != null && runs.some((r) => r.id === c.runId) && (
                    <>
                      {" · "}
                      <button type="button" className="textlink" onClick={() => showLog(c.runId ?? null)}>
                        log lần chạy #{c.runId}
                      </button>
                    </>
                  )}
                </span>
                {/* Lời của agent thường viết bằng Markdown: hiện dạng đã dựng. Lời của bạn giữ nguyên như đã gõ. */}
                {c.author === "agent" ? (
                  <Markdown text={c.body} />
                ) : c.author === "system" && c.body === STOP_NOTE ? (
                  <div className="msg-stop">{c.body}</div>
                ) : c.author === "system" && c.runId != null && compactRuns.has(c.runId) ? (
                  <CompactNote body={c.body} />
                ) : c.author === "system" ? (
                  // Bản tóm tắt có thể dài: để gọn một dòng, bấm mới bung ra.
                  <details>
                    <summary>
                      <Icon name="back" />
                      Bản tóm tắt cuộc trao đổi đã gửi cho agent, vì phiên làm việc cũ không còn
                    </summary>
                    <Markdown text={c.body} />
                  </details>
                ) : (
                  c.body && <div className="msg-body">{c.body}</div>
                )}
                {c.files.some((name) => IMAGE.test(name)) && (
                  <ul className="msg-images">
                    {c.files
                      .filter((name) => IMAGE.test(name))
                      .map((name) => (
                        <li key={name}>
                          <a href={api.taskFileUrl(task.id, name)} target="_blank" rel="noreferrer" title={`${name} · bấm để xem lớn`}>
                            <img src={api.taskFileUrl(task.id, name)} alt={name} loading="lazy" />
                          </a>
                        </li>
                      ))}
                  </ul>
                )}
                {c.files.some((name) => !IMAGE.test(name)) && (
                  <ul className="chat-files msg-files">
                    {c.files
                      .filter((name) => !IMAGE.test(name))
                      .map((name) => (
                        <li key={name}>
                          <a href={api.taskFileUrl(task.id, name)} title={`${name} · bấm để tải về`}>
                            <Icon name="clip" size={14} />
                            <span>{name}</span>
                          </a>
                        </li>
                      ))}
                  </ul>
                )}
              </li>
            ))}
            {busyWithAgent && (
              <LiveRun
                key={`live-${task.progress?.runId ?? 0}`}
                task={task}
                name={agentName}
                compacting={compacting}
                active={active}
                onLog={showLog}
              />
            )}
          </ol>
          {/* Đặt ngay trên ô bình luận: đó là chỗ người dùng đang nhìn khi vừa bấm "Gửi và chạy tiếp" và gặp lỗi. */}
          {byAgent && !closed && !busyWithAgent && task.lostSession === "ask" && (
            <div className="lost-session" role="alert">
              <p>
                <strong>Phiên làm việc cũ của agent không còn</strong> nên agent đã quên phần trao đổi trước. Bạn muốn chạy tiếp thế nào?
              </p>
              <div className="actions">
                <button type="button" className="primary" disabled={action.busy} onClick={() => act(() => api.runFresh(task.id, true))}>
                  Tóm tắt rồi chạy tiếp
                </button>
                <button type="button" className="ghost" disabled={action.busy} onClick={() => act(() => api.runFresh(task.id, false))}>
                  Chạy tiếp, không tóm tắt
                </button>
              </div>
              <p className="small">
                Tóm tắt: workbench lấy cuộc trao đổi đã lưu (lời của bạn và của agent), nhờ model đang chọn của task tóm tắt lại rồi đưa
                cho agent cùng các ghi chú mới của bạn. Việc này tốn thêm một lần gọi model. Không tóm tắt: agent chỉ nhận lại nội dung
                giao việc và các bình luận của bạn, không có phần agent đã trả lời.
              </p>
              <ErrorText>{action.error}</ErrorText>
            </div>
          )}
          <CommentBox task={task} noImages={detail.data.noImages} compacting={compacting} onDone={(d) => detail.setData(d)} />
        </div>
      </section>

      {(task.worktree || task.baseSha) && <DiffSection taskId={task.id} version={`${runs.length}:${latestRun?.status}`} />}

      {(byAgent || runs.length > 0) && (
        <section aria-labelledby={`runs-heading-${task.id}`}>
          <h3 id={`runs-heading-${task.id}`}>
            <button
              type="button"
              className="fold"
              aria-expanded={!runsShut}
              aria-controls={`runs-body-${task.id}`}
              title={runsShut ? "Mở phần Lần chạy" : "Thu gọn phần Lần chạy"}
              onClick={flipRuns}
            >
              <Icon name="back" size={16} />
              Lần chạy ({runs.length})
            </button>
          </h3>
          <div id={`runs-body-${task.id}`} className="fold-body" hidden={runsShut}>
            {runs.length === 0 && <p className="muted">Agent chưa chạy task này lần nào.</p>}
            {runs.length > 0 && (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>Lần</th>
                      <th>Bắt đầu</th>
                      <th>Kết quả</th>
                      <th>Model</th>
                      <th className="n">Lượt</th>
                      <th className="n">Token vào</th>
                      <th className="n">Từ cache</th>
                      <th className="n">Token ra</th>
                      <th className="n">Chi phí</th>
                      <th></th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr className="total">
                      <th scope="row" colSpan={4}>
                        Tổng {num(runs.length)} lần chạy
                      </th>
                      <td className="n">{num(runSum.turns)}</td>
                      <td className="n">{num(runSum.input)}</td>
                      <td className="n">{num(runSum.cached)}</td>
                      <td className="n">{num(runSum.output)}</td>
                      <td className="n">{money(runSum.cost)}</td>
                      <td></td>
                    </tr>
                    {pageRuns.map((r) => (
                      <tr key={r.id} className={shownRun?.id === r.id ? "selected" : undefined}>
                        <td>#{r.id}</td>
                        <td>
                          {when(r.startedAt)} <span className="muted small">({CAUSE[r.cause] ?? r.cause})</span>
                        </td>
                        <td>{RUN_STATUS[r.status] ?? r.status}</td>
                        <td>{r.model}</td>
                        <td className="n">{r.turns}</td>
                        <td className="n">{num(r.inputTokens)}</td>
                        <td className="n">{num(r.cachedTokens)}</td>
                        <td className="n">{num(r.outputTokens)}</td>
                        <td className="n">{money(r.cost)}</td>
                        <td>
                          <button
                            type="button"
                            className="ghost"
                            aria-expanded={shownRun?.id === r.id}
                            aria-controls={`run-log-${task.id}`}
                            onClick={() => setOpenRun(shownRun?.id === r.id ? null : r.id)}
                          >
                            {shownRun?.id === r.id ? "Ẩn log" : "Xem log"}
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {/* Ít lần chạy thì không cần thanh phân trang. */}
            {runs.length > PAGE_SIZES[0] && (
              <Pager
                page={runPageNow}
                pages={runPages}
                pageSize={runSize}
                total={runs.length}
                unit="lần chạy"
                onPage={(p) => setRunPage(p >= runPages ? null : p)}
                onPageSize={(n) => {
                  setRunSize(n);
                  setRunPage(null);
                }}
              />
            )}
            {/* Đang thu gọn thì không dựng log, để không giữ kết nối nhận log khi không ai xem. */}
            {shownRun && !runsShut && <RunLog key={shownRun.id} run={shownRun} panelId={`run-log-${task.id}`} onClose={() => setOpenRun(null)} />}
          </div>
        </section>
      )}
      {active && <ScrollJump taskId={task.id} />}
    </div>
  );
}

/**
 * Hai nút mũi tên nổi ở góc dưới bên phải trang task: lên đầu trang, và xuống ô bình luận ở cuối phần Trao đổi (task đã
 * đóng không có ô bình luận thì xuống cuối phần Trao đổi). Trang ngắn không cần cuộn thì không hiện; đang ở sẵn chỗ đó thì
 * nút mờ đi.
 */
function ScrollJump({ taskId }: { taskId: number }) {
  const [at, setAt] = useState({ need: false, top: true, end: false });
  const target = () => document.getElementById(`comment-${taskId}`)?.closest(".comment-box") ?? document.getElementById(`thread-${taskId}`);
  useEffect(() => {
    const look = () => {
      const box = (document.getElementById(`comment-${taskId}`)?.closest(".comment-box") ?? document.getElementById(`thread-${taskId}`))?.getBoundingClientRect();
      const next = {
        need: document.documentElement.scrollHeight > window.innerHeight + 40,
        top: window.scrollY < 8,
        // Đã thấy đáy của ô bình luận trong màn hình: không còn gì để cuộn tới.
        end: !!box && box.bottom <= window.innerHeight + 4 && box.bottom > 0,
      };
      setAt((was) => (was.need === next.need && was.top === next.top && was.end === next.end ? was : next));
    };
    look();
    window.addEventListener("scroll", look, { passive: true });
    window.addEventListener("resize", look);
    // Trang dài ra hay ngắn lại (tin nhắn mới, mở log, thu gọn một phần) cũng phải xét lại.
    const watch = new ResizeObserver(look);
    watch.observe(document.body);
    return () => {
      window.removeEventListener("scroll", look);
      window.removeEventListener("resize", look);
      watch.disconnect();
    };
  }, [taskId]);
  if (!at.need) return null;
  const behavior: ScrollBehavior = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
  return (
    <div className="scroll-jump">
      <button type="button" className="scroll-up" disabled={at.top} aria-label="Lên đầu trang" title="Lên đầu trang" onClick={() => window.scrollTo({ top: 0, behavior })}>
        <Icon name="back" size={16} />
      </button>
      <button
        type="button"
        className="scroll-down"
        disabled={at.end}
        aria-label="Xuống ô bình luận"
        title="Xuống ô bình luận ở cuối phần Trao đổi"
        onClick={() => {
          target()?.scrollIntoView({ block: "end", behavior });
          // Xuống tới nơi là gõ được ngay.
          document.getElementById(`comment-${taskId}`)?.focus({ preventScroll: true });
        }}
      >
        <Icon name="back" size={16} />
      </button>
    </div>
  );
}

/** Nút chuyển trạng thái cho task bạn tự làm hoặc chưa gán. */
function OwnActions(props: { task: Task; busy: boolean; act: (fn: () => Promise<TaskDetail>) => void }) {
  const { task, busy, act } = props;
  const move = (status: ManualStatus, label: string, ghost = false) => (
    <button type="button" className={ghost ? "ghost" : undefined} disabled={busy} onClick={() => act(() => api.updateTask(task.id, { status }))}>
      {label}
    </button>
  );
  switch (task.status) {
    case "todo":
      return (
        <>
          {move("doing", "Bắt đầu làm")}
          {move("done", "Đánh dấu xong", true)}
        </>
      );
    case "doing":
      return (
        <>
          {move("done", "Đánh dấu xong")}
          {move("review", "Chuyển sang chờ duyệt", true)}
          {move("todo", "Về cần làm", true)}
        </>
      );
    case "review":
      return (
        <>
          {move("done", "Duyệt xong")}
          {move("doing", "Về đang làm", true)}
        </>
      );
    case "done":
      return move("todo", "Mở lại", true);
    default:
      return null;
  }
}

/** resume: tên nút cho agent chạy khi task đang ở chờ duyệt mà việc còn dở ("Chạy tiếp") hoặc chưa chạy lần nào ("Chạy"); rỗng là không có nút. */
function AgentActions(props: { task: Task; resume: string; busy: boolean; act: (fn: () => Promise<TaskDetail>) => void }) {
  const { task, resume, busy, act } = props;
  const id = task.id;
  const run = (label: string) => (
    <button type="button" disabled={busy} onClick={() => act(() => api.runTask(id))}>
      {label}
    </button>
  );
  // Task chạy ngay trong thư mục dự án: bỏ task không hoàn tác gì ở đó. Task cũ còn worktree riêng thì worktree bị xóa.
  const discard = (label: string) => (
    <ConfirmButton
      className="ghost"
      label={label}
      confirmLabel={task.worktree ? "Xóa worktree và nhánh của task" : "Bỏ task, giữ nguyên thư mục dự án"}
      disabled={busy}
      onConfirm={() => act(() => api.discardTask(id))}
    />
  );
  switch (task.status) {
    case "todo":
      return (
        <>
          {run("Chạy")}
          {discard("Bỏ task")}
        </>
      );
    case "queued":
      return (
        <button type="button" className="ghost" disabled={busy} onClick={() => act(() => api.cancelTask(id))}>
          Rút khỏi hàng chờ
        </button>
      );
    case "running":
      return (
        <button type="button" className="danger" disabled={busy} onClick={() => act(() => api.cancelTask(id))}>
          Dừng agent
        </button>
      );
    case "review":
      return (
        <>
          <ConfirmButton
            label="Nhận kết quả"
            confirmLabel={task.worktree ? "Merge vào repo gốc" : "Đánh dấu task đã xong"}
            disabled={busy}
            onConfirm={() => act(() => api.acceptTask(id))}
          />
          {discard(task.worktree ? "Bỏ kết quả" : "Bỏ task")}
          {/* Bạn vừa dừng agent, hoặc task chưa chạy lần nào: cho agent chạy mà không cần viết bình luận. */}
          {resume && (
            <button
              type="button"
              className="ghost"
              disabled={busy}
              title="Cho agent chạy mà không dặn gì thêm. Muốn dặn thêm thì viết bình luận rồi bấm Gửi và chạy tiếp."
              onClick={() => act(() => api.runTask(id))}
            >
              {resume}
            </button>
          )}
          {task.reopened && (
            <button
              type="button"
              className="ghost"
              disabled={busy}
              title="Lỡ tay mở lại: đưa task về Xong như trước, giờ xong giữ nguyên. Chỉ còn khi agent chưa chạy thêm lần nào."
              onClick={() => act(() => api.undoReopenTask(id))}
            >
              Hoàn tác mở lại
            </button>
          )}
        </>
      );
    case "waiting":
      return (
        <>
          {task.waitingFor === "plan" && (
            <button type="button" disabled={busy} onClick={() => act(() => api.approvePlan(id))}>
              Duyệt plan
            </button>
          )}
          {discard("Bỏ task")}
        </>
      );
    case "failed":
    case "canceled":
      return (
        <>
          {run("Chạy tiếp")}
          {discard("Bỏ task")}
        </>
      );
    case "done":
      // Mở lại chỉ đưa task về chờ duyệt, agent chưa chạy gì: muốn agent sửa thêm thì viết bình luận rồi gửi và chạy tiếp.
      return (
        <button
          type="button"
          className="ghost"
          disabled={busy}
          title="Đưa task về Chờ duyệt để xem lại hoặc nhờ agent sửa thêm. Agent chưa chạy gì cho tới khi bạn bảo."
          onClick={() => act(() => api.reopenTask(id))}
        >
          Mở lại
        </button>
      );
    case "discarded":
      // Bỏ nhầm hoặc đổi ý: task về chờ duyệt với cuộc trao đổi như lúc bỏ, agent chưa chạy gì.
      return (
        <button
          type="button"
          className="ghost"
          disabled={busy}
          title="Đưa task đã bỏ về Chờ duyệt để làm tiếp. Agent chưa chạy gì cho tới khi bạn bảo."
          onClick={() => act(() => api.reopenTask(id))}
        >
          Mở lại
        </button>
      );
    default:
      return null;
  }
}

/** Nút mở thư mục của task bằng trình quản lý file của máy: thư mục dự án, hoặc worktree riêng mà task cũ còn giữ. */
function OpenFolder({ taskId, worktree, label }: { taskId: number; worktree: boolean; label: string }) {
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    if (!note) return;
    const timer = window.setTimeout(() => setNote(null), 6000);
    return () => window.clearTimeout(timer);
  }, [note]);
  const open = () =>
    api.openTaskFolder(taskId, worktree).then(
      (r) => setNote({ ok: true, text: `Đã mở ${r.path}` }),
      (err) => setNote({ ok: false, text: message(err) }),
    );
  return (
    <>
      <button type="button" className="textlink" onClick={() => void open()}>
        <Icon name="folder" size={13} />
        {label}
      </button>
      {note && (
        <span className={note.ok ? "muted small" : "error small"} role="status">
          {" "}
          {note.text}
        </span>
      )}
    </>
  );
}

/** Lời workbench ghi sau một lượt tóm gọn phiên: dòng đầu là lời báo, phần sau (nếu có) là bản tóm tắt agent giữ lại. */
function CompactNote({ body }: { body: string }) {
  const cut = body.indexOf("\n\n");
  const head = (cut < 0 ? body : body.slice(0, cut)).trim();
  const rest = cut < 0 ? "" : body.slice(cut).trim();
  if (!rest) return <div className="msg-stop">{head}</div>;
  return (
    <details>
      <summary title="Bấm để xem bản tóm tắt agent giữ lại thay cho phần cũ của phiên">
        <Icon name="back" />
        {head}
      </summary>
      <Markdown text={rest} />
    </details>
  );
}

function CommentBox(props: { task: Task; noImages: string; compacting: boolean; onDone: (d: TaskDetail) => void }) {
  const { task, noImages, compacting, onDone } = props;
  const [body, setBody] = useState("");
  const [images, setImageList] = useState<Attachment[]>([]);
  /** Bản mới nhất của danh sách hình, đọc được ngay cả khi màn hình chưa kịp vẽ lại. */
  const pending = useRef<Attachment[]>([]);
  const setImages = (next: Attachment[]) => {
    pending.current = next;
    setImageList(next);
  };
  const [problem, setProblem] = useState("");
  const [over, setOver] = useState(false);
  // Đang chờ model viết lại bình luận: ô khóa tạm và chưa gửi được.
  const [rewriting, setRewriting] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const action = useAction();
  const byAgent = automated(task);
  const hasLine = (text: string, line: string) => text.split("\n").some((l) => l.trim() === line);
  /** Thêm câu nhắc thành một dòng riêng ở cuối ô bình luận; câu đã có thì bỏ đi. */
  const quick = (line: string) => {
    setBody((now) => {
      if (hasLine(now, line)) return now.split("\n").filter((l) => l.trim() !== line).join("\n");
      return now.trim() === "" ? line : `${now.trimEnd()}\n${line}`;
    });
    input.current?.focus();
  };
  const canRun = byAgent && ["todo", "review", "waiting", "failed", "canceled"].includes(task.status);
  const closed = task.status === "done" || task.status === "discarded";
  if (closed) return null;
  // Phiên làm việc của agent: mức đầy ngữ cảnh và nút tóm gọn. Cụm agent chạy bằng Claude Code cũng giữ một phiên chung
  // cho các agent của nó; cụm chạy bằng provider khác thì không có phiên nào.
  const session = byAgent && task.hasSession;
  const running = task.status === "running" || task.status === "queued";
  const full = task.contextLimit > 0 ? Math.min(100, Math.max(1, Math.round((task.contextTokens / task.contextLimit) * 100))) : 0;

  async function add(list: File[]) {
    if (noImages) {
      setProblem(noImages);
      return;
    }
    const read: Attachment[] = [];
    let issue = "";
    for (const f of list) {
      const name = attachmentName(f);
      if (!IMAGE.test(name)) {
        issue = `Ở đây chỉ đính kèm được hình (png, jpg, gif, webp), nên bỏ qua ${name}.`;
        continue;
      }
      if (f.size > MAX_FILE_BYTES) {
        issue = `Hình ${name} lớn hơn 10 MB.`;
        continue;
      }
      try {
        read.push(await readAttachment(f, name));
      } catch (err) {
        issue = message(err);
      }
    }
    // Nối vào danh sách đang có lúc đọc xong, để hai lần thêm sát nhau (dán rồi kéo thả) không đè mất nhau.
    const next = [...pending.current, ...read];
    if (next.length > MAX_FILES) issue = `Mỗi lần gửi đính kèm tối đa ${MAX_FILES} hình.`;
    setImages(next.slice(0, MAX_FILES));
    setProblem(issue);
  }

  const empty = !body.trim() && images.length === 0;
  const send = (run: boolean) =>
    action.run(async () => {
      onDone(await api.comment(task.id, body, run, images.map(({ name, data }) => ({ name, data }))));
      setBody("");
      setImages([]);
      setProblem("");
    });

  return (
    <div
      className={`comment-box${over ? " comment-box-over" : ""}`}
      onDragOver={(e) => {
        if (e.dataTransfer.types.includes("Files")) {
          e.preventDefault();
          setOver(true);
        }
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        void add([...e.dataTransfer.files]);
      }}
    >
      <div className="field">
        <div className="comment-head">
          <label htmlFor={`comment-${task.id}`}>{byAgent ? "Bình luận cho agent" : "Ghi chú"}</label>
          {byAgent && (
            <div className="chips" role="group" aria-label="Câu nhắc nhanh">
              {QUICK_PROMPTS.map((p) => (
                <button
                  key={p}
                  type="button"
                  className="preset"
                  aria-pressed={hasLine(body, p)}
                  title={hasLine(body, p) ? "Bấm để bỏ câu này khỏi bình luận" : "Bấm để thêm câu này vào bình luận"}
                  onClick={() => quick(p)}
                >
                  {p}
                </button>
              ))}
            </div>
          )}
          {byAgent && <RewriteButton value={body} onChange={setBody} onBusy={setRewriting} disabled={action.busy} />}
        </div>
        <textarea
          id={`comment-${task.id}`}
          ref={input}
          value={body}
          readOnly={rewriting}
          onChange={(e) => setBody(e.target.value)}
          onPaste={(e) => {
            const pasted = [...e.clipboardData.files];
            if (pasted.length > 0) {
              e.preventDefault();
              void add(pasted);
            }
          }}
          rows={3}
          placeholder={byAgent ? "Yêu cầu sửa thêm, bổ sung thông tin…" : "Ghi lại tiến độ, thông tin cần nhớ…"}
        />
      </div>
      {images.length > 0 && (
        <ul className="chat-files">
          {images.map((f, i) => (
            <li key={`${f.name}-${i}`}>
              <span title={f.name}>
                {f.preview ? <img src={f.preview} alt="" /> : <Icon name="clip" size={14} />}
                <span>{f.name}</span>
              </span>
              <button type="button" className="link" aria-label={`Bỏ hình ${f.name}`} onClick={() => setImages(images.filter((_, n) => n !== i))}>
                Bỏ
              </button>
            </li>
          ))}
        </ul>
      )}
      {problem && <p className="error small">{problem}</p>}
      <ErrorText>{action.error}</ErrorText>
      <div className="actions">
        {/* Agent đang chạy: nút dừng nằm ngay chỗ đang gõ, như nút dừng của một khung chat. Dừng xong thì gửi tiếp được. */}
        {byAgent && task.status === "running" && (
          <button
            type="button"
            className="danger"
            disabled={action.busy}
            title={
              compacting
                ? "Dừng lượt tóm gọn phiên. Phiên của agent giữ nguyên như trước khi tóm gọn."
                : "Ngắt agent đang chạy. Phần đã làm được giữ lại, task về Chờ duyệt; viết bình luận rồi gửi là agent làm tiếp."
            }
            onClick={() => action.run(async () => onDone(await api.cancelTask(task.id)))}
          >
            Dừng agent
          </button>
        )}
        {byAgent && (
          <button type="button" disabled={empty || action.busy || rewriting || !canRun} onClick={() => void send(true)}>
            Gửi và chạy tiếp
          </button>
        )}
        <button
          type="button"
          className={byAgent ? "ghost" : undefined}
          disabled={empty || action.busy || rewriting}
          title={byAgent ? "Lưu bình luận, chưa cho agent chạy. Agent đọc bình luận ở lần chạy sau." : undefined}
          onClick={() => void send(false)}
        >
          {byAgent ? "Chỉ gửi" : "Lưu ghi chú"}
        </button>
        <input
          ref={picker}
          type="file"
          multiple
          accept="image/png,image/jpeg,image/gif,image/webp"
          className="sr-only"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            const list = [...(e.target.files ?? [])];
            e.target.value = "";
            void add(list);
          }}
        />
        <button
          type="button"
          className="ghost"
          disabled={action.busy || noImages !== ""}
          onClick={() => picker.current?.click()}
          title={noImages || "Đính kèm hình; cũng có thể kéo thả hoặc dán hình vào ô nhập"}
        >
          <Icon name="clip" size={16} />
          Đính kèm hình
        </button>
        {session && (
          <span className="session-size">
            {task.contextTokens > 0 && (
              <span
                className={full >= 70 ? "chat-context chat-context-high" : "chat-context"}
                title={
                  `Mỗi lần chạy tiếp, agent mang theo khoảng ${num(task.contextTokens)}` +
                  (task.contextLimit > 0 ? ` / ${num(task.contextLimit)} token` : " token") +
                  " của cuộc trao đổi. Càng đầy thì mỗi lần chạy càng tốn token."
                }
              >
                Ngữ cảnh {full > 0 ? `${full}%` : `${num(task.contextTokens)} token`}
              </span>
            )}
            <button
              type="button"
              className="ghost"
              disabled={action.busy || running}
              title={
                running
                  ? "Agent đang chạy. Chờ agent chạy xong rồi tóm gọn."
                  : "Nhờ agent thay phần cũ của phiên bằng một bản tóm tắt, để các lần chạy sau tốn ít token hơn. Tốn một lần gọi model. Lời đã trao đổi trên trang vẫn giữ nguyên; agent chỉ còn nhớ bản tóm tắt của phần cũ."
              }
              onClick={() => action.run(async () => onDone(await api.compactTask(task.id)))}
            >
              Tóm gọn phiên
            </button>
          </span>
        )}
      </div>
      {byAgent && images.length > 0 && (
        <p className="muted small">Hình được gửi tới agent của task: đừng đính kèm hình có mật khẩu, khóa API hay dữ liệu cá nhân của người khác.</p>
      )}
    </div>
  );
}

function DiffSection({ taskId, version }: { taskId: number; version: string }) {
  const [diff, setDiff] = useState<Diff | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Phần này có thể rất dài: thu gọn được, và lựa chọn được nhớ cho mọi task. Đang thu gọn thì không tải diff.
  const [shut, flip] = useSavedFlag("workbench.diffClosed");
  useEffect(() => {
    if (shut) return;
    let stale = false;
    api
      .diff(taskId)
      .then((d) => !stale && (setDiff(d), setError(null)))
      .catch((err) => !stale && setError(message(err)));
    return () => {
      stale = true;
    };
  }, [taskId, version, shut]);

  return (
    <section aria-labelledby={`diff-heading-${taskId}`}>
      <h3 id={`diff-heading-${taskId}`}>
        <button
          type="button"
          className="fold"
          aria-expanded={!shut}
          aria-controls={`diff-body-${taskId}`}
          title={shut ? "Mở phần Thay đổi" : "Thu gọn phần Thay đổi"}
          onClick={flip}
        >
          <Icon name="back" size={16} />
          Thay đổi
        </button>
      </h3>
      <div id={`diff-body-${taskId}`} className="fold-body" hidden={shut}>
        <ErrorText>{error}</ErrorText>
        {diff && diff.noGit && (
          <p className="muted">
            Thư mục dự án này không dùng git nên workbench không liệt kê được thay đổi của agent. Hãy đọc tóm tắt của agent ở phần Trao đổi và mở
            thư mục dự án để kiểm tra.
          </p>
        )}
        {diff && !diff.noGit && (diff.direct || diff.hasWorktree) && (
          <>
            {diff.direct ? (
              <p className="muted small">
                Mọi thay đổi trong thư mục dự án (nhánh <strong>{diff.targetBranch || "(không xác định)"}</strong>) kể từ lần chạy đầu của task,
                gồm cả phần chưa commit và phần bạn tự sửa trong lúc đó. Workbench không commit: bạn xem rồi tự commit.
              </p>
            ) : (
              <p className="muted small">
                Nhánh {diff.branch}; khi nhận kết quả sẽ merge vào nhánh <strong>{diff.targetBranch || "(không xác định)"}</strong> của repo gốc.
              </p>
            )}
            {diff.patch === "" && diff.stat === "" ? (
              <p className="muted">{diff.direct ? "Chưa có file nào thay đổi." : "Chưa có thay đổi nào được commit."}</p>
            ) : (
              <>
                <pre className="stat">{diff.stat}</pre>
                <pre className="diff" tabIndex={0} aria-label="Nội dung diff">
                  {diff.patch.split("\n").map((line, i) => (
                    <span key={i} className={diffClass(line)}>
                      {line + "\n"}
                    </span>
                  ))}
                </pre>
                {diff.truncated && <p className="muted small">Diff quá dài nên chỉ hiện phần đầu. Xem đầy đủ bằng git trong thư mục của task.</p>}
              </>
            )}
          </>
        )}
      </div>
    </section>
  );
}

function diffClass(line: string) {
  if (line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ")) return "d-file";
  if (line.startsWith("@@")) return "d-hunk";
  if (line.startsWith("+")) return "d-add";
  if (line.startsWith("-")) return "d-del";
  return undefined;
}

const EVENT_LABEL: Record<RunEvent["kind"], string> = {
  text: "agent",
  tool: "gọi tool",
  tool_result: "kết quả",
  system: "hệ thống",
  step: "bước",
  error: "lỗi",
  compact: "tóm gọn",
};

/** Số dòng và số ký tự tối đa được hiện thẳng; dài hơn thì gập lại, bấm mới mở. */
const FOLD: Partial<Record<RunEvent["kind"], [number, number]>> = {
  tool: [6, 600],
  tool_result: [2, 200],
  compact: [1, 300],
};

function EventBody({ ev }: { ev: RunEvent }) {
  const text = ev.content.trimEnd();
  const limit = FOLD[ev.kind];
  const lines = text.split("\n");
  if (!limit || (lines.length <= limit[0] && text.length <= limit[1])) return <div className="ev-body">{text}</div>;
  const first = lines.find((l) => l.trim() !== "") ?? "";
  return (
    <details className="ev-fold">
      <summary>
        <span className="ev-count">{lines.length > 1 ? `${num(lines.length)} dòng` : `${num(text.length)} ký tự`}</span>
        {first.trim().slice(0, 160)}
      </summary>
      <div className="ev-body">{text}</div>
    </details>
  );
}

/** Dòng mở đầu một bước của cụm agent: dòng đầu là "Bước i/n · vai trò", phần còn lại là việc của bước đó. */
function StepHead({ ev }: { ev: RunEvent }) {
  const [head, ...rest] = ev.content.split("\n");
  const desc = rest.join("\n").trim();
  return (
    <div className="ev-step">
      <span className="ev-time">{clock(ev.createdAt)}</span>
      <div>
        <strong>{head}</strong>
        {desc && (
          <details className="ev-fold">
            <summary>Việc của bước này</summary>
            <div className="ev-body">{desc}</div>
          </details>
        )}
      </div>
    </div>
  );
}

/** Số bước gần nhất được giữ trong khung đang chạy của phần Trao đổi; muốn xem hết thì mở log đầy đủ. */
const LIVE_STEPS = 200;
/** Sự kiện tính là một bước đáng xem trong khung đang chạy: lời của agent, lần gọi tool, bước của cụm, lỗi, tóm gọn. */
const LIVE_KINDS: RunEvent["kind"][] = ["text", "tool", "step", "error", "compact"];

/**
 * Lần chạy đang diễn ra, hiện ngay ở cuối phần Trao đổi để bạn biết agent còn chạy và chạy tới đâu mà không phải mở log.
 * Mặc định chỉ là một dòng tự cập nhật; bấm vào mới bung ra các bước agent đã làm trong lần chạy này, để phần Trao đổi
 * không bị tràn. Chỉ nhận các bước khi khung đang mở và tab đang được xem, để không giữ kết nối thừa.
 */
function LiveRun(props: { task: Task; name: string; compacting: boolean; active: boolean; onLog: (runId: number) => void }) {
  const { task, name, compacting, active, onLog } = props;
  const now = useNow();
  const [open, setOpen] = useState(false);
  const [steps, setSteps] = useState<RunEvent[]>([]);
  const box = useRef<HTMLOListElement>(null);
  const stick = useRef(true);
  const p = task.progress;
  const runId = p?.runId ?? null;
  const watch = open && active && runId !== null;
  useEffect(() => {
    if (!watch) return;
    setSteps([]);
    const source = new EventSource(`/api/runs/${runId}/stream`);
    source.onmessage = (e) => {
      const ev = JSON.parse(e.data) as RunEvent;
      if (!LIVE_KINDS.includes(ev.kind)) return;
      setSteps((prev) => (prev.length > 0 && prev[prev.length - 1].id >= ev.id ? prev : [...prev, ev].slice(-LIVE_STEPS)));
    };
    source.addEventListener("done", () => source.close());
    return () => source.close();
  }, [watch, runId]);
  // Bước mới thì cuộn danh sách xuống cuối, trừ khi bạn đang kéo lên xem bước cũ.
  useEffect(() => {
    const el = box.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [steps]);

  if (!p || runId === null) {
    const waiting =
      task.status !== "queued"
        ? `${name} đang bắt đầu…`
        : task.blockedBy.length > 0
          ? `Đang chờ ${task.blockedBy.map((d) => `#${d}`).join(", ")} xong rồi mới tới lượt chạy.`
          : "Đang trong hàng chờ, sẽ chạy khi tới lượt.";
    return (
      <li className="msg msg-agent msg-live">
        <p className="live-line" role="status">
          <span className={task.status === "queued" ? "live-dot live-dot-wait" : "live-dot"} aria-hidden="true" />
          {waiting}
        </p>
      </li>
    );
  }
  const step = p.steps > 0 && p.step > 0 ? ` · bước ${p.step}/${p.steps}${p.role ? ` (${p.role})` : ""}` : "";
  const warning = p.looping ? "có thể đang lặp" : p.stalled ? "có thể đang kẹt" : "";
  return (
    <li className="msg msg-agent msg-live">
      <details open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary title="Bấm để xem các bước agent đã làm trong lần chạy này">
          <span className="live-dot" aria-hidden="true" />
          <span className="live-what">
            {compacting ? `${name} đang tóm gọn phiên` : `${name} đang chạy`} · {span(now - Date.parse(p.startedAt))} · {num(p.turns)} lượt{step}
          </span>
          {warning && <span className="live-warn">{warning}</span>}
          {p.doing && <span className="live-doing">Đang: {p.doing}</span>}
          <Icon name="back" size={15} />
        </summary>
        <div className="live-body">
          {steps.length === 0 ? (
            <p className="muted small">Đang chờ bước tiếp theo của agent…</p>
          ) : (
            <ol
              className="live-steps"
              ref={box}
              tabIndex={0}
              aria-label="Các bước agent đã làm trong lần chạy này"
              onScroll={(e) => {
                const el = e.currentTarget;
                stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
              }}
            >
              {steps.map((ev) => {
                const line = (ev.content.split("\n").find((l) => l.trim() !== "") ?? "").trim();
                return (
                  <li key={ev.id} className={`live-step live-step-${ev.kind}`}>
                    <span className="ev-time">{clock(ev.createdAt)}</span>
                    <span className="ev-kind">{EVENT_LABEL[ev.kind] ?? ev.kind}</span>
                    <span className="live-step-text" title={line.slice(0, 600)}>
                      {line.slice(0, 300)}
                    </span>
                  </li>
                );
              })}
            </ol>
          )}
          <div className="live-foot">
            <button type="button" className="textlink" onClick={() => onLog(runId)}>
              Xem log đầy đủ
            </button>
            <span className="muted small">Mỗi bước chỉ hiện dòng đầu; kết quả của tool và chi tiết nằm trong log.</span>
          </div>
        </div>
      </details>
    </li>
  );
}

/** Log của một lần chạy, nhận trực tiếp qua SSE cho tới khi lần chạy kết thúc. */
function RunLog({ run, panelId, onClose }: { run: Run; panelId: string; onClose: () => void }) {
  const [events, setEvents] = useState<RunEvent[]>([]);
  const [live, setLive] = useState(true);
  const panel = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    const source = new EventSource(`/api/runs/${run.id}/stream`);
    source.onmessage = (e) => {
      const ev = JSON.parse(e.data) as RunEvent;
      // Khi kết nối lại, server gửi tiếp từ id cuối; vẫn lọc trùng cho chắc.
      setEvents((prev) => (prev.length > 0 && prev[prev.length - 1].id >= ev.id ? prev : [...prev, ev]));
    };
    source.addEventListener("done", () => {
      setLive(false);
      source.close();
    });
    return () => source.close();
  }, [run.id]);

  // Vừa mở thì cuộn tới log; cuộn lại lần nữa sau khi log cũ đã tải xong và khung đã cao lên.
  useEffect(() => {
    const show = () => panel.current?.scrollIntoView({ block: "nearest" });
    show();
    const timer = window.setTimeout(show, 500);
    return () => window.clearTimeout(timer);
  }, []);

  useEffect(() => {
    const el = box.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [events]);

  return (
    <div className="log-panel" id={panelId} ref={panel}>
      <div className="log-head">
        <strong>Log lần chạy #{run.id}</strong>
        <span className={live ? "log-state log-live" : "log-state"}>{live ? "đang nhận trực tiếp" : "đã kết thúc"}</span>
        <span className="muted small">{num(events.length)} mục</span>
        <button type="button" className="ghost" onClick={onClose}>
          Ẩn log
        </button>
      </div>
      <div
        className="log"
        ref={box}
        tabIndex={0}
        role="log"
        aria-label={`Log lần chạy ${run.id}`}
        onScroll={(e) => {
          const el = e.currentTarget;
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
      >
        {events.length === 0 && <p className="muted">{live ? "Đang chờ agent…" : "Lần chạy không có log."}</p>}
        {events.map((ev) =>
          ev.kind === "step" ? (
            <StepHead key={ev.id} ev={ev} />
          ) : (
            <div key={ev.id} className={`ev ev-${ev.kind}`}>
              <span className="ev-time">{clock(ev.createdAt)}</span>
              <span className="ev-kind">{EVENT_LABEL[ev.kind] ?? ev.kind}</span>
              <EventBody ev={ev} />
            </div>
          ),
        )}
      </div>
    </div>
  );
}
