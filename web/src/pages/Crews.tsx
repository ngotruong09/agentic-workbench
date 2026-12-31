import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Crew, type CrewAgent, type CrewInput, type CrewRuntime, type CrewStep, type CrewTool, type Project, type Provider } from "../api";
import { ConfirmButton, ErrorText, Icon, useAction, usePoll } from "../ui";

const TOOL_LABELS: { key: CrewTool; label: string; hint: string }[] = [
  { key: "read", label: "Đọc file", hint: "liệt kê, đọc và tìm trong thư mục dự án" },
  { key: "write", label: "Sửa file", hint: "tạo và sửa file trong thư mục dự án" },
  { key: "commands", label: "Chạy lệnh", hint: "lệnh shell; chỉ có hiệu lực khi quyền tương ứng của provider được bật trong Cài đặt" },
];

const blankAgent = (key: string): CrewAgent => ({ key, role: "", goal: "", backstory: "", model: "", tools: ["read"] });
const blankStep = (agent: string): CrewStep => ({ agent, description: "", expectedOutput: "" });

/** Mẫu ba bước để sửa lại cho nhanh: viết code, soát lại, rồi kiểm tra trước khi bàn giao. */
function template(): Pick<CrewInput, "description" | "agents" | "steps"> {
  return {
    description: "Nhận một yêu cầu lập trình: viết code, review, rồi kiểm tra lại trước khi bàn giao.",
    agents: [
      {
        key: "coder",
        role: "Lập trình viên",
        goal: "Viết code đúng yêu cầu, gọn và theo đúng cách làm sẵn có của repo",
        backstory: "Kỹ sư phần mềm cẩn thận, luôn đọc code liên quan trước khi sửa.",
        model: "",
        tools: ["read", "write"],
      },
      {
        key: "reviewer",
        role: "Người review",
        goal: "Tìm lỗi và điểm chưa đạt trong thay đổi vừa làm",
        backstory: "Kỹ sư lâu năm, review thẳng thắn và chỉ ra đúng file, đúng dòng.",
        model: "",
        tools: ["read"],
      },
      {
        key: "releaser",
        role: "Người bàn giao",
        goal: "Sửa các điểm review nêu và viết hướng dẫn triển khai",
        backstory: "Kỹ sư phụ trách bàn giao, chỉ đổi những gì review yêu cầu.",
        model: "",
        tools: ["read", "write"],
      },
    ],
    steps: [
      { agent: "coder", description: "Thực hiện yêu cầu sau trong repo:\n{yeu_cau}", expectedOutput: "Tóm tắt các file đã tạo hoặc sửa và lý do." },
      {
        agent: "reviewer",
        description: "Review thay đổi của bước trước so với yêu cầu:\n{yeu_cau}\nĐọc lại các file đã sửa, không tự sửa file.",
        expectedOutput: "Danh sách vấn đề (file, dòng, mức độ), hoặc ghi rõ là không có vấn đề.",
      },
      {
        agent: "releaser",
        description: "Sửa các vấn đề mà review nêu (nếu có), rồi viết các bước triển khai lên môi trường UAT.",
        expectedOutput: "Những gì đã sửa thêm và các bước triển khai.",
      },
    ],
  };
}

function nextKey(agents: CrewAgent[]) {
  let n = agents.length + 1;
  while (agents.some((a) => a.key === `a${n}`)) n++;
  return `a${n}`;
}

