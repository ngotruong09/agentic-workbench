import { useState } from "react";
import { api, type McpServer, type ToolPick } from "./api";
import { ErrorText, toggle, useAction, when } from "./ui";

/** Phần chọn tool gửi lên máy chủ: chỉ giữ các server đang được tick. */
export function pickFor(ids: number[], pick: ToolPick): ToolPick {
  const out: ToolPick = {};
  for (const id of ids) {
    const names = pick[id];
    if (names) out[id] = names;
  }
  return out;
}

/** Đổi phần chọn tool của một server; names undefined nghĩa là trở về dùng mọi tool. */
export function setPick(pick: ToolPick, id: number, names: string[] | undefined): ToolPick {
  const out = { ...pick };
  if (names === undefined) delete out[id];
  else out[id] = names;
  return out;
}

/** Câu ngắn cho biết một server đang được dùng bao nhiêu tool. */
export function pickLabel(server: McpServer, chosen: string[] | undefined) {
  const total = server.tools.length;
  if (chosen === undefined) return total > 0 ? `Mọi tool (${total})` : "Mọi tool";
  return total > 0 ? `${chosen.length}/${Math.max(total, chosen.length)} tool` : `${chosen.length} tool`;
}

const same = (a: string[] | undefined, b: string[] | undefined) =>
  a === undefined || b === undefined ? a === b : a.length === b.length && a.every((x) => b.includes(x));

/**
 * Dòng chọn tool nằm dưới một MCP server đang được tick. Mặc định agent dùng mọi tool của server; bấm "Chọn tool" để
 * chỉ giữ lại vài tool, các tool còn lại không được đưa vào phiên của agent nên không tốn token.
 *
 * chosen undefined: mọi tool. apply = true: thay đổi chỉ được gửi đi khi bấm "Áp dụng" ở đầu dòng (dùng ở nơi lưu ngay từng thay
 * đổi, như phiên chat đang mở); không có apply thì mỗi lần tick gọi onChange luôn (dùng trong form có nút Lưu).
 */
