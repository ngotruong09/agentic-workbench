import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Assignee, type Crew, type Priority, type Project, type Provider, type Task, type TaskChain, type TaskChoice, type TaskTemplate, type TemplateFields } from "./api";
import { ErrorText, PRIORITY_LABELS, useAction } from "./ui";

/** Không chọn lại gì: mọi thứ theo mẫu. */
export const NO_CHOICE: TaskChoice = { projectId: 0, assignee: "", providerId: 0, crewId: 0, model: "", priority: "" };

export interface Lists {
  projects: Project[];
  providers: Provider[];
  crews: Crew[];
}

/** Project, người nhận và ưu tiên của một task sắp tạo. */
export type Plan = Pick<TemplateFields, "projectId" | "assignee" | "providerId" | "crewId" | "model" | "priority">;

export const isEmpty = (c: TaskChoice) => c.projectId === 0 && c.assignee === "" && c.priority === "";

const isAuto = (assignee: Assignee) => assignee === "agent" || assignee === "crew";

/** Giao f cho người nhận của lựa chọn c; chọn đúng provider đang dùng mà không nói model thì giữ model cũ. */
function assign(f: Plan, c: TaskChoice): Plan {
  const model = c.model === "" && c.assignee === "agent" && f.assignee === "agent" && f.providerId === c.providerId ? f.model : c.model;
  return { ...f, assignee: c.assignee, providerId: c.providerId, crewId: c.crewId, model };
}

/** Đè lựa chọn lên f: thứ nào đã chọn thì thay, thứ không chọn thì giữ. */
function over(f: Plan, c: TaskChoice): Plan {
  let out = c.projectId !== 0 ? { ...f, projectId: c.projectId } : f;
  if (c.assignee !== "") out = assign(out, c);
  if (c.priority !== "") out = { ...out, priority: c.priority };
  return out;
}

/**
 * Task sẽ tạo ở một bước của chuỗi, theo đúng quy tắc của workbench: chọn riêng của bước (own) đè lên mẫu; project và
 * người nhận chung (wide) chỉ điền vào chỗ còn trống; ưu tiên chung áp cho mọi bước không chọn ưu tiên riêng.
 */
export function stepPlan(t: TaskTemplate, own: TaskChoice, wide: TaskChoice): Plan {
  let f = over(t, own);
  if (f.projectId === 0) f = { ...f, projectId: wide.projectId };
  if (f.assignee === "" && wide.assignee !== "") f = assign(f, wide);
  if (own.priority === "" && wide.priority !== "") f = { ...f, priority: wide.priority };
  return f;
}

/** Project chung của cụm đang được giao (0 = không có): task giao cho cụm làm trong project đó, không theo project đã chọn. */
function crewProject(f: Pick<Plan, "assignee" | "crewId">, lists: Lists) {
  const id = f.assignee === "crew" ? (lists.crews.find((c) => c.id === f.crewId)?.projectId ?? 0) : 0;
  return lists.projects.some((p) => p.id === id) ? id : 0;
}

/** Task sắp tạo sau khi áp project của cụm, như workbench sẽ làm lúc tạo. */
function settled(f: Plan, lists: Lists): Plan {
  const id = crewProject(f, lists);
  return id !== 0 ? { ...f, projectId: id } : f;
}

function whoLabel(f: Pick<Plan, "assignee" | "providerId" | "crewId" | "model">, lists: Lists) {
  if (f.assignee === "agent") {
    const p = lists.providers.find((x) => x.id === f.providerId);
    return p ? `Agent: ${p.name}${f.model ? ` · ${f.model}` : ""}` : "Agent đã bị xóa";
  }
  if (f.assignee === "crew") {
    const c = lists.crews.find((x) => x.id === f.crewId);
    return c ? `Cụm: ${c.name}` : "Cụm agent đã bị xóa";
  }
  return f.assignee === "me" ? "Tôi" : "Chưa gán";
}

function projectLabel(id: number, lists: Lists) {
  if (id === 0) return "không có project";
  return lists.projects.find((x) => x.id === id)?.name ?? "project đã bị xóa";
}

/** Một dòng tả task sắp tạo: người nhận, project, ưu tiên. */
export function planLabel(plan: Plan, lists: Lists) {
  const f = settled(plan, lists);
  return `${whoLabel(f, lists)} · ${projectLabel(f.projectId, lists)} · ưu tiên ${PRIORITY_LABELS[f.priority].toLowerCase()}`;
}

