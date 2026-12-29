import { useEffect, useState } from "react";
import { Icon, message } from "./ui";

/**
 * Nút icon nhỏ mở phiên làm việc Claude Code (của một task hoặc một phiên chat) trong VS Code trên máy.
 * open gọi workbench: nó mở thư mục của phiên bằng VS Code rồi bảo tiện ích Claude Code mở lại đúng phiên đó.
 */
export function OpenSession({ open, disabled, why }: { open: () => Promise<{ path: string }>; disabled?: boolean; why?: string }) {
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    if (!note) return;
    const timer = window.setTimeout(() => setNote(null), 12000);
    return () => window.clearTimeout(timer);
  }, [note]);
  const run = () => {
    setBusy(true);
    setNote(null);
    open()
      .then(
        (r) =>
          setNote({
            ok: true,
            text: `Đã gửi sang VS Code (thư mục ${r.path}). Phiên hiện ra sau vài giây; nếu VS Code mở một cuộc trò chuyện trống thì bấm lại.`,
          }),
        (err) => setNote({ ok: false, text: message(err) }),
      )
      .finally(() => setBusy(false));
  };
  const label = "Mở phiên này trong VS Code";
  return (
    <span className="open-session">
      <button type="button" className="ghost icon-btn" disabled={disabled || busy} title={disabled && why ? why : label} aria-label={label} onClick={run}>
        <Icon name="code" size={15} />
      </button>
      {busy && (
        <span className="muted small" role="status">
          Đang mở VS Code…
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
