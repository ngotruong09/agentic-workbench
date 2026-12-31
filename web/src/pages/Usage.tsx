import { useState, type ReactNode } from "react";
import { api, type UsageGroup, type UsageTotals } from "../api";
import { ErrorText, Meter, money, num, usePoll } from "../ui";

const fresh = (t: UsageTotals) => t.inputTokens + t.outputTokens;

export default function UsagePage() {
  const [days, setDays] = useState(14);
  const usage = usePoll(() => api.usage(days), 10000, [days]);
  const u = usage.data;
  const range = days === 1 ? "hôm nay" : `${days} ngày qua`;

  return (
    <div className="stack">
      <div className="section-head">
        <h2>Tổng quan</h2>
        <label className="inline">
          Khoảng thời gian
          <select value={days} onChange={(e) => setDays(Number(e.target.value))}>
            <option value={1}>Hôm nay</option>
            <option value={7}>7 ngày</option>
            <option value={14}>14 ngày</option>
            <option value={30}>30 ngày</option>
            <option value={90}>90 ngày</option>
          </select>
        </label>
      </div>
      <ErrorText>{usage.error}</ErrorText>
      {!u && !usage.error && <p className="muted">Đang tải…</p>}
      {u && (
        <>
          <div className="tiles">
            <div className="tile">
              <span className="tile-label">Token mới hôm nay</span>
              <span className="tile-value">{num(fresh(u.today))}</span>
              {u.dailyTokenCap > 0 && <Meter used={fresh(u.today)} cap={u.dailyTokenCap} label="Token hôm nay so với trần ngày" />}
              <span className="tile-note">
                {u.dailyTokenCap > 0
                  ? `${Math.round((fresh(u.today) / u.dailyTokenCap) * 100)}% của trần ngày ${num(u.dailyTokenCap)}`
                  : "Không đặt trần ngày"}
              </span>
            </div>
            <div className="tile">
              <span className="tile-label">Lần chạy hôm nay</span>
              <span className="tile-value">{num(u.today.runs)}</span>
              <span className="tile-note">
                Trần cho một task: {u.taskTokenCap > 0 ? `${num(u.taskTokenCap)} token` : "không giới hạn"}
              </span>
            </div>
            <div className="tile">
              <span className="tile-label">Token mới, {range}</span>
              <span className="tile-value">{num(fresh(u.total))}</span>
              <span className="tile-note">
                {num(u.total.runs)} lần chạy · {num(u.total.cachedTokens)} token đọc từ cache
              </span>
            </div>
            <div className="tile">
              <span className="tile-label">Chi phí, {range}</span>
              <span className="tile-value">{money(u.total.cost)}</span>
              <span className="tile-note">USD quy đổi hoặc theo đơn giá đã nhập</span>
            </div>
          </div>
          <p className="muted small">
            “Token mới” là token vào không lấy từ cache cộng token ra; trần được tính trên số này, kể cả khi chạy bằng gói Claude Code không
            tính tiền theo token. Token đọc từ cache được ghi riêng và không tính vào trần. Chi phí của Claude Code là con số quy đổi USD do
            CLI báo; chi phí của provider khác tính theo đơn giá bạn nhập. Đổi các trần ở <a href="#/settings">Cài đặt</a>.
          </p>
          <UsageTable caption="Theo ngày" first="Ngày" rows={u.byDay} cell={(g) => g.day} total={u.total} />
          <UsageTable caption="Theo model" first="Provider · model" rows={u.byModel} cell={(g) => `${g.provider} · ${g.model}`} />
          <UsageTable
            caption="Theo task và phiên chat (30 mục dùng nhiều nhất)"
            first="Task"
            rows={u.byTask}
            cell={(g) =>
              g.chatId ? (
                <a href={`#/chat/${g.chatId}`}>Chat: {g.title || `phiên #${g.chatId}`}</a>
              ) : !g.taskId ? (
                // Không thuộc task hay phiên chat nào: các lần bấm nút viết lại nội dung, gom thành một dòng.
                g.title
              ) : (
                <a href={`#/usage/${g.taskId}`}>
                  #{g.taskId} {g.title}
                </a>
              )
            }
          />
        </>
      )}
    </div>
  );
}

function UsageTable(props: { caption: string; first: string; rows: UsageGroup[]; cell: (g: UsageGroup) => ReactNode; total?: UsageTotals }) {
  const cells = (t: UsageTotals) => (
    <>
      <td className="n">{t.runs}</td>
      <td className="n">{num(fresh(t))}</td>
      <td className="n">{num(t.inputTokens)}</td>
      <td className="n">{num(t.outputTokens)}</td>
      <td className="n">{num(t.cachedTokens)}</td>
      <td className="n">{money(t.cost)}</td>
    </>
  );
  return (
    <div className="table-wrap">
      <table>
        <caption>{props.caption}</caption>
        <thead>
          <tr>
            <th>{props.first}</th>
            <th className="n">Lần chạy</th>
            <th className="n">Token mới</th>
            <th className="n">Vào</th>
            <th className="n">Ra</th>
            <th className="n">Từ cache</th>
            <th className="n">Chi phí</th>
          </tr>
        </thead>
        <tbody>
          {props.rows.length === 0 && (
            <tr>
              <td colSpan={7} className="muted">
                Chưa có lần chạy nào trong khoảng này.
              </td>
            </tr>
          )}
          {props.rows.map((g, i) => (
            <tr key={i}>
              <td>{props.cell(g)}</td>
              {cells(g)}
            </tr>
          ))}
        </tbody>
        {props.total && props.rows.length > 1 && (
          <tfoot>
            <tr>
              <th>Tổng</th>
              {cells(props.total)}
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}
