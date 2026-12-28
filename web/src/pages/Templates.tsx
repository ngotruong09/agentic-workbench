import { useState } from "react";
import { api, type Task, type TaskTemplate } from "../api";
import { TaskDialog } from "../TaskDialog";
import { ConfirmButton, ErrorText, Icon, PRIORITY_LABELS, useAction, usePoll } from "../ui";

/** Trang mẫu task: soạn sẵn những task hay lặp lại, khi cần thì bấm một lần để có task mới. */
export default function TemplatesPage() {
  const templates = usePoll(api.taskTemplates, 15000);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);
  const action = useAction();
  /** Hộp thoại đang mở: mẫu mới (null) hoặc mẫu đang sửa. */
  const [dialog, setDialog] = useState<{ template: TaskTemplate | null } | null>(null);
  /** Task vừa tạo từ mẫu, để bạn mở xem ngay. */
  const [made, setMade] = useState<Task | null>(null);

  const create = (t: TaskTemplate) =>
    action.run(async () => {
      setMade(null);
      setMade(await api.createTaskFromTemplate(t.id));
    });
  const remove = (t: TaskTemplate) =>
    action.run(async () => {
      await api.deleteTaskTemplate(t.id);
      await templates.reload();
    });

  /** Người nhận của mẫu, viết như trên thẻ task. */
  const who = (t: TaskTemplate) => {
    if (t.assignee === "agent") {
      const p = providers.data?.find((x) => x.id === t.providerId);
      return p ? `Agent: ${p.name}${t.model ? ` · ${t.model}` : ""}` : "Agent đã bị xóa";
    }
    if (t.assignee === "crew") {
      const c = crews.data?.crews.find((x) => x.id === t.crewId);
      return c ? `Cụm: ${c.name}` : "Cụm agent đã bị xóa";
    }
    return t.assignee === "me" ? "Tôi" : "Chưa gán";
  };
  const project = (t: TaskTemplate) => {
    if (t.projectId === 0) return "Không có project";
    return projects.data?.find((x) => x.id === t.projectId)?.name ?? "Project đã bị xóa";
  };
  const options = (t: TaskTemplate) =>
    [
      t.planFirst && "duyệt plan trước",
      t.autoAccept && "tự nhận kết quả",
      t.skills.length > 0 && `skill: ${t.skills.join(", ")}${t.skillsRequired ? " (bắt buộc)" : ""}`,
      t.mcpIds.length > 0 && `${t.mcpIds.length} MCP server`,
    ].filter(Boolean);

  return (
    <>
      <div className="toolbar">
        <button type="button" onClick={() => setDialog({ template: null })}>
          <Icon name="plus" size={16} />
          Mẫu mới
        </button>
      </div>
      <p className="muted small">
        Bấm “Tạo task” là có ngay một task mới giống hệt mẫu ở cột Cần làm; task không tự chạy. Muốn đổi vài chỗ trước khi tạo thì mở “Task mới” ở trang
        Task rồi chọn “Dùng mẫu”. Một task có sẵn lưu được thành mẫu bằng nút “Lưu thành mẫu” trong trang của task đó.
      </p>
      {made && (
        <p className="banner banner-info" role="status">
          Đã tạo task #{made.id} “{made.title}” ở Cần làm. <a href={`#/tasks/${made.id}`}>Mở task</a>
        </p>
      )}
      <ErrorText>{action.error ?? templates.error}</ErrorText>
      {templates.data?.length === 0 && <p className="muted">Chưa có mẫu nào. Bấm “Mẫu mới” để soạn mẫu đầu tiên.</p>}
      <ul className="list">
        {templates.data?.map((t) => (
          <li key={t.id} className="row">
            <span className="row-top">
              <span className="row-title">{t.name}</span>
              {t.problem && <span className="pill pill-failed">Cần sửa</span>}
            </span>
            {t.title !== t.name && <span className="small">Task: {t.title}</span>}
            <span className="muted small">
              {[who(t), project(t), `Ưu tiên ${PRIORITY_LABELS[t.priority].toLowerCase()}`, ...options(t)].join(" · ")}
            </span>
            {t.prompt && <span className="prompt-preview">{t.prompt}</span>}
            {t.problem && <span className="banner banner-warn small">Mẫu chưa dùng được: {t.problem} Bấm Sửa để chọn lại.</span>}
            <span className="actions">
              <button type="button" disabled={action.busy || t.problem !== ""} onClick={() => void create(t)}>
                Tạo task
              </button>
              <button type="button" className="ghost" disabled={action.busy} onClick={() => setDialog({ template: t })}>
                Sửa
              </button>
              <ConfirmButton className="ghost" label="Xóa" confirmLabel="Xóa mẫu này" disabled={action.busy} onConfirm={() => void remove(t)} />
            </span>
          </li>
        ))}
      </ul>
      {dialog && (
        <TaskDialog
          key={dialog.template?.id ?? "new"}
          task={null}
          template={dialog.template ? { id: dialog.template.id, name: dialog.template.name, fields: dialog.template } : { id: null, name: "" }}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          onClose={() => setDialog(null)}
          onSaved={() => void templates.reload()}
        />
      )}
    </>
  );
}
