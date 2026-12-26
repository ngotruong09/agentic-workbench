import { useEffect, useState, type FormEvent } from "react";
import { api, type Schedule, type ScheduleInput } from "../api";
import { ConfirmButton, ErrorText, useAction, usePoll, when } from "../ui";

export default function SchedulesPage() {
  const schedules = usePoll(api.schedules, 5000);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const action = useAction();

  const [name, setName] = useState("");
  const [cron, setCron] = useState("0 8 * * 1-5");
  const [prompt, setPrompt] = useState("");
  const [projectId, setProjectId] = useState(0);
  const [providerId, setProviderId] = useState(0);
  const [model, setModel] = useState("");

  const provider = providers.data?.find((p) => p.id === providerId);
  useEffect(() => {
    if (projects.data?.length && !projects.data.some((p) => p.id === projectId)) setProjectId(projects.data[0].id);
  }, [projects.data, projectId]);
  useEffect(() => {
    if (providers.data?.length && !providers.data.some((p) => p.id === providerId)) setProviderId(providers.data[0].id);
  }, [providers.data, providerId]);
  useEffect(() => {
    if (provider && !provider.models.includes(model)) setModel(provider.models[0] ?? "");
  }, [provider, model]);

  const ready = name.trim() !== "" && cron.trim() !== "" && prompt.trim() !== "" && projectId > 0 && providerId > 0 && !action.busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const ok = await action.run(() => api.createSchedule({ name, cron, prompt, projectId, providerId, model, enabled: true }));
    if (ok) {
      setName("");
      setPrompt("");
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
        <label>
          Biểu thức cron
          <input value={cron} onChange={(e) => setCron(e.target.value)} required spellCheck={false} />
          <span className="small">
            Năm trường: phút giờ ngày tháng thứ. Ví dụ <code>0 8 * * 1-5</code> là 8 giờ sáng thứ Hai đến thứ Sáu;{" "}
            <code>@every 2h</code> là mỗi 2 giờ. Tính theo giờ của máy này.
          </span>
        </label>
        <label>
          Nội dung giao việc mỗi lần chạy
          <textarea value={prompt} onChange={(e) => setPrompt(e.target.value)} rows={6} required />
        </label>
        <label>
          Project
          <select value={projectId} onChange={(e) => setProjectId(Number(e.target.value))}>
            {projects.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <div className="pair">
          <label>
            Provider
            <select value={providerId} onChange={(e) => setProviderId(Number(e.target.value))}>
              {providers.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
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
        </div>
        <ErrorText>{action.error}</ErrorText>
        <button type="submit" disabled={!ready}>
          Tạo lịch
        </button>
      </form>

      <section aria-labelledby="schedules-heading">
        <h2 id="schedules-heading">Lịch đang có{schedules.data ? ` (${schedules.data.length})` : ""}</h2>
        <p className="muted small">
          Mỗi lần tới giờ, lịch tạo một task mới và đưa vào hàng chờ. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task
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
                <code>{s.cron}</code> · {s.projectName} · {s.providerName} · {s.model}
              </span>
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
