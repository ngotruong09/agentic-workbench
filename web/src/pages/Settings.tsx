import { createContext, useContext, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, type McpInfo, type McpKind, type McpServer, type ProbeResult, type Provider, type Settings, type Telegram } from "../api";
import { useInstall } from "../install";
import { ListSearch, matching } from "../ListSearch";
import { ConfirmButton, ErrorText, Icon, clock, message, useAction, usePoll, when } from "../ui";

/** Tên các thẻ của trang, theo thứ tự hiện trên màn hình. */
const CARD_IDS = ["projects", "providers", "mcp", "connect", "telegram", "app", "limits", "log"];
const CLOSED_KEY = "workbench.settingsClosed";

/** Những thẻ đang thu gọn và cách đổi trạng thái của một thẻ. */
const Cards = createContext<{ closed: string[]; flip: (id: string) => void }>({ closed: [], flip: () => {} });

export default function SettingsPage() {
  // Thẻ nào đang thu gọn được nhớ trong trình duyệt cho những lần mở sau.
  const [closed, setClosed] = useState<string[]>(() => {
    try {
      const saved: unknown = JSON.parse(localStorage.getItem(CLOSED_KEY) ?? "[]");
      return Array.isArray(saved) ? saved.filter((id): id is string => typeof id === "string" && CARD_IDS.includes(id)) : [];
    } catch {
      return [];
    }
  });
  useEffect(() => {
    try {
      localStorage.setItem(CLOSED_KEY, JSON.stringify(closed));
    } catch {
      // Không lưu được thì lựa chọn chỉ giữ tới khi tải lại trang.
    }
  }, [closed]);
  const flip = (id: string) => setClosed((was) => (was.includes(id) ? was.filter((x) => x !== id) : [...was, id]));
  const allClosed = CARD_IDS.every((id) => closed.includes(id));

  return (
    <Cards.Provider value={{ closed, flip }}>
      <div className="stack">
        <div className="actions cards-all">
          <button type="button" className="ghost" onClick={() => setClosed(allClosed ? [] : CARD_IDS)}>
            {allClosed ? "Mở tất cả" : "Thu gọn tất cả"}
          </button>
        </div>
        <ProjectsSection />
        <ProvidersSection />
        <McpSection />
        <ConnectSection />
        <TelegramSection />
        <AppSection />
        <LimitsSection />
        <LogSection />
      </div>
    </Cards.Provider>
  );
}

/**
 * Một thẻ của trang Cài đặt, thu gọn và mở lại bằng cách bấm vào tiêu đề. Nội dung chỉ bị ẩn chứ không bị gỡ khỏi trang,
 * nên chữ đang gõ dở trong thẻ không mất khi thu gọn.
 */
function SettingsCard(props: { id: string; title: string; children: ReactNode }) {
  const { closed, flip } = useContext(Cards);
  const shut = closed.includes(props.id);
  return (
    <section className={shut ? "card card-closed" : "card"} aria-labelledby={`${props.id}-heading`}>
      <h3 id={`${props.id}-heading`} className="card-head">
        <button
          type="button"
          className="card-toggle"
          aria-expanded={!shut}
          aria-controls={`${props.id}-body`}
          title={shut ? "Mở thẻ này" : "Thu gọn thẻ này"}
          onClick={() => flip(props.id)}
        >
          <span>{props.title}</span>
          <Icon name="back" size={16} />
        </button>
      </h3>
      <div id={`${props.id}-body`} className="card-body" hidden={shut}>
        {props.children}
      </div>
    </section>
  );
}

function ProjectsSection() {
  const projects = usePoll(api.projects, 15000);
  const action = useAction();
  const [query, setQuery] = useState("");
  const [name, setName] = useState("");
  const [repoPath, setRepoPath] = useState("");
  // Thao tác trên từng dòng báo lỗi ngay trên danh sách, để không phải kéo xuống cuối thẻ mới thấy.
  const row = useAction();
  const open = (id: number) => void row.run(() => api.openProjectFolder(id));
  const openInVSCode = (id: number) => void row.run(() => api.openProjectInVSCode(id));

  async function submit(event: FormEvent) {
    event.preventDefault();
    const ok = await action.run(() => api.createProject({ name, repoPath }));
    if (ok) {
      setName("");
      setRepoPath("");
      void projects.reload();
    }
  }
  const all = projects.data ?? [];
  const shown = matching(all, query, (p) => `${p.name} ${p.repoPath}`);

  return (
    <SettingsCard id="projects" title="Project">
      <p className="muted small">
        Mỗi project là một thư mục trên máy này. Agent làm việc ngay trong thư mục đó và workbench không commit gì. Mỗi project chỉ chạy một
        task một lúc; task khác của cùng project chờ trong hàng.
      </p>
      <p className="muted small">
        Thư mục không cần dùng git. Có git thì trang của task liệt kê được những gì agent đã sửa, và bạn quay lui được bằng git khi agent sửa
        hỏng. Không có git thì bạn tự mở thư mục để kiểm tra, và nên giữ một bản sao của những file quan trọng.
      </p>
      <ErrorText>{projects.error}</ErrorText>
      <ListSearch
        query={query}
        onChange={setQuery}
        shown={shown.length}
        total={all.length}
        label="Tìm project theo tên hoặc đường dẫn"
        hint="Gõ một phần tên hoặc đường dẫn thư mục. Gõ không dấu cũng được."
      />
      <ErrorText>{row.error}</ErrorText>
      <ul className="list list-scroll">
        {shown.map((p) => (
          <li key={p.id} className="row row-inline">
            <span>
              <strong>{p.name}</strong> <span className="muted small path">{p.repoPath}</span>
            </span>
            <span className="actions">
              <button type="button" className="ghost" disabled={row.busy} onClick={() => open(p.id)}>
                <Icon name="folder" size={15} />
                Mở thư mục
              </button>
              <button
                type="button"
                className="ghost"
                disabled={row.busy}
                title="Mở thư mục này bằng VS Code trên máy"
                onClick={() => openInVSCode(p.id)}
              >
                <Icon name="code" size={15} />
                Mở bằng VS Code
              </button>
              <ConfirmButton
                className="ghost"
                label="Xóa"
                confirmLabel="Xóa khỏi workbench"
                disabled={row.busy || action.busy}
                onConfirm={() => void row.run(() => api.deleteProject(p.id)).then(() => projects.reload())}
              />
            </span>
          </li>
        ))}
      </ul>
      {projects.data?.length === 0 && <p className="muted">Chưa có project nào.</p>}
      {all.length > 0 && shown.length === 0 && <p className="muted">Không có project nào khớp “{query.trim()}”.</p>}
      <form className="form-row" onSubmit={submit}>
        <label>
          Đường dẫn thư mục
          <input value={repoPath} onChange={(e) => setRepoPath(e.target.value)} placeholder="D:\du-an\ten-du-an" required spellCheck={false} />
        </label>
        <label>
          Tên hiển thị (để trống sẽ lấy tên thư mục)
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} />
        </label>
        <button type="submit" disabled={!repoPath.trim() || action.busy}>
          Thêm project
        </button>
      </form>
      <ErrorText>{action.error}</ErrorText>
    </SettingsCard>
  );
}

