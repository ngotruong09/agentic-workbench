import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  api,
  type Assignee,
  type BacklogItem,
  type Crew,
  type ManualStatus,
  type McpServer,
  type Priority,
  type Project,
  type Provider,
  type Skill,
  type Task,
  type TaskChain,
  type TaskChoice,
  type TaskInput,
  type TaskTemplate,
  type TemplateFields,
  type ToolPick,
} from "./api";
import { DOC, IMAGE, MAX_FILES, MAX_FILE_BYTES, attachmentName, readAttachment, type Attachment } from "./attach";
import { ToolChooser, pickFor, setPick } from "./McpTools";
import { RewriteButton } from "./Rewrite";
import { ChainUse, NO_CHOICE, chainProblem } from "./TemplateUse";
import { ErrorText, Icon, PRIORITY_LABELS, localStamp, message, toggle, useAction } from "./ui";

const PHASES: { value: ManualStatus; label: string }[] = [
  { value: "todo", label: "Cần làm" },
  { value: "doing", label: "Đang làm" },
  { value: "review", label: "Chờ duyệt" },
  { value: "done", label: "Xong" },
];

/** Phần của một task mà mẫu giữ lại. */
export function templateFields(task: Task): TemplateFields {
  return {
    title: task.title,
    prompt: task.prompt,
    assignee: task.assignee,
    priority: task.priority,
    projectId: task.projectId ?? 0,
    providerId: task.providerId ?? 0,
    crewId: task.crewId ?? 0,
    model: task.model,
    effort: task.effort,
    autoAccept: task.autoAccept,
    planFirst: task.planFirst,
    mcpIds: task.mcpIds,
    mcpTools: task.mcpTools,
    skills: task.skills,
    skillsRequired: task.skillsRequired,
  };
}

/** Dòng đầu của mục backlog đầu tiên, làm tiêu đề gợi ý cho task tạo từ backlog. */
function backlogTitle(items: BacklogItem[]) {
  const line = (items[0]?.content ?? "").split("\n")[0].trim();
  return line.length > 120 ? `${line.slice(0, 117).trimEnd()}…` : line;
}

/** Project chung của các mục backlog: mọi mục có gắn project đều gắn cùng một project thì lấy nó, không thì để trống. */
function backlogProject(items: BacklogItem[], projects: Project[]) {
  const ids = [...new Set(items.map((i) => i.projectId).filter((id): id is number => id !== null))];
  return ids.length === 1 && projects.some((p) => p.id === ids[0]) ? ids[0] : 0;
}

/** Người nhận gộp cả lựa chọn provider và cụm: "" chưa gán, "me" bạn tự làm, "agent:<id provider>", "crew:<id cụm>". */
function whoOf(f: Pick<TemplateFields, "assignee" | "providerId" | "crewId">) {
  return f.assignee === "agent" ? `agent:${f.providerId}` : f.assignee === "crew" ? `crew:${f.crewId}` : f.assignee;
}

/**
 * Hộp thoại tạo task mới (task = null) hoặc sửa một task có sẵn. Có template thì hộp thoại soạn một mẫu task thay vì
 * một task: cùng các ô, trừ thời gian và thứ tự.
 */