/** Một dòng tả một lựa chọn: chỉ những thứ đã chọn; rỗng khi không chọn gì. */
export function choiceLabel(c: TaskChoice, lists: Lists) {
  return [
    c.projectId !== 0 && projectLabel(c.projectId, lists),
    c.assignee !== "" && whoLabel(c, lists),
    c.priority !== "" && `ưu tiên ${PRIORITY_LABELS[c.priority].toLowerCase()}`,
  ]
    .filter(Boolean)
    .join(" · ");
}

/** Lý do task này chưa tạo được, nếu có. */
function planProblem(plan: Plan, lists: Lists) {
  const f = settled(plan, lists);
  if (f.projectId !== 0 && !lists.projects.some((p) => p.id === f.projectId)) return "project đã bị xóa";
  if (f.assignee === "agent" && !lists.providers.some((p) => p.id === f.providerId)) return "agent đã bị xóa";
  if (f.assignee === "crew" && !lists.crews.some((c) => c.id === f.crewId)) return "cụm agent đã bị xóa";
  if (isAuto(f.assignee) && f.projectId === 0) return "giao cho agent thì cần có project";
  return "";
}

/** Lý do chuỗi chưa tạo được với lựa chọn chung wide: bước đầu tiên có vấn đề, nói rõ là bước nào. Rỗng là tạo được. */
export function chainProblem(chain: TaskChain, templates: TaskTemplate[], wide: TaskChoice, lists: Lists) {
  for (let i = 0; i < chain.steps.length; i++) {
    const t = templates.find((x) => x.id === chain.steps[i]);
    if (!t) return `Bước ${i + 1} trỏ tới một mẫu đã bị xóa.`;
    const problem = planProblem(stepPlan(t, chain.stepChoices[i] ?? NO_CHOICE, wide), lists);
    if (problem) return `Bước ${i + 1} (${t.name}): ${problem}.`;
  }
  return "";
}

const whoValue = (c: Pick<TaskChoice, "assignee" | "providerId" | "crewId">) =>
  c.assignee === "agent" ? `agent:${c.providerId}` : c.assignee === "crew" ? `crew:${c.crewId}` : c.assignee;

/**
 * Ba ô chọn project, người nhận (kèm model khi là agent) và ưu tiên. blank là chữ của lựa chọn rỗng ở từng ô; không
 * đưa blank.priority thì ô ưu tiên luôn có một mức cụ thể.
 */
