import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Priority, type Task, type TaskChain, type TaskChoice, type TaskTemplate } from "../api";
import { TaskDialog } from "../TaskDialog";
import { ChoiceFields, NO_CHOICE, UseChainDialog, UseTemplateDialog, choiceLabel, isEmpty, planLabel, stepPlan, type Lists } from "../TemplateUse";
import { ConfirmButton, ErrorText, Icon, PRIORITY_LABELS, Pager, useAction, usePoll, useStored, when } from "../ui";

type Tab = "templates" | "chains";
type TemplateSort = "name" | "title" | "who" | "project" | "priority" | "updated";
type ChainSort = "name" | "count" | "mode" | "updated";
type Dir = "asc" | "desc";

const TEMPLATE_COLUMNS: { key: TemplateSort; title: string }[] = [
  { key: "name", title: "Tên mẫu" },
  { key: "title", title: "Tiêu đề task" },
  { key: "who", title: "Người nhận" },
  { key: "project", title: "Project" },
  { key: "priority", title: "Ưu tiên" },
  { key: "updated", title: "Cập nhật" },
];

const CHAIN_COLUMNS: { key: ChainSort; title: string; numeric?: boolean }[] = [
  { key: "name", title: "Tên chuỗi" },
  { key: "count", title: "Số bước", numeric: true },
  { key: "mode", title: "Cách chạy" },
  { key: "updated", title: "Cập nhật" },
];

const PRIORITY_RANK: Record<Priority, number> = { high: 3, normal: 2, low: 1 };

/** Bộ lọc, cách sắp xếp và trang đang xem của từng lưới; cỡ trang dùng chung. */
const INITIAL = {
  tab: "templates" as Tab,
  pageSize: 20,
  templates: { q: "", sort: "name" as TemplateSort, dir: "asc" as Dir, page: 1 },
  chains: { q: "", sort: "name" as ChainSort, dir: "asc" as Dir, page: 1 },
};

/** Sắp xếp theo khóa: chữ theo thứ tự tiếng Việt, số theo giá trị. */
function sorted<T>(rows: T[], key: (row: T) => string | number, dir: Dir) {
  const out = [...rows].sort((a, b) => {
    const x = key(a);
    const y = key(b);
    return typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), "vi", { numeric: true, sensitivity: "base" });
  });
  return dir === "asc" ? out : out.reverse();
}

/** Cắt lấy một trang của danh sách; trang đang xem không còn (vừa lọc hoặc xóa bớt) thì lấy trang cuối. */
function paged<T>(rows: T[], page: number, pageSize: number) {
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const at = Math.min(Math.max(page, 1), pages);
  return { pages, page: at, rows: rows.slice((at - 1) * pageSize, at * pageSize) };
}

const has = (text: string, q: string) => text.toLocaleLowerCase("vi").includes(q);

/** Trang mẫu task: soạn sẵn những task hay lặp lại (mẫu độc lập) và những dãy task nối đuôi nhau (chuỗi tuần tự). Mỗi
 * loại là một lưới có tìm kiếm, sắp xếp và phân trang, để trang không dài ra khi có nhiều mẫu. */
