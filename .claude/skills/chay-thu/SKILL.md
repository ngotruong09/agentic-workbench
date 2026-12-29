---
name: chay-thu
description: Chạy một bản workbench riêng ở cổng khác với database tạm để thử thay đổi (giao diện, API, cổng MCP) mà không đụng workbench và dữ liệu thật của người dùng. Dùng khi cần xem thay đổi chạy thật ra sao, chụp màn hình, hoặc gọi thử API.
---

# Chạy thử trên bản riêng

Người dùng thường có một workbench đang chạy thật ở `127.0.0.1:7900`, với database chứa token và API key. Bản thử phải **tách hẳn** khỏi nó: cổng khác, database khác.

## Ba điều không được làm

- Không chạy bản thử ở cổng 7900 và không dùng `-restart` hay `-stop` với cổng 7900.
- Không trỏ `-db` vào `data\workbench.db`, và không chép file đó ra để thử.
- Không để bản thử gọi Claude Code thật khi không cần: thêm `-claude lenh-khong-ton-tai`.

## Chạy

Dùng một thư mục tạm ngoài repo, ví dụ `$env:TEMP\workbench-thu`.

```powershell
pnpm --dir web build      # chỉ cần khi có sửa giao diện
go run . -addr 127.0.0.1:7913 -db "$env:TEMP\workbench-thu\thu.db" -crew "$env:TEMP\workbench-thu\crew" -claude lenh-khong-ton-tai
```

- Lệnh này chạy mãi cho tới khi bị tắt: cho nó **chạy nền**.
- Database tạm được tạo mới, trống. Thư viện skill và log của bản thử nằm cạnh file database, trong thư mục tạm đó.
- Bản thử chưa có token Telegram nên bot không chạy, không gửi gì ra ngoài.
- Mở `http://127.0.0.1:7913` để xem giao diện.

Đang sửa giao diện và muốn nó tự nạp lại: `pnpm --dir web dev` chạy ở cổng 5173 nhưng chuyển `/api` sang cổng **7900**, tức là sang workbench thật. Đừng dùng cách này để thử việc ghi dữ liệu, trừ khi người dùng đồng ý.

## Tạo dữ liệu mẫu

Tạo qua API của bản thử, đừng ghi thẳng vào file database (bản ghi chèn thẳng có thể thiếu phần mà API tự tạo). Danh sách địa chỉ: `docs/api.md`.

```powershell
$base = "http://127.0.0.1:7913"
Invoke-RestMethod "$base/api/health"
Invoke-RestMethod "$base/api/tasks" -Method Post -ContentType "application/json; charset=utf-8" -Body '{"title":"Task thử"}'
```

Project cần một thư mục git có thật: tạo một repo trống trong thư mục tạm rồi thêm qua `POST /api/projects`.

Dữ liệu mẫu dùng tên bịa. Không dùng tên người thật, tên công ty, đường dẫn hay nội dung lấy từ máy của người dùng, nhất là khi sẽ chụp hình đưa vào tài liệu.

## Thử cổng MCP

Cổng MCP của bản thử ở `http://127.0.0.1:7913/mcp`, nhận JSON-RPC qua `POST`, cần header `Accept: application/json, text/event-stream`. Gọi `initialize` trước, lấy `Mcp-Session-Id` trong header trả về và gửi kèm ở các lần gọi sau (`tools/list`, `tools/call`).

## Tắt và dọn

```powershell
go run . -stop -addr 127.0.0.1:7913
```

- **Luôn ghi rõ `-addr 127.0.0.1:7913`.** Thiếu nó là lệnh tắt workbench thật ở cổng 7900.
- Chỉ tắt tiến trình do mình mở.
- Xong việc thì xóa thư mục tạm. Kiểm tra lại đường dẫn trước khi xóa.

## Báo lại

Nói đã thử những gì và thấy gì. Nói luôn những gì bản thử không cho thấy được: agent thật trả lời, bot Telegram thật, dữ liệu lớn.
