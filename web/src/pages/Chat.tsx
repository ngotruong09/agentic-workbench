import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type Chat, type ChatFile, type ChatMessage, type McpServer, type Project, type Provider, type ToolPick } from "../api";
import { ToolChooser, pickFor, pickLabel, setPick } from "../McpTools";
import { ConfirmButton, ErrorText, Icon, PRIORITY_LABELS, dueTime, message, money, num, toggle, useAction, usePoll, useSavedFlag, useStored, when } from "../ui";

/** Trùng với giới hạn của backend, để báo ngay mà không phải gửi cả file lên. */
const MAX_FILES = 10;
const MAX_FILE_BYTES = 10 * 1024 * 1024;
const IMAGE = /\.(png|jpe?g|gif|webp)$/i;

type Attachment = ChatFile & { size: number; preview?: string };

function readAttachment(file: File, name: string) {
  return new Promise<Attachment>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error(`Không đọc được file ${name} trên máy.`));
    reader.onload = () => {
      const url = String(reader.result);
      resolve({ name, data: url.split(",")[1] ?? "", size: file.size, preview: file.type.startsWith("image/") ? url : undefined });
    };
    reader.readAsDataURL(file);
  });
}

const chatTitle = (c: Pick<Chat, "title" | "id">) => c.title || `Phiên #${c.id}`;

/** Số phiên thanh bên tải lúc đầu, và số phiên thêm vào mỗi lần bấm "Hiện thêm". */
const CHAT_STEP = 30;

export default function ChatPage({ id }: { id: number | null }) {
  // Thanh bên chỉ tải các phiên vừa hoạt động nhất; phiên cũ hơn hiện ra khi bấm "Hiện thêm".
  const [shown, setShown] = useState(CHAT_STEP);
  const chats = usePoll(() => api.chats(shown), 5000, [shown]);
  // Giữ danh sách vừa xem trong lúc tải thêm, để thanh bên không nháy về trống.
  const lastChats = useRef<{ chats: Chat[]; total: number } | null>(null);
  if (chats.data) lastChats.current = chats.data;
  const list = chats.data ?? lastChats.current;
  const rest = list ? list.total - list.chats.length : 0;
  const providers = usePoll(api.providers, 30000);
  const projects = usePoll(api.projects, 30000);
  const mcpServers = usePoll(api.mcpServers, 30000);
  // Khung danh sách phiên thu gọn được thành một dải hẹp, để cuộc trò chuyện rộng hơn; lựa chọn được nhớ cho lần sau.
  const [mini, toggleMini] = useSavedFlag("workbench.chatSideMini");
  const live = list?.chats.filter((c) => c.status === "running").length ?? 0;

  return (
    <div className={mini ? "chat chat-mini" : "chat"}>
      <aside className="chat-side" aria-label="Các phiên chat">
        <div className="chat-side-head">
          <a className="chat-new" href="#/chat" aria-current={id === null ? "page" : undefined} title={mini ? "Phiên mới" : undefined}>
            <Icon name="plus" size={16} />
            <span className="chat-new-label">Phiên mới</span>
          </a>
          <button
            type="button"
            className="ghost chat-side-toggle"
            onClick={toggleMini}
            aria-expanded={!mini}
            aria-controls="chat-sessions"
            aria-label={mini ? "Mở danh sách phiên" : "Thu gọn danh sách phiên"}
            title={mini ? "Mở danh sách phiên" : "Thu gọn danh sách phiên"}
          >
            <Icon name="back" size={16} />
          </button>
        </div>
        {mini && live > 0 && (
          <span className="chat-side-live" title={`${live} phiên đang trả lời`}>
            <span className="dot dot-live" aria-hidden="true" />
            <span aria-label={`${live} phiên đang trả lời`}>{live}</span>
          </span>
        )}
        <ErrorText>{chats.error}</ErrorText>
        <ul className="chat-sessions" id="chat-sessions">
          {list?.chats.map((c) => (
            <li key={c.id}>
              <a href={`#/chat/${c.id}`} aria-current={c.id === id ? "page" : undefined}>
                <span className="chat-session-title">
                  {c.status === "running" && <span className="dot dot-live" aria-label="đang trả lời" />}
                  {chatTitle(c)}
                </span>
                <span className="chat-session-meta">
                  {c.providerName}
                  {c.model && ` · ${c.model}`}
                  {c.projectName && ` · ${c.projectName}`}
                </span>
              </a>
            </li>
          ))}
          {list?.chats.length === 0 && <li className="muted small chat-empty">Chưa có phiên nào.</li>}
          {rest > 0 && (
            <li className="chat-more">
              <button type="button" className="ghost" onClick={() => setShown(list!.chats.length + CHAT_STEP)}>
                Hiện thêm {Math.min(CHAT_STEP, rest)} phiên
              </button>
              <span className="muted small">còn {num(rest)} phiên cũ hơn</span>
            </li>
          )}
        </ul>
      </aside>
      {id === null ? (
        <NewChat
          providers={providers.data ?? []}
          projects={projects.data ?? []}
          mcpServers={mcpServers.data ?? []}
          onServers={() => void mcpServers.reload()}
          onCreated={() => void chats.reload()}
        />
      ) : (
        <Conversation
          key={id}
          id={id}
          providers={providers.data ?? []}
          mcpServers={mcpServers.data ?? []}
          onServers={() => void mcpServers.reload()}
          onChanged={() => void chats.reload()}
        />
      )}
    </div>
  );
}