/** Nhắc cài môi trường chạy cụm, cho bấm cài ngay tại đây và theo dõi lần cài tới khi xong. */
function RuntimeSetup({ initial, onReady }: { initial: CrewRuntime; onReady: () => void }) {
  // Hỏi nhanh hơn danh sách cụm để dòng log của uv hiện gần như tức thời.
  const poll = usePoll(api.crewRuntime, 2000);
  const action = useAction();
  const runtime = poll.data ?? initial;
  const logRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    if (poll.data?.ready) onReady();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [poll.data?.ready]);
  useEffect(() => {
    const el = logRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [runtime.log]);

  const install = () =>
    action.run(async () => {
      poll.setData(await api.installCrewRuntime());
    });

  if (runtime.ready) return null;
  return (
    <div className="banner banner-warn runtime-setup">
      <p>{runtime.message}</p>
      {runtime.installing ? (
        <p role="status">Lần đầu phải tải Python và CrewAI (khoảng 600 MB) nên có thể mất vài phút. Cứ để trang này mở hoặc quay lại sau.</p>
      ) : (
        <>
          {runtime.uvMissing && (
            <p>
              Máy này chưa có <code>uv</code>, công cụ dùng để cài. Cài theo hướng dẫn ở{" "}
              <a href="https://docs.astral.sh/uv/getting-started/installation/" target="_blank" rel="noreferrer">
                docs.astral.sh/uv
              </a>
              , nút bên dưới sẽ tự bật lên.
            </p>
          )}
          <div className="actions">
            <button type="button" disabled={!runtime.canInstall || action.busy} onClick={() => void install()}>
              {runtime.failed ? "Cài lại" : "Cài môi trường"}
            </button>
          </div>
        </>
      )}
      <ErrorText>{action.error || (!runtime.installing && runtime.failed)}</ErrorText>
      {(runtime.installing || runtime.failed) && runtime.log && (
        <pre className="log runtime-log" ref={logRef} tabIndex={0} aria-label="Kết quả của lệnh cài">
          {runtime.log}
        </pre>
      )}
    </div>
  );
}

