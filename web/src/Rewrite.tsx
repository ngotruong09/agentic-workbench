import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { Icon, message } from "./ui";

/**
 * Nút nhỏ đặt cạnh một ô nhập: gửi chữ đang gõ cho model chọn ở Cài đặt để viết lại cho rõ, gọn, rồi ghi đè lên ô.
 * Ngay sau khi ghi đè, nút đổi thành "lấy lại bản cũ"; sửa tiếp nội dung thì nút trở lại như đầu.
 * onBusy báo cho nơi dùng biết đang chờ model, để khóa ô nhập trong lúc đó. Lỗi hiện thành một ô nổi cạnh nút, không
 * đẩy các thứ khác trên trang.
 */
export function RewriteButton(props: {
  value: string;
  onChange: (text: string) => void;
  disabled?: boolean;
  onBusy?: (busy: boolean) => void;
  /** Lời báo lỗi hiện phía trên nút thay vì phía dưới, cho ô nhập nằm sát đáy màn hình. */
  above?: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [undo, setUndo] = useState<{ before: string; after: string } | null>(null);
  // Giá trị mới nhất của ô và việc nút còn trên trang hay không, đọc được sau khi model trả lời.
  const latest = useRef(props.value);
  latest.current = props.value;
  const alive = useRef(true);
  const onBusy = useRef(props.onBusy);
  onBusy.current = props.onBusy;
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      onBusy.current?.(false);
    };
  }, []);
  useEffect(() => {
    if (!error) return;
    const timer = window.setTimeout(() => setError(""), 12000);
    return () => window.clearTimeout(timer);
  }, [error]);

  const canUndo = undo !== null && undo.after === props.value;
  const empty = props.value.trim() === "";

  async function rewrite() {
    const sent = props.value;
    setBusy(true);
    setError("");
    onBusy.current?.(true);
    try {
      const res = await api.rewrite(sent);
      if (!alive.current) return;
      if (latest.current !== sent) {
        // Ô đã đổi trong lúc chờ (ví dụ bấm một câu nhắc nhanh): không ghi đè lên phần vừa đổi.
        setError("Nội dung đã đổi trong lúc chờ nên bản viết lại không được ghi vào. Bấm lại nếu vẫn muốn viết lại.");
        return;
      }
      props.onChange(res.text);
      setUndo({ before: sent, after: res.text });
    } catch (err) {
      if (alive.current) setError(message(err));
    } finally {
      if (alive.current) {
        setBusy(false);
        onBusy.current?.(false);
      }
    }
  }

  const label = busy ? "Đang viết lại nội dung" : canUndo ? "Lấy lại nội dung trước khi viết lại" : "Viết lại nội dung cho rõ, gọn";
  const title = busy
    ? "Đang viết lại…"
    : canUndo
      ? "Lấy lại nội dung trước khi viết lại"
      : empty
        ? "Gõ nội dung trước rồi mới viết lại được."
        : "Viết lại cho rõ, gọn, dễ hiểu. Bản viết lại thay cho nội dung đang có; bấm lại nút này ngay sau đó để lấy lại bản cũ. Nội dung được gửi tới model chọn ở Cài đặt.";
  return (
    <span className="rewrite">
      <button
        type="button"
        className={`ghost icon-btn rewrite-btn${busy ? " rewrite-busy" : ""}`}
        disabled={props.disabled || busy || (empty && !canUndo)}
        aria-label={label}
        title={title}
        onClick={() => {
          if (canUndo && undo) {
            props.onChange(undo.before);
            setUndo(null);
            setError("");
          } else {
            void rewrite();
          }
        }}
      >
        <Icon name={busy ? "spinner" : canUndo ? "undo" : "spark"} size={15} />
      </button>
      {error && (
        <span className={props.above ? "rewrite-error rewrite-error-above" : "rewrite-error"} role="alert" onClick={() => setError("")} title="Bấm để đóng">
          {error}
        </span>
      )}
    </span>
  );
}