const EMPTY = { name: "", baseUrl: "", apiKey: "", models: "", efforts: "", priceIn: "0", priceOut: "0", contextLimit: "" };

function ProvidersSection() {
  const providers = usePoll(api.providers, 15000);
  const action = useAction();
  const [editing, setEditing] = useState<Provider | "new" | null>(null);
  const [form, setForm] = useState(EMPTY);
  const [probe, setProbe] = useState<Record<number, ProbeResult | "busy">>({});

  function open(target: Provider | "new") {
    setEditing(target);
    action.setError(null);
    setForm(
      target === "new"
        ? EMPTY
        : {
            name: target.name,
            baseUrl: target.baseUrl,
            apiKey: "",
            models: target.models.join(", "),
            efforts: target.efforts.join(", "),
            priceIn: String(target.priceIn),
            priceOut: String(target.priceOut),
            contextLimit: target.contextLimit > 0 ? String(target.contextLimit) : "",
          },
    );
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!editing) return;
    const input = {
      name: form.name,
      baseUrl: form.baseUrl,
      apiKey: form.apiKey,
      models: form.models.split(","),
      efforts: form.efforts.split(","),
      priceIn: Number(form.priceIn) || 0,
      priceOut: Number(form.priceOut) || 0,
      contextLimit: Math.round(Number(form.contextLimit)) || 0,
    };
    const ok = await action.run(() => (editing === "new" ? api.createProvider(input) : api.updateProvider(editing.id, input)));
    if (ok) {
      setEditing(null);
      void providers.reload();
    }
  }

  async function test(p: Provider) {
    setProbe((prev) => ({ ...prev, [p.id]: "busy" }));
    let result: ProbeResult;
    try {
      result = await api.testProvider(p.id, p.models[0] ?? "");
    } catch (err) {
      result = { ok: false, toolCalling: false, message: message(err) };
    }
    setProbe((prev) => ({ ...prev, [p.id]: result }));
  }

  const isOpenAI = editing === "new" || (editing !== null && editing.kind === "openai");
  const set = (key: keyof typeof EMPTY) => (e: { target: { value: string } }) => setForm((f) => ({ ...f, [key]: e.target.value }));

  return (
    <SettingsCard id="providers" title="Provider">
      <p className="muted small">
        Claude Code dùng lệnh <code>claude</code> và phiên đăng nhập sẵn có trên máy. Provider chuẩn OpenAI là bất kỳ endpoint nào có{" "}
        <code>/chat/completions</code> và model biết gọi tool; workbench tự chạy vòng lặp agent với bộ tool đọc, sửa, tìm file của riêng nó.
      </p>
      <ErrorText>{providers.error}</ErrorText>
      <ul className="list">
        {providers.data?.map((p) => {
          const result = probe[p.id];
          return (
            <li key={p.id} className="row">
              <span className="row-top">
                <span className="row-title">{p.name}</span>
                <span className="pill">{p.kind === "claude_cli" ? "Claude Code" : "Chuẩn OpenAI"}</span>
              </span>
              <span className="muted small">
                {p.kind === "openai" && (
                  <>
                    <span className="path">{p.baseUrl}</span> · {p.hasKey ? "đã lưu API key" : "không có API key"} · giá vào {p.priceIn} / ra{" "}
                    {p.priceOut} mỗi 1 triệu token · ngữ cảnh {(p.contextLimit || 100000).toLocaleString("vi-VN")} token ·{" "}
                  </>
                )}
                model: {p.models.join(", ")}
                {p.kind === "claude_cli" && <> · effort: {p.efforts.length > 0 ? p.efforts.join(", ") : "theo Claude Code"}</>}
              </span>
              {result && result !== "busy" && <span className={result.ok && result.toolCalling ? "ok small" : "error small"}>{result.message}</span>}
              <span className="actions">
                <button type="button" className="ghost" onClick={() => open(p)}>
                  Sửa
                </button>
                <button type="button" className="ghost" disabled={result === "busy"} onClick={() => void test(p)}>
                  {result === "busy" ? "Đang thử…" : "Thử kết nối"}
                </button>
                {p.kind === "openai" && (
                  <ConfirmButton
                    className="ghost"
                    label="Xóa"
                    confirmLabel="Xóa provider"
                    disabled={action.busy}
                    onConfirm={() => void action.run(() => api.deleteProvider(p.id)).then(() => providers.reload())}
                  />
                )}
              </span>
            </li>
          );
        })}
      </ul>
      {editing === null ? (
        <div className="actions">
          <button type="button" onClick={() => open("new")}>
            Thêm provider chuẩn OpenAI
          </button>
        </div>
      ) : (
        <form className="subform" onSubmit={submit}>
          <h4>{editing === "new" ? "Provider mới" : `Sửa ${editing.name}`}</h4>
          <label>
            Tên
            <input value={form.name} onChange={set("name")} maxLength={80} required />
          </label>
          {isOpenAI && (
            <>
              <label>
                Base URL
                <input value={form.baseUrl} onChange={set("baseUrl")} placeholder="https://máy-chủ/v1" required spellCheck={false} />
              </label>
              <label>
                API key {editing !== "new" && editing.hasKey && "(để trống để giữ key đang lưu)"}
                <input type="password" value={form.apiKey} onChange={set("apiKey")} autoComplete="off" />
                <span className="small">Key được lưu trong file database trên máy này, không mã hóa, và không bao giờ hiển thị lại.</span>
              </label>
            </>
          )}
          <label>
            Model (cách nhau bằng dấu phẩy; model đầu tiên là mặc định)
            <input value={form.models} onChange={set("models")} required spellCheck={false} />
            {!isOpenAI && (
              <span className="small">
                Thêm, bớt hoặc đổi thứ tự tùy ý. Dùng tên gọn như <code>sonnet</code>, <code>haiku</code>, <code>opus</code>, <code>fable</code>{" "}
                (luôn trỏ tới bản mới nhất) hoặc tên đầy đủ của một model. Workbench chuyển nguyên tên này cho lệnh <code>claude --model</code>,
                nên tên phải là tên mà Claude Code trên máy này nhận. Danh sách mới có ở mọi chỗ chọn model: task, chat, cụm agent, lịch,
                Telegram.
              </span>
            )}
          </label>
          {!isOpenAI && (
            <label>
              Effort (cách nhau bằng dấu phẩy; mức đầu tiên là mặc định)
              <input value={form.efforts} onChange={set("efforts")} spellCheck={false} placeholder="high, low, medium, xhigh, max" />
              <span className="small">
                Mức suy nghĩ của agent: mức cao làm kỹ hơn nhưng chậm và tốn token hơn. Claude Code nhận các mức <code>low</code>,{" "}
                <code>medium</code>, <code>high</code>, <code>xhigh</code>, <code>max</code>; thêm, bớt hoặc đổi thứ tự tùy ý. Các mức này chọn
                được ở hộp thoại task, mẫu task, chat và cụm agent. Chỗ nào chưa chọn (task cũ, lịch, Telegram) thì dùng mức đầu tiên. Để trống
                ô này thì không còn ô chọn effort và Claude Code tự quyết mức như trước.
              </span>
            </label>
          )}
          {isOpenAI && (
            <div className="pair">
              <label>
                Giá token vào (mỗi 1 triệu)
                <input type="number" min="0" step="any" value={form.priceIn} onChange={set("priceIn")} />
              </label>
              <label>
                Giá token ra (mỗi 1 triệu)
                <input type="number" min="0" step="any" value={form.priceOut} onChange={set("priceOut")} />
              </label>
            </div>
          )}
          {isOpenAI && (
            <label>
              Giới hạn ngữ cảnh (token)
              <input type="number" min="8000" step="1000" value={form.contextLimit} onChange={set("contextLimit")} placeholder="100000" />
              <span className="small">
                Số token model nhận được trong một lần gọi. Khi cuộc trò chuyện hoặc task dài quá khoảng 70% con số này, workbench tự tóm gọn phần cũ để
                không bị endpoint từ chối. Để trống thì dùng 100.000; model có ngữ cảnh nhỏ hơn thì nhập đúng con số của nó.
              </span>
            </label>
          )}
          <ErrorText>{action.error}</ErrorText>
          <div className="actions">
            <button type="submit" disabled={action.busy}>
              Lưu
            </button>
            <button type="button" className="ghost" onClick={() => setEditing(null)}>
              Hủy
            </button>
          </div>
        </form>
      )}
      {editing === null && <ErrorText>{action.error}</ErrorText>}
    </SettingsCard>
  );
}

