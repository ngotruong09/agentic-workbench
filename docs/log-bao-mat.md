# Log chi tiết và bảo mật

[← Về trang giới thiệu Workbench](../README.md)

**Trong trang này:** [Log chi tiết](#log-chi-tiết) · [Bảo mật](#bảo-mật)

## Log chi tiết

Workbench ghi lại chi tiết những gì nó làm vào file chữ, để khi có lỗi thì bạn, hoặc một agent, lần lại được chuyện gì đã xảy ra.

- **Nơi lưu.** Thư mục `logs\` cạnh file database (mặc định `data\logs\`), mỗi ngày một file `workbench-NĂM-THÁNG-NGÀY.log`. File quá 14 ngày tự bị xóa. **Cài đặt** có nút **Mở thư mục log**.
- **Ghi bất đồng bộ.** Log dùng `log/slog` của Go; việc che bí mật và ghi file do một goroutine nền làm, nên không giữ chân agent hay API. Khi log dồn quá 8192 dòng chờ ghi, dòng mới bị bỏ và log có một dòng `WARN  [log] thiếu N dòng log`. Tắt workbench bình thường thì mọi dòng đều được ghi nốt; bị tắt ngang (crash, End task) thì các dòng cuối đang chờ có thể mất.
- **Ghi những gì.** Workbench bật và tắt; mỗi lần chạy của task (bắt đầu, từng sự kiện của agent, kết thúc, thời gian, token, lỗi); từng bước của cụm agent; lịch tới giờ; lượt trả lời trong Chat; tin bot Telegram gửi đi và lệnh nhận về; từng lời gọi qua cổng MCP (ai gọi, tool nào, được hay lỗi); request thay đổi dữ liệu tới API; mọi dòng của Nhật ký; và lỗi nội bộ.
- **Không ghi.** API key, token của bot, biến và header của MCP server được che thành `***` trước khi ghi. Nội dung file đính kèm, nội dung tin nhắn Telegram bạn gửi và tham số của lời gọi MCP không được ghi.
- **Có trong log.** Đường dẫn trên máy, nội dung giao việc, lệnh agent chạy và phần đầu kết quả của lệnh. Hãy xem qua trước khi gửi file log cho người khác.

Mỗi dòng có dạng `ngày giờ MỨC [mảng] nội dung`, với bốn mức `DEBUG`, `INFO`, `WARN`, `ERROR`:

```text
2026-12-27 14:38:29 INFO  [nhật ký] run.started task #15: Bắt đầu lần chạy #3 bằng Claude Code (CLI) · haiku.
2026-12-27 14:38:51 DEBUG [lần chạy] task #15 lần chạy #3 tool: PowerShell {"command":"git status"}
2026-12-27 14:40:01 WARN  [nhật ký] run.stalled task #15: Lần chạy #3 không có động tĩnh nào trong 1 phút …
```

**Đọc log qua MCP.** Tool `get_logs` thuộc nhóm **Xem** (bật sẵn), nên agent trong Chat và agent ngoài đã nối đều đọc được. Tham số, đều không bắt buộc: `date` (ngày `YYYY-MM-DD`, mặc định hôm nay), `level` (mức thấp nhất: `error`, `warn`, `info`, `debug`; mặc định `info`), `q` (từ khóa), `task` (số task), `limit` (số dòng mới nhất, mặc định 200, tối đa 500). Ví dụ hỏi agent: “task 15 chạy lâu thế, xem log giúp tôi nó đang làm gì”.

## Bảo mật

- API chỉ nhận request tới localhost và từ origin localhost; request thay đổi dữ liệu phải có `Content-Type: application/json`. Địa chỉ A2A của các cụm (`/a2a/...`) chịu cùng giới hạn này.
- Workbench không có đăng nhập, nên đừng đổi `-addr` sang địa chỉ mà máy khác truy cập được.
- Kênh duy nhất nhận lệnh từ ngoài máy là bot Telegram, nếu bạn bật.
- Cổng MCP (`/mcp`) chịu cùng giới hạn localhost như API và cũng không có đăng nhập: chương trình nào chạy trên máy bạn cũng nối vào được, và làm được mọi việc thuộc các nhóm tool đang bật (mặc định: xem, quản lý task, cụm agent, skill, lịch, project; xem [Chọn agent được làm gì](mcp-workbench.md#chọn-agent-được-làm-gì)). Cho task chạy là cho một agent sửa file trong project. Chỉ bật các nhóm tắt sẵn (duyệt và xóa task, provider, MCP server, quyền của agent) khi bạn thật sự cần. Agent trong Chat đọc file và (nếu bật “dùng mọi tool”) đọc trang web, là nội dung có thể chứa chỉ dẫn gài sẵn; hãy xem Nhật ký nếu thấy task lạ.
- Log chi tiết nằm trong `data\logs\`, không mã hóa, có đường dẫn trên máy và nội dung giao việc; agent nối qua MCP đọc được khi nhóm **Xem** đang bật.
- File đính kèm của các phiên chat nằm trong `data\chats\`, không mã hóa, và được gửi tới provider của phiên đó.
- Hình đính kèm khi trao đổi trong task nằm trong `data\tasks\`, không mã hóa, và được gửi tới provider của task khi agent mở hình.
- API key của provider, biến của MCP server và token của bot Telegram nằm trong file database, không mã hóa. Thư mục `data\` đã nằm trong `.gitignore`; đừng đưa nó vào nơi đồng bộ hoặc chia sẻ chung.
