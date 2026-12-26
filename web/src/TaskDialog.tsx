import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  api,
  type Assignee,
  type Crew,
  type ManualStatus,
  type McpServer,
  type Priority,
  type Project,
  type Provider,
  type Skill,
  type Task,
  type TaskInput,
} from "./api";
import { ErrorText, PRIORITY_LABELS, localStamp, useAction } from "./ui";

const PHASES: { value: ManualStatus; label: string }[] = [
  { value: "todo", label: "Cần làm" },
  { value: "doing", label: "Đang làm" },
  { value: "review", label: "Chờ duyệt" },
  { value: "done", label: "Xong" },
];

/** Bật hoặc tắt một phần tử trong danh sách. */
function toggle<T>(list: T[], item: T, on: boolean) {
  return on ? [...list.filter((x) => x !== item), item] : list.filter((x) => x !== item);
}

/** Hộp thoại tạo task mới (task = null) hoặc sửa một task có sẵn. */
export function TaskDialog(props: {
  task: Task | null;
  projects: Project[];
  providers: Provider[];
  crews: Crew[];
  /** Task còn mở, để chọn task phải xong trước. */
  openTasks?: Task[];
  /** Mở từ thao tác kéo thẻ vào cột "Đang làm": phải chọn người nhận; là bạn thì task sang đang làm, là agent thì chạy. */
  starting?: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { task, projects, providers, crews, starting } = props;
  const ref = useRef<HTMLDialogElement>(null);
  const titleRef = useRef<HTMLInputElement>(null);
  const whoRef = useRef<HTMLSelectElement>(null);
  const action = useAction();

  const [title, setTitle] = useState(task?.title ?? "");
  const [prompt, setPrompt] = useState(task?.prompt ?? "");
  // Người nhận gộp cả lựa chọn provider và cụm: "" chưa gán, "me" bạn tự làm, "agent:<id provider>" giao cho agent,
  // "crew:<id cụm>" giao cho một cụm agent.
  const [who, setWho] = useState(
    task?.assignee === "agent" ? `agent:${task.providerId ?? 0}` : task?.assignee === "crew" ? `crew:${task.crewId ?? 0}` : (task?.assignee ?? ""),
  );
  const [projectId, setProjectId] = useState(task?.projectId ?? 0);
  const [model, setModel] = useState(task?.model ?? "");
  const [priority, setPriority] = useState<Priority>(task?.priority ?? "normal");
  const [phase, setPhase] = useState<ManualStatus>("todo");
  const [startAt, setStartAt] = useState(task?.startAt ? localStamp(new Date(task.startAt)) : "");
  const [dueDay, setDueDay] = useState(task?.dueDate.split("T")[0] ?? "");
  const [dueClock, setDueClock] = useState(task?.dueDate.split("T")[1] ?? "");
  const [dependsOn, setDependsOn] = useState<number[]>(task?.dependsOn ?? []);
  const [planFirst, setPlanFirst] = useState(task?.planFirst ?? false);
  const [autoAccept, setAutoAccept] = useState(task?.autoAccept ?? false);
  const [mcpIds, setMcpIds] = useState<number[]>(task?.mcpIds ?? []);
  const [skills, setSkills] = useState<string[]>(task?.skills ?? []);
  const [skillsRequired, setSkillsRequired] = useState(task?.skillsRequired ?? false);

  const [mcpServers, setMcpServers] = useState<McpServer[]>([]);
  const [library, setLibrary] = useState<Skill[]>([]);
  useEffect(() => {
    // Không tải được thì chỉ thiếu hai danh sách chọn thêm; phần còn lại của hộp thoại vẫn dùng được.
    api.mcpServers().then(setMcpServers, () => undefined);
    api.skills().then(setLibrary, () => undefined);
  }, []);

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
    // showModal tự đưa con trỏ vào ô đầu tiên; khi cần chọn người nhận thì đưa thẳng tới ô đó.
    (starting ? whoRef : titleRef).current?.focus();
  }, [starting]);

  const isAgent = who.startsWith("agent:");
  const isCrew = who.startsWith("crew:");
  /** Task do workbench chạy: agent đơn hoặc cụm agent. */
  const isAuto = isAgent || isCrew;
  const providerId = isAgent ? Number(who.slice("agent:".length)) : 0;
  const crewId = isCrew ? Number(who.slice("crew:".length)) : 0;
  const provider = providers.find((p) => p.id === providerId);
  const crew = crews.find((c) => c.id === crewId);
  /** MCP server và skill dạng thư mục là tính năng của Claude Code. */
  const byClaude = (isAgent ? provider : providers.find((p) => p.id === crew?.providerId))?.kind === "claude_cli";
  useEffect(() => {
    if (provider && !provider.models.includes(model)) setModel(provider.models[0] ?? "");
  }, [provider, model]);
  // Agent và cụm agent chỉ có hai phase khi tạo: chưa chạy hoặc chạy ngay.
  useEffect(() => {
    if (isAuto && (phase === "review" || phase === "done")) setPhase("todo");
  }, [isAuto, phase]);

  function chooseWho(value: string) {
    setWho(value);
    // Agent cần một repo để làm việc: chọn sẵn project đầu tiên, bạn đổi lại được.
    if ((value.startsWith("agent:") || value.startsWith("crew:")) && projectId === 0 && projects.length > 0) setProjectId(projects[0].id);
  }

  // Agent đã bắt đầu làm, hoặc task đã đóng: backend chỉ cho sửa các trường không đổi đề bài.
  const closed = task?.status === "done" || task?.status === "discarded";
  const locked = task !== null && (task.worktree !== "" || task.baseSha !== "" || closed || (isAuto && (task.status === "review" || task.status === "waiting")));
  const runsNow = isAuto && (task === null ? phase === "doing" : starting === true);
  const candidates = (props.openTasks ?? []).filter((t) => t.id !== task?.id);
  // Task đang chọn mà không còn mở (đã xong) vẫn hiện để bạn bỏ chọn được.
  const stale = dependsOn.filter((id) => !candidates.some((t) => t.id === id));

  let problem = "";
  if (isAuto && projectId === 0) problem = "Giao cho agent hoặc cụm agent thì cần chọn project, là repo mà agent sẽ làm việc.";
  else if (starting && who === "") problem = "Chọn người nhận để bắt đầu làm task này.";
  else if (dueClock !== "" && dueDay === "") problem = "Hạn chót có giờ thì cần chọn cả ngày.";
  const ready = title.trim() !== "" && problem === "" && !action.busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const start = startAt === "" ? null : new Date(startAt);
    const input: TaskInput = {
      title,
      prompt,
      assignee: (isAgent ? "agent" : isCrew ? "crew" : who) as Assignee,
      priority,
      dueDate: dueDay === "" ? "" : dueClock === "" ? dueDay : `${dueDay}T${dueClock}`,
      projectId,
      providerId,
      crewId,
      model: isAgent ? model : "",
      startAt: start && !Number.isNaN(start.getTime()) ? start.toISOString() : "",
      autoAccept: isAuto && autoAccept,
      planFirst: isAgent && planFirst,
      mcpIds: isAuto && byClaude ? mcpIds : [],
      skills: isAuto ? skills : [],
      skillsRequired: isAuto && skills.length > 0 && skillsRequired,
    };
    const ok = await action.run(async () => {
      if (task === null) {
        await api.createTask({ ...input, dependsOn, status: phase });
      } else {
        await api.updateTask(task.id, {
          ...input,
          // Task đã đóng không đổi được thứ tự; các task khác gửi kèm để lưu thay đổi.
          ...(closed ? {} : { dependsOn }),
          ...(runsNow ? { run: true } : {}),
          ...(starting && who === "me" ? { status: "doing" as const } : {}),
        });
      }
    });
    if (ok) {
      props.onSaved();
      props.onClose();
    }
  }

  const heading = task === null ? "Task mới" : starting ? `Ai làm task #${task.id}?` : `Sửa task #${task.id}`;
  const submitLabel = action.busy ? "Đang lưu…" : task === null ? (runsNow ? "Tạo và chạy ngay" : "Tạo task") : runsNow ? "Lưu và chạy" : "Lưu";
  const options = [planFirst && isAgent, autoAccept, mcpIds.length > 0 && byClaude, skills.length > 0].filter(Boolean).length;

  return (
    <dialog ref={ref} className="dialog" aria-labelledby="task-dialog-heading" onClose={props.onClose}>
      <form className="dialog-form" onSubmit={submit}>
        <h2 id="task-dialog-heading">{heading}</h2>
        {locked && (
          <p className="banner banner-warn">
            {closed
              ? "Task đã đóng nên chỉ sửa được tiêu đề, độ ưu tiên và thời gian."
              : "Agent đã bắt đầu làm task này nên không đổi được nội dung, người nhận và project. Muốn đổi yêu cầu thì viết bình luận trong task."}
          </p>
        )}
        <label>
          Tiêu đề
          <input ref={titleRef} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} required />
        </label>
        <label>
          Nội dung
          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            rows={6}
            disabled={locked}
            placeholder="Mô tả việc cần làm. Nếu giao cho agent, đây là đề bài agent nhận được."
          />
        </label>
        <div className="pair">
          <label>
            Người nhận
            <select ref={whoRef} value={who} onChange={(e) => chooseWho(e.target.value)} disabled={locked}>
              <option value="">Chưa gán</option>
              <option value="me">Tôi</option>
              {providers.map((p) => (
                <option key={p.id} value={`agent:${p.id}`}>
                  Agent: {p.name}
                </option>
              ))}
              {crews.map((c) => (
                <option key={c.id} value={`crew:${c.id}`}>
                  Cụm: {c.name}
                </option>
              ))}
            </select>
          </label>
          {isAgent && (
            <label>
              Model
              <select value={model} onChange={(e) => setModel(e.target.value)} disabled={locked}>
                {provider?.models.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
        {crew && (
          <p className="muted small">
            Cụm {crew.name} chạy {crew.steps.length} bước nối tiếp: {crew.steps.map((s) => crew.agents.find((a) => a.key === s.agent)?.role ?? "?").join(" → ")}.
            Provider {crew.providerName} · {crew.model}. Mỗi bước là một agent riêng nên tốn token hơn một agent đơn.
          </p>
        )}
        <label>
          Project{isAuto ? "" : " (không bắt buộc)"}
          <select value={projectId} onChange={(e) => setProjectId(Number(e.target.value))} disabled={locked}>
            <option value={0}>Không có</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        {isAuto && projects.length === 0 && (
          <p className="banner banner-warn">
            Chưa có project nào. Vào <a href="#/settings">Cài đặt</a> để khai báo repo mà agent sẽ làm việc.
          </p>
        )}
        <div className="pair">
          {task === null && (
            <label>
              Phase
              <select value={phase} onChange={(e) => setPhase(e.target.value as ManualStatus)}>
                {PHASES.map((p) => (
                  <option key={p.value} value={p.value} disabled={isAuto && (p.value === "review" || p.value === "done")}>
                    {p.label}
                    {isAuto && p.value === "doing" ? " (chạy ngay)" : ""}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label>
            Độ ưu tiên
            <select value={priority} onChange={(e) => setPriority(e.target.value as Priority)}>
              {(["high", "normal", "low"] as const).map((p) => (
                <option key={p} value={p}>
                  {PRIORITY_LABELS[p]}
                </option>
              ))}
            </select>
          </label>
        </div>
        {task === null && isAuto && (
          <p className="muted small">
            {phase === "doing"
              ? `${isCrew ? "Cụm" : "Agent"} vào hàng chờ và chạy ngay khi bạn tạo task, trong phạm vi trần token ở Cài đặt.`
              : `Ở Cần làm, ${isCrew ? "cụm" : "agent"} chưa chạy. Task chạy khi tới giờ bắt đầu, khi bạn kéo thẻ sang Đang làm, hoặc khi bạn bấm Chạy.`}
          </p>
        )}
        <div className="pair">
          <label>
            Giờ bắt đầu
            <input type="datetime-local" value={startAt} onChange={(e) => setStartAt(e.target.value)} />
          </label>
          <div className="field">
            <span id="due-label">Hạn chót</span>
            <div className="date-time" role="group" aria-labelledby="due-label">
              <input type="date" aria-label="Ngày hạn chót" value={dueDay} onChange={(e) => setDueDay(e.target.value)} />
              <input type="time" aria-label="Giờ hạn chót (không bắt buộc)" value={dueClock} onChange={(e) => setDueClock(e.target.value)} />
            </div>
          </div>
        </div>
        {startAt !== "" && (task === null ? phase === "todo" : task.status === "todo") && (
          <p className="muted small">
            Tới giờ bắt đầu, task tự chuyển từ Cần làm sang Đang làm{isAuto ? ` và ${isCrew ? "cụm" : "agent"} chạy` : ""}. Giờ đã qua thì task bắt
            đầu ngay; nếu lúc đó workbench đang tắt thì task bắt đầu khi workbench mở lại.
          </p>
        )}
        {!closed && (candidates.length > 0 || stale.length > 0) && (
          <details open={task !== null && dependsOn.length > 0}>
            <summary>Chạy sau task khác{dependsOn.length > 0 ? ` (${dependsOn.length})` : ""}</summary>
            <div className="checks">
              {stale.map((id) => (
                <label key={id} className="check">
                  <input type="checkbox" checked onChange={() => setDependsOn((prev) => prev.filter((x) => x !== id))} />#{id} (đã đóng)
                </label>
              ))}
              {candidates.map((t) => (
                <label key={t.id} className="check">
                  <input type="checkbox" checked={dependsOn.includes(t.id)} onChange={(e) => setDependsOn((prev) => toggle(prev, t.id, e.target.checked))} />
                  #{t.id} {t.title}
                </label>
              ))}
            </div>
            <p className="muted small">
              Task này chỉ bắt đầu sau khi các task được chọn đã xong, kể cả khi đã tới giờ bắt đầu. Với task của agent, “xong” là bạn đã nhận kết
              quả (hoặc task đặt tự nhận kết quả), vì task sau cần thấy code của task trước.
            </p>
          </details>
        )}
        {isAuto && (
          <details open={options > 0}>
            <summary>Tùy chọn cho {isCrew ? "cụm agent" : "agent"}{options > 0 ? ` (${options})` : ""}</summary>
            <div className="checks">
              {isAgent && (
                <label className="check">
                  <input type="checkbox" checked={planFirst} onChange={(e) => setPlanFirst(e.target.checked)} />
                  <span>
                    Duyệt plan trước khi làm
                    <span className="small">
                      Lần chạy đầu agent chỉ đọc và lập plan, rồi dừng lại. Bạn duyệt plan thì agent mới làm; bạn góp ý thì agent sửa plan.
                    </span>
                  </span>
                </label>
              )}
              <label className="check">
                <input type="checkbox" checked={autoAccept} onChange={(e) => setAutoAccept(e.target.checked)} />
                <span>
                  Tự nhận kết quả khi chạy xong
                  <span className="small">
                    Chạy xong thì task chuyển luôn sang Xong, không chờ bạn duyệt. Dùng cho chuỗi task chạy nối tiếp mà bạn không cần duyệt từng bước.
                  </span>
                </span>
              </label>
            </div>
            <fieldset className="pick">
              <legend>MCP server được dùng</legend>
              {!byClaude ? (
                <p className="muted small">MCP server chỉ dùng được khi task chạy bằng Claude Code.</p>
              ) : mcpServers.length === 0 ? (
                <p className="muted small">
                  Chưa khai báo MCP server nào. Thêm ở <a href="#/settings">Cài đặt</a>.
                </p>
              ) : (
                <div className="checks">
                  {mcpServers.map((m) => (
                    <label key={m.id} className="check">
                      <input type="checkbox" checked={mcpIds.includes(m.id)} onChange={(e) => setMcpIds((prev) => toggle(prev, m.id, e.target.checked))} />
                      <span>
                        {m.name}
                        <span className="small path">{m.kind === "stdio" ? [m.command, ...m.args].join(" ") : m.url}</span>
                      </span>
                    </label>
                  ))}
                </div>
              )}
            </fieldset>
            <fieldset className="pick">
              <legend>Skill được dùng</legend>
              {library.length === 0 ? (
                <p className="muted small">
                  Thư viện skill đang trống. Thêm hoặc nhập skill ở trang <a href="#/skills">Skill</a>.
                </p>
              ) : (
                <>
                  <div className="checks">
                    {library.map((s) => (
                      <label key={s.name} className="check">
                        <input type="checkbox" checked={skills.includes(s.name)} onChange={(e) => setSkills((prev) => toggle(prev, s.name, e.target.checked))} />
                        <span>
                          {s.name}
                          <span className="small">{s.description}</span>
                        </span>
                      </label>
                    ))}
                  </div>
                  {skills.length > 0 && (
                    <label className="check">
                      <input type="checkbox" checked={skillsRequired} onChange={(e) => setSkillsRequired(e.target.checked)} />
                      <span>
                        Bắt buộc dùng {skills.length > 1 ? "các skill đã chọn" : "skill đã chọn"}
                        <span className="small">Không tick thì agent tự chọn skill phù hợp trong các skill trên.</span>
                      </span>
                    </label>
                  )}
                </>
              )}
            </fieldset>
          </details>
        )}
        {problem && <p className="muted small">{problem}</p>}
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={!ready}>
            {submitLabel}
          </button>
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>
            Thôi
          </button>
        </div>
      </form>
    </dialog>
  );
}