const NO_MCP = { name: "", kind: "stdio" as McpKind, command: "", args: "", url: "", vars: "" };

/** Đọc các dòng "TÊN=giá trị" thành bảng tra; dòng không có dấu bằng được coi là tên với giá trị rỗng (giữ giá trị đang lưu). */
function parseVars(text: string) {
  const vars: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const at = line.indexOf("=");
    const key = (at < 0 ? line : line.slice(0, at)).trim();
    if (key) vars[key] = at < 0 ? "" : line.slice(at + 1).trim();
  }
  return vars;
}

/** Mọi chữ của một MCP server mà ô tìm dò tới: tên, cách nối, lệnh hoặc URL, tên biến, tên các tool. */
function mcpText(m: McpServer) {
  const kind = m.kind === "stdio" ? "lệnh trên máy stdio" : m.kind;
  return [m.name, kind, m.command, ...m.args, m.url, ...m.varKeys, ...m.tools.map((t) => t.name)].join(" ");
}

function McpSection() {
  const servers = usePoll(api.mcpServers, 15000);
  const action = useAction();
  const [query, setQuery] = useState("");
  const [editing, setEditing] = useState<McpServer | "new" | null>(null);
  const [form, setForm] = useState(NO_MCP);

  function open(target: McpServer | "new") {
    setEditing(target);
    action.setError(null);
    setForm(
      target === "new"
        ? NO_MCP
        : {
            name: target.name,
            kind: target.kind,
            command: target.command,
            args: target.args.join("\n"),
            url: target.url,
            // Giá trị đang lưu không được trả về: chỉ hiện tên, để trống sau dấu bằng là giữ nguyên.
            vars: target.varKeys.map((k) => `${k}=`).join("\n"),
          },
    );
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!editing) return;
    const input = {
      name: form.name,
      kind: form.kind,
      command: form.command,
      args: form.args.split("\n"),
      url: form.url,
      vars: parseVars(form.vars),
    };
    const ok = await action.run(() => (editing === "new" ? api.createMcp(input) : api.updateMcp(editing.id, input)));
    if (ok) {
      setEditing(null);
      void servers.reload();
    }
  }

  const set = (key: keyof typeof NO_MCP) => (e: { target: { value: string } }) => setForm((f) => ({ ...f, [key]: e.target.value }));
  const stdio = form.kind === "stdio";
  const all = servers.data ?? [];
  const shown = matching(all, query, mcpText);

  return (
    <SettingsCard id="mcp" title="MCP server">
      <p className="muted small">
        MCP server cho agent Claude Code thêm tool ngoài bộ có sẵn, ví dụ tra cứu database hay gọi hệ thống nội bộ. Khai báo ở đây rồi chọn cho
        từng task trong hộp thoại task, hoặc cho từng phiên ở trang Chat: agent chỉ thấy những server được chọn, và được dùng tool của chúng
        mà không hỏi lại. Server có nhiều tool thì khi chọn server, bấm "Chọn tool" để chỉ giữ vài tool cần dùng: các tool còn lại không được
        đưa cho agent nên đỡ tốn token. Các MCP server cá nhân bạn đã cài cho Claude Code không tự động có trong workbench.
      </p>
      <ErrorText>{servers.error}</ErrorText>
      <ListSearch
        query={query}
        onChange={setQuery}
        shown={shown.length}
        total={all.length}
        label="Tìm MCP server theo tên, lệnh, URL hoặc tên tool"
        hint="Gõ một phần tên server, lệnh, URL hoặc tên một tool của nó. Gõ không dấu cũng được."
      />
      <ul className="list list-scroll">
        {shown.map((m) => (
          <li key={m.id} className="row">
            <span className="row-top">
              <span className="row-title">{m.name}</span>
              <span className="pill">{m.kind === "stdio" ? "Lệnh trên máy" : m.kind === "http" ? "HTTP" : "SSE"}</span>
            </span>
            <span className="muted small">
              <span className="path">{m.kind === "stdio" ? [m.command, ...m.args].join(" ") : m.url}</span>
              {m.varKeys.length > 0 && ` · ${m.kind === "stdio" ? "biến môi trường" : "header"}: ${m.varKeys.join(", ")}`}
            </span>
            <span className="muted small">
              {m.toolsAt ? `${m.tools.length} tool · danh sách lấy lúc ${when(m.toolsAt)}` : "Chưa lấy danh sách tool"}
            </span>
            <span className="actions">
              <button
                type="button"
                className="ghost"
                disabled={action.busy}
                title="Workbench nối tới server và hỏi nó có những tool nào, để bạn tick chọn tool cho từng task hay phiên chat."
                onClick={() => void action.run(() => api.refreshMcpTools(m.id)).then(() => servers.reload())}
              >
                {m.toolsAt ? "Tải lại danh sách tool" : "Lấy danh sách tool"}
              </button>
              <button type="button" className="ghost" onClick={() => open(m)}>
                Sửa
              </button>
              <ConfirmButton
                className="ghost"
                label="Xóa"
                confirmLabel="Xóa MCP server"
                disabled={action.busy}
                onConfirm={() => void action.run(() => api.deleteMcp(m.id)).then(() => servers.reload())}
              />
            </span>
          </li>
        ))}
      </ul>
      {servers.data?.length === 0 && editing === null && <p className="muted">Chưa có MCP server nào.</p>}
      {all.length > 0 && shown.length === 0 && <p className="muted">Không có MCP server nào khớp “{query.trim()}”.</p>}
      {editing === null ? (
        <div className="actions">
          <button type="button" onClick={() => open("new")}>
            Thêm MCP server
          </button>
        </div>
      ) : (
        <form className="subform" onSubmit={submit}>
          <h4>{editing === "new" ? "MCP server mới" : `Sửa ${editing.name}`}</h4>
          <div className="pair">
            <label>
              Tên
              <input value={form.name} onChange={set("name")} maxLength={40} required spellCheck={false} placeholder="vi-du-oracle" />
              <span className="small">Chữ không dấu, số, gạch ngang, gạch dưới. Tool của server sẽ có tên mcp__tên__tool.</span>
            </label>
            <label>
              Cách nối
              <select value={form.kind} onChange={(e) => setForm((f) => ({ ...f, kind: e.target.value as McpKind }))}>
                <option value="stdio">Chạy một lệnh trên máy này (stdio)</option>
                <option value="http">Server từ xa (HTTP)</option>
                <option value="sse">Server từ xa (SSE)</option>
              </select>
            </label>
          </div>
          {stdio ? (
            <>
              <label>
                Lệnh
                <input value={form.command} onChange={set("command")} required spellCheck={false} placeholder="npx" />
              </label>
              <label>
                Tham số (mỗi dòng một tham số)
                <textarea value={form.args} onChange={set("args")} rows={3} spellCheck={false} placeholder={"-y\n@ten-goi/mcp-server"} />
              </label>
            </>
          ) : (
            <label>
              URL
              <input value={form.url} onChange={set("url")} required spellCheck={false} placeholder="https://máy-chủ/mcp" />
            </label>
          )}
          <label>
            {stdio ? "Biến môi trường" : "Header"} (mỗi dòng một cặp TÊN=giá trị)
            <textarea value={form.vars} onChange={set("vars")} rows={3} spellCheck={false} autoComplete="off" />
            <span className="small">
              Giá trị được lưu trong file database trên máy này, không mã hóa, và không bao giờ hiển thị lại.
              {editing !== "new" && " Dòng chỉ có tên (để trống sau dấu bằng) là giữ giá trị đang lưu; xóa dòng là xóa biến đó."}
            </span>
          </label>
          <ErrorText>{action.error}</ErrorText>
          <div className="actions">
            <button type="submit" disabled={action.busy}>
              Lưu
            </button>
            <button type="button" className="ghost" onClick={() => setEditing(null)}>
              Hủy
            </button>
          </div>
        </form>
      )}
      {editing === null && <ErrorText>{action.error}</ErrorText>}
    </SettingsCard>
  );
}