export function ChoiceFields(
  props: Lists & { value: TaskChoice; onChange: (value: TaskChoice) => void; blank: { project: string; who: string; priority?: string }; disabled?: boolean },
) {
  const { value, projects, providers, crews, blank, disabled } = props;
  const provider = value.assignee === "agent" ? providers.find((p) => p.id === value.providerId) : undefined;
  const who = whoValue(value);
  // Thứ đang chọn mà đã bị xóa vẫn hiện trong ô, để bạn thấy và chọn lại.
  const lostProject = value.projectId !== 0 && !projects.some((p) => p.id === value.projectId);
  const lostWho = (value.assignee === "agent" && !provider) || (value.assignee === "crew" && !crews.some((c) => c.id === value.crewId));
  // Giao cho cụm có project chung: ô Project hiện project của cụm và khóa lại.
  const fixedProject = crewProject(value, props);

  function setWho(next: string) {
    if (next.startsWith("agent:")) {
      const id = Number(next.slice("agent:".length));
      const models = providers.find((p) => p.id === id)?.models ?? [];
      props.onChange({ ...value, assignee: "agent", providerId: id, crewId: 0, model: models.includes(value.model) ? value.model : (models[0] ?? "") });
    } else if (next.startsWith("crew:")) {
      props.onChange({ ...value, assignee: "crew", providerId: 0, crewId: Number(next.slice("crew:".length)), model: "" });
    } else {
      props.onChange({ ...value, assignee: next as Assignee, providerId: 0, crewId: 0, model: "" });
    }
  }

  return (
    <div className="pair">
      <label>
        Project
        <select
          value={fixedProject || value.projectId}
          disabled={disabled || fixedProject !== 0}
          title={fixedProject !== 0 ? "Task giao cho cụm này làm trong project của cụm. Muốn đổi thì sửa project của cụm ở trang Cụm agent." : undefined}
          onChange={(e) => props.onChange({ ...value, projectId: Number(e.target.value) })}
        >
          <option value={0}>{blank.project}</option>
          {lostProject && fixedProject === 0 && <option value={value.projectId}>(project đã bị xóa)</option>}
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </label>
      <label>
        Người nhận
        <select value={who} disabled={disabled} onChange={(e) => setWho(e.target.value)}>
          <option value="">{blank.who}</option>
          {lostWho && <option value={who}>(người nhận đã bị xóa)</option>}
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
      {provider && provider.models.length > 0 && (
        <label>
          Model
          <select value={value.model} disabled={disabled} onChange={(e) => props.onChange({ ...value, model: e.target.value })}>
            {provider.models.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
        </label>
      )}
      <label>
        Ưu tiên
        <select value={value.priority} disabled={disabled} onChange={(e) => props.onChange({ ...value, priority: e.target.value as Priority | "" })}>
          {blank.priority !== undefined && <option value="">{blank.priority}</option>}
          {(["high", "normal", "low"] as const).map((p) => (
            <option key={p} value={p}>
              {PRIORITY_LABELS[p]}
            </option>
          ))}
        </select>
      </label>
    </div>
  );
}

/**
 * Phần chọn lại khi tạo task từ một chuỗi: ba ô chọn chung cho cả chuỗi, rồi từng bước kèm task sẽ tạo ra, để bạn
 * thấy lựa chọn chung rơi vào bước nào.
 */
export function ChainUse(props: Lists & { chain: TaskChain; templates: TaskTemplate[]; wide: TaskChoice; onWide: (value: TaskChoice) => void; disabled?: boolean }) {
  const { chain, templates, wide } = props;
  return (
    <>
      <fieldset className="pick">
        <legend>Chọn chung cho cả chuỗi</legend>
        <ChoiceFields
          value={wide}
          onChange={props.onWide}
          projects={props.projects}
          providers={props.providers}
          crews={props.crews}
          disabled={props.disabled}
          blank={{ project: "Không chọn", who: "Không chọn", priority: "Theo từng bước" }}
        />
        <p className="muted small">
          Project và người nhận chọn ở đây chỉ điền vào bước còn trống thứ đó; bước đã có sẵn thì giữ nguyên. Ưu tiên áp cho mọi bước, trừ bước đã chọn ưu
          tiên riêng trong chuỗi. Chỉ dùng cho lần tạo này, chuỗi đã lưu không đổi.
        </p>
      </fieldset>
      <p className="muted small">
        Chuỗi tạo {chain.steps.length} task ở Cần làm, mỗi bước một task, task sau đặt chạy sau task trước:
      </p>
      <ol className="chain-steps">
        {chain.steps.map((id, i) => {
          const t = templates.find((x) => x.id === id);
          if (!t) {
            return (
              <li key={i}>
                <span className="muted">(mẫu đã bị xóa)</span>
              </li>
            );
          }
          const plan = stepPlan(t, chain.stepChoices[i] ?? NO_CHOICE, wide);
          return (
            <li key={i}>
              {t.title === t.name ? t.title : `${t.name}: ${t.title}`}
              <span className="chain-step-plan">{planLabel(plan, props)}</span>
            </li>
          );
        })}
      </ol>
    </>
  );
}

/** Hộp thoại tạo task từ một chuỗi: chọn lại project, người nhận, ưu tiên chung rồi tạo, hoặc tạo và chạy. */
export function UseChainDialog(props: Lists & { chain: TaskChain; templates: TaskTemplate[]; onClose: () => void; onDone: (tasks: Task[], ran: boolean) => void }) {
  const { chain, templates } = props;
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  const [wide, setWide] = useState<TaskChoice>(chain.choice);

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
  }, []);

  const problem = chainProblem(chain, templates, wide, props);
  const blocked = action.busy || problem !== "";

  async function create(run: boolean) {
    if (blocked) return;
    let tasks: Task[] = [];
    const ok = await action.run(async () => {
      tasks = await api.createTasksFromChain(chain.id, run, wide);
    });
    if (ok) {
      props.onDone(tasks, run);
      props.onClose();
    }
  }

  return (
    <dialog ref={ref} className="dialog" aria-labelledby="use-chain-heading" onClose={props.onClose}>
      <form
        className="dialog-form"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void create(false);
        }}
      >
        <h2 id="use-chain-heading">Tạo task từ chuỗi “{chain.name}”</h2>
        <ChainUse chain={chain} templates={templates} wide={wide} onWide={setWide} projects={props.projects} providers={props.providers} crews={props.crews} />
        <p className="muted small">
          {chain.autoAccept
            ? "Chuỗi đặt chạy liền mạch: các bước của agent trước bước cuối tự nhận kết quả, nên bước sau chạy tiếp mà không chờ bạn duyệt."
            : "Bước sau chỉ chạy khi bước trước đã Xong, tức là bạn đã nhận kết quả của nó."}{" "}
          “Tạo và chạy” cho bước đầu chạy ngay, các bước sau nằm hàng chờ.
        </p>
        {problem && <p className="banner banner-warn">Chưa tạo được: {problem} Hãy chọn lại ở trên, hoặc sửa chuỗi.</p>}
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={blocked}>
            {action.busy ? "Đang tạo…" : `Tạo ${chain.steps.length} task`}
          </button>
          <button type="button" className="ghost" disabled={blocked} title="Tạo các task rồi cho chạy luôn: agent sẽ sửa file thật trong project." onClick={() => void create(true)}>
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

