import { useEffect, useRef, useState } from "react";
import { api, type ImportResult } from "./api";
import { ErrorText, Icon, PRIORITY_LABELS, dueTime, num, useAction, when } from "./ui";

/** Trùng với giới hạn của backend, để báo ngay mà không phải gửi cả file lên. */
const MAX_BYTES = 5 * 1024 * 1024;

/** Đọc file thành base64: API chỉ nhận thay đổi dạng JSON nên file đi trong một trường chữ. */
function readBase64(file: File) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("Không đọc được file trên máy."));
    reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
    reader.readAsDataURL(file);
  });
}

const dueText = (dueDate: string) => {
  const at = dueTime(dueDate);
  if (!at) return "";
  return dueDate.includes("T") ? when(at.toISOString()) : at.toLocaleDateString("vi-VN");
};

/**
 * Hộp thoại nhập task từ file Excel: chọn file, xem trước từng dòng kèm lỗi, rồi mới tạo.
 * File còn dòng lỗi thì không tạo task nào: sửa file rồi chọn lại.
 */
export function ImportDialog(props: { onClose: () => void; onImported: (result: ImportResult) => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  const [file, setFile] = useState<{ name: string; data: string } | null>(null);
  const [preview, setPreview] = useState<ImportResult | null>(null);
  const [onlyBad, setOnlyBad] = useState(true);

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
  }, []);

  async function choose(picked: File | undefined) {
    if (!picked) return;
    setFile(null);
    setPreview(null);
    await action.run(async () => {
      if (picked.size > MAX_BYTES) throw new Error("File lớn hơn 5 MB.");
      const chosen = { name: picked.name, data: await readBase64(picked) };
      setPreview(await api.importTasks(chosen, true));
      setFile(chosen);
    });
  }

  async function create() {
    if (!file) return;
    let done: ImportResult | null = null;
    const ok = await action.run(async () => {
      done = await api.importTasks(file, false);
    });
    if (ok && done) {
      props.onImported(done);
      ref.current?.close();
    }
  }

  const bad = preview?.invalid ?? 0;
  const rows = preview ? (bad > 0 && onlyBad ? preview.rows.filter((r) => r.errors.length > 0) : preview.rows) : [];
  const selfStart = preview?.rows.filter((r) => r.automated && r.startAt && r.errors.length === 0).length ?? 0;

  return (
    <dialog ref={ref} className="dialog dialog-wide" aria-labelledby="import-dialog-heading" onClose={props.onClose}>
      <div className="dialog-form">
        <h2 id="import-dialog-heading">Nhập task từ Excel</h2>
        <p className="muted">
          Điền task vào file mẫu, mỗi dòng một task, rồi chọn file ở đây. Bạn sẽ xem trước từng dòng trước khi tạo. Task nhập vào nằm ở cột Cần làm và
          chưa chạy.
        </p>
        <div className="import-pick">
          <label className="file-pick">
            <Icon name="upload" size={16} />
            {file ? "Chọn file khác" : "Chọn file .xlsx"}
            <input
              type="file"
              className="sr-only"
              accept=".xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
              disabled={action.busy}
              onChange={(e) => {
                const picked = e.target.files?.[0];
                // Xóa lựa chọn để chọn lại đúng file đó (sau khi sửa) vẫn được đọc lại.
                e.target.value = "";
                void choose(picked);
              }}
            />
          </label>
          <a className="template-link" href={api.importTemplateUrl}>
            <Icon name="download" size={15} />
            Tải file mẫu
          </a>
          {action.busy && <span className="muted small">{file ? "Đang tạo task…" : "Đang đọc file…"}</span>}
        </div>
        <ErrorText>{action.error}</ErrorText>

        {preview && (
          <>
            <p role="status">
              <strong>{preview.file || "File đã chọn"}</strong>: {num(preview.rows.length)} dòng task,{" "}
              {bad > 0 ? (
                <>
                  <span className="error">{num(bad)} dòng lỗi</span>, {num(preview.valid)} dòng hợp lệ.
                </>
              ) : (
                <span className="ok">tất cả hợp lệ.</span>
              )}
            </p>
            {bad > 0 && <p className="banner banner-warn import-note">Chưa task nào được tạo. Hãy sửa các dòng lỗi trong file, lưu lại, rồi chọn lại file.</p>}
            {bad === 0 && selfStart > 0 && (
              <p className="banner banner-info import-note">
                {num(selfStart)} task giao cho agent hoặc cụm agent có giờ bắt đầu: tới giờ đó task tự chạy.
              </p>
            )}
            {preview.ignoredColumns.length > 0 && <p className="muted small">Các cột không nhập: {preview.ignoredColumns.join(", ")}.</p>}
            {bad > 0 && bad < preview.rows.length && (
              <label className="check">
                <input type="checkbox" checked={onlyBad} onChange={(e) => setOnlyBad(e.target.checked)} />
                Chỉ hiện dòng lỗi
              </label>
            )}
            <div className="table-wrap import-table">
              <table className="grid">
                <thead>
                  <tr>
                    <th>Dòng</th>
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
                  {rows.map((r) => (
                    <tr key={r.line}>
                      <td className="muted">{r.line}</td>
                      <td className="import-title" title={r.prompt || undefined}>
                        {r.title || <span className="muted">(trống)</span>}
                      </td>
                      <td>{r.assignee || <span className="muted">Chưa gán</span>}</td>
                      <td>{r.project}</td>
                      <td>{r.priority ? PRIORITY_LABELS[r.priority] : ""}</td>
                      <td className="nowrap">{r.startAt ? when(r.startAt) : ""}</td>
                      <td className="nowrap">{dueText(r.dueDate)}</td>
                      <td>{r.skills.join(", ")}</td>
                      <td className="import-check">
                        {r.errors.length === 0 ? (
                          <span className="ok">Hợp lệ</span>
                        ) : (
                          r.errors.map((msg) => (
                            <span key={msg} className="error">
                              {msg}
                            </span>
                          ))
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}

        <div className="actions">
          <button type="button" disabled={!file || !preview || bad > 0 || action.busy} onClick={() => void create()}>
            {preview && bad === 0 ? `Tạo ${num(preview.valid)} task` : "Tạo task"}
          </button>
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>
            Thôi
          </button>
        </div>
      </div>
    </dialog>
  );
}
