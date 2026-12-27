import { useCallback, useState } from "react";
import { api, type BulkDeleteResult } from "./api";
import { ConfirmButton, ErrorText, num, useAction } from "./ui";

/** Các task đang được tick chọn trên bảng Task hoặc trang Danh sách. */
export function useSelection() {
  const [ids, setIds] = useState<ReadonlySet<number>>(new Set());
  /** Chọn (on) hoặc bỏ chọn một nhóm task. */
  const set = useCallback((list: number[], on: boolean) => {
    setIds((prev) => {
      const next = new Set(prev);
      for (const id of list) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }, []);
  const clear = useCallback(() => setIds(new Set()), []);
  return { ids, set, clear };
}

/** Bỏ dấu tiếng Việt và viết thường, để gõ "nghien cuu" vẫn tìm ra "Nghiên cứu". */
export function fold(text: string) {
  return text
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[đĐ]/g, "d")
    .toLowerCase();
}

/** Thanh hiện khi có task được chọn: xóa hết một lần (hỏi lại trước khi xóa) hoặc bỏ chọn. */
export function BulkDeleteBar(props: { ids: number[]; onClear: () => void; onDone: (result: BulkDeleteResult) => void }) {
  const { ids } = props;
  const action = useAction();
  if (ids.length === 0) return null;
  const remove = () =>
    action.run(async () => {
      props.onDone(await api.deleteTasks(ids));
    });
  return (
    <div className="bulk-bar" role="region" aria-label="Task đang chọn">
      <strong>Đã chọn {num(ids.length)} task</strong>
      <ConfirmButton
        className="ghost"
        label={`Xóa ${num(ids.length)} task`}
        confirmLabel={`Xóa hẳn ${num(ids.length)} task`}
        onConfirm={() => void remove()}
        disabled={action.busy}
      />
      <button type="button" className="ghost" onClick={props.onClear} disabled={action.busy}>
        Bỏ chọn
      </button>
      <span className="muted small">Chỉ xóa được task chưa từng chạy và không có task khác đang chờ nó. Task không xóa được sẽ được báo lại.</span>
      <ErrorText>{action.error}</ErrorText>
    </div>
  );
}

/** Kết quả của lần xóa nhiều task: xóa được bao nhiêu, task nào còn lại và vì sao. */
export function BulkDeleteReport(props: { result: BulkDeleteResult | null; onClose: () => void }) {
  const { result } = props;
  if (!result) return null;
  const failed = result.failed;
  return (
    <div className={failed.length > 0 ? "banner banner-warn bulk-report" : "banner banner-info bulk-report"} role="status">
      <p>
        {result.deleted.length > 0 ? `Đã xóa ${num(result.deleted.length)} task.` : "Chưa xóa task nào."}
        {failed.length > 0 && ` ${num(failed.length)} task không xóa được:`}{" "}
        <button type="button" className="link" onClick={props.onClose}>
          Ẩn
        </button>
      </p>
      {failed.length > 0 && (
        <ul>
          {failed.map((f) => (
            <li key={f.id}>
              {f.title ? (
                <a href={`#/tasks/${f.id}`}>
                  #{f.id} {f.title}
                </a>
              ) : (
                `#${f.id}`
              )}
              : {f.reason}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