export default function TemplatesPage() {
  const templates = usePoll(api.taskTemplates, 15000);
  const chains = usePoll(api.taskChains, 15000);
  const projects = usePoll(api.projects, 30000);
  const providers = usePoll(api.providers, 30000);
  const crews = usePoll(api.crews, 30000);
  const action = useAction();
  const [view, setView] = useStored("workbench.templates", INITIAL);
  /** Hộp thoại mẫu đang mở: mẫu mới (null) hoặc mẫu đang sửa. */
  const [dialog, setDialog] = useState<{ template: TaskTemplate | null } | null>(null);
  /** Hộp thoại chuỗi đang mở: chuỗi mới (null) hoặc chuỗi đang sửa. */
  const [chainDialog, setChainDialog] = useState<{ chain: TaskChain | null } | null>(null);
  /** Hộp thoại tạo task đang mở: từ một mẫu hoặc từ một chuỗi, để chọn lại project, người nhận, ưu tiên trước khi tạo. */
  const [use, setUse] = useState<{ template: TaskTemplate } | { chain: TaskChain } | null>(null);
  /** Các task vừa tạo từ một mẫu hoặc một chuỗi, để bạn mở xem ngay. */
  const [made, setMade] = useState<{ tasks: Task[]; ran: boolean } | null>(null);
  const lists: Lists = { projects: projects.data ?? [], providers: providers.data ?? [], crews: crews.data?.crews ?? [] };

  const reload = () => {
    void templates.reload();
    void chains.reload(); // sửa hay xóa một mẫu có thể làm chuỗi dùng nó hỏng hoặc hết hỏng
  };
  const remove = (run: () => Promise<unknown>) =>
    action.run(async () => {
      await run();
      reload();
    });

  /** Người nhận của mẫu, viết như trên thẻ task. */
  const who = (t: TaskTemplate) => {
    if (t.assignee === "agent") {
      const p = providers.data?.find((x) => x.id === t.providerId);
      return p ? `Agent: ${p.name}${t.model ? ` · ${t.model}` : ""}${t.effort ? ` · ${t.effort}` : ""}` : "Agent đã bị xóa";
    }
    if (t.assignee === "crew") {
      const c = crews.data?.crews.find((x) => x.id === t.crewId);
      return c ? `Cụm: ${c.name}` : "Cụm agent đã bị xóa";
    }
    return t.assignee === "me" ? "Tôi" : "Chưa gán";
  };
  const project = (t: TaskTemplate) => {
    if (t.projectId === 0) return "";
    return projects.data?.find((x) => x.id === t.projectId)?.name ?? "Project đã bị xóa";
  };
  const options = (t: TaskTemplate) =>
    [
      t.planFirst && "duyệt plan trước",
      t.autoAccept && "tự nhận kết quả",
      t.skills.length > 0 && `skill: ${t.skills.join(", ")}${t.skillsRequired ? " (bắt buộc)" : ""}`,
      t.mcpIds.length > 0 && `${t.mcpIds.length} MCP server${Object.keys(t.mcpTools).length > 0 ? " (chọn riêng tool)" : ""}`,
    ]
      .filter(Boolean)
      .join(" · ");
  const all = templates.data ?? [];
  const allChains = chains.data ?? [];
  /** Tên các bước của một chuỗi, theo thứ tự chạy. */
  const stepNames = (c: TaskChain) => c.steps.map((id) => all.find((x) => x.id === id)?.name ?? "(mẫu đã bị xóa)");
  const mode = (c: TaskChain) => (c.autoAccept ? "Liền mạch" : "Dừng từng bước") + (c.shareSession ? (c.compactSession ? " · nối phiên, tóm gọn" : " · nối phiên") : "");

  // Lưới mẫu độc lập.
  const tv = view.templates;
  const tq = tv.q.trim().toLocaleLowerCase("vi");
  const templateKeys: Record<TemplateSort, (t: TaskTemplate) => string | number> = {
    name: (t) => t.name,
    title: (t) => t.title,
    who,
    project,
    priority: (t) => PRIORITY_RANK[t.priority],
    updated: (t) => Date.parse(t.updatedAt),
  };
  const templateRows = sorted(
    all.filter((t) => tq === "" || [t.name, t.title, t.prompt, who(t), project(t)].some((text) => has(text, tq))),
    templateKeys[tv.sort],
    tv.dir,
  );
  const templatePage = paged(templateRows, tv.page, view.pageSize);

  // Lưới chuỗi tuần tự.
  const cv = view.chains;
  const cq = cv.q.trim().toLocaleLowerCase("vi");
  const chainKeys: Record<ChainSort, (c: TaskChain) => string | number> = {
    name: (c) => c.name,
    count: (c) => c.steps.length,
    mode,
    updated: (c) => Date.parse(c.updatedAt),
  };
  const chainRows = sorted(
    allChains.filter((c) => cq === "" || [c.name, ...stepNames(c)].some((text) => has(text, cq))),
    chainKeys[cv.sort],
    cv.dir,
  );
  const chainPage = paged(chainRows, cv.page, view.pageSize);

  const onChains = view.tab === "chains";
  const setTemplates = (patch: Partial<typeof tv>) => setView((v) => ({ ...v, templates: { ...v.templates, ...patch } }));
  const setChains = (patch: Partial<typeof cv>) => setView((v) => ({ ...v, chains: { ...v.chains, ...patch } }));
  /** Bấm lại cột đang sắp xếp thì đảo chiều; cột mới bắt đầu từ chiều hay dùng: ngày và mức ưu tiên thì lớn trước. */
  const nextDir = (same: boolean, dir: Dir, key: string): Dir => (same ? (dir === "asc" ? "desc" : "asc") : key === "updated" || key === "priority" || key === "count" ? "desc" : "asc");

  return (
    <div className="stack">
      {made && (
        <p className="banner banner-info" role="status">
          {made.tasks.length === 1 ? "Đã tạo task " : `Đã tạo ${made.tasks.length} task nối tiếp nhau: `}
          {made.tasks.map((t, i) => (
            <span key={t.id}>
              {i > 0 && " → "}
              <a href={`#/tasks/${t.id}`} title={t.title}>
                #{t.id}
              </a>
            </span>
          ))}
          {made.tasks.length === 1 && ` “${made.tasks[0].title}”`}
          {!made.ran ? " ở Cần làm." : made.tasks.length === 1 ? ". Agent đã vào hàng chờ." : ". Chuỗi đang chạy: bước sau tự chạy khi bước trước xong."}{" "}
          <a href="#/tasks">Mở bảng task</a>
        </p>
      )}
      <ErrorText>{action.error ?? templates.error ?? chains.error}</ErrorText>

      <div className="toolbar">
        <div className="seg" role="group" aria-label="Loại mẫu">
          <button type="button" className="ghost" aria-pressed={!onChains} onClick={() => setView((v) => ({ ...v, tab: "templates" }))}>
            Mẫu độc lập{templates.data ? ` (${all.length})` : ""}
          </button>
          <button type="button" className="ghost" aria-pressed={onChains} onClick={() => setView((v) => ({ ...v, tab: "chains" }))}>
            Chuỗi tuần tự{chains.data ? ` (${allChains.length})` : ""}
          </button>
        </div>
        <label className="search">
          <span className="sr-only">{onChains ? "Tìm chuỗi" : "Tìm mẫu"}</span>
          <Icon name="search" size={16} />
          {onChains ? (
            <input type="search" value={cv.q} onChange={(e) => setChains({ q: e.target.value, page: 1 })} placeholder="Tìm theo tên chuỗi hoặc tên bước" />
          ) : (
            <input
              type="search"
              value={tv.q}
              onChange={(e) => setTemplates({ q: e.target.value, page: 1 })}
              placeholder="Tìm theo tên mẫu, tiêu đề, nội dung, người nhận hoặc project"
            />
          )}
        </label>
        {onChains ? (
          <button type="button" disabled={all.length === 0} onClick={() => setChainDialog({ chain: null })}>
            <Icon name="plus" size={16} />
            Chuỗi mới
          </button>
        ) : (
          <button type="button" onClick={() => setDialog({ template: null })}>
            <Icon name="plus" size={16} />
            Mẫu mới
          </button>
        )}
      </div>

      {onChains ? (
        <>
          <p className="muted small">
            Một chuỗi là các mẫu độc lập nối đuôi nhau. “Tạo task” mở hộp chọn lại project, người nhận, ưu tiên chung, rồi tạo mỗi bước một task ở
            Cần làm, task sau đặt chạy sau task trước. “Tạo và chạy” trong hộp đó cho bước đầu chạy ngay; các bước sau nằm hàng chờ và tự chạy khi
            bước trước đã Xong. Các bước làm chung một project thì bước sau thấy file bước trước đã sửa.
          </p>
          <div className="table-wrap">
            <table className="grid">
              <thead>
                <tr>
                  {CHAIN_COLUMNS.slice(0, 1).map((c) => (
                    <SortHeader key={c.key} title={c.title} active={cv.sort === c.key} dir={cv.dir} onSort={() => setChains({ sort: c.key, dir: nextDir(cv.sort === c.key, cv.dir, c.key), page: 1 })} />
                  ))}
                  <th>Các bước</th>
                  <th>Chọn chung</th>
                  {CHAIN_COLUMNS.slice(1).map((c) => (
                    <SortHeader
                      key={c.key}
                      title={c.title}
                      numeric={c.numeric}
                      active={cv.sort === c.key}
                      dir={cv.dir}
                      onSort={() => setChains({ sort: c.key, dir: nextDir(cv.sort === c.key, cv.dir, c.key), page: 1 })}
                    />
                  ))}
                  <th className="grid-actions">Thao tác</th>
                </tr>
              </thead>
              <tbody>
                {chainPage.rows.map((c) => {
                  const names = stepNames(c);
                  return (
                    <tr key={c.id}>
                      <td className="grid-name">
                        <button type="button" className="link" title="Sửa chuỗi này" onClick={() => setChainDialog({ chain: c })}>
                          {c.name}
                        </button>
                        {c.problem && (
                          <span className="pill pill-failed" title={c.problem}>
                            Cần sửa
                          </span>
                        )}
                        {c.problem && <span className="grid-problem">{c.problem}</span>}
                        {c.needsProject && !c.problem && <span className="grid-note">Có bước chưa có project: chọn project chung khi tạo task.</span>}
                      </td>
                      <td className="grid-steps" title={names.map((n, i) => `${i + 1}. ${n}`).join("\n")}>
                        {names.join(" → ")}
                      </td>
                      <td className="grid-clip small" title="Project, người nhận, ưu tiên chọn chung cho cả chuỗi">
                        {choiceLabel(c.choice, lists)}
                      </td>
                      <td className="num">{c.steps.length}</td>
                      <td
                        className="nowrap"
                        title={
                          (c.autoAccept ? "Các bước trước bước cuối tự nhận kết quả" : "Dừng ở từng bước chờ bạn nhận kết quả rồi mới chạy bước sau") +
                          (c.shareSession ? ". Các bước cùng agent và cùng project nối tiếp phiên của nhau" : "") +
                          (c.compactSession ? ", phiên được tóm gọn trước mỗi bước" : "")
                        }
                      >
                        {mode(c)}
                      </td>
                      <td className="nowrap">{when(c.updatedAt)}</td>
                      <td className="grid-actions">
                        <button type="button" disabled={action.busy} title="Chọn lại project, người nhận, ưu tiên rồi tạo các task của chuỗi" onClick={() => setUse({ chain: c })}>
                          Tạo task
                        </button>
                        <button type="button" className="ghost" disabled={action.busy} onClick={() => setChainDialog({ chain: c })}>
                          Sửa
                        </button>
                        <ConfirmButton
                          className="ghost"
                          label="Xóa"
                          confirmLabel="Xóa chuỗi này"
                          disabled={action.busy}
                          onConfirm={() => void remove(() => api.deleteTaskChain(c.id))}
                        />
                      </td>
                    </tr>
                  );
                })}
                {chains.data && chainRows.length === 0 && (
                  <tr>
                    <td colSpan={CHAIN_COLUMNS.length + 3} className="muted grid-empty">
                      {cq !== ""
                        ? "Không có chuỗi nào khớp từ đang tìm."
                        : all.length === 0
                          ? "Chưa có chuỗi nào. Hãy soạn vài mẫu độc lập trước, rồi ghép chúng thành chuỗi."
                          : "Chưa có chuỗi nào. Bấm “Chuỗi mới” để ghép các mẫu thành chuỗi."}
                    </td>
                  </tr>
                )}
                {!chains.data && !chains.error && (
                  <tr>
                    <td colSpan={CHAIN_COLUMNS.length + 3} className="muted grid-empty">
                      Đang tải…
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <Pager
            page={chainPage.page}
            pages={chainPage.pages}
            pageSize={view.pageSize}
            total={chainRows.length}
            unit="chuỗi"
            onPage={(n) => setChains({ page: n })}
            onPageSize={(n) => setView((v) => ({ ...v, pageSize: n, templates: { ...v.templates, page: 1 }, chains: { ...v.chains, page: 1 } }))}
          />
        </>
      ) : (
        <>
          <p className="muted small">
            “Tạo task” mở hộp chọn lại project, người nhận, ưu tiên cho riêng task đó, rồi tạo một task mới ở cột Cần làm; mẫu giữ nguyên. Muốn đổi cả
            tiêu đề hay nội dung thì mở “Task mới” ở trang Task rồi chọn “Dùng mẫu”. Một task có sẵn lưu được thành mẫu bằng nút “Lưu thành mẫu” trong
            trang của task đó. Rê chuột lên tên mẫu để xem nội dung giao việc.
          </p>
          <div className="table-wrap grid-fit">
            <table className="grid">
              <thead>
                <tr>
                  {TEMPLATE_COLUMNS.slice(0, 5).map((c) => (
                    <SortHeader key={c.key} title={c.title} active={tv.sort === c.key} dir={tv.dir} onSort={() => setTemplates({ sort: c.key, dir: nextDir(tv.sort === c.key, tv.dir, c.key), page: 1 })} />
                  ))}
                  <th>Tùy chọn</th>
                  {TEMPLATE_COLUMNS.slice(5).map((c) => (
                    <SortHeader key={c.key} className="grid-extra" title={c.title} active={tv.sort === c.key} dir={tv.dir} onSort={() => setTemplates({ sort: c.key, dir: nextDir(tv.sort === c.key, tv.dir, c.key), page: 1 })} />
                  ))}
                  <th className="grid-actions">Thao tác</th>
                </tr>
              </thead>
              <tbody>
                {templatePage.rows.map((t) => (
                  <tr key={t.id}>
                    <td className="grid-name">
                      <button type="button" className="link" title={t.prompt || "Sửa mẫu này"} onClick={() => setDialog({ template: t })}>
                        {t.name}
                      </button>
                      {t.problem && (
                        <span className="pill pill-failed" title={t.problem}>
                          Cần sửa
                        </span>
                      )}
                      {t.problem && <span className="grid-problem">{t.problem}</span>}
                    </td>
                    <td className="grid-clip" title={t.title}>
                      {t.title}
                    </td>
                    <td className="nowrap">{who(t)}</td>
                    <td className="nowrap">{t.needsProject ? <span className="muted" title="Mẫu để trống project: bạn chọn project lúc tạo task">Chọn khi tạo task</span> : project(t)}</td>
                    <td className="nowrap">{PRIORITY_LABELS[t.priority]}</td>
                    <td className="grid-clip small" title={options(t)}>
                      {options(t)}
                    </td>
                    <td className="nowrap grid-extra">{when(t.updatedAt)}</td>
                    <td className="grid-actions">
                      <button type="button" disabled={action.busy} title="Chọn lại project, người nhận, ưu tiên rồi tạo task" onClick={() => setUse({ template: t })}>
                        Tạo task
                      </button>
                      <button type="button" className="ghost" disabled={action.busy} onClick={() => setDialog({ template: t })}>
                        Sửa
                      </button>
                      <ConfirmButton
                        className="ghost"
                        label="Xóa"
                        confirmLabel="Xóa mẫu này"
                        disabled={action.busy}
                        onConfirm={() => void remove(() => api.deleteTaskTemplate(t.id))}
                      />
                    </td>
                  </tr>
                ))}
                {templates.data && templateRows.length === 0 && (
                  <tr>
                    <td colSpan={TEMPLATE_COLUMNS.length + 2} className="muted grid-empty">
                      {tq !== "" ? "Không có mẫu nào khớp từ đang tìm." : "Chưa có mẫu nào. Bấm “Mẫu mới” để soạn mẫu đầu tiên."}
                    </td>
                  </tr>
                )}
                {!templates.data && !templates.error && (
                  <tr>
                    <td colSpan={TEMPLATE_COLUMNS.length + 2} className="muted grid-empty">
                      Đang tải…
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <Pager
            page={templatePage.page}
            pages={templatePage.pages}
            pageSize={view.pageSize}
            total={templateRows.length}
            unit="mẫu"
            onPage={(n) => setTemplates({ page: n })}
            onPageSize={(n) => setView((v) => ({ ...v, pageSize: n, templates: { ...v.templates, page: 1 }, chains: { ...v.chains, page: 1 } }))}
          />
        </>
      )}

      {dialog && (
        <TaskDialog
          key={dialog.template?.id ?? "new"}
          task={null}
          template={dialog.template ? { id: dialog.template.id, name: dialog.template.name, fields: dialog.template } : { id: null, name: "" }}
          projects={projects.data ?? []}
          providers={providers.data ?? []}
          crews={crews.data?.crews ?? []}
          onClose={() => setDialog(null)}
          onSaved={reload}
        />
      )}
      {chainDialog && (
        <ChainDialog key={chainDialog.chain?.id ?? "new"} chain={chainDialog.chain} templates={all} lists={lists} onClose={() => setChainDialog(null)} onSaved={reload} />
      )}
      {use && "template" in use && (
        <UseTemplateDialog key={`t${use.template.id}`} template={use.template} {...lists} onClose={() => setUse(null)} onDone={(tasks, ran) => setMade({ tasks, ran })} />
      )}
      {use && "chain" in use && (
        <UseChainDialog key={`c${use.chain.id}`} chain={use.chain} templates={all} {...lists} onClose={() => setUse(null)} onDone={(tasks, ran) => setMade({ tasks, ran })} />
      )}
    </div>
  );
}

/** Tiêu đề một cột sắp xếp được, giống lưới Danh sách. */
function SortHeader(props: { title: string; active: boolean; dir: Dir; numeric?: boolean; className?: string; onSort: () => void }) {
  return (
    <th className={[props.numeric ? "num" : "", props.className ?? ""].filter(Boolean).join(" ") || undefined} aria-sort={props.active ? (props.dir === "asc" ? "ascending" : "descending") : undefined}>
      <button type="button" className="sort" onClick={props.onSort} title={`Sắp xếp theo ${props.title.toLowerCase()}`}>
        {props.title}
        {props.active && <Icon name={props.dir === "asc" ? "up" : "down"} size={13} />}
      </button>
    </th>
  );
}

/** Một bước đang soạn: mẫu của bước, phần chọn riêng, và ô chỉnh riêng có đang mở không. key giữ bước đúng chỗ khi xếp lại. */
interface DraftStep {
  key: number;
  templateId: number;
  choice: TaskChoice;
  open: boolean;
}

/**
 * Hộp thoại soạn một chuỗi: tên, lựa chọn chung cho cả chuỗi (project, người nhận, ưu tiên), các bước (mỗi bước là một
 * mẫu độc lập, xếp lên xuống được, chỉnh riêng được ba thứ trên) và lựa chọn chạy liền mạch.
 */
function ChainDialog(props: { chain: TaskChain | null; templates: TaskTemplate[]; lists: Lists; onClose: () => void; onSaved: () => void }) {
  const { chain, templates, lists } = props;
  const ref = useRef<HTMLDialogElement>(null);
  const action = useAction();
  const nextKey = useRef(0);
  const [name, setName] = useState(chain?.name ?? "");
  const [wide, setWide] = useState<TaskChoice>(chain?.choice ?? NO_CHOICE);
  const [steps, setSteps] = useState<DraftStep[]>(() =>
    (chain?.steps ?? []).map((templateId, i) => ({ key: nextKey.current++, templateId, choice: chain?.stepChoices[i] ?? NO_CHOICE, open: false })),
  );
  const [autoAccept, setAutoAccept] = useState(chain?.autoAccept ?? false);
  const [shareSession, setShareSession] = useState(chain?.shareSession ?? false);
  const [compactSession, setCompactSession] = useState(chain?.compactSession ?? false);
  /** Mẫu đang chọn ở ô thêm bước. */
  const [next, setNext] = useState(0);

  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) el.showModal();
  }, []);

  const move = (i: number, by: number) =>
    setSteps((prev) => {
      const out = [...prev];
      [out[i], out[i + by]] = [out[i + by], out[i]];
      return out;
    });
  const patch = (key: number, change: Partial<DraftStep>) => setSteps((prev) => prev.map((s) => (s.key === key ? { ...s, ...change } : s)));
  const missing = steps.some((s) => !templates.some((t) => t.id === s.templateId));
  let problem = "";
  if (steps.length < 2) problem = "Chuỗi cần ít nhất 2 bước.";
  else if (missing) problem = "Có bước trỏ tới mẫu đã bị xóa. Hãy bỏ bước đó.";
  const ready = name.trim() !== "" && problem === "" && !action.busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const input = { name, steps: steps.map((s) => s.templateId), autoAccept, shareSession, compactSession: shareSession && compactSession, choice: wide, stepChoices: steps.map((s) => s.choice) };
    const ok = await action.run(() => (chain ? api.updateTaskChain(chain.id, input) : api.createTaskChain(input)));
    if (ok) {
      props.onSaved();
      props.onClose();
    }
  }

  return (
    <dialog ref={ref} className="dialog dialog-mid" aria-labelledby="chain-dialog-heading" onClose={props.onClose}>
      <form className="dialog-form" onSubmit={submit}>
        <h2 id="chain-dialog-heading">{chain ? "Sửa chuỗi tuần tự" : "Chuỗi tuần tự mới"}</h2>
        <label>
          Tên chuỗi
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required autoFocus />
        </label>
        <fieldset className="pick">
          <legend>Chọn chung cho cả chuỗi</legend>
          <ChoiceFields value={wide} onChange={setWide} {...lists} blank={{ project: "Không chọn", who: "Không chọn", priority: "Theo từng bước" }} />
          <p className="muted small">
            Project và người nhận chọn ở đây chỉ điền vào bước còn trống thứ đó; bước mà mẫu đã có sẵn, hoặc bạn đã chỉnh riêng, thì giữ nguyên. Ưu tiên
            áp cho mọi bước, trừ bước chỉnh ưu tiên riêng. Lúc tạo task bạn còn chọn lại được.
          </p>
        </fieldset>
        <fieldset className="pick">
          <legend>Các bước, chạy từ trên xuống</legend>
          {steps.length === 0 && <p className="muted small">Chưa có bước nào. Chọn mẫu bên dưới rồi bấm Thêm bước.</p>}
          <ol className="chain-edit">
            {steps.map((step, i) => {
              const t = templates.find((x) => x.id === step.templateId);
              const own = !isEmpty(step.choice);
              return (
                <li key={step.key}>
                  <div className="chain-step-head">
                    <span className="chain-edit-name">{t ? t.name : <span className="muted">(mẫu đã bị xóa)</span>}</span>
                    {t && (
                      <button
                        type="button"
                        className="ghost"
                        aria-expanded={step.open}
                        title="Chọn project, người nhận, ưu tiên cho riêng bước này"
                        onClick={() => patch(step.key, { open: !step.open })}
                      >
                        {own ? "Đang chỉnh riêng" : "Chỉnh riêng"}
                      </button>
                    )}
                    <button type="button" className="ghost icon-btn" disabled={i === 0} onClick={() => move(i, -1)} aria-label={`Đưa bước ${i + 1} lên`}>
                      <Icon name="up" size={14} />
                    </button>
                    <button
                      type="button"
                      className="ghost icon-btn"
                      disabled={i === steps.length - 1}
                      onClick={() => move(i, 1)}
                      aria-label={`Đưa bước ${i + 1} xuống`}
                    >
                      <Icon name="down" size={14} />
                    </button>
                    <button type="button" className="ghost" onClick={() => setSteps((prev) => prev.filter((s) => s.key !== step.key))} aria-label={`Bỏ bước ${i + 1}`}>
                      Bỏ
                    </button>
                  </div>
                  {t && <span className="chain-step-plan">Task sẽ tạo: {planLabel(stepPlan(t, step.choice, wide), lists)}</span>}
                  {t && step.open && (
                    <div className="chain-step-own">
                      <ChoiceFields
                        value={step.choice}
                        onChange={(choice) => patch(step.key, { choice })}
                        {...lists}
                        blank={{ project: "Theo mẫu hoặc chọn chung", who: "Theo mẫu hoặc chọn chung", priority: "Theo mẫu hoặc chọn chung" }}
                      />
                      <p className="muted small">Thứ chọn ở đây thay cho giá trị của mẫu, chỉ trong chuỗi này; mẫu “{t.name}” giữ nguyên.</p>
                    </div>
                  )}
                </li>
              );
            })}
          </ol>
          <div className="chain-add">
            <select value={next} onChange={(e) => setNext(Number(e.target.value))} aria-label="Mẫu cho bước mới">
              <option value={0}>Chọn mẫu…</option>
              {templates.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
            <button
              type="button"
              className="ghost"
              disabled={next === 0 || steps.length >= 20}
              onClick={() => setSteps((prev) => [...prev, { key: nextKey.current++, templateId: next, choice: NO_CHOICE, open: false }])}
            >
              Thêm bước
            </button>
          </div>
        </fieldset>
        <label className="check">
          <input type="checkbox" checked={autoAccept} onChange={(e) => setAutoAccept(e.target.checked)} />
          <span>
            Chạy liền mạch, không chờ bạn duyệt từng bước
            <span className="small">
              Không tick: agent làm xong một bước thì chuỗi dừng lại, bạn bấm Nhận kết quả rồi bước sau mới chạy. Tick: agent làm xong bước nào là
              bước kế chạy luôn. Bước cuối vẫn chờ bạn duyệt, trừ khi mẫu của bước đó đặt tự nhận kết quả.
            </span>
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={shareSession} onChange={(e) => setShareSession(e.target.checked)} />
          <span>
            Các bước nối tiếp phiên của nhau
            <span className="small">
              Tick: agent của mỗi bước bắt đầu với một bản sao những gì nó đã tìm hiểu và đã làm ở bước trước, thay vì bắt đầu lại từ đầu. Chỉ nối
              được giữa các bước giao cho cùng một agent và cùng project; bước của cụm agent, của người, hoặc khác agent thì chạy phiên mới. Phiên
              càng dài thì các bước sau càng tốn token.
            </span>
          </span>
        </label>
        {shareSession && (
          <label className="check chain-compact">
            <input type="checkbox" checked={compactSession} onChange={(e) => setCompactSession(e.target.checked)} />
            <span>
              Tóm gọn phiên trước mỗi bước
              <span className="small">
                Tick: bước nào nối tiếp phiên thì agent nhận một bản tóm tắt thay cho toàn bộ cuộc trò chuyện của bước trước. Các bước sau tốn ít
                token hơn, đổi lại mỗi bước tốn thêm một lượt tóm gọn lúc bắt đầu và agent không còn nhớ từng chi tiết. Phiên của bước trước giữ
                nguyên.
              </span>
            </span>
          </label>
        )}
        {problem && <p className="muted small">{problem}</p>}
        <ErrorText>{action.error}</ErrorText>
        <div className="actions">
          <button type="submit" disabled={!ready}>
            {action.busy ? "Đang lưu…" : "Lưu chuỗi"}
          </button>
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>
            Thôi
          </button>
        </div>
      </form>
    </dialog>
  );
}
