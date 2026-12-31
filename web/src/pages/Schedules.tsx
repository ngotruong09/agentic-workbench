import { useEffect, useState, type FormEvent } from "react";
import { api, type Schedule, type ScheduleInput } from "../api";
import { ConfirmButton, ErrorText, toggle, useAction, usePoll, when } from "../ui";

/** Các giờ chạy hay dùng: bấm vào là điền biểu thức cron tương ứng. */
const CRON_PRESETS = [
  { label: "Mỗi 5 phút", cron: "*/5 * * * *" },
  { label: "Mỗi giờ", cron: "0 * * * *" },
  { label: "3h hằng ngày", cron: "0 3 * * *" },
  { label: "14h05 hằng ngày", cron: "5 14 * * *" },
  { label: "8h thứ Hai đến thứ Sáu", cron: "0 8 * * 1-5" },
  { label: "9h thứ Hai hằng tuần", cron: "0 9 * * 1" },
  { label: "12h ngày 2 hằng tháng", cron: "0 12 2 * *" },
];

export default function SchedulesPage() {
  const schedules = usePoll(api.schedules, 5000);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crewList = usePoll(api.crews, 30000);
  const library = usePoll(api.skills, 30000);
  const action = useAction();

  const [name, setName] = useState("");
  const [cron, setCron] = useState("0 8 * * 1-5");
  const [prompt, setPrompt] = useState("");
  const [projectId, setProjectId] = useState(0);
  // Người nhận gộp cả lựa chọn provider và cụm, giống hộp thoại tạo task: "agent:<id provider>" hoặc "crew:<id cụm>".
  const [who, setWho] = useState("");
  const [model, setModel] = useState("");
  const [skills, setSkills] = useState<string[]>([]);
  const [skillsRequired, setSkillsRequired] = useState(false);

  const crews = crewList.data?.crews ?? [];
  const isCrew = who.startsWith("crew:");
  const providerId = who.startsWith("agent:") ? Number(who.slice("agent:".length)) : 0;
  const crewId = isCrew ? Number(who.slice("crew:".length)) : 0;
  const provider = providers.data?.find((p) => p.id === providerId);
  const crew = crews.find((c) => c.id === crewId);
  /** Skill dạng thư mục (có file đi kèm) là tính năng của Claude Code; provider khác chỉ nhận phần chữ hướng dẫn. */
  const byClaude = (isCrew ? providers.data?.find((p) => p.id === crew?.providerId) : provider)?.kind === "claude_cli";
  // Skill đã bị xóa khỏi thư viện thì không gửi đi nữa.
  const chosen = skills.filter((name) => library.data?.some((s) => s.name === name));
  useEffect(() => {
    if (projects.data?.length && !projects.data.some((p) => p.id === projectId)) setProjectId(projects.data[0].id);
  }, [projects.data, projectId]);
  useEffect(() => {
    // Chưa chọn, hoặc provider hay cụm đang chọn vừa bị xóa: quay về provider đầu tiên.
    if (!providers.data || !crewList.data) return;
    if (provider || crew) return;
    if (providers.data.length) setWho(`agent:${providers.data[0].id}`);
    else if (crewList.data.crews.length) setWho(`crew:${crewList.data.crews[0].id}`);
  }, [providers.data, crewList.data, provider, crew]);
  useEffect(() => {
    if (provider && !provider.models.includes(model)) setModel(provider.models[0] ?? "");
  }, [provider, model]);

  // Cụm có project chung: lịch giao cho cụm theo project đó và ô Project khóa lại.
  const crewProject = crew && projects.data?.some((p) => p.id === crew.projectId) ? crew.projectId : 0;
  const projectNow = crewProject || projectId;
  const ready = name.trim() !== "" && cron.trim() !== "" && prompt.trim() !== "" && projectNow > 0 && (provider || crew) !== undefined && !action.busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const ok = await action.run(() =>
      api.createSchedule({ name, cron, prompt, projectId: projectNow, providerId, model, crewId, skills: chosen, skillsRequired: skillsRequired && chosen.length > 0, enabled: true }),
    );
    if (ok) {
      setName("");
      setPrompt("");
      setSkills([]);
      setSkillsRequired(false);
      void schedules.reload();
    }
  }

  const change = (fn: () => Promise<unknown>) => action.run(fn).then(() => schedules.reload());
  const input = (s: Schedule, enabled: boolean): ScheduleInput => ({
    name: s.name,
    cron: s.cron,
    prompt: s.prompt,
    projectId: s.projectId,
    providerId: s.providerId,
    model: s.model,
    crewId: s.crewId,
    skills: s.skills,
    skillsRequired: s.skillsRequired,
    enabled,
  });

  return (
    <div className="layout">
      <form className="card" onSubmit={submit} aria-labelledby="new-schedule-heading">
        <h2 id="new-schedule-heading">Lịch mới</h2>
        <label>
          Tên
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={120} required />
        </label>
        <div className="field">
          <label>
            Biểu thức cron
            <input value={cron} onChange={(e) => setCron(e.target.value)} required spellCheck={false} />
          </label>
          <div className="chips" role="group" aria-label="Giờ chạy hay dùng">
            {CRON_PRESETS.map((p) => (
              <button key={p.cron} type="button" className="preset" title={p.cron} aria-pressed={cron.trim() === p.cron} onClick={() => setCron(p.cron)}>
                {p.label}
              </button>
            ))}
          </div>
          <span className="muted small">
            Bấm một nhãn để điền nhanh, hoặc tự gõ năm trường: phút giờ ngày tháng thứ. Ví dụ <code>0 8 * * 1-5</code> là 8 giờ sáng thứ Hai đến
            thứ Sáu; <code>@every 2h</code> là mỗi 2 giờ. Tính theo giờ của máy này.
          </span>
        </div>
        <label>
          Nội dung giao việc mỗi lần chạy
          <textarea value={prompt} onChange={(e) => setPrompt(e.target.value)} rows={6} required />
        </label>
        <label>
          Project
          <select
            value={projectNow}
            onChange={(e) => setProjectId(Number(e.target.value))}
            disabled={crewProject !== 0}
            title={crewProject !== 0 ? `Task giao cho cụm ${crew?.name} làm trong project của cụm. Muốn đổi thì sửa project của cụm ở trang Cụm agent.` : undefined}
          >
            {projects.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <div className="pair">
          <label>
            Người nhận
            <select value={who} onChange={(e) => setWho(e.target.value)}>
              {providers.data?.map((p) => (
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
          {!isCrew && (
            <label>
              Model
              <select value={model} onChange={(e) => setModel(e.target.value)}>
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
            Provider {crew.providerName} · {crew.model}. Mỗi bước là một agent riêng nên mỗi lần lịch chạy tốn token hơn một agent đơn.
          </p>
        )}
        {crew && crewList.data && !crewList.data.runtime.ready && (
          <p className="banner banner-warn">
            Chưa cài môi trường chạy cụm agent nên task của lịch này sẽ lỗi. Vào trang <a href="#/crews">Cụm agent</a> bấm Cài môi trường.
          </p>
        )}
        <fieldset className="pick">
          <legend>Skill được dùng</legend>
          {!library.data || library.data.length === 0 ? (
            <p className="muted small">
              Thư viện skill đang trống. Thêm hoặc nhập skill ở trang <a href="#/skills">Skill</a>.
            </p>
          ) : (
            <>
              <div className="checks">
                {library.data.map((s) => (
                  <label key={s.name} className="check">
                    <input type="checkbox" checked={skills.includes(s.name)} onChange={(e) => setSkills((prev) => toggle(prev, s.name, e.target.checked))} />
                    <span>
                      {s.name}
                      <span className="small">{s.description}</span>
                    </span>
                  </label>
                ))}
              </div>
              {chosen.length > 0 && (
                <label className="check">
                  <input type="checkbox" checked={skillsRequired} onChange={(e) => setSkillsRequired(e.target.checked)} />
                  <span>
                    Bắt buộc dùng {chosen.length > 1 ? "các skill đã chọn" : "skill đã chọn"}
                    <span className="small">Không tick thì agent tự chọn skill phù hợp trong các skill trên.</span>
                  </span>
                </label>
              )}
              {chosen.length > 0 && (provider || crew) && !byClaude && (
                <p className="muted small">Người nhận này không chạy bằng Claude Code nên chỉ nhận phần chữ hướng dẫn của skill, không dùng được file đi kèm.</p>
              )}
            </>
          )}
        </fieldset>
        <ErrorText>{action.error}</ErrorText>
        <button type="submit" disabled={!ready}>
          Tạo lịch
        </button>
      </form>

      <section aria-labelledby="schedules-heading">
        <h2 id="schedules-heading">Lịch đang có{schedules.data ? ` (${schedules.data.length})` : ""}</h2>
        <p className="muted small">
          Mỗi lần tới giờ, lịch tạo một task mới giao cho agent hoặc cụm agent đã chọn và đưa vào hàng chờ. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task
          của lần trước chưa chạy xong.
        </p>
        <ErrorText>{schedules.error}</ErrorText>
        {schedules.data?.length === 0 && <p className="muted">Chưa có lịch nào.</p>}
        <ul className="list">
          {schedules.data?.map((s) => (
            <li key={s.id} className="row">
              <span className="row-top">
                <span className="row-title">{s.name}</span>
                <span className={`pill ${s.enabled ? "pill-running" : ""}`}>{s.enabled ? "Đang bật" : "Đang tắt"}</span>
              </span>
              <span className="muted small">
                <code>{s.cron}</code> · {s.projectName} · {s.crewId ? `Cụm: ${s.crewName}` : `${s.providerName} · ${s.model}`}
              </span>
              {s.skills.length > 0 && (
                <span className="muted small">
                  Skill: {s.skills.join(", ")}
                  {s.skillsRequired ? " (bắt buộc dùng)" : ""}
                </span>
              )}
              <span className="muted small">
                Lần tới: {s.enabled ? when(s.nextRunAt) : "không (đang tắt)"} · Lần gần nhất: {when(s.lastRunAt)}
              </span>
              <span className="prompt-preview">{s.prompt}</span>
              <span className="actions">
                <button type="button" className="ghost" disabled={action.busy} onClick={() => void change(() => api.updateSchedule(s.id, input(s, !s.enabled)))}>
                  {s.enabled ? "Tắt" : "Bật"}
                </button>
                <button type="button" className="ghost" disabled={action.busy} onClick={() => void change(() => api.runSchedule(s.id))}>
                  Chạy ngay
                </button>
                <ConfirmButton
                  className="ghost"
                  label="Xóa"
                  confirmLabel="Xóa lịch này"
                  disabled={action.busy}
                  onConfirm={() => void change(() => api.deleteSchedule(s.id))}
                />
              </span>
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}