/**
 * Ô tick các MCP server cho một phiên chat: workbench đứng đầu, rồi tới các server bạn khai báo, kèm lời nhắc khi có
 * server được chọn. Dưới mỗi server đang tick là phần chọn tool của nó. own = false: phiên không chạy bằng Claude Code
 * nên không nối được server bạn khai báo. apply = true: phần chọn tool chỉ được gửi đi khi bấm "Áp dụng".
 */
function McpPicker(props: {
  workbench: boolean;
  onWorkbench: (on: boolean) => void;
  own: boolean;
  servers: McpServer[];
  value: number[];
  tools: ToolPick;
  disabled?: boolean;
  apply?: boolean;
  onChange: (ids: number[]) => void;
  onTools: (tools: ToolPick) => void;
  /** Danh sách tool của một server vừa được lấy lại: tải lại danh sách server. */
  onServers: () => void;
}) {
  const { value } = props;
  const servers = props.own ? props.servers : [];
  return (
    <>
      <div className="checks">
        <label className="check">
          <input type="checkbox" checked={props.workbench} disabled={props.disabled} onChange={(e) => props.onWorkbench(e.target.checked)} />
          <span>
            workbench
            <span className="small">
              Xem và làm việc với task, project, lịch… của workbench, theo các nhóm tool đang bật ở Cài đặt.
            </span>
          </span>
        </label>
        {servers.map((m) => (
          <div key={m.id} className="mcp-row">
            <label className="check">
              <input
                type="checkbox"
                checked={value.includes(m.id)}
                disabled={props.disabled}
                onChange={(e) => props.onChange(toggle(value, m.id, e.target.checked))}
              />
              <span>
                {m.name}
                <span className="small path">{m.kind === "stdio" ? [m.command, ...m.args].join(" ") : m.url}</span>
              </span>
            </label>
            {value.includes(m.id) && (
              <ToolChooser
                server={m}
                chosen={props.tools[m.id]}
                disabled={props.disabled}
                apply={props.apply}
                onChange={(names) => props.onTools(setPick(props.tools, m.id, names))}
                onLoaded={props.onServers}
              />
            )}
          </div>
        ))}
      </div>
      {!props.own ? (
        <p className="muted small">MCP server bạn khai báo chỉ dùng được khi phiên chat chạy bằng Claude Code.</p>
      ) : (
        servers.length === 0 && (
          <p className="muted small">
            Chưa khai báo MCP server nào khác. Thêm ở <a href="#/settings">Cài đặt</a>.
          </p>
        )
      )}
      {servers.some((m) => value.includes(m.id)) && (
        <p className="banner banner-warn small chat-mcp-warn">
          Agent trong Chat không sửa file hay chạy lệnh, nhưng dùng được các tool bạn để lại của MCP server đã tick, kể cả tool làm thay đổi hệ
          thống thật. Nếu chỉ cần tra cứu, hãy bấm "Chọn tool" để bỏ các tool làm thay đổi, hoặc cấp cho server đó tài khoản chỉ xem.
        </p>
      )}
    </>
  );
}