/** Một đoạn lệnh hoặc cấu hình để chép sang nơi khác. */
function Snippet({ label, text }: { label: string; text: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 2000);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return (
    <div className="snippet">
      <div className="snippet-head">
        <span>{label}</span>
        <button
          type="button"
          className="ghost"
          onClick={() => {
            void navigator.clipboard.writeText(text).then(() => setCopied(true));
          }}
        >
          {copied ? "Đã chép" : "Chép"}
        </button>
      </div>
      <pre>
        <code>{text}</code>
      </pre>
    </div>
  );
}

function connectSnippets(info: McpInfo) {
  const args = JSON.stringify(info.args).replace(/","/g, '", "');
  return {
    claude: `claude mcp add --transport http ${info.name} ${info.url}`,
    // Chuỗi nháy đơn của TOML giữ nguyên dấu \ trong đường dẫn Windows.
    codex: `[mcp_servers.${info.name}]\ncommand = '${info.command}'\nargs = ${args}`,
    json: JSON.stringify({ mcpServers: { [info.name]: { command: info.command, args: info.args } } }, null, 2),
  };
}

/** Workbench tự là một MCP server: mục này chọn agent được làm gì qua nó, và chỉ cách nối agent ngoài vào. */
function ConnectSection() {
  const info = usePoll(api.mcpInfo, 60000);
  const action = useAction();
  const snippets = info.data && connectSnippets(info.data);
  const toggle = (key: string, on: boolean) => {
    const groups = (info.data?.groups ?? []).filter((g) => (g.key === key ? on : g.enabled)).map((g) => g.key);
    void action.run(async () => {
      await api.setMcpGroups(groups);
      await info.reload();
    });
  };
  return (
    <SettingsCard id="connect" title="Nối agent khác vào workbench">
      <p className="muted small">
        Workbench có sẵn một MCP server để agent khác (Codex, Claude Code ở terminal, …) hỏi thẳng workbench và làm việc trong đó. Agent trong
        trang Chat đã được nối sẵn. Agent nối vào làm được những việc bạn tick dưới đây mà không hỏi lại bạn, và việc nó làm được ghi ở Nhật
        ký. Workbench phải đang chạy thì agent mới nối được.
      </p>
      <ErrorText>{info.error}</ErrorText>
      {info.data && snippets && (
        <>
          <h4>Agent được làm gì</h4>
          <p className="muted small">
            Nhóm nào bỏ tick thì agent không thấy và không gọi được tool của nhóm đó. Áp dụng cho cả agent trong trang Chat lẫn agent ngoài, có
            hiệu lực ngay; agent ngoài đang nối sẵn phải nối lại mới thấy tool của nhóm vừa bật. API key và token không bao giờ đi qua đây: bạn
            tự điền ở mục Provider và MCP server.
          </p>
          <div className="mcp-groups">
            {info.data.groups.map((g) => (
              <label className="check" key={g.key}>
                <input type="checkbox" checked={g.enabled} disabled={action.busy} onChange={(e) => toggle(g.key, e.target.checked)} />
                <span>
                  {g.label}
                  {g.risky && <span className="mcp-risky">Cân nhắc trước khi bật</span>}
                  <span className="small">{g.description}</span>
                  <span className="small mcp-tools">{g.tools.join(", ")}</span>
                </span>
              </label>
            ))}
          </div>
          <ErrorText>{action.error}</ErrorText>
          <h4>Cách nối</h4>
          <p>
            Địa chỉ: <code>{info.data.url}</code>
          </p>
          <Snippet label="Claude Code: chạy lệnh này một lần ở terminal" text={snippets.claude} />
          <Snippet label="Codex: thêm vào file config.toml trong thư mục .codex của bạn" text={snippets.codex} />
          <Snippet label="Agent khác nối MCP bằng cách chạy một lệnh: thêm vào file cấu hình MCP của agent đó" text={snippets.json} />
        </>
      )}
    </SettingsCard>
  );
}

