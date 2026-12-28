import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Task, type TaskChain, type TaskTemplate } from "../api";
import { TaskDialog } from "../TaskDialog";
import { ConfirmButton, ErrorText, Icon, PRIORITY_LABELS, useAction, usePoll } from "../ui";

/** Trang mẫu task: soạn sẵn những task hay lặp lại (mẫu độc lập) và những dãy task nối đuôi nhau (chuỗi tuần tự). */
export default function TemplatesPage() {
  const templates = usePoll(api.taskTemplates, 15000);
  const chains = usePoll(api.taskChains, 15000);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);
  const action = useAction();
  /** Hộp thoại mẫu đang mở: mẫu mới (null) hoặc mẫu đang sửa. */
  const [dialog, setDialog] = useState<{ template: TaskTemplate | null } | null>(null);
  /** Hộp thoại chuỗi đang mở: chuỗi mới (null) hoặc chuỗi đang sửa. */
  const [chainDialog, setChainDialog] = useState<{ chain: TaskChain | null } | null>(null);
  /** Các task vừa tạo từ một mẫu hoặc một chuỗi, để bạn mở xem ngay. */
  const [made, setMade] = useState<{ tasks: Task[]; ran: boolean } | null>(null);

  const reload = () => {
    void templates.reload();
    void chains.reload(); // sửa hay xóa một mẫu có thể làm chuỗi dùng nó hỏng hoặc hết hỏng
  };
  const create = (t: TaskTemplate) =>
    action.run(async () => {
      setMade(null);
      setMade({ tasks: [await api.createTaskFromTemplate(t.id)], ran: false });
    });
  const createChain = (c: TaskChain, run: boolean) =>
    action.run(async () => {
      setMade(null);
      setMade({ tasks: await api.createTasksFromChain(c.id, run), ran: run });
    });
  const remove = (run: () => Promise<unknown>) =>
    action.run(async () => {
      await run();
      reload();
    });

  /** Người nhận của mẫu, viết như trên thẻ task. */
  const who = (t: TaskTemplate) => {
    if (t.assignee === "agent") {
      const p = providers.data?.find((x) => x.id === t.providerId);
      return p ? `Agent: ${p.name}${t.model ? ` · ${t.model}` : ""}` : "Agent đã bị xóa";
    }
    if (t.assignee === "crew") {
      const c = crews.data?.crews.find((x) => x.id === t.crewId);
      return c ? `Cụm: ${c.name}` : "Cụm agent đã bị xóa";
    }
    return t.assignee === "me" ? "Tôi" : "Chưa gán";
  };
  const project = (t: TaskTemplate) => {
    if (t.projectId === 0) return "Không có project";
    return projects.data?.find((x) => x.id === t.projectId)?.name ?? "Project đã bị xóa";
  };
  const options = (t: TaskTemplate) =>
    [
      t.planFirst && "duyệt plan trước",
      t.autoAccept && "tự nhận kết quả",
      t.skills.length > 0 && `skill: ${t.skills.join(", ")}${t.skillsRequired ? " (bắt buộc)" : ""}`,
      t.mcpIds.length > 0 && `${t.mcpIds.length} MCP server`,
    ].filter(Boolean);
  const all = templates.data ?? [];

  return (
    <>
      {made && (
        <p className="banner banner-info" role="status">
          {made.tasks.length === 1 ? "Đã tạo task " : `Đã tạo ${made.tasks.length} task nối tiếp nhau: `}
          {made.tasks.map((t, i) => (
            <span key={t.id}>
              {i > 0 && " → "}
              <a href={`#/tasks/${t.id}`} title={t.title}>
                #{t.id}
              </a>
            </span>
          ))}
          {made.tasks.length === 1 && ` “${made.tasks[0].title}”`}
          {made.ran ? ". Chuỗi đang chạy: bước sau tự chạy khi bước trước xong." : " ở Cần làm."} <a href="#/tasks">Mở bảng task</a>
        </p>
      )}
      <ErrorText>{action.error ?? templates.error ?? chains.error}</ErrorText>

      <section aria-labelledby="templates-heading">
        <h2 id="templates-heading">Mẫu độc lập{templates.data ? ` (${all.length})` : ""}</h2>
        <div className="toolbar">
          <button type="button" onClick={() => setDialog({ template: null })}>
            <Icon name="plus" size={16} />
            Mẫu mới
          </button>
        </div>
        <p className="muted small">
          Bấm “Tạo task” là có ngay một task mới giống hệt mẫu ở cột Cần làm; task không tự chạy. Muốn đổi vài chỗ trước khi tạo thì mở “Task mới” ở
          trang Task rồi chọn “Dùng mẫu”. Một task có sẵn lưu được thành mẫu bằng nút “Lưu thành mẫu” trong trang của task đó.
        </p>
        {templates.data?.length === 0 && <p className="muted">Chưa có mẫu nào. Bấm “Mẫu mới” để soạn mẫu đầu tiên.</p>}
        <ul className="list">
          {all.map((t) => (
            <li key={t.id} className="row">
              <span className="row-top">
                <span className="row-title">{t.name}</span>
                {t.problem && <span className="pill pill-failed">Cần sửa</span>}
              </span>
              {t.title !== t.name && <span className="small">Task: {t.title}</span>}
              <span className="muted small">
                {[who(t), project(t), `Ưu tiên ${PRIORITY_LABELS[t.priority].toLowerCase()}`, ...options(t)].join(" · ")}
              </span>
              {t.prompt && <span className="prompt-preview">{t.prompt}</span>}
              {t.problem && <span className="banner banner-warn small">Mẫu chưa dùng được: {t.problem} Bấm Sửa để chọn lại.</span>}
              <span className="actions">
                <button type="button" disabled={action.busy || t.problem !== ""} onClick={() => void create(t)}>
                  Tạo task
                </button>
                <button type="button" className="ghost" disabled={action.busy} onClick={() => setDialog({ template: t })}>
                  Sửa
                </button>
                <ConfirmButton
                  className="ghost"
                  label="Xóa"
                  confirmLabel="Xóa mẫu này"
                  disabled={action.busy}
                  onConfirm={() => void remove(() => api.deleteTaskTemplate(t.id))}
                />
              </span>
            </li>
          ))}
        </ul>
      </section>

      <section className="chain-section" aria-labelledby="chains-heading">
        <h2 id="chains-heading">Chuỗi tuần tự{chains.data ? ` (${chains.data.length})` : ""}</h2>
        <div className="toolbar">
          <button type="button" disabled={all.length === 0} onClick={() => setChainDialog({ chain: null })}>
            <Icon name="plus" size={16} />
            Chuỗi mới
          </button>
        </div>
        <p className="muted small">
          Một chuỗi là các mẫu độc lập nối đuôi nhau. “Tạo chuỗi” tạo mỗi bước một task ở Cần làm, task sau đặt chạy sau task trước. “Tạo và chạy” cho
          bước đầu chạy ngay; các bước sau nằm hàng chờ và tự chạy khi bước trước đã Xong. Các bước làm chung thư mục project nên bước sau thấy file
          bước trước đã sửa.
        </p>
        {chains.data?.length === 0 && (
          <p className="muted">{all.length === 0 ? "Chưa có chuỗi nào. Hãy soạn vài mẫu độc lập trước, rồi ghép chúng thành chuỗi." : "Chưa có chuỗi nào. Bấm “Chuỗi mới” để ghép các mẫu thành chuỗi."}</p>
        )}
        <ul className="list">
          {chains.data?.map((c) => (
            <li key={c.id} className="row">
              <span className="row-top">
                <span className="row-title">{c.name}</span>
                {c.problem && <span className="pill pill-failed">Cần sửa</span>}
              </span>
              <ol className="chain-steps">
                {c.steps.map((id, i) => {
                  const t = all.find((x) => x.id === id);
                  return (
                    <li key={i}>
                      {t ? t.name : <span className="muted">(mẫu đã bị xóa)</span>}
                      {t && <span className="muted small"> · {who(t)}</span>}
                    </li>
                  );
                })}
              </ol>
              <span className="muted small">
                {c.steps.length} bước ·{" "}
                {c.autoAccept ? "chạy liền mạch: các bước trước bước cuối tự nhận kết quả" : "dừng ở từng bước chờ bạn nhận kết quả rồi mới chạy bước sau"}
              </span>
              {c.problem && <span className="banner banner-warn small">Chuỗi chưa dùng được: {c.problem}</span>}
              <span className="actions">
                <button type="button" disabled={action.busy || c.problem !== ""} onClick={() => void createChain(c, false)}>
                  Tạo chuỗi
                </button>
                <button
                  type="button"
                  className="ghost"
                  disabled={action.busy || c.problem !== ""}
                  title="Tạo các task rồi cho chạy luôn: agent sẽ sửa file thật trong project."
                  onClick={() => void createChain(c, true)}
                >
                  Tạo và chạy
                </button>
                <button type="button" className="ghost" disabled={action.busy} onClick={() => setChainDialog({ chain: c })}>
                  Sửa
                </button>
                <ConfirmButton
                  className="ghost"
                  label="Xóa"
                  confirmLabel="Xóa chuỗi này"
                  disabled={action.busy}
                  onConfirm={() => void remove(() => api.deleteTaskChain(c.id))}
                />
              </span>
            </li>
          ))}
        </ul>
      </section>

      {dialog && (
        <TaskDialog
          key={dialog.template?.id ?? "new"}
          task={null}
          template={dialog.template ? { id: dialog.template.id, name: dialog.template.name, fields: dialog.template } : { id: null, name: "" }}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          onClose={() => setDialog(null)}
          onSaved={reload}
        />
      )}
      {chainDialog && (
        <ChainDialog key={chainDialog.chain?.id ?? "new"} chain={chainDialog.chain} templates={all} onClose={() => setChainDialog(null)} onSaved={reload} />
      )}
    </>
  );
}

