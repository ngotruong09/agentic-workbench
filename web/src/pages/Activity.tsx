import { useEffect, useRef } from "react";
import { api, type ActivityPage as Page } from "../api";
import { ErrorText, Pager, usePoll, useStored, when } from "../ui";

export default function ActivityPage() {
  // Trang đang xem được giữ lại, để mở một task từ nhật ký rồi quay về vẫn đúng chỗ.
  const [view, setView] = useStored("workbench.activity", { page: 1, pageSize: 50 });
  const wanted = `${view.page}/${view.pageSize}`;
  const result = usePoll(() => api.activity(view.page, view.pageSize).then((data) => ({ data, wanted })), 5000, [wanted]);
  // Giữ trang vừa xem trong lúc tải trang mới, để bảng không nháy về trống.
  const last = useRef<Page | null>(null);
  if (result.data) last.current = result.data.data;
  const page = result.data?.data ?? last.current;
  // Nhật ký ngắn lại làm trang đang xem không còn: server trả về trang cuối, ghi lại số trang đó. Chỉ làm khi phản hồi
  // đúng là của yêu cầu hiện tại, nếu không một phản hồi cũ sẽ kéo ngược lần bấm lật trang vừa rồi.
  const answered = result.data?.wanted === wanted ? result.data.data.page : null;
  useEffect(() => {
    if (answered !== null && answered !== view.page) setView((v) => ({ ...v, page: answered }));
  }, [answered, view.page, setView]);

  const pages = page?.pages ?? 1;
  return (
    <div className="stack">
      <ErrorText>{result.error}</ErrorText>
      {!page && !result.error && <p className="muted">Đang tải…</p>}
      {page && page.total === 0 && <p className="muted">Chưa có hoạt động nào.</p>}
      {page && page.total > 0 && (
        <>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Lúc</th>
                  <th>Task</th>
                  <th>Sự kiện</th>
                </tr>
              </thead>
              <tbody>
                {page.activity.map((a) => (
                  <tr key={a.id}>
                    <td className="nowrap">{when(a.createdAt)}</td>
                    <td>{a.taskId ? <a href={`#/activity/${a.taskId}`}>#{a.taskId}</a> : ""}</td>
                    <td>{a.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Pager
            page={Math.min(view.page, pages)}
            pages={pages}
            pageSize={view.pageSize}
            total={page.total}
            unit="sự kiện"
            onPage={(n) => setView((v) => ({ ...v, page: n }))}
            onPageSize={(n) => setView((v) => ({ ...v, pageSize: n, page: 1 }))}
          />
        </>
      )}
    </div>
  );
}