const TELEGRAM_STATE: Record<Telegram["state"], string> = {
  off: "Đang tắt",
  connecting: "Đang nối tới Telegram…",
  ok: "Đã nối",
  error: "Chưa nối được",
};

/** Giờ gợi ý cho tóm tắt cuối ngày khi bạn chưa đặt. */
const DIGEST_DEFAULT = "18:00";

function TelegramSection() {
  const view = usePoll(api.telegram, 3000);
  const action = useAction();
  const [form, setForm] = useState<{ token: string; enabled: boolean; details: boolean; starts: boolean; digest: boolean; digestAt: string } | null>(null);
  const [note, setNote] = useState("");
  const data = view.data;

  // Điền form một lần từ cấu hình đang lưu; sau đó form là của bạn cho tới khi bấm Lưu.
  useEffect(() => {
    if (data && !form) setForm({
        token: "",
        enabled: data.enabled,
        details: data.details,
        starts: data.starts,
        digest: data.digestAt !== "",
        digestAt: data.digestAt || DIGEST_DEFAULT,
      });
  }, [data, form]);

  /** Chạy một thao tác trả về tình trạng mới của kết nối rồi hiện ngay, không chờ lượt tải kế tiếp. */
  const act = (fn: () => Promise<Telegram>, done = "") => {
    setNote("");
    return action.run(async () => {
      view.setData(await fn());
      setNote(done);
    });
  };

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!form) return;
    const { digest, digestAt, ...rest } = form;
    const ok = await act(() => api.saveTelegram({ ...rest, digestAt: digest ? digestAt || DIGEST_DEFAULT : "" }), "Đã lưu.");
    if (ok) setForm({ ...form, token: "" });
  }

  if (!data || !form) {
    return (
      <SettingsCard id="telegram" title="Telegram">
        {view.error ? <ErrorText>{view.error}</ErrorText> : <p className="muted">Đang tải…</p>}
      </SettingsCard>
    );
  }

  const bot = data.botName ? `@${data.botName}` : "bot";
  return (
    <SettingsCard id="telegram" title="Telegram">
      <p className="muted small">
        Nối workbench với một bot Telegram của riêng bạn để nhận tin khi task cần bạn (duyệt plan, trả lời agent, duyệt kết quả, lỗi) và ra
        lệnh từ điện thoại. Workbench tự gọi ra Telegram nên không mở cổng nào trên máy này. Bot chỉ nhận lệnh từ một tài khoản đã ghép đôi;
        tài khoản đó ra lệnh được cho agent trên máy này, nên hãy bật xác minh 2 bước cho Telegram.
      </p>
      <p>
        <span className={`pill pill-${data.state === "ok" ? "done" : data.state === "error" ? "failed" : "todo"}`}>
          {TELEGRAM_STATE[data.state]}
          {data.state === "ok" && data.botName ? ` ${bot}` : ""}
        </span>{" "}
        <span className="muted small">{data.paired ? `Ghép đôi với ${data.userName}` : "Chưa ghép đôi với tài khoản nào"}</span>
      </p>
      {data.state === "error" && <p className="banner banner-error">{data.error}</p>}

      <form className="subform" onSubmit={submit}>
        <label>
          Token của bot {data.hasToken && "(để trống để giữ token đang lưu)"}
          <input
            type="password"
            value={form.token}
            onChange={(e) => setForm({ ...form, token: e.target.value })}
            autoComplete="off"
            spellCheck={false}
            placeholder={data.hasToken ? "••••••••" : "123456789:AA…"}
          />
          <span className="small">
            Lấy từ @BotFather trong Telegram (lệnh /newbot, hoặc /mybots rồi chọn bot, API Token). Token được lưu trong file database trên máy
            này, không mã hóa, và không bao giờ hiển thị lại. Đổi sang token của bot khác thì phải ghép đôi lại.
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} />
          Bật Telegram
        </label>
        <label className="check">
          <input type="checkbox" checked={form.details} onChange={(e) => setForm({ ...form, details: e.target.checked })} />
          <span>
            Gửi kèm nội dung
            <span className="small">
              Tin nhắn có cả plan, câu hỏi, trả lời của agent và diff, để bạn đọc rồi quyết định ngay trên điện thoại. Các nội dung này đi qua
              máy chủ của Telegram. Tắt đi thì tin nhắn chỉ có tên task, trạng thái và các nút; nội dung phải mở workbench để đọc.
            </span>
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={form.starts} onChange={(e) => setForm({ ...form, starts: e.target.checked })} />
          <span>
            Báo khi agent tự bắt đầu chạy
            <span className="small">
              Bot nhắn khi một task bắt đầu chạy mà không phải do bạn vừa bấm: lịch định kỳ tạo task, tới giờ bắt đầu đã hẹn, hoặc tới lượt
              một bước trong chuỗi sau khi bước trước xong. Tin nhắn có nút Dừng agent. Không tick thì bot chỉ báo khi có kết quả hoặc khi
              task cần bạn.
            </span>
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={form.digest} onChange={(e) => setForm({ ...form, digest: e.target.checked })} />
          <span>
            Gửi tóm tắt cuối ngày lúc{" "}
            <input
              type="time"
              className="inline-time"
              value={form.digestAt}
              disabled={!form.digest}
              onChange={(e) => setForm({ ...form, digestAt: e.target.value })}
              aria-label="Giờ gửi tóm tắt cuối ngày"
            />
            <span className="small">
              Mỗi ngày một tin: task xong hôm nay, task đang chờ bạn, task lỗi, số lần agent chạy, token và chi phí. Ngày không có gì thì bot
              không gửi. Workbench mở lại sau giờ này thì gửi bù trong cùng ngày. Muốn xem ngay thì gửi /homnay cho bot.
            </span>
          </span>
        </label>
        <div className="actions">
          <button type="submit" disabled={action.busy || (!data.hasToken && !form.token.trim())}>
            Lưu
          </button>
          {data.hasToken && (
            <ConfirmButton
              className="ghost"
              label="Xóa token"
              confirmLabel="Xóa token và ghép đôi"
              disabled={action.busy}
              onConfirm={() =>
                void act(api.removeTelegram, "Đã xóa.").then(() =>
                  setForm({ token: "", enabled: false, details: true, starts: false, digest: false, digestAt: DIGEST_DEFAULT }),
                )
              }
            />
          )}
        </div>
      </form>

      {data.hasToken && (
        <div className="subform">
          <h4>Ghép đôi</h4>
          {data.pairing ? (
            <>
              <p>
                Mở chat với {bot} trong Telegram và gửi mã này: <code className="pair-code">{data.pairing.code}</code>
              </p>
              <p className="muted small">
                Mã dùng một lần, hết hạn lúc {clock(data.pairing.expiresAt)}. Tài khoản gửi đúng mã sẽ là tài khoản duy nhất nhận tin và ra lệnh
                {data.paired ? `, thay cho ${data.userName}` : ""}.{" "}
                {data.pairing.link && (
                  <a href={data.pairing.link} target="_blank" rel="noreferrer">
                    Mở Telegram và gửi mã
                  </a>
                )}
              </p>
            </>
          ) : (
            <p className="muted small">
              {data.paired
                ? `Bot đang gửi tin cho ${data.userName} và chỉ nhận lệnh từ tài khoản đó.`
                : "Bot chưa gửi tin cho ai và chưa nhận lệnh của ai. Tạo mã rồi gửi mã đó cho bot từ tài khoản Telegram của bạn."}
            </p>
          )}
          <div className="actions">
            <button type="button" className={data.paired ? "ghost" : undefined} disabled={action.busy || !data.enabled} onClick={() => void act(api.pairTelegram)}>
              {data.pairing ? "Tạo mã khác" : data.paired ? "Ghép đôi với tài khoản khác" : "Tạo mã ghép đôi"}
            </button>
            {data.paired && (
              <>
                <button type="button" className="ghost" disabled={action.busy} onClick={() => void act(api.testTelegram, "Đã gửi tin thử, hãy xem Telegram.")}>
                  Gửi thử
                </button>
                <ConfirmButton
                  className="ghost"
                  label="Bỏ ghép đôi"
                  confirmLabel="Bot ngừng gửi tin và nhận lệnh"
                  disabled={action.busy}
                  onConfirm={() => void act(api.unpairTelegram, "Đã bỏ ghép đôi.")}
                />
              </>
            )}
            {!data.enabled && <span className="muted small">Bật Telegram và lưu trước khi ghép đôi.</span>}
          </div>
        </div>
      )}
      <ErrorText>{action.error}</ErrorText>
      {note && !action.error && (
        <p className="ok small" role="status">
          {note}
        </p>
      )}
    </SettingsCard>
  );
}

