# Telegram

[← Về trang giới thiệu Workbench](../README.md)

Workbench có thể báo cho bạn qua một bot Telegram khi task cần bạn, và nhận lệnh từ điện thoại. Workbench tự gọi ra Telegram (long polling) nên không mở cổng nào trên máy; bot không gọi model nên không tốn thêm token.

**Thiết lập.**

1. Trong Telegram, mở chat với **@BotFather** (tài khoản có dấu tick), gửi `/newbot` để tạo bot và nhận token. Nên gửi thêm `/setjoingroups` rồi chọn **Disable** để bot không bị thêm vào nhóm.
2. Trong **Cài đặt** của workbench, mục **Telegram**: dán token, tích **Bật Telegram**, bấm **Lưu**. Trạng thái chuyển sang “Đã nối @tên_bot”.
3. Bấm **Tạo mã ghép đôi**, rồi gửi mã đó cho bot từ tài khoản Telegram của bạn (hoặc bấm link “Mở Telegram và gửi mã”). Mã dùng một lần, hết hạn sau 10 phút, và bị hủy sau 5 lần gửi sai.
4. Bấm **Gửi thử** để kiểm tra.

**Bot báo khi nào.** Agent lập xong plan, agent hỏi lại, agent chạy xong (chờ duyệt, hoặc đã tự nhận kết quả), lần chạy lỗi hoặc chạm trần token, lần chạy có vẻ kẹt (im lặng quá lâu hoặc lặp một thao tác, xem [Theo dõi agent đang chạy](su-dung.md#theo-dõi-agent-đang-chạy)), hàng chờ tạm dừng vì trần ngày, và khi tới giờ bắt đầu một task bạn tự làm. Việc bạn đã xử lý trên web thì bot không báo lại. Không gửi được (mất mạng) thì bot thử lại trong 15 phút rồi bỏ.

**Thao tác.** Mỗi thông báo kèm các nút hợp với tình trạng của task: Duyệt plan, Nhận kết quả, Xem diff, Chạy tiếp, Dừng agent, Bỏ task. Muốn trả lời agent, góp ý cho plan hoặc yêu cầu sửa thì **reply vào tin nhắn của task**: nội dung thành bình luận và agent chạy tiếp.

| Lệnh | Việc |
|---|---|
| `/status` | Số task đang chạy, đang chờ, chờ bạn; token hôm nay |
| `/tasks` | Task còn mở; bấm `/t12` trong danh sách để mở task 12 |
| `/task 12` | Thẻ của task kèm các nút |
| `/new tiêu đề` | Tạo task: dòng đầu là tiêu đề, phần sau là nội dung; rồi chọn người nhận, project, model bằng nút |
| `/run 12`, `/stop 12` | Chạy hoặc chạy tiếp; dừng agent hoặc rút khỏi hàng chờ |
| `/approve 12` | Duyệt plan |
| `/accept 12`, `/discard 12` | Nhận kết quả hoặc bỏ task; cả hai đều hỏi lại |
| `/diff 12` | Tóm tắt thay đổi và file diff |
| `/c 12 nội dung` | Gửi bình luận cho task |

**Các chốt an toàn.**

- Bot chỉ nghe đúng một tài khoản đã ghép đôi, trong chat riêng. Tin của người khác và tin trong nhóm bị bỏ qua, không có phản hồi.
- Nhận kết quả và bỏ task luôn qua một bước xác nhận. Nút duyệt plan và nhận kết quả gắn với lần chạy mà tin nhắn mô tả: task đã chạy thêm thì nút cũ bị từ chối, để bạn không duyệt thứ chưa đọc.
- Những gì bạn gửi lúc workbench chưa chạy bị bỏ qua khi workbench mở lại, và tin tới trễ quá 10 phút cũng vậy; bot báo để bạn gửi lại.
- Lệnh làm đổi trạng thái task phải có số task sau một khoảng trắng. Chữ `/lệnh` trong một tin nhắn Telegram bấm vào là gửi đi ngay, nên dạng bấm được chỉ có `/t12`, là lệnh mở thẻ.

**Cần biết.**

- Tài khoản đã ghép đôi cho agent chạy được trên máy này, mà agent có thể có quyền chạy lệnh shell. Hãy bật xác minh 2 bước cho Telegram; mất quyền kiểm soát tài khoản thì bấm **Bỏ ghép đôi** hoặc **Xóa token** trong Cài đặt.
- Mặc định bật “Gửi kèm nội dung”: plan, câu hỏi, trả lời của agent và diff đi qua máy chủ của Telegram (chat với bot không mã hóa đầu cuối). Tắt đi thì tin nhắn chỉ có tên task, trạng thái và các nút. Tên task luôn được gửi.
- Token của bot lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện hay ghi vào log. Lộ token thì gửi `/revoke` cho BotFather.
- Bot chỉ hoạt động khi workbench đang chạy và máy gọi được `api.telegram.org`. Mỗi bot chỉ nối được với một workbench.