export function TaskDialog(props: {
  task: Task | null;
  /** Soạn mẫu task: id = null là mẫu mới, điền sẵn theo fields (nếu có). Chỉ dùng khi task = null. */
  template?: { id: number | null; name: string; fields?: TemplateFields };
  projects: Project[];
  providers: Provider[];
  crews: Crew[];
  /** Task còn mở, để chọn task phải xong trước. */
  openTasks?: Task[];
  /** Mọi task, để chọn task mà task này nối tiếp phiên làm việc (kể cả task đã xong). */
  allTasks?: Task[];
  /** Mở từ thao tác kéo thẻ vào cột "Đang làm": phải chọn người nhận; là bạn thì task sang đang làm, là agent thì chạy. */
  starting?: boolean;
  /**
   * Tạo task từ các mục backlog (chỉ dùng khi task = null): nội dung các mục điền sẵn vào ô nội dung, task tạo ra được
   * ghi là sinh từ các mục này. phase là cột bạn thả mục vào.
   */
  backlog?: { items: BacklogItem[]; phase: ManualStatus };
  onClose: () => void;
  onSaved: () => void;
}) {
  const { task, projects, providers, crews, starting } = props;
  const tpl = task === null ? props.template : undefined;
  const from = task === null && !tpl ? props.backlog : undefined;
  /** Giá trị điền sẵn của các ô mà task và mẫu cùng có. */
  const seed = task ? templateFields(task) : tpl?.fields;
  const ref = useRef<HTMLDialogElement>(null);
  const titleRef = useRef<HTMLInputElement>(null);
  const whoRef = useRef<HTMLSelectElement>(null);
  const action = useAction();

  const [name, setName] = useState(tpl?.name ?? "");
  const [title, setTitle] = useState(seed?.title ?? (from ? backlogTitle(from.items) : ""));
  const [prompt, setPrompt] = useState(seed?.prompt ?? from?.items.map((i) => i.content).join("\n\n") ?? "");
  const [who, setWho] = useState(seed ? whoOf(seed) : "");
  const [projectId, setProjectId] = useState(seed?.projectId ?? (from ? backlogProject(from.items, projects) : 0));
  const [model, setModel] = useState(seed?.model ?? "");
  const [effort, setEffort] = useState(seed?.effort ?? "");
  const [priority, setPriority] = useState<Priority>(seed?.priority ?? "normal");
  const [phase, setPhase] = useState<ManualStatus>(from?.phase ?? "todo");
  const [startAt, setStartAt] = useState(task?.startAt ? localStamp(new Date(task.startAt)) : "");
  const [dueDay, setDueDay] = useState(task?.dueDate.split("T")[0] ?? "");
  const [dueClock, setDueClock] = useState(task?.dueDate.split("T")[1] ?? "");
  const [dependsOn, setDependsOn] = useState<number[]>(task?.dependsOn ?? []);
  /** Task mà task này nối tiếp phiên làm việc; 0 = phiên mới. */
  const [continueFrom, setContinueFrom] = useState(task?.continueFrom ?? 0);
  /** Tóm gọn bản sao phiên của task đó trước khi làm; chỉ có nghĩa khi đang nối tiếp phiên. */
  const [continueCompact, setContinueCompact] = useState(task?.continueCompact ?? false);
  const [planFirst, setPlanFirst] = useState(seed?.planFirst ?? false);
  const [autoAccept, setAutoAccept] = useState(seed?.autoAccept ?? false);
  const [mcpIds, setMcpIds] = useState<number[]>(seed?.mcpIds ?? []);
  /** Tool được chọn của từng MCP server đang tick; server không có ở đây thì agent dùng mọi tool của nó. */
  const [mcpTools, setMcpTools] = useState<ToolPick>(seed?.mcpTools ?? {});
  const [skills, setSkills] = useState<string[]>(seed?.skills ?? []);
  const [skillsRequired, setSkillsRequired] = useState(seed?.skillsRequired ?? false);
  /** File đính kèm theo đề bài (hình, PDF, file chữ, file Word). Chỉ có khi tạo một task mới. */
  const canAttach = task === null && !tpl;
  const [files, setFileList] = useState<Attachment[]>([]);
  /** Bản mới nhất của files, để hai lần thêm sát nhau (dán rồi kéo thả) không đè mất nhau. */
  const pendingFiles = useRef<Attachment[]>([]);
  const setFiles = (next: Attachment[]) => {
    pendingFiles.current = next;
    setFileList(next);
  };
  const [fileIssue, setFileIssue] = useState("");
  const [over, setOver] = useState(false);
  // Đang chờ model viết lại ô Nội dung: ô khóa tạm và chưa lưu được, để bản viết lại không đè lên chữ vừa gõ.
  const [rewriting, setRewriting] = useState(false);
  const filePicker = useRef<HTMLInputElement>(null);

  const [mcpServers, setMcpServers] = useState<McpServer[]>([]);
  const [library, setLibrary] = useState<Skill[]>([]);
  /** Các mẫu độc lập để điền sẵn một task mới, các chuỗi tuần tự để tạo cả dãy task, và thứ bạn vừa chọn. */
  const [templates, setTemplates] = useState<TaskTemplate[]>([]);
  const [chains, setChains] = useState<TaskChain[]>([]);
  /** "" không dùng mẫu, "t:<id>" một mẫu độc lập, "c:<id>" một chuỗi tuần tự. */
  const [used, setUsed] = useState("");
  /** Project, người nhận, ưu tiên chọn chung cho chuỗi đang chọn; mở ra theo lựa chọn đã lưu trong chuỗi. */
  const [wide, setWide] = useState<TaskChoice>(NO_CHOICE);
  // Task tạo từ backlog lấy nội dung của các mục backlog nên không điền theo mẫu.
  const pickTemplate = task === null && !tpl && !starting && !from;
  useEffect(() => {
    // Không tải được thì chỉ thiếu các danh sách chọn thêm; phần còn lại của hộp thoại vẫn dùng được.
    api.mcpServers().then(setMcpServers, () => undefined);
    api.skills().then(setLibrary, () => undefined);
    if (pickTemplate) {
      api.taskTemplates().then(setTemplates, () => undefined);
      api.taskChains().then(setChains, () => undefined);
    }
  }, [pickTemplate]);
  /** Chuỗi đang chọn: hộp thoại không soạn một task nữa mà tạo cả dãy task của chuỗi. */
  const chain = used.startsWith("c:") ? chains.find((c) => c.id === Number(used.slice(2))) : undefined;

  /** Điền các ô theo mẫu độc lập vừa chọn; thời gian, phase và thứ tự bạn đã chọn thì giữ nguyên. */
  function fillFrom(value: string) {
    setUsed(value);
    action.setError(null);
    if (value.startsWith("c:")) setWide(chains.find((c) => c.id === Number(value.slice(2)))?.choice ?? NO_CHOICE);
    const t = value.startsWith("t:") ? templates.find((x) => x.id === Number(value.slice(2))) : undefined;
    if (!t) return;
    // Agent, cụm hay project của mẫu đã bị xóa thì để trống cho bạn chọn lại.
    const gone = (t.assignee === "agent" && !providers.some((p) => p.id === t.providerId)) || (t.assignee === "crew" && !crews.some((c) => c.id === t.crewId));
    setTitle(t.title);
    setPrompt(t.prompt);
    setWho(gone ? "" : whoOf(t));
    setProjectId(projects.some((p) => p.id === t.projectId) ? t.projectId : 0);
    setModel(t.model);
    setEffort(t.effort);
    setPriority(t.priority);
    setPlanFirst(t.planFirst);
    setAutoAccept(t.autoAccept);
    setMcpIds(t.mcpIds);
    setMcpTools(t.mcpTools);
    setSkills(t.skills);
    setSkillsRequired(t.skillsRequired);
  }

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
  /** Các model chọn được. Model task đang dùng mà provider không còn liệt kê vẫn được giữ, để mở ra sửa việc khác không vô tình đổi model. */
  const kept = seed && seed.assignee === "agent" && seed.providerId === providerId ? seed.model : "";
  const models = provider ? (kept && !provider.models.includes(kept) ? [kept, ...provider.models] : provider.models) : [];
  useEffect(() => {
    if (provider && model !== kept && !provider.models.includes(model)) setModel(provider.models[0] ?? "");
  }, [provider, model, kept]);
  /** Mức effort chỉ có với agent chạy bằng Claude Code, và chỉ khi Cài đặt có khai báo các mức. Mức đầu là mặc định. */
  const efforts = isAgent && provider?.kind === "claude_cli" ? provider.efforts : [];
  const effortNow = efforts.includes(effort) ? effort : (efforts[0] ?? "");
  // Agent và cụm agent chỉ có hai phase khi tạo: chưa chạy hoặc chạy ngay.
  useEffect(() => {
    if (isAuto && (phase === "review" || phase === "done")) setPhase("todo");
  }, [isAuto, phase]);

  function chooseWho(value: string) {
    setWho(value);
    // Agent cần một repo để làm việc: chọn sẵn project đầu tiên, bạn đổi lại được. Mẫu thì không chọn sẵn: mẫu được để
    // trống project, tới lúc tạo task mới phải chọn.
    if (!tpl && (value.startsWith("agent:") || value.startsWith("crew:")) && projectId === 0 && projects.length > 0) setProjectId(projects[0].id);
  }

  // Agent đã bắt đầu làm, hoặc task đã đóng: backend chỉ cho sửa các trường không đổi đề bài.
  const closed = task?.status === "done" || task?.status === "discarded";
  const locked = task !== null && (task.worktree !== "" || task.baseSha !== "" || closed || (isAuto && (task.status === "review" || task.status === "waiting")));
  // Cụm có project chung: task giao cho cụm tự lấy project đó và ô Project khóa lại. Task agent đã bắt đầu làm thì ở lại
  // project cũ của nó.
  const crewProject = crew && !locked && projects.some((p) => p.id === crew.projectId) ? crew.projectId : 0;
  const projectNow = crewProject || projectId;
  const runsNow = isAuto && !tpl && (task === null ? phase === "doing" : starting === true);
  const candidates = (props.openTasks ?? []).filter((t) => t.id !== task?.id);
  // Task đang chọn mà không còn mở (đã xong) vẫn hiện để bạn bỏ chọn được.
  const stale = dependsOn.filter((id) => !candidates.some((t) => t.id === id));
  // Nối tiếp phiên: chỉ giữa hai task cùng một agent và cùng project. Agent đã bắt đầu thì phiên đã chép, không đổi nữa.
  const begun = task !== null && (task.worktree !== "" || task.baseSha !== "");
  const sessionTasks = (props.allTasks ?? props.openTasks ?? [])
    .filter((t) => t.id !== task?.id && t.status !== "discarded" && t.assignee === "agent" && t.providerId === providerId && t.projectId === projectId)
    .sort((a, b) => b.id - a.id);
  const continueNow = begun ? continueFrom : isAgent && sessionTasks.some((t) => t.id === continueFrom) ? continueFrom : 0;
  const compactNow = continueNow !== 0 && continueCompact;
  function chooseContinue(id: number) {
    setContinueFrom(id);
    // Nối tiếp phiên của task nào thì cũng chờ task đó xong.
    if (id !== 0) setDependsOn((prev) => (prev.includes(id) ? prev : [...prev, id]));
  }
  function setDep(id: number, on: boolean) {
    setDependsOn((prev) => toggle(prev, id, on));
    if (!on && id === continueFrom && !begun) setContinueFrom(0);
  }

  /** Lý do người nhận đang chọn không mở được file đính kèm; rỗng là mở được (Claude Code), hoặc file để bạn tự xem. */
  const noFiles = isAuto && !byClaude ? "Agent nhận task này chỉ đọc được chữ, không mở được hình và file đính kèm. Hãy đưa nội dung vào ô Nội dung, hoặc giao cho Claude Code." : "";

  async function addFiles(list: File[]) {
    if (!canAttach || list.length === 0) return;
    if (noFiles) {
      setFileIssue(noFiles);
      return;
    }
    const read: Attachment[] = [];
    let issue = "";
    for (const f of list) {
      const fileName = attachmentName(f);
      if (!IMAGE.test(fileName) && !DOC.test(fileName)) {
        issue = `Ở đây chỉ đính kèm được hình (png, jpg, gif, webp), file PDF, file chữ .txt và file Word .docx, nên bỏ qua ${fileName}.`;
        continue;
      }
      if (f.size > MAX_FILE_BYTES) {
        issue = `File ${fileName} lớn hơn 10 MB.`;
        continue;
      }
      try {
        read.push(await readAttachment(f, fileName));
      } catch (err) {
        issue = message(err);
      }
    }
    const next = [...pendingFiles.current, ...read];
    if (next.length > MAX_FILES) issue = `Mỗi task đính kèm tối đa ${MAX_FILES} file.`;
    setFiles(next.slice(0, MAX_FILES));
    setFileIssue(issue);
  }

  let problem = "";
  if (isAuto && projectNow === 0 && !tpl) problem = "Giao cho agent hoặc cụm agent thì cần chọn project, là repo mà agent sẽ làm việc.";
  else if (starting && who === "") problem = "Chọn người nhận để bắt đầu làm task này.";
  else if (dueClock !== "" && dueDay === "") problem = "Hạn chót có giờ thì cần chọn cả ngày.";
  else if (files.length > 0 && noFiles) problem = "Agent đang chọn chỉ đọc được chữ nên không nhận file đính kèm. Hãy bỏ các file, hoặc giao cho Claude Code.";
  const ready = title.trim() !== "" && problem === "" && !action.busy && !rewriting;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const start = startAt === "" ? null : new Date(startAt);
    const input: TaskInput & { mcpTools: ToolPick; effort: string } = {
      title,
      prompt,
      assignee: (isAgent ? "agent" : isCrew ? "crew" : who) as Assignee,
      priority,
      dueDate: dueDay === "" ? "" : dueClock === "" ? dueDay : `${dueDay}T${dueClock}`,
      projectId: projectNow,
      providerId,
      crewId,
      model: isAgent ? model : "",
      effort: effortNow,
      startAt: start && !Number.isNaN(start.getTime()) ? start.toISOString() : "",
      autoAccept: isAuto && autoAccept,
      planFirst: isAgent && planFirst,
      mcpIds: isAuto && byClaude ? mcpIds : [],
      mcpTools: isAuto && byClaude ? pickFor(mcpIds, mcpTools) : {},
      skills: isAuto ? skills : [],
      skillsRequired: isAuto && skills.length > 0 && skillsRequired,
    };
    const ok = await action.run(async () => {
      if (tpl) {
        const saved = { ...input, name, dueDate: undefined, startAt: undefined };
        if (tpl.id === null) await api.createTaskTemplate(saved);
        else await api.updateTaskTemplate(tpl.id, saved);
      } else if (task === null) {
        await api.createTask({
          ...input,
          dependsOn,
          continueFrom: continueNow,
          continueCompact: compactNow,
          status: phase,
          ...(from ? { backlogIds: from.items.map((i) => i.id) } : {}),
          ...(files.length > 0 ? { files: files.map(({ name: fileName, data }) => ({ name: fileName, data })) } : {}),
        });
      } else {
        await api.updateTask(task.id, {
          ...input,
          // Task đã đóng không đổi được thứ tự; các task khác gửi kèm để lưu thay đổi.
          ...(closed ? {} : { dependsOn }),
          ...(closed || begun ? {} : { continueFrom: continueNow, continueCompact: compactNow }),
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

  async function createChain(run: boolean) {
    if (!chain) return;
    const ok = await action.run(() => api.createTasksFromChain(chain.id, run, wide));
    if (ok) {
      props.onSaved();
      props.onClose();
    }
  }

  const heading = tpl ? (tpl.id === null ? "Mẫu task mới" : "Sửa mẫu task") : task === null ? (from ? "Task mới từ backlog" : "Task mới") : starting ? `Ai làm task #${task.id}?` : `Sửa task #${task.id}`;
  const submitLabel = action.busy ? "Đang lưu…" : tpl ? "Lưu mẫu" : task === null ? (runsNow ? "Tạo và chạy ngay" : "Tạo task") : runsNow ? "Lưu và chạy" : "Lưu";
  const options = [planFirst && isAgent, autoAccept, mcpIds.length > 0 && byClaude, skills.length > 0].filter(Boolean).length;

  // Khi tạo task mới, bạn chọn được một trong hai loại mẫu: mẫu độc lập (điền sẵn hộp thoại này) hoặc chuỗi tuần tự.
  const picker = pickTemplate && (templates.length > 0 || chains.length > 0) && (
    <label key="picker">
      Dùng mẫu
      <select value={used} onChange={(e) => fillFrom(e.target.value)}>
        <option value="">Không dùng mẫu</option>
        {templates.length > 0 && (
          <optgroup label="Mẫu độc lập">
            {templates.map((t) => (
              <option key={t.id} value={`t:${t.id}`}>
                {t.name}
              </option>
            ))}
          </optgroup>
        )}
        {chains.length > 0 && (
          <optgroup label="Chuỗi tuần tự">
            {chains.map((c) => (
              <option key={c.id} value={`c:${c.id}`}>
                {c.name} ({c.steps.length} bước)
              </option>
            ))}
          </optgroup>
        )}
      </select>
    </label>
  );

  if (chain) {
    const chainIssue = chainProblem(chain, templates, wide, { projects, providers, crews });
    const blocked = action.busy || chainIssue !== "";
    return (
      <dialog ref={ref} className="dialog" aria-labelledby="task-dialog-heading" onClose={props.onClose}>
        <form
          className="dialog-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (!blocked) void createChain(false);
          }}
        >
          <h2 id="task-dialog-heading">Task mới</h2>
          {picker}
          <ChainUse chain={chain} templates={templates} wide={wide} onWide={setWide} projects={projects} providers={providers} crews={crews} />
          <p className="muted small">
            {chain.autoAccept
              ? "Chuỗi đặt chạy liền mạch: các bước của agent trước bước cuối tự nhận kết quả, nên bước sau chạy tiếp mà không chờ bạn duyệt."
              : "Bước sau chỉ chạy khi bước trước đã Xong, tức là bạn đã nhận kết quả của nó."}{" "}
            “Tạo và chạy” cho bước đầu chạy ngay, các bước sau nằm hàng chờ. Muốn đổi các bước thì sửa chuỗi ở trang <a href="#/templates">Mẫu task</a>.
          </p>
          {chainIssue && <p className="banner banner-warn">Chưa tạo được: {chainIssue} Hãy chọn lại ở trên, hoặc sửa chuỗi.</p>}
          <ErrorText>{action.error}</ErrorText>
          <div className="actions">
            <button type="submit" disabled={blocked}>
              {action.busy ? "Đang tạo…" : `Tạo ${chain.steps.length} task`}
            </button>
            <button
              type="button"
              className="ghost"
              disabled={blocked}
              title="Tạo các task rồi cho chạy luôn: agent sẽ sửa file thật trong project."
              onClick={() => void createChain(true)}
            >
              Tạo và chạy
            </button>
            <button type="button" className="ghost" onClick={() => ref.current?.close()}>
              Thôi
            </button>
          </div>
        </form>
      </dialog>
    );
  }

  return (
    <dialog ref={ref} className="dialog" aria-labelledby="task-dialog-heading" onClose={props.onClose}>
      <form className="dialog-form" onSubmit={submit}>
        <h2 id="task-dialog-heading">{heading}</h2>
        {locked && (
          <p className="banner banner-warn">
            {closed
              ? "Task đã đóng nên không đổi được nội dung, người nhận, model và project."
              : "Agent đã bắt đầu làm task này nên không đổi được nội dung, người nhận và project. Model, effort, MCP server và skill vẫn đổi được, có hiệu lực từ lần chạy sau. Muốn đổi yêu cầu thì viết bình luận trong task."}
          </p>
        )}
        {picker}
        {from && (
          <p className="muted small">
            Tạo từ {from.items.length === 1 ? `mục ${from.items[0].id}` : `${from.items.length} mục (${from.items.map((i) => i.id).join(", ")})`} trong backlog. Nội dung đã
            điền sẵn bên dưới, bạn sửa lại cho thành lời giao việc. Tạo xong, mục vẫn nằm trong backlog cho tới khi bạn bấm “Đã xong”.
          </p>
        )}
        {tpl && (
          <>
            <p className="muted small">
              Mẫu giữ đề bài và cách giao việc. Thời gian và thứ tự giữa các task thì bạn chọn ở từng task tạo ra từ mẫu.
            </p>
            <label>
              Tên mẫu
              <input value={name} onChange={(e) => setName(e.target.value)} maxLength={200} placeholder="Để trống thì lấy theo tiêu đề" />
            </label>
          </>
        )}
        <label>
          {tpl ? "Tiêu đề của task" : "Tiêu đề"}
          <input ref={titleRef} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} required />
        </label>
        <label
          className={over ? "rewrite-host task-attach-over" : "rewrite-host"}
          onDragOver={(e) => {
            if (canAttach && e.dataTransfer.types.includes("Files")) {
              e.preventDefault();
              setOver(true);
            }
          }}
          onDragLeave={() => setOver(false)}
          onDrop={(e) => {
            if (!canAttach) return;
            e.preventDefault();
            setOver(false);
            void addFiles([...e.dataTransfer.files]);
          }}
        >
          Nội dung
          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onPaste={(e) => {
              const pasted = [...e.clipboardData.files];
              if (canAttach && pasted.length > 0) {
                e.preventDefault();
                void addFiles(pasted);
              }
            }}
            rows={6}
            disabled={locked}
            readOnly={rewriting}
            placeholder="Mô tả việc cần làm. Nếu giao cho agent, đây là đề bài agent nhận được."
          />
          {!locked && <RewriteButton value={prompt} onChange={setPrompt} onBusy={setRewriting} disabled={action.busy} />}
        </label>
        {canAttach && (
          <div className="task-attach">
            <input
              ref={filePicker}
              type="file"
              multiple
              accept="image/png,image/jpeg,image/gif,image/webp,application/pdf,text/plain,.txt,.docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document"
              className="sr-only"
              tabIndex={-1}
              aria-hidden="true"
              onChange={(e) => {
                const list = [...(e.target.files ?? [])];
                e.target.value = "";
                void addFiles(list);
              }}
            />
            <button
              type="button"
              className="ghost"
              disabled={action.busy || noFiles !== ""}
              onClick={() => filePicker.current?.click()}
              title={noFiles || "Đính kèm hình, file PDF, file chữ .txt hoặc file Word .docx để agent đọc cùng đề bài. Cũng có thể kéo thả hoặc dán vào ô Nội dung."}
            >
              <Icon name="clip" size={16} />
              Đính kèm file
            </button>
            {files.length > 0 && (
              <ul className="chat-files">
                {files.map((f, i) => (
                  <li key={`${f.name}-${i}`}>
                    <span title={f.name}>
                      {f.preview ? <img src={f.preview} alt="" /> : <Icon name="clip" size={14} />}
                      <span>{f.name}</span>
                    </span>
                    <button type="button" className="link" aria-label={`Bỏ file ${f.name}`} onClick={() => setFiles(files.filter((_, n) => n !== i))}>
                      Bỏ
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        {fileIssue && <p className="error small">{fileIssue}</p>}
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
              <select value={model} onChange={(e) => setModel(e.target.value)} disabled={closed}>
                {models.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          )}
          {efforts.length > 0 && (
            <label>
              Effort
              <select
                value={effortNow}
                onChange={(e) => setEffort(e.target.value)}
                title="Mức suy nghĩ của agent: mức cao làm kỹ hơn nhưng chậm và tốn token hơn. Các mức sửa được ở Cài đặt, mục Provider."
              >
                {efforts.map((m) => (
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
            Provider {crew.providerName} · {crew.model}.
          </p>
        )}
        <label>
          Project{isAuto && !tpl ? "" : " (không bắt buộc)"}
          <select
            value={projectNow}
            onChange={(e) => setProjectId(Number(e.target.value))}
            disabled={locked || crewProject !== 0}
            title={crewProject !== 0 ? `Task giao cho cụm ${crew?.name} làm trong project của cụm. Muốn đổi thì sửa project của cụm ở trang Cụm agent.` : undefined}
          >
            <option value={0}>{tpl && isAuto ? "Để trống, chọn khi tạo task" : "Không có"}</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        {tpl && isAuto && projectNow === 0 && (
          <p className="muted small">Mẫu để trống project thì mỗi lần tạo task từ mẫu, hoặc từ chuỗi có mẫu này, bạn chọn project lúc đó.</p>
        )}
        {isAuto && !tpl && projects.length === 0 && (
          <p className="banner banner-warn">
            Chưa có project nào. Vào <a href="#/settings">Cài đặt</a> để khai báo repo mà agent sẽ làm việc.
          </p>
        )}
        <div className="pair">
          {task === null && !tpl && (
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
        {task === null && !tpl && isAuto && (
          <p className="muted small">
            {phase === "doing"
              ? `${isCrew ? "Cụm" : "Agent"} vào hàng chờ và chạy ngay khi bạn tạo task, trong phạm vi trần token ở Cài đặt.`
              : `Ở Cần làm, ${isCrew ? "cụm" : "agent"} chưa chạy. Task chạy khi tới giờ bắt đầu, khi bạn kéo thẻ sang Đang làm, hoặc khi bạn bấm Chạy.`}
          </p>
        )}
        {!tpl && (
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
        )}
        {!tpl && startAt !== "" && (task === null ? phase === "todo" : task.status === "todo") && (
          <p className="muted small">
            Tới giờ bắt đầu, task tự chuyển từ Cần làm sang Đang làm{isAuto ? ` và ${isCrew ? "cụm" : "agent"} chạy` : ""}. Giờ đã qua thì task bắt
            đầu ngay; nếu lúc đó workbench đang tắt thì task bắt đầu khi workbench mở lại.
          </p>
        )}
        {!tpl && !closed && (candidates.length > 0 || stale.length > 0 || (isAgent && sessionTasks.length > 0) || continueNow !== 0) && (
          <details open={task !== null && (dependsOn.length > 0 || continueNow !== 0)}>
            <summary>
              Chạy sau task khác{dependsOn.length > 0 ? ` (${dependsOn.length})` : ""}
              {continueNow !== 0 ? ` · nối tiếp phiên của #${continueNow}` : ""}
            </summary>
            {(candidates.length > 0 || stale.length > 0) && (
              <>
                <div className="checks">
                  {stale.map((id) => (
                    <label key={id} className="check">
                      <input type="checkbox" checked onChange={() => setDep(id, false)} />#{id} (đã đóng)
                    </label>
                  ))}
                  {candidates.map((t) => (
                    <label key={t.id} className="check">
                      <input type="checkbox" checked={dependsOn.includes(t.id)} onChange={(e) => setDep(t.id, e.target.checked)} />
                      #{t.id} {t.title}
                    </label>
                  ))}
                </div>
                <p className="muted small">
                  Task này chỉ bắt đầu sau khi các task được chọn đã xong, kể cả khi đã tới giờ bắt đầu. Với task của agent, “xong” là bạn đã nhận
                  kết quả (hoặc task đặt tự nhận kết quả), vì task sau cần thấy code của task trước.
                </p>
              </>
            )}
            {isAgent && (sessionTasks.length > 0 || continueNow !== 0) && (
              <label className="session-pick">
                Phiên làm việc của agent
                <select value={continueNow} disabled={begun} onChange={(e) => chooseContinue(Number(e.target.value))}>
                  <option value={0}>Phiên mới: agent chỉ biết nội dung giao việc của task này</option>
                  {continueNow !== 0 && !sessionTasks.some((t) => t.id === continueNow) && <option value={continueNow}>Nối tiếp phiên của #{continueNow}</option>}
                  {sessionTasks.map((t) => (
                    <option key={t.id} value={t.id}>
                      Nối tiếp phiên của #{t.id} {t.title}
                    </option>
                  ))}
                </select>
                <span className="muted small">
                  {begun
                    ? "Agent đã bắt đầu làm task này nên phiên làm việc không đổi được nữa."
                    : "Nối tiếp phiên: agent bắt đầu với một bản sao những gì nó đã tìm hiểu và đã làm ở task được chọn, rồi mới làm task này. Task này tự chờ task đó xong. Chỉ chọn được task cùng agent và cùng project. Phiên càng dài thì mỗi lần chạy càng tốn token."}
                </span>
              </label>
            )}
            {isAgent && continueNow !== 0 && (
              <label className="check session-compact">
                <input type="checkbox" checked={continueCompact} disabled={begun} onChange={(e) => setContinueCompact(e.target.checked)} />
                <span>
                  Tóm gọn phiên đó trước khi làm
                  <span className="small">
                    Agent nhận một bản tóm tắt thay cho toàn bộ cuộc trò chuyện của task #{continueNow}: task này tốn ít token hơn, đổi lại tốn thêm một
                    lượt tóm gọn lúc bắt đầu và agent không còn nhớ từng chi tiết. Phiên của task #{continueNow} giữ nguyên.
                  </span>
                </span>
              </label>
            )}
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
                    <div key={m.id} className="mcp-row">
                      <label className="check">
                        <input type="checkbox" checked={mcpIds.includes(m.id)} onChange={(e) => setMcpIds((prev) => toggle(prev, m.id, e.target.checked))} />
                        <span>
                          {m.name}
                          <span className="small path">{m.kind === "stdio" ? [m.command, ...m.args].join(" ") : m.url}</span>
                        </span>
                      </label>
                      {mcpIds.includes(m.id) && (
                        <ToolChooser
                          server={m}
                          chosen={mcpTools[m.id]}
                          onChange={(names) => setMcpTools((prev) => setPick(prev, m.id, names))}
                          onLoaded={(fresh) => setMcpServers((prev) => prev.map((x) => (x.id === fresh.id ? fresh : x)))}
                        />
                      )}
                    </div>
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