export default function CrewsPage() {
  const crews = usePoll(api.crews, 10000);
  const providers = usePoll(api.providers, 30000);
  const projects = usePoll(api.projects, 30000);
  const action = useAction();
  const [editing, setEditing] = useState<Crew | "new" | null>(null);

  const list = crews.data?.crews ?? [];
  // Cụm chạy được bằng cả hai loại provider: Claude Code (các bước nối tiếp nhau trong một phiên) và chuẩn OpenAI.
  const usable = providers.data ?? [];
  const runtime = crews.data?.runtime;
  const nameOf = (id: number) => list.find((c) => c.id === id)?.name ?? `#${id}`;

  if (editing !== null) {
    return (
      <CrewEditor
        key={editing === "new" ? "new" : editing.id}
        crew={editing === "new" ? null : editing}
        providers={usable}
        projects={projects.data ?? []}
        others={list.filter((c) => editing === "new" || c.id !== editing.id)}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null);
          void crews.reload();
        }}
      />
    );
  }

  return (
    <section aria-labelledby="crews-heading">
      <div className="section-head">
        <h2 id="crews-heading">Cụm đang có{crews.data ? ` (${list.length})` : ""}</h2>
        <button type="button" disabled={usable.length === 0} onClick={() => setEditing("new")}>
          <Icon name="plus" size={15} />
          Cụm mới
        </button>
      </div>
      {runtime && !runtime.ready && <RuntimeSetup initial={runtime} onReady={() => void crews.reload()} />}
      {providers.data && usable.length === 0 && (
        <p className="banner banner-warn">
          Chưa có provider nào để chạy cụm. Vào <a href="#/settings">Cài đặt</a> để thêm provider trước khi tạo cụm.
        </p>
      )}
      <ErrorText>{crews.error || action.error}</ErrorText>
      {crews.data && list.length === 0 && (
        <p className="muted">Chưa có cụm nào. Một cụm gồm vài agent chạy nối tiếp, ví dụ viết code rồi review rồi bàn giao.</p>
      )}
      <ul className="list">
        {list.map((c) => (
          <li key={c.id} className="row">
            <span className="row-top">
              <span className="row-title">{c.name}</span>
              <span className="muted small">
                {c.providerName} · {c.model}
                {c.projectName && ` · project ${c.projectName}`}
              </span>
            </span>
            {c.description && <span className="muted small">{c.description}</span>}
            <ol className="crew-flow" aria-label={`Các bước của cụm ${c.name}`}>
              {c.steps.map((s, i) => (
                <li key={i} title={s.fresh ? "Bước này chạy phiên riêng" : undefined}>
                  {c.agents.find((a) => a.key === s.agent)?.role ?? "?"}
                  {s.fresh && " (phiên riêng)"}
                  {(s.rounds ?? 0) > 0 && ` (chấm, tối đa ${s.rounds} vòng sửa)`}
                </li>
              ))}
            </ol>
            {c.calls.length > 0 && <span className="muted small">Được giao việc sang: {c.calls.map(nameOf).join(", ")}</span>}
            <span className="actions">
              <button type="button" className="ghost" disabled={action.busy} onClick={() => setEditing(c)}>
                Sửa
              </button>
              <ConfirmButton
                className="ghost"
                label="Xóa"
                confirmLabel="Xóa cụm này"
                disabled={action.busy}
                onConfirm={() => void action.run(() => api.deleteCrew(c.id)).then(() => crews.reload())}
              />
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

function CrewEditor(props: { crew: Crew | null; providers: Provider[]; projects: Project[]; others: Crew[]; onClose: () => void; onSaved: () => void }) {
  const { crew, providers, projects, others } = props;
  const action = useAction();
  const [name, setName] = useState(crew?.name ?? "");
  const [description, setDescription] = useState(crew?.description ?? "");
  const [providerId, setProviderId] = useState(crew?.providerId ?? providers[0]?.id ?? 0);
  const [model, setModel] = useState(crew?.model ?? "");
  const [effort, setEffort] = useState(crew?.effort ?? "");
  const [projectId, setProjectId] = useState(crew?.projectId ?? 0);
  const [agents, setAgents] = useState<CrewAgent[]>(crew?.agents ?? [blankAgent("a1")]);
  const [steps, setSteps] = useState<CrewStep[]>(crew?.steps ?? [blankStep("a1")]);
  const [calls, setCalls] = useState<number[]>(crew?.calls ?? []);

  const provider = providers.find((p) => p.id === providerId);
  const models = provider?.models ?? [];
  // Model đã lưu mà provider không còn liệt kê thì vẫn giữ trong danh sách, để không tự đổi model của cụm.
  const withCurrent = (current: string) => (current && !models.includes(current) ? [current, ...models] : models);
  const defaultModel = model || models[0] || "";
  /** Mức effort chỉ có khi cụm chạy bằng Claude Code và Cài đặt có khai báo các mức. Mức đầu là mặc định. */
  const efforts = provider?.kind === "claude_cli" ? provider.efforts : [];
  const defaultEffort = efforts.length === 0 ? "" : effort || efforts[0];
  const effortsWith = (current: string) => (current && !efforts.includes(current) ? [current, ...efforts] : efforts);

  const setAgent = (i: number, patch: Partial<CrewAgent>) => setAgents((prev) => prev.map((a, j) => (j === i ? { ...a, ...patch } : a)));
  const setStep = (i: number, patch: Partial<CrewStep>) => setSteps((prev) => prev.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const moveStep = (i: number, by: number) =>
    setSteps((prev) => {
      const next = [...prev];
      [next[i], next[i + by]] = [next[i + by], next[i]];
      return next;
    });
  function removeAgent(i: number) {
    const gone = agents[i].key;
    const rest = agents.filter((_, j) => j !== i);
    setAgents(rest);
    // Bước của agent vừa xóa chuyển sang agent đầu tiên còn lại, để không bước nào mất người phụ trách.
    setSteps((prev) => prev.map((s) => (s.agent === gone ? { ...s, agent: rest[0]?.key ?? "" } : s)));
  }
  function fillTemplate() {
    const t = template();
    setDescription((d) => d || t.description);
    setAgents(t.agents);
    setSteps(t.steps);
  }

  let problem = "";
  if (name.trim() === "") problem = "Đặt tên cho cụm.";
  else if (!projects.some((p) => p.id === projectId)) problem = "Chọn project cho cụm.";
  else if (agents.some((a) => a.role.trim() === "")) problem = "Mỗi agent cần có vai trò.";
  else if (steps.length === 0) problem = "Cụm cần ít nhất một bước.";
  else if (steps.some((s) => !agents.some((a) => a.key === s.agent))) problem = "Mỗi bước cần một agent phụ trách.";
  else if (steps.some((s) => s.description.trim() === "")) problem = "Mỗi bước cần mô tả việc cần làm.";
  else if ((steps[steps.length - 1].rounds ?? 0) > 0) problem = "Bước chấm cần ít nhất một bước đứng sau nó để sửa theo nhận xét.";
  const ready = problem === "" && providerId > 0 && !action.busy;
  const untouched = crew === null && agents.length === 1 && agents[0].role === "" && steps.every((s) => s.description === "");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const input: CrewInput = {
      name,
      description,
      providerId,
      model: defaultModel,
      effort: defaultEffort,
      projectId,
      agents: agents.map((a) => ({ ...a, effort: efforts.length === 0 ? "" : (a.effort ?? "") })),
      steps: steps.map((s) => ({ ...s, fresh: provider?.kind === "claude_cli" && (s.fresh ?? false) })),
      calls,
    };
    const ok = await action.run(() => (crew ? api.updateCrew(crew.id, input) : api.createCrew(input)));
    if (ok) props.onSaved();
  }

  return (
    <form className="crew-editor" onSubmit={submit} aria-labelledby="crew-editor-heading">
      <div className="section-head">
        <h2 id="crew-editor-heading">{crew ? `Sửa cụm ${crew.name}` : "Cụm mới"}</h2>
        {untouched && (
          <button type="button" className="ghost" onClick={fillTemplate}>
            Điền mẫu: code → review → bàn giao
          </button>
        )}
      </div>

      <section className="card" aria-labelledby="crew-info-heading">
        <h3 id="crew-info-heading">Thông tin cụm</h3>
        <label>
          Tên cụm
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={60} required placeholder="Ví dụ: Dev-UAT" />
          <span className="small">Mỗi cụm có một tên riêng; đây là tên bạn chọn ở ô “Người nhận” của task.</span>
        </label>
        <label>
          Mô tả
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={2} placeholder="Cụm này nhận loại việc gì và trả ra gì." />
        </label>
        <label>
          Project
          <select
            value={projectId}
            onChange={(e) => setProjectId(Number(e.target.value))}
            required
            title="Mọi agent của cụm làm việc trong thư mục của project này. Task giao cho cụm tự lấy project này."
          >
            <option value={0}>Chọn project</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        {projects.length === 0 && (
          <p className="banner banner-warn">
            Chưa có project nào. Vào <a href="#/settings">Cài đặt</a> để khai báo thư mục mà cụm sẽ làm việc.
          </p>
        )}
        <div className="pair">
          <label>
            Provider
            <select
              value={providerId}
              onChange={(e) => {
                setProviderId(Number(e.target.value));
                setModel("");
                setEffort("");
                setAgents((prev) => prev.map((a) => ({ ...a, model: "", effort: "" })));
              }}
            >
              {providers.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            Model mặc định
            <select value={defaultModel} onChange={(e) => setModel(e.target.value)}>
              {withCurrent(model).map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
          {efforts.length > 0 && (
            <label>
              Effort mặc định
              <select value={defaultEffort} onChange={(e) => setEffort(e.target.value)}>
                {effortsWith(effort).map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
        {provider?.kind === "claude_cli" ? (
          <p className="muted small">
            Các agent của cụm nối tiếp nhau trong cùng một phiên Claude Code, dùng gói đăng nhập sẵn có của bạn. Quyền của từng agent quyết định tool Claude
            Code được dùng trong bước đó; quyền chạy lệnh chỉ có hiệu lực khi bật “Cho agent Claude Code dùng mọi tool” trong Cài đặt.
          </p>
        ) : (
          <p className="muted small">
            Model phải hỗ trợ gọi tool (function calling). Quyền chạy lệnh chỉ có hiệu lực khi bật “Cho agent của provider chuẩn OpenAI chạy lệnh shell” trong Cài
            đặt.
          </p>
        )}
      </section>

      <section className="card" aria-labelledby="crew-agents-heading">
        <h3 id="crew-agents-heading">Agent ({agents.length})</h3>
        <ul className="list">
          {agents.map((a, i) => (
            <li key={a.key} className="row crew-item">
              <div className="pair">
                <label>
                  Vai trò
                  <input value={a.role} onChange={(e) => setAgent(i, { role: e.target.value })} maxLength={100} placeholder="Ví dụ: Lập trình viên" />
                </label>
                <label>
                  Model
                  <select
                    value={a.model}
                    onChange={(e) => setAgent(i, { model: e.target.value })}
                    title={
                      provider?.kind === "claude_cli"
                        ? "Các agent của cụm nối tiếp nhau trong một phiên. Agent dùng model khác agent đứng trước thì phần đã đọc của phiên phải tính tiền lại từ đầu, nên để các agent cùng model sẽ tốn ít token hơn."
                        : undefined
                    }
                  >
                    <option value="">Theo cụm ({defaultModel || "chưa có"})</option>
                    {withCurrent(a.model).map((m) => (
                      <option key={m} value={m}>
                        {m}
                      </option>
                    ))}
                  </select>
                </label>
                {efforts.length > 0 && (
                  <label>
                    Effort
                    <select value={a.effort ?? ""} onChange={(e) => setAgent(i, { effort: e.target.value })}>
                      <option value="">Theo cụm ({defaultEffort})</option>
                      {effortsWith(a.effort ?? "").map((m) => (
                        <option key={m} value={m}>
                          {m}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </div>
              <label>
                Mục tiêu
                <input value={a.goal} onChange={(e) => setAgent(i, { goal: e.target.value })} placeholder="Agent này phải đạt được điều gì" />
              </label>
              <label>
                Mô tả thêm (không bắt buộc)
                <textarea value={a.backstory} onChange={(e) => setAgent(i, { backstory: e.target.value })} rows={2} placeholder="Kinh nghiệm, cách làm việc, điều cần tránh" />
              </label>
              <fieldset className="crew-tools">
                <legend>Quyền trong thư mục dự án</legend>
                {TOOL_LABELS.map((t) => (
                  <label key={t.key} className="check" title={t.hint}>
                    <input
                      type="checkbox"
                      checked={a.tools.includes(t.key)}
                      onChange={(e) => setAgent(i, { tools: e.target.checked ? [...a.tools, t.key] : a.tools.filter((k) => k !== t.key) })}
                    />
                    {t.label}
                  </label>
                ))}
              </fieldset>
              {agents.length > 1 && (
                <span className="actions">
                  <button type="button" className="ghost" onClick={() => removeAgent(i)}>
                    Xóa agent này
                  </button>
                </span>
              )}
            </li>
          ))}
        </ul>
        <span className="actions">
          <button type="button" className="ghost" disabled={agents.length >= 12} onClick={() => setAgents((prev) => [...prev, blankAgent(nextKey(prev))])}>
            <Icon name="plus" size={15} />
            Thêm agent
          </button>
          <span className="muted small">“Chạy lệnh” chỉ có hiệu lực khi bạn bật quyền chạy lệnh shell trong Cài đặt.</span>
        </span>
      </section>

      <section className="card" aria-labelledby="crew-steps-heading">
        <h3 id="crew-steps-heading">Các bước ({steps.length})</h3>
        <p className="muted small">
          Các bước chạy nối tiếp từ trên xuống; bước sau nhận kết quả của bước trước. Viết <code>{"{yeu_cau}"}</code> ở chỗ cần chèn nội dung
          task. Nếu không bước nào có <code>{"{yeu_cau}"}</code>, nội dung task được gắn vào bước đầu.
        </p>
        <ol className="list">
          {steps.map((s, i) => (
            <li key={i} className="row crew-item">
              <div className="crew-step-head">
                <span className="crew-step-no">Bước {i + 1}</span>
                <label className="inline">
                  Agent phụ trách
                  <select value={s.agent} onChange={(e) => setStep(i, { agent: e.target.value })}>
                    {agents.map((a, j) => (
                      <option key={a.key} value={a.key}>
                        {a.role.trim() || `Agent ${j + 1}`}
                      </option>
                    ))}
                  </select>
                </label>
                <span className="actions">
                  <button type="button" className="ghost icon-btn" disabled={i === 0} onClick={() => moveStep(i, -1)} aria-label={`Đưa bước ${i + 1} lên`}>
                    <Icon name="up" size={15} />
                  </button>
                  <button
                    type="button"
                    className="ghost icon-btn"
                    disabled={i === steps.length - 1}
                    onClick={() => moveStep(i, 1)}
                    aria-label={`Đưa bước ${i + 1} xuống`}
                  >
                    <Icon name="down" size={15} />
                  </button>
                  {steps.length > 1 && (
                    <button type="button" className="ghost" onClick={() => setSteps((prev) => prev.filter((_, j) => j !== i))}>
                      Xóa
                    </button>
                  )}
                </span>
              </div>
              <label>
                Việc cần làm
                <textarea value={s.description} onChange={(e) => setStep(i, { description: e.target.value })} rows={3} />
              </label>
              <label>
                Đầu ra mong đợi (không bắt buộc)
                <input value={s.expectedOutput} onChange={(e) => setStep(i, { expectedOutput: e.target.value })} />
              </label>
              {provider?.kind === "claude_cli" && (
                <label
                  className="check"
                  title="Agent của bước này bắt đầu một phiên mới: chỉ nhận đề bài và kết quả các bước trước, không thấy các agent khác đã nghĩ và làm thế nào. Hợp với bước soát cần cái nhìn độc lập. Tốn token hơn vì agent phải tự đọc lại file."
                >
                  <input type="checkbox" checked={s.fresh ?? false} onChange={(e) => setStep(i, { fresh: e.target.checked })} />
                  Bước này chạy phiên riêng
                </label>
              )}
              <span className="actions">
                <label
                  className="check"
                  title="Agent của bước này chấm kết quả: mở đầu câu trả lời bằng ĐẠT thì cụm dừng. CHƯA ĐẠT thì các bước đứng sau chạy để sửa, rồi bước này chấm lại. Mỗi cụm chỉ có một bước chấm; mỗi vòng sửa tốn thêm token."
                >
                  <input
                    type="checkbox"
                    checked={(s.rounds ?? 0) > 0}
                    onChange={(e) => setSteps((prev) => prev.map((p, j) => ({ ...p, rounds: j === i && e.target.checked ? 2 : 0 })))}
                  />
                  Bước chấm: lặp tới khi ĐẠT
                </label>
                {(s.rounds ?? 0) > 0 && (
                  <label className="inline">
                    Tối đa
                    <select value={s.rounds} onChange={(e) => setStep(i, { rounds: Number(e.target.value) })}>
                      {[1, 2, 3, 4, 5].map((n) => (
                        <option key={n} value={n}>
                          {n} vòng sửa
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </span>
            </li>
          ))}
        </ol>
        <span className="actions">
          <button type="button" className="ghost" disabled={steps.length >= 20} onClick={() => setSteps((prev) => [...prev, blankStep(agents[0]?.key ?? "")])}>
            <Icon name="plus" size={15} />
            Thêm bước
          </button>
        </span>
      </section>

      {others.length > 0 && (
        <section className="card" aria-labelledby="crew-calls-heading">
          <h3 id="crew-calls-heading">Cụm được giao việc sang</h3>
          <p className="muted small">
            Agent trong cụm này có thêm tool <code>call_crew</code> để giao việc cho các cụm được chọn (qua giao thức A2A) và nhận lại kết quả. Cụm được giao làm việc
            trong cùng thư mục của task; log và token của nó tính vào lần chạy này. Hãy viết trong mô tả bước khi nào cần giao việc và giao cho cụm nào. Cụm kia được
            giới thiệu với agent bằng phần mô tả của nó.
          </p>
          <div className="checks">
            {others.map((c) => (
              <label key={c.id} className="check">
                <input
                  type="checkbox"
                  checked={calls.includes(c.id)}
                  onChange={(e) => setCalls((prev) => (e.target.checked ? [...prev, c.id] : prev.filter((id) => id !== c.id)))}
                />
                {c.name}
                {c.description && <span className="muted small">{c.description}</span>}
              </label>
            ))}
          </div>
        </section>
      )}

      {problem && <p className="muted small">{problem}</p>}
      <ErrorText>{action.error}</ErrorText>
      <div className="actions">
        <button type="submit" disabled={!ready}>
          {action.busy ? "Đang lưu…" : crew ? "Lưu cụm" : "Tạo cụm"}
        </button>
        <button type="button" className="ghost" onClick={props.onClose}>
          Thôi
        </button>
      </div>
    </form>
  );
}