/** Hộp thoại tạo task từ một mẫu độc lập: chọn lại project, người nhận, ưu tiên cho riêng task này rồi tạo. */
export function UseTemplateDialog(props: Lists & { template: TaskTemplate; onClose: () => void; onDone: (tasks: Task[], ran: boolean) => void }) {
  const { template: t, projects, providers, crews } = props;
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  // Mở ra với đúng giá trị của mẫu; thứ mẫu trỏ tới mà đã bị xóa thì để trống cho bạn chọn lại.
  const [choice, setChoice] = useState<TaskChoice>(() => {
    const gone = (t.assignee === "agent" && !providers.some((p) => p.id === t.providerId)) || (t.assignee === "crew" && !crews.some((c) => c.id === t.crewId));
    return {
      projectId: projects.some((p) => p.id === t.projectId) ? t.projectId : 0,
      assignee: gone ? "" : t.assignee,
      providerId: gone || t.assignee !== "agent" ? 0 : t.providerId,
      crewId: gone || t.assignee !== "crew" ? 0 : t.crewId,
      model: gone ? "" : t.model,
      priority: t.priority,
    };
  });

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
  }, []);

  const auto = isAuto(choice.assignee);
  const problem = auto && choice.projectId === 0 && crewProject(choice, props) === 0 ? "Giao cho agent hoặc cụm agent thì cần chọn project, là repo mà agent sẽ làm việc." : "";
  const blocked = action.busy || problem !== "";

  async function create(run: boolean) {
    if (blocked) return;
    let task: Task | undefined;
    const ok = await action.run(async () => {
      task = await api.createTaskFromTemplate(t.id, choice, run);
    });
    if (ok && task) {
      props.onDone([task], run);
      props.onClose();
    }
  }

  return (
    <dialog ref={ref} className="dialog" aria-labelledby="use-template-heading" onClose={props.onClose}>
      <form
        className="dialog-form"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void create(false);
        }}
      >
        <h2 id="use-template-heading">Tạo task từ mẫu “{t.name}”</h2>
        <p className="muted small">
          Task sẽ tạo: <strong>{t.title}</strong>. Ba ô dưới đây đang theo mẫu; đổi ô nào thì chỉ task này đổi, mẫu giữ nguyên. Muốn đổi cả tiêu đề hay nội
          dung thì mở “Task mới” ở trang Task rồi chọn “Dùng mẫu”.
        </p>
        <ChoiceFields value={choice} onChange={setChoice} projects={projects} providers={providers} crews={crews} blank={{ project: "Không có", who: "Chưa gán" }} />
        {problem && <p className="muted small">{problem}</p>}
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={blocked}>
            {action.busy ? "Đang tạo…" : "Tạo task"}
          </button>
          {auto && (
            <button type="button" className="ghost" disabled={blocked} title="Tạo task rồi cho chạy luôn: agent sẽ sửa file thật trong project." onClick={() => void create(true)}>
              Tạo và chạy
            </button>
          )}
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>
            Thôi
          </button>
        </div>
      </form>
    </dialog>
  );
}