export function ToolChooser(props: {
  server: McpServer;
  chosen: string[] | undefined;
  disabled?: boolean;
  apply?: boolean;
  onChange: (names: string[] | undefined) => void;
  /** Vừa lấy được danh sách tool mới của server: nơi giữ danh sách server nên cập nhật theo. */
  onLoaded: (server: McpServer) => void;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [onlyChosen, setOnlyChosen] = useState(false);
  /** Bản nháp khi apply = true; null: chưa sửa gì, đang theo giá trị đã lưu. */
  const [draft, setDraft] = useState<{ names: string[] | undefined } | null>(null);
  /** Danh sách tool vừa lấy về, dùng trong lúc chờ nơi giữ danh sách server cập nhật. */
  const [fresh, setFresh] = useState<McpServer | null>(null);
  const action = useAction();

  const server = fresh && (fresh.toolsAt ?? "") > (props.server.toolsAt ?? "") ? fresh : props.server;
  const tools = server.tools;
  const chosen = draft ? draft.names : props.chosen;
  const change = (names: string[] | undefined) => (props.apply ? setDraft({ names }) : props.onChange(names));

  const all = tools.map((t) => t.name);
  const isOn = (name: string) => chosen === undefined || chosen.includes(name);
  /** Tool đã chọn mà server không còn (hoặc chưa lấy lại danh sách): vẫn hiện để bạn bỏ đi được. */
  const stale = (chosen ?? []).filter((name) => !all.includes(name));
  const q = query.trim().toLowerCase();
  const shown = tools.filter(
    (t) => (!onlyChosen || isOn(t.name)) && (q === "" || t.name.toLowerCase().includes(q) || t.description.toLowerCase().includes(q)),
  );
  const filtered = q !== "" || onlyChosen;

  /** Tick đủ mọi tool thì coi như "mọi tool", để tool server thêm về sau cũng được dùng. */
  const tidy = (names: string[]) => (stale.length === 0 && all.length > 0 && all.every((n) => names.includes(n)) ? undefined : names);
  const flip = (name: string, on: boolean) => change(tidy(toggle(chosen ?? all, name, on)));
  const many = (on: boolean) => {
    const names = shown.map((t) => t.name);
    if (!filtered) return change(on ? undefined : []);
    const base = (chosen ?? all).filter((n) => !names.includes(n));
    change(tidy(on ? [...base, ...names] : base));
  };

  const load = () =>
    action.run(async () => {
      const m = await api.refreshMcpTools(server.id);
      setFresh(m);
      props.onLoaded(m);
    });

  const changed = draft !== null && !same(draft.names, props.chosen);
  const empty = chosen !== undefined && chosen.length === 0;

  return (
    <div className="tool-pick">
      <div className="tool-pick-head">
        <span className={chosen === undefined ? "muted small" : "small"}>{pickLabel(server, chosen)}</span>
        <button type="button" className="ghost small" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? "Thu gọn" : "Chọn tool"}
        </button>
        {props.apply && changed && (
          // Nằm ngay đầu để không phải cuộn hết danh sách tool mới thấy nút lưu.
          <span className="tool-pick-apply">
            <span className="muted small">Chưa áp dụng</span>
            <button type="button" className="ghost small" onClick={() => setDraft(null)}>
              Hủy
            </button>
            <button
              type="button"
              className="small"
              disabled={props.disabled || empty}
              onClick={() => {
                props.onChange(draft?.names);
                setDraft(null);
              }}
            >
              Áp dụng
            </button>
          </span>
        )}
      </div>
      {open && (
        <div className="tool-pick-body">
          {tools.length === 0 ? (
            <p className="muted small">
              Chưa có danh sách tool của server này.
              {server.kind === "stdio" ? " Workbench sẽ chạy lệnh của server để hỏi nó có những tool nào." : " Workbench sẽ nối tới server để hỏi nó có những tool nào."}
            </p>
          ) : (
            <>
              <p className="muted small">Agent chỉ thấy các tool được tick. Bỏ bớt tool không cần thì đỡ tốn token.</p>
              <div className="tool-pick-bar">
                {tools.length > 8 && (
                  <input type="search" placeholder="Tìm tool…" aria-label={`Tìm tool của ${server.name}`} value={query} onChange={(e) => setQuery(e.target.value)} />
                )}
                <label className="check small">
                  <input type="checkbox" checked={onlyChosen} onChange={(e) => setOnlyChosen(e.target.checked)} />
                  <span>Chỉ hiện tool đang chọn</span>
                </label>
                <button type="button" className="ghost small" disabled={props.disabled || shown.length === 0} onClick={() => many(true)}>
                  {filtered ? `Chọn ${shown.length} tool đang hiện` : "Chọn hết"}
                </button>
                <button type="button" className="ghost small" disabled={props.disabled || shown.length === 0} onClick={() => many(false)}>
                  {filtered ? `Bỏ ${shown.length} tool đang hiện` : "Bỏ hết"}
                </button>
              </div>
              <div className="tool-pick-list">
                {shown.map((t) => (
                  <label key={t.name} className="check">
                    <input type="checkbox" checked={isOn(t.name)} disabled={props.disabled} onChange={(e) => flip(t.name, e.target.checked)} />
                    <span>
                      <span className="path">{t.name}</span>
                      {t.description && (
                        <span className="small" title={t.description}>
                          {t.description}
                        </span>
                      )}
                    </span>
                  </label>
                ))}
                {shown.length === 0 && <p className="muted small">Không có tool nào khớp.</p>}
              </div>
            </>
          )}
          {stale.length > 0 && (
            <div className="tool-pick-stale">
              <p className="muted small">
                {tools.length === 0 ? "Tool đang chọn:" : "Tool đang chọn nhưng không còn trong danh sách của server:"}
              </p>
              {stale.map((name) => (
                <label key={name} className="check">
                  <input type="checkbox" checked disabled={props.disabled} onChange={() => change(tidy((chosen ?? []).filter((n) => n !== name)))} />
                  <span className="path">{name}</span>
                </label>
              ))}
            </div>
          )}
          {empty && <p className="banner banner-warn small">Chưa tick tool nào. Server không có tool nào thì coi như không được dùng.</p>}
          <ErrorText>{action.error}</ErrorText>
          <div className="tool-pick-foot">
            <button type="button" className="ghost small" disabled={action.busy} onClick={() => void load()}>
              {action.busy ? "Đang hỏi server…" : tools.length === 0 ? "Lấy danh sách tool" : "Tải lại danh sách"}
            </button>
            {server.toolsAt && <span className="muted small">Danh sách lấy lúc {when(server.toolsAt)}</span>}
          </div>
        </div>
      )}
    </div>
  );
}
