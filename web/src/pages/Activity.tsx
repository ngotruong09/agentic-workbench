import { api } from "../api";
import { ErrorText, usePoll, when } from "../ui";

export default function ActivityPage() {
  const activity = usePoll(api.activity, 5000);
  return (
    <div className="stack">
      <ErrorText>{activity.error}</ErrorText>
      {activity.data?.length === 0 && <p className="muted">Chưa có hoạt động nào.</p>}
      {activity.data && activity.data.length > 0 && (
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
              {activity.data.map((a) => (
                <tr key={a.id}>
                  <td className="nowrap">{when(a.createdAt)}</td>
                  <td>{a.taskId ? <a href={`#/activity/${a.taskId}`}>#{a.taskId}</a> : ""}</td>
                  <td>{a.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
