import { useState, type FormEvent } from "react";
import { api, type Skill } from "../api";
import { ListSearch, matching } from "../ListSearch";
import { ConfirmButton, ErrorText, useAction, usePoll } from "../ui";

const EMPTY = { name: "", description: "", body: "" };

export default function SkillsPage() {
  const skills = usePoll(api.skills, 15000);
  const action = useAction();
  const [editing, setEditing] = useState<Skill | "new" | null>(null);
  const [form, setForm] = useState(EMPTY);
  const [importing, setImporting] = useState(false);
  const [query, setQuery] = useState("");
  const all = skills.data ?? [];
  const shown = matching(all, query, (s) => `${s.name} ${s.description}`);

  async function open(target: Skill | "new") {
    action.setError(null);
    if (target === "new") {
      setForm(EMPTY);
      setEditing("new");
      return;
    }
    // Danh sách không kèm nội dung hướng dẫn nên phải đọc riêng skill cần sửa.
    await action.run(async () => {
      const full = await api.skill(target.name);
      setForm({ name: full.name, description: full.description, body: full.body });
      setEditing(full);
    });
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!editing) return;
    const ok = await action.run(() =>
      editing === "new" ? api.createSkill(form) : api.updateSkill(editing.name, { description: form.description, body: form.body }),
    );
    if (ok) {
      setEditing(null);
      void skills.reload();
    }
  }

  const set = (key: keyof typeof EMPTY) => (e: { target: { value: string } }) => setForm((f) => ({ ...f, [key]: e.target.value }));

  return (
    <div className="stack">
      <section className="card" aria-labelledby="skills-heading">
        <h3 id="skills-heading">Skill đang có ({skills.data?.length ?? 0})</h3>
        <p className="muted small">
          Khi một task chọn skill, agent Claude Code nhận skill đó đúng dạng skill của Claude Code (thư mục có SKILL.md và các file đi kèm) trong
          lúc chạy, rồi workbench gỡ ra khi chạy xong. Agent của provider chuẩn OpenAI không có cơ chế skill nên nhận nội dung hướng dẫn ngay
          trong đề bài; file đi kèm của skill thì không dùng được.
        </p>
        <ErrorText>{skills.error}</ErrorText>
        <ListSearch
          query={query}
          onChange={setQuery}
          shown={shown.length}
          total={all.length}
          label="Tìm skill theo tên hoặc mô tả"
          hint="Gõ một phần tên hoặc mô tả. Gõ không dấu cũng được."
        />
        <ul className="list list-scroll">
          {shown.map((s) => (
            <li key={s.name} className="row">
              <span className="row-top">
                <span className="row-title path">{s.name}</span>
                {s.files.length > 0 && <span className="pill">{s.files.length} file đi kèm</span>}
              </span>
              <span className="muted small">{s.description || "Chưa có mô tả."}</span>
              <span className="actions">
                <button type="button" className="ghost" disabled={action.busy} onClick={() => void open(s)}>
                  Sửa
                </button>
                <ConfirmButton
                  className="ghost"
                  label="Xóa"
                  confirmLabel={s.files.length > 0 ? "Xóa skill và các file đi kèm" : "Xóa skill"}
                  disabled={action.busy}
                  onConfirm={() => void action.run(() => api.deleteSkill(s.name)).then(() => skills.reload())}
                />
              </span>
            </li>
          ))}
        </ul>
        {all.length > 0 && shown.length === 0 && <p className="muted">Không có skill nào khớp với chữ đã gõ.</p>}
        {skills.data?.length === 0 && editing === null && <p className="muted">Thư viện chưa có skill nào. Thêm skill mới hoặc nhập skill bạn đã có trong Claude Code.</p>}
        {editing === null ? (
          <div className="actions">
            <button type="button" onClick={() => void open("new")}>
              Skill mới
            </button>
            <button type="button" className="ghost" onClick={() => setImporting(!importing)} aria-expanded={importing}>
              {importing ? "Đóng phần nhập" : "Nhập từ Claude Code"}
            </button>
          </div>
        ) : (
          <form className="subform" onSubmit={submit}>
            <h4>{editing === "new" ? "Skill mới" : `Sửa ${editing.name}`}</h4>
            {editing === "new" && (
              <label>
                Tên
                <input value={form.name} onChange={set("name")} maxLength={64} required spellCheck={false} placeholder="viet-api-hana" pattern="[a-z0-9][a-z0-9\-]*" />
                <span className="small">Chữ thường không dấu, số và dấu gạch ngang. Tên không đổi được sau khi tạo.</span>
              </label>
            )}
            <label>
              Mô tả
              <textarea value={form.description} onChange={set("description")} rows={2} maxLength={1000} required />
              <span className="small">
                Nói skill làm gì và khi nào nên dùng. Agent đọc mô tả này để tự quyết định có dùng skill hay không, nên hãy viết cụ thể.
              </span>
            </label>
            <label>
              Nội dung hướng dẫn
              <textarea value={form.body} onChange={set("body")} rows={16} required spellCheck={false} className="code-area" />
              <span className="small">Viết bằng Markdown: các bước làm, quy ước, ví dụ, lệnh cần chạy. Agent chỉ đọc phần này khi dùng skill.</span>
            </label>
            {editing !== "new" && editing.files.length > 0 && (
              <p className="muted small">
                File đi kèm (giữ nguyên khi lưu): <span className="path">{editing.files.join(", ")}</span>
              </p>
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
      </section>
      {importing && editing === null && <ImportSection onDone={() => void skills.reload()} />}
    </div>
  );
}

/** Nhập skill cá nhân của Claude Code trên máy này vào thư viện của workbench. */
function ImportSection({ onDone }: { onDone: () => void }) {
  const found = usePoll(api.skillImports, 60000);
  const action = useAction();
  const [picked, setPicked] = useState<string[]>([]);
  const [done, setDone] = useState("");
  const [query, setQuery] = useState("");
  const all = found.data?.skills ?? [];
  const shown = matching(all, query, (s) => `${s.name} ${s.description}`);

  async function run() {
    const names = picked;
    const ok = await action.run(() => api.importSkills(names));
    if (ok) {
      setDone(`Đã nhập ${names.length} skill: ${names.join(", ")}.`);
      setPicked([]);
      void found.reload();
      onDone();
    }
  }

  return (
    <section className="card" aria-labelledby="import-heading">
      <h3 id="import-heading">Nhập từ Claude Code</h3>
      <p className="muted small">
        Chép skill từ <span className="path">{found.data?.source ?? "thư mục skill của Claude Code"}</span> vào thư viện của workbench. Bản trong
        thư viện là bản sao riêng: sửa hay xóa ở đây không ảnh hưởng tới skill của Claude Code, và ngược lại. Nhập lại một skill đã có sẽ thay
        bản trong thư viện.
      </p>
      <ErrorText>{found.error}</ErrorText>
      {found.data?.skills.length === 0 && <p className="muted">Không tìm thấy skill nào ở thư mục trên.</p>}
      <ListSearch
        query={query}
        onChange={setQuery}
        shown={shown.length}
        total={all.length}
        label="Tìm skill theo tên hoặc mô tả"
        hint="Gõ một phần tên hoặc mô tả. Gõ không dấu cũng được."
      />
      {all.length > 0 && shown.length === 0 && <p className="muted">Không có skill nào khớp với chữ đã gõ.</p>}
      <div className="checks">
        {shown.map((s) => (
          <label key={s.name} className="check">
            <input
              type="checkbox"
              checked={picked.includes(s.name)}
              onChange={(e) => setPicked((prev) => (e.target.checked ? [...prev, s.name] : prev.filter((n) => n !== s.name)))}
            />
            <span>
              <span className="path">{s.name}</span>
              {s.imported && " (đã có trong thư viện, nhập lại sẽ thay)"}
              {s.files.length > 0 && ` · ${s.files.length} file đi kèm`}
              <span className="small">{s.description}</span>
            </span>
          </label>
        ))}
      </div>
      <ErrorText>{action.error}</ErrorText>
      <div className="actions">
        <button type="button" disabled={picked.length === 0 || action.busy} onClick={() => void run()}>
          {action.busy ? "Đang nhập…" : `Nhập ${picked.length > 0 ? `${picked.length} skill` : "skill đã chọn"}`}
        </button>
        {done && (
          <span className="ok small" role="status">
            {done}
          </span>
        )}
      </div>
    </section>
  );
}