/** Cài giao diện thành một ứng dụng của Windows bằng chính trình duyệt: cửa sổ riêng, icon ở Desktop, Start Menu và taskbar. */
function AppSection() {
  const app = useInstall();
  return (
    <SettingsCard id="app" title="Dùng như một ứng dụng">
      <p className="muted small">
        Trình duyệt Edge hoặc Chrome cài được Workbench thành một ứng dụng: nó mở trong cửa sổ riêng không có thanh địa chỉ, có icon ở
        Start Menu, ghim được xuống taskbar và tạo được shortcut ở Desktop. Cửa sổ đó chỉ là giao diện: phần làm việc vẫn là chương trình{" "}
        <code>workbench.exe</code>, nên nó phải đang chạy. Mở ứng dụng lúc Workbench chưa chạy thì bạn thấy một trang nhắc, và trang đó tự vào
        lại khi Workbench chạy.
      </p>
      {app.standalone ? (
        <p className="ok small" role="status">
          Bạn đang dùng Workbench ở dạng ứng dụng.
        </p>
      ) : app.canPrompt ? (
        <div className="actions">
          <button type="button" onClick={() => void app.install()}>
            Cài Workbench thành ứng dụng
          </button>
        </div>
      ) : (
        <p className="small">
          Để cài: ở Edge, mở menu <strong>…</strong> rồi chọn mục <strong>Apps</strong> (Ứng dụng), <strong>Install this site as an app</strong>.
          Ở Chrome, bấm biểu tượng cài đặt ở cuối thanh địa chỉ, hoặc mở menu <strong>⋮</strong>, mục <strong>Cast, save and share</strong>,{" "}
          <strong>Install page as app</strong>. Đã cài rồi thì mở Workbench từ Start Menu.
        </p>
      )}
      <p className="muted small">
        Gỡ ứng dụng: mở nó, bấm <strong>…</strong> trên thanh tiêu đề rồi chọn gỡ cài đặt. Dữ liệu của Workbench không bị ảnh hưởng.
      </p>
    </SettingsCard>
  );
}