function NewChat(props: { providers: Provider[]; projects: Project[]; mcpServers: McpServer[]; onServers: () => void; onCreated: () => void }) {
  const { providers, projects, mcpServers } = props;
  const [pref, setPref] = useStored("workbench.chatNew", { providerId: 0, model: "", effort: "", projectId: 0 });
  /** MCP server không được nhớ sang phiên sau: mỗi phiên mở ra với workbench tick sẵn, các server khác bạn tự tick lại. */
  const [workbench, setWorkbench] = useState(true);
  const [mcpIds, setMcpIds] = useState<number[]>([]);
  const [mcpTools, setMcpTools] = useState<ToolPick>({});
  const action = useAction();
  const provider = providers.find((p) => p.id === pref.providerId) ?? providers[0];
  const byClaude = provider?.kind === "claude_cli";
  const model = provider && (provider.models.includes(pref.model) ? pref.model : (provider.models[0] ?? pref.model));
  /** Mức effort chỉ có với Claude Code, và chỉ khi Cài đặt có khai báo các mức. Mức đầu là mặc định. */
  const efforts = byClaude ? (provider?.efforts ?? []) : [];
  const effort = efforts.includes(pref.effort ?? "") ? pref.effort : (efforts[0] ?? "");
  const projectId = projects.some((p) => p.id === pref.projectId) ? pref.projectId : 0;

  const create = () =>
    action.run(async () => {
      if (!provider) return;
      const chosen = byClaude ? mcpIds.filter((id) => mcpServers.some((m) => m.id === id)) : [];
      const chat = await api.createChat({
        providerId: provider.id,
        model: model ?? "",
        effort,
        projectId,
        workbenchMcp: workbench,
        mcpIds: chosen,
        mcpTools: pickFor(chosen, mcpTools),
      });
      props.onCreated();
      window.location.hash = `#/chat/${chat.id}`;
    });

  return (
    <section className="chat-main chat-start">
      <form
        className="card chat-start-form"
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <h2>Phiên chat mới</h2>
        <p className="muted">
          Trò chuyện với agent để làm rõ công việc, đính kèm file và ảnh làm ngữ cảnh, rồi nhờ agent chốt danh sách task. Agent trong phiên chat không
          sửa file hay chạy lệnh; khi ô workbench bên dưới được tick, nó xem được project, task và các dữ liệu khác của workbench, và tạo, sửa, cho
          chạy, dừng task khi bạn yêu cầu.
        </p>
        <label>
          Agent
          <select value={provider?.id ?? 0} onChange={(e) => setPref((v) => ({ ...v, providerId: Number(e.target.value), model: "", effort: "" }))}>
            {providers.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        {provider && provider.models.length > 0 ? (
          <label>
            Model
            <select value={model} onChange={(e) => setPref((v) => ({ ...v, providerId: provider.id, model: e.target.value }))}>
              {provider.models.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
        ) : (
          <label>
            Model
            <input value={pref.model} onChange={(e) => setPref((v) => ({ ...v, model: e.target.value }))} placeholder="Để trống là model mặc định" />
          </label>
        )}
        {efforts.length > 0 && (
          <label>
            Effort
            <select value={effort} onChange={(e) => setPref((v) => ({ ...v, effort: e.target.value }))}>
              {efforts.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
            <span className="small">Mức suy nghĩ của agent: mức cao trả lời kỹ hơn nhưng chậm và tốn token hơn.</span>
          </label>
        )}
        <label>
          Project (tùy chọn)
          <select value={projectId} onChange={(e) => setPref((v) => ({ ...v, projectId: Number(e.target.value) }))}>
            <option value={0}>Không gắn project</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <p className="muted small">
          Gắn project thì agent đọc được code trong thư mục của project đó. Agent và project giữ nguyên suốt phiên; model, effort và MCP server đổi được
          giữa chừng.
        </p>
        <fieldset className="pick">
          <legend>MCP server được dùng</legend>
          <McpPicker
            workbench={workbench}
            onWorkbench={setWorkbench}
            own={byClaude}
            servers={mcpServers}
            value={mcpIds}
            tools={mcpTools}
            onChange={setMcpIds}
            onTools={setMcpTools}
            onServers={props.onServers}
          />
        </fieldset>
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={!provider || action.busy}>
            {action.busy ? "Đang tạo…" : "Bắt đầu chat"}
          </button>
        </div>
      </form>
    </section>
  );
}

/** Tải phiên và tin nhắn, rồi chỉ tải phần mới: nhanh trong lúc agent đang trả lời, thưa hơn khi phiên rảnh. */
function useChatFeed(id: number) {
  const [chat, setChat] = useState<Chat | null>(null);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [error, setError] = useState<string | null>(null);
  const last = useRef(0);
  const alive = useRef(true);

  const reload = useCallback(async () => {
    try {
      const d = await api.chat(id, last.current);
      if (!alive.current) return;
      setChat(d.chat);
      if (d.messages.length > 0) {
        last.current = Math.max(last.current, d.messages[d.messages.length - 1].id);
        // Hai lần tải chồng nhau có thể cùng mang về một tin nhắn.
        setMessages((prev) => [...prev, ...d.messages.filter((m) => !prev.some((p) => p.id === m.id))]);
      }
      setError(null);
    } catch (err) {
      if (alive.current) setError(message(err));
    }
  }, [id]);

  const running = chat?.status === "running";
  useEffect(() => {
    alive.current = true;
    void reload();
    const timer = window.setInterval(() => {
      if (!document.hidden) void reload();
    }, running ? 1000 : 5000);
    return () => {
      alive.current = false;
      window.clearInterval(timer);
    };
  }, [reload, running]);

  return { chat, setChat, messages, error, reload };
}

/** Các bước làm việc liền nhau của agent (gọi tool, kết quả, thông tin hệ thống) gộp thành một khối thu gọn được. */
type Item = { type: "message"; m: ChatMessage } | { type: "steps"; key: number; steps: ChatMessage[] };

function group(messages: ChatMessage[]): Item[] {
  const out: Item[] = [];
  for (const m of messages) {
    if (m.kind === "tool" || m.kind === "tool_result" || m.kind === "system") {
      const prev = out[out.length - 1];
      if (prev?.type === "steps") prev.steps.push(m);
      else out.push({ type: "steps", key: m.id, steps: [m] });
    } else {
      out.push({ type: "message", m });
    }
  }
  return out;
}

/** Nút trên đầu phiên cho biết phiên đang nối MCP server nào, bấm vào để tick hoặc bỏ. Thay đổi có hiệu lực từ tin nhắn sau. */
function ChatMcp(props: {
  chat: Chat;
  servers: McpServer[];
  busy: boolean;
  onWorkbench: (on: boolean) => void;
  onChange: (ids: number[]) => void;
  onTools: (tools: ToolPick) => void;
  onServers: () => void;
}) {
  const { chat, servers } = props;
  const box = useRef<HTMLDetailsElement>(null);
  /** Nút nằm sát mép phải thì bảng chọn mở về bên trái, để không tràn khỏi cửa sổ. */
  const [end, setEnd] = useState(false);
  // Bấm ra ngoài hoặc nhấn Esc thì đóng bảng chọn.
  useEffect(() => {
    const close = (e: Event) => {
      const el = box.current;
      if (!el?.open) return;
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !el.contains(e.target as Node)) el.open = false;
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, []);
  const own = chat.providerKind === "claude_cli";
  // Server đã bị xóa ở Cài đặt thì không còn được nối, nên không tính.
  const chosen = own ? servers.filter((m) => chat.mcpIds.includes(m.id)) : [];
  // Tick nhiều server thì nút chỉ hiện hai tên đầu và số còn lại, để đầu phiên không dài ra; rê chuột vào thấy đủ tên.
  const names = [...(chat.workbenchMcp ? ["workbench"] : []), ...chosen.map((m) => m.name)];
  const label = names.length === 0 ? "chưa chọn" : names.slice(0, 2).join(", ") + (names.length > 2 ? ` +${names.length - 2}` : "");
  /** Server nào đang được chọn riêng tool, để rê chuột vào nút là thấy. */
  const picked = chosen.filter((m) => chat.mcpTools[m.id]).map((m) => `${m.name}: ${pickLabel(m, chat.mcpTools[m.id])}`);
  return (
    <details
      className={end ? "chat-mcp chat-mcp-end" : "chat-mcp"}
      ref={box}
      onToggle={(e) => {
        const el = e.currentTarget;
        const page = document.documentElement.clientWidth;
        if (el.open) setEnd(el.getBoundingClientRect().left + Math.min(380, page * 0.8) > page - 12);
      }}
    >
      <summary
        title={
          (names.length > 2 ? `Đang nối: ${names.join(", ")}. ` : "") +
          (picked.length > 0 ? `Chọn riêng tool: ${picked.join("; ")}. ` : "") +
          "MCP server của phiên này. Bấm để chọn."
        }
      >
        MCP: {label}
        {picked.length > 0 && " (chọn riêng tool)"}
      </summary>
      <div className="chat-mcp-panel">
        <McpPicker
          workbench={chat.workbenchMcp}
          onWorkbench={props.onWorkbench}
          own={own}
          servers={servers}
          value={chosen.map((m) => m.id)}
          tools={chat.mcpTools}
          disabled={props.busy}
          apply
          onChange={props.onChange}
          onTools={props.onTools}
          onServers={props.onServers}
        />
        <p className="muted small">Thay đổi có hiệu lực từ tin nhắn sau.</p>
      </div>
    </details>
  );
}

function Conversation(props: { id: number; providers: Provider[]; mcpServers: McpServer[]; onServers: () => void; onChanged: () => void }) {
  const { id, providers, mcpServers, onChanged } = props;
  const feed = useChatFeed(id);
  const { chat, messages } = feed;
  const action = useAction();
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const [renaming, setRenaming] = useState<string | null>(null);
  /** Lượt đang chạy là lượt tóm gọn bạn vừa bấm, không phải một câu trả lời. */
  const [compacting, setCompacting] = useState(false);

  // Giữ khung chat ở cuối khi có tin mới, trừ khi bạn đã cuộn lên đọc phần trước.
  useEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [messages.length, chat?.status]);

  // Danh sách phiên bên trái cập nhật ngay khi agent bắt đầu hoặc xong lượt trả lời.
  const status = chat?.status;
  const changed = useRef(onChanged);
  changed.current = onChanged;
  useEffect(() => {
    if (status) changed.current();
    if (status === "idle") setCompacting(false);
  }, [status]);

  const items = useMemo(() => group(messages), [messages]);
  /** Task đã tạo từ từng danh sách đề xuất: id tin nhắn chứa danh sách -> số thứ tự task -> id task. */
  const createdBy = useMemo(() => {
    const map = new Map<number, Map<number, number>>();
    for (const m of messages) {
      if (!m.created) continue;
      const lines = map.get(m.created.messageId) ?? new Map<number, number>();
      for (const t of m.created.tasks) lines.set(t.line, t.id);
      map.set(m.created.messageId, lines);
    }
    return map;
  }, [messages]);

  if (feed.error && !chat) {
    return (
      <section className="chat-main">
        <ErrorText>{feed.error}</ErrorText>
      </section>
    );
  }
  if (!chat) {
    return (
      <section className="chat-main">
        <p className="muted">Đang tải…</p>
      </section>
    );
  }

  const running = chat.status === "running";
  const provider = providers.find((p) => p.id === chat.providerId);
  const gone = chat.providerId === null || (chat.projectId === null && chat.projectName !== "");
  const patch = (p: { title?: string; model?: string; effort?: string; workbenchMcp?: boolean; mcpIds?: number[]; mcpTools?: ToolPick }) =>
    action.run(async () => {
      feed.setChat(await api.updateChat(id, p));
      onChanged();
    });
  const remove = () =>
    action.run(async () => {
      await api.deleteChat(id);
      onChanged();
      window.location.hash = "#/chat";
    });
  const compact = async () => {
    setCompacting(true);
    const ok = await action.run(async () => {
      feed.setChat(await api.compactChat(id));
      pinned.current = true;
    });
    if (!ok) setCompacting(false);
  };
  const full = chat.contextLimit > 0 ? Math.min(100, Math.max(1, Math.round((chat.contextTokens / chat.contextLimit) * 100))) : 0;
  const send = (input: { text: string; files: ChatFile[]; finalize?: boolean }) =>
    action.run(async () => {
      await api.sendChat(id, input);
      pinned.current = true;
      await feed.reload();
      onChanged();
    });

  return (
    <section className="chat-main">
      <header className="chat-head">
        {renaming === null ? (
          <h2>
            {chatTitle(chat)}
            <button type="button" className="link small" onClick={() => setRenaming(chat.title)}>
              Đổi tên
            </button>
          </h2>
        ) : (
          <form
            className="chat-rename"
            onSubmit={(e) => {
              e.preventDefault();
              void patch({ title: renaming }).then(() => setRenaming(null));
            }}
          >
            <input autoFocus value={renaming} maxLength={200} onChange={(e) => setRenaming(e.target.value)} aria-label="Tên phiên" />
            <button type="submit">Lưu</button>
            <button type="button" className="ghost" onClick={() => setRenaming(null)}>
              Thôi
            </button>
          </form>
        )}
        <div className="chat-meta">
          <span>{chat.providerName}</span>
          {provider && provider.models.length > 0 ? (
            <label className="inline">
              Model
              <select value={chat.model} onChange={(e) => void patch({ model: e.target.value })}>
                {!provider.models.includes(chat.model) && <option value={chat.model}>{chat.model}</option>}
                {provider.models.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            chat.model && <span>{chat.model}</span>
          )}
          {provider?.kind === "claude_cli" && provider.efforts.length > 0 && (
            <label className="inline" title="Mức suy nghĩ của agent. Đổi thì có hiệu lực từ tin nhắn sau.">
              Effort
              <select value={chat.effort || provider.efforts[0]} onChange={(e) => void patch({ effort: e.target.value })}>
                {chat.effort && !provider.efforts.includes(chat.effort) && <option value={chat.effort}>{chat.effort}</option>}
                {provider.efforts.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          )}
          <span>{chat.projectName ? `Project ${chat.projectName}` : "Không gắn project"}</span>
          {!gone && (
            <ChatMcp
              chat={chat}
              servers={mcpServers}
              busy={action.busy}
              onWorkbench={(on) => void patch({ workbenchMcp: on })}
              onChange={(ids) => void patch({ mcpIds: ids })}
              onTools={(tools) => void patch({ mcpTools: tools })}
              onServers={props.onServers}
            />
          )}
          <span title="Token mới (vào + ra) của cả phiên, tính vào trần ngày">
            {num(chat.tokens)} token{chat.cost > 0 && ` · ${money(chat.cost)} USD`}
          </span>
          {chat.contextTokens > 0 && (
            <span
              className={full >= 70 ? "chat-context chat-context-high" : "chat-context"}
              title={
                `Agent đang mang theo khoảng ${num(chat.contextTokens)}` +
                (chat.contextLimit > 0 ? ` / ${num(chat.contextLimit)} token` : " token") +
                " của cuộc trò chuyện. Gần đầy thì phần cũ được tự tóm gọn."
              }
            >
              Ngữ cảnh {full > 0 ? `${full}%` : `${num(chat.contextTokens)} token`}
            </span>
          )}
          <div className="chat-actions">
            <button
              type="button"
              className="ghost"
              onClick={() => void compact()}
              disabled={running || action.busy || gone || !chat.hasSession}
              title="Nhờ agent tóm tắt phần trò chuyện cũ để phiên còn chỗ đi tiếp. Tin nhắn trên trang vẫn giữ nguyên. Tốn một lần gọi model."
            >
              Tóm gọn
            </button>
            <ConfirmButton className="ghost" label="Xóa phiên" confirmLabel="Xóa hẳn phiên này" onConfirm={() => void remove()} disabled={running} />
          </div>
        </div>
      </header>

      <div
        className="chat-scroll"
        ref={scroller}
        onScroll={(e) => {
          const el = e.currentTarget;
          pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
        }}
      >
        {messages.length === 0 && !running && (
          <p className="muted chat-hint">Hãy mô tả việc bạn đang cần làm. Bạn có thể đính kèm file, kéo thả hoặc dán ảnh vào ô bên dưới.</p>
        )}
        {items.map((item) =>
          item.type === "steps" ? (
            <Steps key={`s${item.key}`} steps={item.steps} live={running && item === items[items.length - 1]} />
          ) : (
            <Bubble key={item.m.id} chat={chat} m={item.m} created={createdBy.get(item.m.id)} onCreated={() => void feed.reload()} />
          ),
        )}
        {running && (
          <p className="chat-typing" role="status">
            <span className="dot dot-live" aria-hidden="true" />
            {compacting ? "Agent đang tóm gọn phần trò chuyện cũ…" : "Agent đang trả lời…"}
          </p>
        )}
      </div>

      <ErrorText>{action.error ?? feed.error}</ErrorText>
      {gone ? (
        <p className="banner banner-warn chat-gone">
          {chat.providerId === null ? "Provider" : "Project"} của phiên này đã bị xóa nên không nhắn tiếp được. Bạn vẫn đọc lại được nội dung; hãy mở
          phiên mới để chat tiếp.
        </p>
      ) : (
        <Composer
          chat={chat}
          busy={action.busy}
          hasTalk={messages.some((m) => m.kind === "text")}
          onSend={send}
          onStop={() => void action.run(() => api.stopChat(id))}
        />
      )}
    </section>
  );
}

function Steps({ steps, live }: { steps: ChatMessage[]; live: boolean }) {
  const tools = steps.filter((s) => s.kind === "tool");
  const latest = tools[tools.length - 1]?.content.split(" ")[0];
  return (
    <details className="chat-steps">
      <summary>
        {tools.length > 0 ? `Agent ${live ? "đang làm" : "đã làm"} ${tools.length} bước` : "Thông tin phiên"}
        {live && latest && ` · ${latest}`}
      </summary>
      <ol>
        {steps.map((s) => (
          <li key={s.id} className={`chat-step chat-step-${s.kind}`}>
            {s.content}
          </li>
        ))}
      </ol>
    </details>
  );
}

function Bubble(props: { chat: Chat; m: ChatMessage; created?: Map<number, number>; onCreated: () => void }) {
  const { chat, m } = props;
  if (m.kind === "error") {
    return (
      <p className="chat-error" role="alert">
        {m.content}
      </p>
    );
  }
  if (m.kind === "compact") {
    const cut = m.content.indexOf("\n\n");
    const notice = cut < 0 ? m.content : m.content.slice(0, cut);
    const summary = cut < 0 ? "" : m.content.slice(cut + 2).trim();
    return (
      <div className="chat-compact">
        <p>
          <strong>{notice}</strong> Tin nhắn phía trên vẫn còn để bạn đọc lại; từ đây agent chỉ mang theo bản tóm tắt của phần đó.
        </p>
        {summary && (
          <details>
            <summary>Xem bản tóm tắt agent đang giữ</summary>
            <pre>{summary}</pre>
          </details>
        )}
      </div>
    );
  }
  if (m.kind === "tasks_created") {
    return (
      <p className="banner banner-info chat-created">
        <Icon name="check" size={16} />
        <span>
          Đã tạo {m.created?.tasks.length ?? 0} task ở cột Cần làm:{" "}
          {m.created?.tasks.map((t, i) => (
            <span key={t.id}>
              {i > 0 && ", "}
              <a href={`#/tasks/${t.id}`}>
                #{t.id} {t.title}
              </a>
            </span>
          ))}
        </span>
      </p>
    );
  }
  if (m.kind === "user") {
    return (
      <div className="chat-msg chat-user">
        {m.content && <p className="chat-text">{m.content}</p>}
        {m.files.length > 0 && (
          <ul className="chat-files">
            {m.files.map((name) => (
              <li key={name}>
                <a href={api.chatFileUrl(chat.id, name)} target="_blank" rel="noreferrer" title={name}>
                  {IMAGE.test(name) ? <img src={api.chatFileUrl(chat.id, name)} alt={name} loading="lazy" /> : <Icon name="clip" size={14} />}
                  <span>{name}</span>
                </a>
              </li>
            ))}
          </ul>
        )}
        <time className="chat-time">{when(m.createdAt)}</time>
      </div>
    );
  }
  return (
    <div className="chat-msg chat-agent">
      {m.content && <Markdown text={m.content} />}
      {m.proposal && <Proposal chat={chat} m={m} created={props.created} onCreated={props.onCreated} />}
      <time className="chat-time">{when(m.createdAt)}</time>
    </div>
  );
}

const dueText = (dueDate: string) => {
  const at = dueTime(dueDate);
  if (!at) return "";
  return dueDate.includes("T") ? when(at.toISOString()) : at.toLocaleDateString("vi-VN");
};

/** Danh sách task agent đề xuất: bạn chọn task muốn tạo rồi xác nhận. Task đã tạo thì không tạo lại được. */
function Proposal(props: { chat: Chat; m: ChatMessage; created?: Map<number, number>; onCreated: () => void }) {
  const p = props.m.proposal!;
  const created = props.created ?? new Map<number, number>();
  const action = useAction();
  const open = p.rows.filter((r) => r.errors.length === 0 && !created.has(r.line));
  const [skipped, setSkipped] = useState<number[]>([]);
  const picked = open.filter((r) => !skipped.includes(r.line));
  const selfStart = picked.filter((r) => r.automated && r.startAt).length;

  if (p.error) return <p className="banner banner-warn chat-proposal-note">{p.error}</p>;
  return (
    <div className="chat-proposal">
      <p className="chat-proposal-head">
        <strong>Danh sách task đề xuất</strong>: {p.rows.length} task
        {p.invalid > 0 && (
          <>
            , <span className="error">{p.invalid} task còn lỗi</span>
          </>
        )}
        {created.size > 0 && `, đã tạo ${created.size}`}.
      </p>
      <div className="table-wrap import-table">
        <table className="grid">
          <thead>
            <tr>
              <th>
                <span className="sr-only">Chọn</span>
              </th>
              <th>Tiêu đề</th>
              <th>Người nhận</th>
              <th>Project</th>
              <th>Ưu tiên</th>
              <th>Giờ bắt đầu</th>
              <th>Hạn chót</th>
              <th>Skill</th>
              <th>Kiểm tra</th>
            </tr>
          </thead>
          <tbody>
            {p.rows.map((r) => {
              const taskId = created.get(r.line);
              const bad = r.errors.length > 0;
              return (
                <tr key={r.line}>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`Tạo task ${r.line}: ${r.title}`}
                      disabled={bad || taskId !== undefined || action.busy}
                      checked={!bad && taskId === undefined && !skipped.includes(r.line)}
                      onChange={(e) => setSkipped((s) => (e.target.checked ? s.filter((n) => n !== r.line) : [...s, r.line]))}
                    />
                  </td>
                  <td className="import-title">
                    {r.title || <span className="muted">(trống)</span>}
                    {r.prompt && <span className="chat-proposal-prompt">{r.prompt}</span>}
                    {r.backlog && r.backlog.length > 0 && <span className="chat-proposal-prompt">Từ backlog: mục {r.backlog.join(", ")}</span>}
                  </td>
                  <td>{r.assignee || <span className="muted">Chưa gán</span>}</td>
                  <td>{r.project}</td>
                  <td>{r.priority ? PRIORITY_LABELS[r.priority] : ""}</td>
                  <td className="nowrap">{r.startAt ? when(r.startAt) : ""}</td>
                  <td className="nowrap">{dueText(r.dueDate)}</td>
                  <td>{r.skills.join(", ")}</td>
                  <td className="import-check">
                    {taskId !== undefined ? (
                      <a href={`#/tasks/${taskId}`}>Đã tạo #{taskId}</a>
                    ) : bad ? (
                      r.errors.map((msg) => (
                        <span key={msg} className="error">
                          {msg}
                        </span>
                      ))
                    ) : (
                      <span className="ok">Hợp lệ</span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {p.invalid > 0 && <p className="muted small">Task còn lỗi không tạo được. Hãy nhắn agent sửa rồi đưa lại danh sách.</p>}
      {selfStart > 0 && <p className="muted small">{selfStart} task giao cho agent hoặc cụm agent có giờ bắt đầu: tới giờ đó task tự chạy.</p>}
      <ErrorText>{action.error}</ErrorText>
      {open.length > 0 && (
        <div className="actions">
          <button
            type="button"
            disabled={picked.length === 0 || action.busy}
            onClick={() =>
              void action.run(async () => {
                await api.createChatTasks(
                  props.chat.id,
                  props.m.id,
                  picked.map((r) => r.line),
                );
                props.onCreated();
              })
            }
          >
            {action.busy ? "Đang tạo…" : `Tạo ${picked.length} task`}
          </button>
          <span className="muted small">Task vào cột Cần làm và chưa chạy.</span>
        </div>
      )}
    </div>
  );
}

function Composer(props: {
  chat: Chat;
  busy: boolean;
  /** Agent đã trả lời ít nhất một lần: có nội dung để chốt thành task. */
  hasTalk: boolean;
  onSend: (input: { text: string; files: ChatFile[]; finalize?: boolean }) => Promise<boolean>;
  onStop: () => void;
}) {
  const { chat, busy } = props;
  const [text, setText] = useState("");
  const [files, setFileList] = useState<Attachment[]>([]);
  /** Bản mới nhất của danh sách file, đọc được ngay cả khi màn hình chưa kịp vẽ lại. */
  const pending = useRef<Attachment[]>([]);
  const setFiles = (next: Attachment[]) => {
    pending.current = next;
    setFileList(next);
  };
  const [problem, setProblem] = useState("");
  const [over, setOver] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const running = chat.status === "running";
  const textOnly = chat.providerKind === "openai";

  async function add(list: File[]) {
    const read: Attachment[] = [];
    let issue = "";
    for (const f of list) {
      // Ảnh dán từ clipboard thường không có tên riêng.
      const name = f.name && f.name !== "image.png" ? f.name : `anh-dan-${new Date().toLocaleTimeString("vi-VN", { hour12: false }).replace(/\D/g, "")}.${f.type.split("/")[1] || "png"}`;
      if (f.size > MAX_FILE_BYTES) {
        issue = `File ${name} lớn hơn 10 MB.`;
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
    if (next.length > MAX_FILES) issue = `Mỗi tin nhắn đính kèm tối đa ${MAX_FILES} file.`;
    setFiles(next.slice(0, MAX_FILES));
    setProblem(issue);
  }

  async function submit(finalize?: boolean) {
    if (busy || running) return;
    if (!finalize && text.trim() === "" && files.length === 0) return;
    const ok = await props.onSend({ text, files: files.map(({ name, data }) => ({ name, data })), finalize });
    if (ok) {
      setText("");
      setFiles([]);
      setProblem("");
    }
  }

  return (
    <form
      className={`chat-compose${over ? " chat-compose-over" : ""}`}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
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
      {files.length > 0 && (
        <ul className="chat-files chat-pending">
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
      <textarea
        value={text}
        rows={2}
        aria-label="Tin nhắn"
        placeholder={running ? "Agent đang trả lời…" : "Nhắn cho agent. Enter để gửi, Shift+Enter để xuống dòng."}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            void submit();
          }
        }}
        onPaste={(e) => {
          const pasted = [...e.clipboardData.files];
          if (pasted.length > 0) {
            e.preventDefault();
            void add(pasted);
          }
        }}
      />
      {problem && <p className="error small">{problem}</p>}
      <div className="chat-compose-bar">
        <input
          ref={picker}
          type="file"
          multiple
          className="sr-only"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            const list = [...(e.target.files ?? [])];
            e.target.value = "";
            void add(list);
          }}
        />
        <button type="button" className="ghost" disabled={running} onClick={() => picker.current?.click()} title="Đính kèm file; cũng có thể kéo thả hoặc dán ảnh vào ô nhập">
          <Icon name="clip" size={16} />
          Đính kèm
        </button>
        <span className="muted small chat-compose-note">
          {textOnly ? "Agent này chỉ nhận file chữ và Excel. " : "Nhận file chữ, ảnh, PDF, Excel. "}
          Nội dung và file được gửi tới {chat.providerName}: đừng đính kèm mật khẩu, khóa API hay dữ liệu cá nhân của người khác.
        </span>
        <button
          type="button"
          className="ghost"
          disabled={running || busy || !props.hasTalk}
          title="Gửi ngay chữ OK cho agent, khi agent hỏi bạn có đồng ý không. Phần đang gõ dở vẫn giữ nguyên."
          onClick={() => {
            // Trả lời nhanh: gửi riêng chữ OK, không đụng tới tin nhắn và file đang soạn dở.
            if (!busy && !running) void props.onSend({ text: "OK", files: [] });
          }}
        >
          OK
        </button>
        <button
          type="button"
          className="ghost"
          disabled={running || busy || !props.hasTalk}
          title="Nhờ agent tổng hợp cuộc trò chuyện thành danh sách task để bạn xem lại rồi tạo"
          onClick={() => void submit(true)}
        >
          <Icon name="check" size={16} />
          Chốt danh sách task
        </button>
        {running ? (
          <button type="button" className="danger" onClick={props.onStop}>
            <Icon name="stop" size={16} />
            Dừng
          </button>
        ) : (
          <button type="submit" disabled={busy || (text.trim() === "" && files.length === 0)}>
            <Icon name="send" size={16} />
            Gửi
          </button>
        )}
      </div>
    </form>
  );
}

/** Chữ trong dòng: `mã` và **đậm**. */
function inline(text: string): ReactNode[] {
  return text.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*)/g).map((part, i) => {
    if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
    if (part.length > 4 && part.startsWith("**") && part.endsWith("**")) return <strong key={i}>{part.slice(2, -2)}</strong>;
    return part;
  });
}

/** Các ô của một dòng bảng Markdown ("| a | b |"); null nếu dòng không phải dòng bảng. */
function tableCells(line: string): string[] | null {
  const t = line.trim();
  if (!t.startsWith("|") || t.length < 2) return null;
  return t
    .slice(1, t.endsWith("|") ? -1 : undefined)
    .split("|")
    .map((c) => c.trim());
}

/** Dòng ngăn giữa tên cột và dữ liệu của bảng: "|---|:--:|". */
const isTableRule = (cells: string[] | null) => !!cells && cells.length > 0 && cells.every((c) => /^:?-{2,}:?$/.test(c));

/**
 * Hiện lời của agent với phần Markdown hay gặp: khối mã, tiêu đề, danh sách, bảng, chữ đậm, mã trong dòng.
 * Mọi thứ đều thành phần tử React, không chèn HTML thô, nên nội dung agent viết không chạy được như mã của trang.
 */
function Markdown({ text }: { text: string }) {
  const out: ReactNode[] = [];
  const lines = text.replace(/\r/g, "").split("\n");
  let para: string[] = [];
  let list: { ordered: boolean; items: string[] } | null = null;
  const flush = () => {
    if (para.length > 0) {
      out.push(<p key={out.length}>{inline(para.join("\n"))}</p>);
      para = [];
    }
    if (list) {
      const items = list.items.map((item, i) => <li key={i}>{inline(item)}</li>);
      out.push(list.ordered ? <ol key={out.length}>{items}</ol> : <ul key={out.length}>{items}</ul>);
      list = null;
    }
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trimStart().startsWith("```")) {
      flush();
      const code: string[] = [];
      for (i++; i < lines.length && !lines[i].trimStart().startsWith("```"); i++) code.push(lines[i]);
      out.push(
        <pre key={out.length}>
          <code>{code.join("\n")}</code>
        </pre>,
      );
      continue;
    }
    const head = tableCells(line);
    if (head && isTableRule(tableCells(lines[i + 1] ?? ""))) {
      flush();
      const rows: string[][] = [];
      for (i += 2; i < lines.length; i++) {
        const cells = tableCells(lines[i]);
        if (!cells) break;
        rows.push(cells);
      }
      i--; // dòng vừa dừng lại chưa thuộc bảng: để vòng lặp xử lý tiếp
      out.push(
        <div key={out.length} className="chat-md-table">
          <table>
            <thead>
              <tr>
                {head.map((c, n) => (
                  <th key={n}>{inline(c)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((cells, r) => (
                <tr key={r}>
                  {head.map((_, n) => (
                    <td key={n}>{inline(cells[n] ?? "")}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }
    const heading = /^(#{1,4})\s+(.*)$/.exec(line);
    const bullet = /^\s*[-*•]\s+(.*)$/.exec(line);
    const numbered = /^\s*\d+[.)]\s+(.*)$/.exec(line);
    if (heading) {
      flush();
      out.push(<h4 key={out.length}>{inline(heading[2])}</h4>);
    } else if (bullet || numbered) {
      const ordered = !bullet;
      if (para.length > 0 || (list && list.ordered !== ordered)) flush();
      list ??= { ordered, items: [] };
      list.items.push((bullet ?? numbered)![1]);
    } else if (line.trim() === "") {
      flush();
    } else if (list && /^\s+\S/.test(line)) {
      list.items[list.items.length - 1] += "\n" + line.trim(); // dòng thụt vào nối tiếp mục đang viết
    } else {
      if (list) flush();
      para.push(line);
    }
  }
  flush();
  return <div className="chat-md">{out}</div>;
}
