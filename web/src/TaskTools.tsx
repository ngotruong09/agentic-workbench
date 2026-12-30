import { useEffect, useRef, useState } from "react";
import { api, type Crew, type McpServer, type Provider, type Skill, type Task, type TaskDetail } from "./api";
import { ToolChooser, setPick } from "./McpTools";
import { ErrorText, toggle, useAction } from "./ui";

type Patch = Parameters<typeof api.updateTask>[1];

/**
 * Model, mức effort, MCP server và skill của một task giao cho agent, đổi ngay trên thanh thao tác của trang task mà không
 * phải mở hộp thoại Sửa. Chọn là lưu luôn; agent dùng lựa chọn mới từ lần chạy sau. Agent đang chạy hoặc task đang trong
 * hàng chờ thì khóa lại. Model và effort chỉ có với task giao cho một agent: cụm agent giữ model trong định nghĩa của cụm.
 *
 * Danh sách MCP server và skill xổ xuống đè lên trang, không đẩy nội dung bên dưới; bấm ra ngoài hoặc nhấn Esc thì đóng.
 */
export function TaskTools(props: { task: Task; providers: Provider[]; crews: Crew[]; onDone: (d: TaskDetail) => void }) {
  const { task } = props;
  const [servers, setServers] = useState<McpServer[] | null>(null);
  const [library, setLibrary] = useState<Skill[] | null>(null);
  const action = useAction();
  useEffect(() => {
    // Không tải được thì chỉ thiếu danh sách để tick; phần còn lại của trang vẫn dùng được.
    api.mcpServers().then(setServers, () => setServers([]));
    api.skills().then(setLibrary, () => setLibrary([]));
  }, []);
  const picker = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const shut = (e: Event) => {
      const el = picker.current;
      if (!el?.open) return;
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !el.contains(e.target as Node)) el.open = false;
    };
    document.addEventListener("mousedown", shut);
    document.addEventListener("keydown", shut);
    return () => {
      document.removeEventListener("mousedown", shut);
      document.removeEventListener("keydown", shut);
    };
  }, []);

  /** MCP server là tính năng của Claude Code: agent đơn chạy bằng Claude Code, hoặc cụm có agent chạy bằng Claude Code. */
  const runBy = task.assignee === "crew" ? props.crews.find((c) => c.id === task.crewId)?.providerId : task.providerId;
  const byClaude = props.providers.find((p) => p.id === runBy)?.kind === "claude_cli";
  // Model và effort: chỉ đổi trong các model, các mức của chính agent đang nhận task. Giá trị đang dùng mà provider không
  // còn liệt kê vẫn hiện, để ô chọn nói đúng task đang chạy bằng gì.
  const provider = task.assignee === "agent" ? props.providers.find((p) => p.id === task.providerId) : undefined;
  const withCurrent = (list: string[], now: string) => (now && !list.includes(now) ? [now, ...list] : list);
  const models = provider ? withCurrent(provider.models, task.model) : [];
  const efforts = provider?.kind === "claude_cli" && provider.efforts.length > 0 ? withCurrent(provider.efforts, task.effort) : [];
  const waiting = task.status === "queued" || task.status === "running";
  const locked = waiting || action.busy;
  const save = (patch: Patch) => action.run(async () => props.onDone(await api.updateTask(task.id, patch)));

  // Server đã bị xóa ở Cài đặt thì không còn được dùng, nên không tính.
  const chosen = byClaude ? (servers ?? []).filter((m) => task.mcpIds.includes(m.id)) : [];
  const names = [
    ...(servers === null && byClaude && task.mcpIds.length > 0 ? [`${task.mcpIds.length} MCP server`] : chosen.map((m) => m.name)),
    ...task.skills.map((s) => `skill ${s}`),
  ];
  const what = byClaude ? "MCP server và skill" : "Skill";
  const picked = names.length === 0 ? "chưa chọn" : names.join(", ");

  return (
    <>
      <div className="task-run-with">
        {models.length > 0 && (
          <label className="inline">
            Model
            <select
              value={task.model}
              disabled={locked}
              title="Model cho lần chạy sau. Agent vẫn nối tiếp phiên làm việc cũ của task."
              onChange={(e) => void save({ model: e.target.value })}
            >
              {models.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
        )}
        {efforts.length > 0 && (
          <label className="inline">
            Effort
            <select
              value={task.effort}
              disabled={locked}
              title="Mức suy nghĩ của agent cho lần chạy sau: mức cao làm kỹ hơn nhưng chậm và tốn token hơn."
              onChange={(e) => void save({ effort: e.target.value })}
            >
              {efforts.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
        )}
        <details className="task-tools" ref={picker}>
          <summary title={`${what} mà agent được dùng ở lần chạy sau: ${picked}. Bấm để chọn.`}>
            {what}: {picked}
          </summary>
          <div className="task-tools-body">
            {waiting && <p className="muted small">Agent đang chạy hoặc task đang trong hàng chờ nên chưa đổi được. Chờ agent dừng rồi chọn lại.</p>}
            {byClaude && (
              <fieldset className="pick">
                <legend>MCP server được dùng</legend>
                {servers === null ? (
                  <p className="muted small">Đang tải…</p>
                ) : servers.length === 0 ? (
                  <p className="muted small">
                    Chưa khai báo MCP server nào. Thêm ở <a href="#/settings">Cài đặt</a>.
                  </p>
                ) : (
                  <div className="checks">
                    {servers.map((m) => (
                      <div key={m.id} className="mcp-row">
                        <label className="check">
                          <input
                            type="checkbox"
                            checked={task.mcpIds.includes(m.id)}
                            disabled={locked}
                            onChange={(e) => void save({ mcpIds: toggle(task.mcpIds, m.id, e.target.checked) })}
                          />
                          <span>
                            {m.name}
                            <span className="small path">{m.kind === "stdio" ? [m.command, ...m.args].join(" ") : m.url}</span>
                          </span>
                        </label>
                        {task.mcpIds.includes(m.id) && (
                          <ToolChooser
                            server={m}
                            chosen={task.mcpTools[m.id]}
                            disabled={locked}
                            apply
                            onChange={(picked) => void save({ mcpTools: setPick(task.mcpTools, m.id, picked) })}
                            onLoaded={(fresh) => setServers((prev) => (prev ?? []).map((x) => (x.id === fresh.id ? fresh : x)))}
                          />
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </fieldset>
            )}
            <fieldset className="pick">
              <legend>Skill được dùng</legend>
              {library === null ? (
                <p className="muted small">Đang tải…</p>
              ) : library.length === 0 ? (
                <p className="muted small">
                  Thư viện skill đang trống. Thêm hoặc nhập skill ở trang <a href="#/skills">Skill</a>.
                </p>
              ) : (
                <>
                  <div className="checks">
                    {library.map((s) => (
                      <label key={s.name} className="check">
                        <input
                          type="checkbox"
                          checked={task.skills.includes(s.name)}
                          disabled={locked}
                          onChange={(e) => void save({ skills: toggle(task.skills, s.name, e.target.checked) })}
                        />
                        <span>
                          {s.name}
                          <span className="small">{s.description}</span>
                        </span>
                      </label>
                    ))}
                  </div>
                  {task.skills.length > 0 && (
                    <label className="check">
                      <input type="checkbox" checked={task.skillsRequired} disabled={locked} onChange={(e) => void save({ skillsRequired: e.target.checked })} />
                      <span>
                        Bắt buộc dùng {task.skills.length > 1 ? "các skill đã chọn" : "skill đã chọn"}
                        <span className="small">Không tick thì agent tự chọn skill phù hợp trong các skill trên.</span>
                      </span>
                    </label>
                  )}
                </>
              )}
            </fieldset>
            <p className="muted small">Tick là lưu ngay. Agent dùng lựa chọn mới từ lần chạy sau.</p>
          </div>
        </details>
        <span className="muted small">{waiting ? "Chờ agent dừng rồi mới đổi được." : "Dùng từ lần chạy sau."}</span>
      </div>
      {/* Nằm ngoài phần mở ra, để lỗi khi lưu vẫn thấy được lúc phần đó đang đóng. */}
      <ErrorText>{action.error}</ErrorText>
    </>
  );
}