/** Hộp thoại soạn một chuỗi: tên, các bước (mỗi bước là một mẫu độc lập, xếp lên xuống được) và lựa chọn chạy liền mạch. */
function ChainDialog(props: { chain: TaskChain | null; templates: TaskTemplate[]; onClose: () => void; onSaved: () => void }) {
  const { chain, templates } = props;
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  const [name, setName] = useState(chain?.name ?? "");
  const [steps, setSteps] = useState<number[]>(chain?.steps ?? []);
  const [autoAccept, setAutoAccept] = useState(chain?.autoAccept ?? false);
  /** Mẫu đang chọn ở ô thêm bước. */
  const [next, setNext] = useState(0);

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
  }, []);

  const move = (i: number, by: number) =>
    setSteps((prev) => {
      const out = [...prev];
      [out[i], out[i + by]] = [out[i + by], out[i]];
      return out;
    });
  const missing = steps.some((id) => !templates.some((t) => t.id === id));
  let problem = "";
  if (steps.length < 2) problem = "Chuỗi cần ít nhất 2 bước.";
  else if (missing) problem = "Có bước trỏ tới mẫu đã bị xóa. Hãy bỏ bước đó.";
  const ready = name.trim() !== "" && problem === "" && !action.busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const input = { name, steps, autoAccept };
    const ok = await action.run(() => (chain ? api.updateTaskChain(chain.id, input) : api.createTaskChain(input)));
    if (ok) {
      props.onSaved();
      props.onClose();
    }
  }

  return (
    <dialog ref={ref} className="dialog" aria-labelledby="chain-dialog-heading" onClose={props.onClose}>
      <form className="dialog-form" onSubmit={submit}>
        <h2 id="chain-dialog-heading">{chain ? "Sửa chuỗi tuần tự" : "Chuỗi tuần tự mới"}</h2>
        <label>
          Tên chuỗi
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required autoFocus />
        </label>
        <fieldset className="pick">
          <legend>Các bước, chạy từ trên xuống</legend>
          {steps.length === 0 && <p className="muted small">Chưa có bước nào. Chọn mẫu bên dưới rồi bấm Thêm bước.</p>}
          <ol className="chain-edit">
            {steps.map((id, i) => {
              const t = templates.find((x) => x.id === id);
              return (
                <li key={i}>
                  <span className="chain-edit-name">{t ? t.name : <span className="muted">(mẫu đã bị xóa)</span>}</span>
                  <button type="button" className="ghost icon-btn" disabled={i === 0} onClick={() => move(i, -1)} aria-label={`Đưa bước ${i + 1} lên`}>
                    <Icon name="up" size={14} />
                  </button>
                  <button
                    type="button"
                    className="ghost icon-btn"
                    disabled={i === steps.length - 1}
                    onClick={() => move(i, 1)}
                    aria-label={`Đưa bước ${i + 1} xuống`}
                  >
                    <Icon name="down" size={14} />
                  </button>
                  <button type="button" className="ghost" onClick={() => setSteps((prev) => prev.filter((_, j) => j !== i))} aria-label={`Bỏ bước ${i + 1}`}>
                    Bỏ
                  </button>
                </li>
              );
            })}
          </ol>
          <div className="chain-add">
            <select value={next} onChange={(e) => setNext(Number(e.target.value))} aria-label="Mẫu cho bước mới">
              <option value={0}>Chọn mẫu…</option>
              {templates.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
            <button type="button" className="ghost" disabled={next === 0 || steps.length >= 20} onClick={() => setSteps((prev) => [...prev, next])}>
              Thêm bước
            </button>
          </div>
        </fieldset>
        <label className="check">
          <input type="checkbox" checked={autoAccept} onChange={(e) => setAutoAccept(e.target.checked)} />
          <span>
            Chạy liền mạch, không chờ bạn duyệt từng bước
            <span className="small">
              Không tick: agent làm xong một bước thì chuỗi dừng lại, bạn bấm Nhận kết quả rồi bước sau mới chạy. Tick: agent làm xong bước nào là
              bước kế chạy luôn. Bước cuối vẫn chờ bạn duyệt, trừ khi mẫu của bước đó đặt tự nhận kết quả.
            </span>
          </span>
        </label>
        {problem && <p className="muted small">{problem}</p>}
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={!ready}>
            {action.busy ? "Đang lưu…" : "Lưu chuỗi"}
          </button>
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>
            Thôi
          </button>
        </div>
      </form>
    </dialog>
  );
}
