import { useEffect, useState } from "react";
import { Icon, message } from "./ui";

/**
 * Nút icon nhỏ mở phiên làm việc Claude Code (của một task hoặc một phiên chat) để đọc và gõ tiếp.
 * open gọi workbench: nó mở một cửa sổ lệnh ở thư mục của phiên và chạy `claude --resume` với mã phiên đó.
 */
export function OpenSession({
  open,
  disabled,
  why,
  onNote,
}: {
  open: () => Promise<{ path: string }>;
  disabled?: boolean;
  why?: string;
  /** Có thì lời báo được đưa ra ngoài (ví dụ dòng thông báo của bảng task) thay vì hiện cạnh nút; nút cũng nhỏ lại cho vừa thẻ. */
  onNote?: (ok: boolean, text: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    if (!note) return;
    const timer = window.setTimeout(() => setNote(null), 12000);
    return () => window.clearTimeout(timer);
  }, [note]);
  const tell = (ok: boolean, text: string) => (onNote ? onNote(ok, text) : setNote({ ok, text }));
  const run = () => {
    setBusy(true);
    setNote(null);
    open()
      .then(
        (r) => tell(true, `Đã mở một cửa sổ lệnh ở thư mục ${r.path}, Claude Code đang nối lại phiên này trong đó.`),
        (err) => tell(false, message(err)),
      )
      .finally(() => setBusy(false));
  };
  const label = "Mở phiên này bằng Claude Code trong một cửa sổ lệnh";
  const button = (
    <button
      type="button"
      className={onNote ? "ghost icon-btn open-session-small" : "ghost icon-btn"}
      disabled={disabled || busy}
      title={disabled && why ? why : busy ? "Đang mở cửa sổ lệnh…" : label}
      aria-label={label}
      onClick={run}
    >
      <Icon name="terminal" size={onNote ? 14 : 16} />
    </button>
  );
  if (onNote) return button;
  return (
    <span className="open-session">
      {button}
      {busy && (
        <span className="muted small" role="status">
          Đang mở cửa sổ lệnh…
        </span>
      )}
      {note && (
        <span className={note.ok ? "muted small" : "error small"} role="status">
          {note.text}
        </span>
      )}
    </span>
  );
}