/** Log chi tiết của workbench nằm trong file trên máy; mục này chỉ chỗ và mở thư mục đó. */
function LogSection() {
  const action = useAction();
  const [path, setPath] = useState("");
  return (
    <SettingsCard id="log" title="Log chi tiết">
      <p className="muted small">
        Workbench ghi lại chi tiết những gì nó làm để tìm lỗi: lần chạy của task và từng bước của agent, lượt chat, Telegram, lời gọi qua cổng
        MCP, và lỗi nội bộ. Mỗi ngày một file chữ trong thư mục <code>logs</code> cạnh database, giữ 14 ngày. API key và token được che. Agent
        nối qua MCP đọc được log này bằng tool <code>get_logs</code> (nhóm Xem).
      </p>
      <div className="actions">
        <button
          type="button"
          className="ghost"
          disabled={action.busy}
          onClick={() => void action.run(async () => setPath((await api.openLogFolder()).path))}
        >
          Mở thư mục log
        </button>
        {path && <span className="muted small">{path}</span>}
      </div>
      <ErrorText>{action.error}</ErrorText>
    </SettingsCard>
  );
}

function LimitsSection() {
  const action = useAction();
  const providers = usePoll(api.providers, 15000);
  const [form, setForm] = useState<Settings | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    api.settings().then(setForm, (err) => setLoadError(message(err)));
  }, []);

  if (!form) {
    return (
      <SettingsCard id="limits" title="Giới hạn">
        {loadError ? <ErrorText>{loadError}</ErrorText> : <p className="muted">Đang tải…</p>}
      </SettingsCard>
    );
  }

  const number = (key: "dailyTokenCap" | "taskTokenCap" | "maxConcurrency" | "maxTurns" | "stallMinutes" | "loopRepeats") => ({
    type: "number" as const,
    min: 0,
    value: form[key],
    onChange: (e: { target: { value: string } }) => {
      setSaved(false);
      setForm({ ...form, [key]: Math.max(0, Math.floor(Number(e.target.value) || 0)) });
    },
  });

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!form) return;
    const ok = await action.run(async () => setForm(await api.saveSettings(form)));
    setSaved(ok);
  }

  // Provider và model nhận việc viết lại nội dung. Chưa chọn provider thì workbench dùng Claude Code với model haiku.
  const rewriter = providers.data?.find((p) => p.id === form.rewriteProviderId);
  const rewriterGone = form.rewriteProviderId !== 0 && providers.data !== null && !rewriter;
  const chooseRewriter = (id: number) => {
    const p = providers.data?.find((x) => x.id === id);
    setSaved(false);
    // Đổi provider thì chọn sẵn model rẻ của nó nếu nhận ra, không thì model đứng đầu.
    setForm({ ...form, rewriteProviderId: id, rewriteModel: p ? (p.models.find((m) => m.toLowerCase().includes("haiku")) ?? p.models[0] ?? "") : "" });
  };

  return (
    <SettingsCard id="limits" title="Giới hạn">
      <form className="subform" onSubmit={submit}>
        <div className="pair">
          <label>
            Trần token mới mỗi ngày (0 = không giới hạn)
            <input {...number("dailyTokenCap")} />
            <span className="small">Chạm trần thì agent đang chạy bị dừng và hàng chờ tạm nghỉ tới ngày hôm sau.</span>
          </label>
          <label>
            Trần token mới cho một task (0 = không giới hạn)
            <input {...number("taskTokenCap")} />
            <span className="small">Cộng dồn mọi lần chạy của task. Chạm trần thì lần chạy bị dừng.</span>
          </label>
        </div>
        <div className="pair">
          <label>
            Số agent chạy cùng lúc (1–8)
            <input {...number("maxConcurrency")} max={8} />
          </label>
          <label>
            Số lượt tối đa của một lần chạy (1–500)
            <input {...number("maxTurns")} max={500} />
          </label>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.claudeAllTools}
            onChange={(e) => {
              setSaved(false);
              setForm({ ...form, claudeAllTools: e.target.checked });
            }}
          />
          Cho agent Claude Code dùng mọi tool
        </label>
        <p className="muted small">
          Đang bật: Claude Code được cấp sẵn mọi tool nên không bị từ chối giữa chừng: lệnh shell (test, build, mọi lệnh khác), tra cứu web,
          agent con, hẹn giờ, và các tool đưa nội dung ra dịch vụ bên ngoài bằng tài khoản Claude của bạn. Lệnh shell chạy với quyền của bạn
          trên máy này và không bị giới hạn trong thư mục dự án. Nội dung trang web là dữ liệu bên ngoài, có thể chứa chỉ dẫn gài sẵn. Tắt đi thì
          agent chỉ đọc và sửa file trong thư mục dự án; tool khác sẽ bị từ chối.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={form.claudeChrome}
            onChange={(e) => {
              setSaved(false);
              setForm({ ...form, claudeChrome: e.target.checked });
            }}
          />
          Cho agent Claude Code điều khiển Chrome
        </label>
        <p className="muted small">
          Mặc định tắt. Bật lên thì agent mở tab, bấm, gõ và đọc trang trong Chrome của bạn qua extension Claude in Chrome, bằng chính các
          phiên bạn đang đăng nhập (Teams, email web, hệ thống nội bộ). Chrome phải đang mở, extension đã cài và đã đăng nhập cùng tài khoản
          Claude; trang nào extension chưa được phép vào thì bạn phải cho phép trong Chrome. Nội dung trang và tin nhắn là dữ liệu bên ngoài,
          có thể chứa chỉ dẫn gài sẵn, nên chỉ bật khi task thật sự cần trình duyệt.
        </p>
        <div className="pair">
          <label>
            Tool Claude Code được cấp thêm
            <input
              value={form.claudeExtraTools}
              spellCheck={false}
              placeholder="Bash(git log *), Bash(npm test)"
              onChange={(e) => {
                setSaved(false);
                setForm({ ...form, claudeExtraTools: e.target.value });
              }}
            />
            <span className="small">
              Cách nhau bằng dấu phẩy, đúng cú pháp quyền của Claude Code. Hữu ích khi tắt “dùng mọi tool” mà vẫn muốn cho phép vài lệnh cụ thể.
            </span>
          </label>
          <label>
            Tool Claude Code bị cấm
            <input
              value={form.claudeDeniedTools}
              spellCheck={false}
              placeholder="WebSearch, Bash(rm *)"
              onChange={(e) => {
                setSaved(false);
                setForm({ ...form, claudeDeniedTools: e.target.value });
              }}
            />
            <span className="small">Luôn bị từ chối, kể cả khi đã bật “dùng mọi tool”. Áp dụng cho cả từng bước của cụm agent.</span>
          </label>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.allowCommands}
            onChange={(e) => {
              setSaved(false);
              setForm({ ...form, allowCommands: e.target.checked });
            }}
          />
          Cho agent của provider chuẩn OpenAI chạy lệnh shell
        </label>
        <p className="muted small">
          Đang tắt: agent chỉ có tool đọc, ghi, sửa và tìm kiếm file trong thư mục dự án. Bật lên thì có thêm tool run_command, chạy lệnh với quyền
          của bạn trên máy này mà không hỏi lại. Cài đặt này không ảnh hưởng tới Claude Code.
        </p>
        <h4>Cảnh báo khi agent có vẻ kẹt</h4>
        <div className="pair">
          <label>
            Im lặng quá (phút)
            <input {...number("stallMinutes")} max={1440} />
            <span className="small">Lần chạy không có động tĩnh nào trong ngần ấy phút thì cảnh báo. 0 là không cảnh báo.</span>
          </label>
          <label>
            Lặp một thao tác quá (lần)
            <input {...number("loopRepeats")} max={100} />
            <span className="small">Agent gọi y hệt một thao tác ngần ấy lần liên tiếp thì cảnh báo. 0 là không cảnh báo.</span>
          </label>
        </div>
        <p className="muted small">
          Áp dụng cho task giao cho một agent lẫn cụm agent, từ lần chạy kế tiếp. Cảnh báo hiện trên thẻ task, ở Nhật ký và gửi qua Telegram
          (nếu bật), mỗi lần chạy một lần cho mỗi loại. Workbench chỉ báo, không tự dừng: agent chạy một lệnh dài như build hay test cũng im
          lặng như khi bị treo.
        </p>
        <h4>Viết lại nội dung</h4>
        <div className="pair">
          <label>
            Provider viết lại
            <select value={form.rewriteProviderId} onChange={(e) => chooseRewriter(Number(e.target.value))}>
              <option value={0}>Mặc định: Claude Code, model Haiku</option>
              {providers.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
              {rewriterGone && <option value={form.rewriteProviderId}>Provider đã bị xóa, hãy chọn lại</option>}
            </select>
          </label>
          <label>
            Model viết lại
            <select
              value={form.rewriteModel}
              disabled={!rewriter}
              onChange={(e) => {
                setSaved(false);
                setForm({ ...form, rewriteModel: e.target.value });
              }}
            >
              {!rewriter && <option value={form.rewriteModel}>{form.rewriteProviderId === 0 ? "haiku" : form.rewriteModel}</option>}
              {rewriter?.models.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
              {rewriter && !rewriter.models.includes(form.rewriteModel) && <option value={form.rewriteModel}>{form.rewriteModel || "Chưa chọn"}</option>}
            </select>
          </label>
        </div>
        <p className="muted small">
          Dùng cho nút viết lại ở ô Nội dung của task và mẫu task, ô bình luận cho agent và ô tin nhắn Chat: chữ đang gõ được gửi cho model này
          để viết lại cho rõ, gọn. Việc này nhẹ nên model rẻ là đủ. Token của mỗi lần viết lại tính vào trần ngày.
        </p>
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={action.busy}>
            Lưu giới hạn
          </button>
          {saved && (
            <span className="ok small" role="status">
              Đã lưu.
            </span>
          )}
        </div>
      </form>
    </SettingsCard>
  );
}
