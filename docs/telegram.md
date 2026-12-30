# Telegram

[← Về trang giới thiệu Workbench](../README.md)

Workbench có thể báo cho bạn qua một bot Telegram khi task cần bạn, và nhận lệnh từ điện thoại. Workbench tự gọi ra Telegram (long polling) nên không mở cổng nào trên máy; bot không gọi model nên không tốn thêm token.

**Thiết lập.**

1. Trong Telegram, mở chat với **@BotFather** (tài khoản có dấu tick), gửi `/newbot` để tạo bot và nhận token. Nên gửi thêm `/setjoingroups` rồi chọn **Disable** để bot không bị thêm vào nhóm.
2. Trong **Cài đặt** của workbench, mục **Telegram**: dán token, tích **Bật Telegram**, bấm **Lưu**. Trạng thái chuyển sang “Đã nối @tên_bot”.
3. Bấm **Tạo mã ghép đôi**, rồi gửi mã đó cho bot từ tài khoản Telegram của bạn (hoặc bấm link “Mở Telegram và gửi mã”). Mã dùng một lần, hết hạn sau 10 phút, và bị hủy sau 5 lần gửi sai.
4. Bấm **Gửi thử** để kiểm tra.

**Bot báo khi nào.** Agent lập xong plan, agent hỏi lại, agent chạy xong (chờ duyệt, hoặc đã tự nhận kết quả), lần chạy lỗi hoặc chạm trần token, lần chạy có vẻ kẹt (im lặng quá lâu hoặc lặp một thao tác, xem [Theo dõi agent đang chạy](su-dung.md#theo-dõi-agent-đang-chạy)), hàng chờ tạm dừng vì trần ngày, và khi tới giờ bắt đầu một task bạn tự làm. Việc bạn đã xử lý trên web thì bot không báo lại. Tick **Báo khi agent tự bắt đầu chạy** trong Cài đặt (mặc định tắt) thì bot báo thêm lúc một task bắt đầu chạy mà không phải do bạn vừa bấm: lịch định kỳ tạo task, tới giờ bắt đầu đã hẹn, hoặc tới lượt một bước trong chuỗi sau khi bước trước xong; tin nhắn có nút **Dừng agent**. Tick **Gửi tóm tắt cuối ngày** và chọn giờ (mặc định tắt) thì mỗi ngày bot gửi một tin: task xong hôm nay, task đang chờ bạn, task lỗi, số lần agent chạy, token và chi phí; ngày không có gì thì không gửi, và workbench mở lại sau giờ đã đặt thì gửi bù trong cùng ngày. Không gửi được (mất mạng) thì bot thử lại trong 15 phút rồi bỏ.

**Thao tác.** Mỗi thông báo kèm các nút hợp với tình trạng của task: Duyệt plan, Nhận kết quả, Xem diff, Chạy tiếp, Dừng agent, Bỏ task. Muốn trả lời agent, góp ý cho plan hoặc yêu cầu sửa thì **reply vào tin nhắn của task**: nội dung thành bình luận và agent chạy tiếp.

Task có thứ tự với task khác (ví dụ các bước của một [chuỗi tuần tự](su-dung.md#mẫu-task)) thì thẻ ghi rõ nó còn chờ task nào xong và task nào đang chờ nó, dạng `/t12` bấm được để mở thẻ kia. Danh sách `/tasks` ghi “(chờ #12)” bên cạnh task còn phải chờ.

| Lệnh | Việc |
|---|---|
| `/status` | Số task đang chạy, đang chờ, chờ bạn; token hôm nay |
| `/tasks` | Task còn mở; bấm `/t12` trong danh sách để mở task 12 |
| `/canlam`, `/danglam`, `/choduyet`, `/xong` | Danh sách task của riêng một cột trên bảng, đúng như cột đó trên web: **Cần làm** gồm cả task lỗi và bị hủy, **Đang làm** gồm task bạn tự làm, task trong hàng chờ và task agent đang chạy, **Chờ duyệt** gồm cả task chờ duyệt plan và task agent đang hỏi, **Xong** gồm cả task đã bỏ (task vừa đóng đứng trước). Mỗi lệnh liệt kê tối đa 30 task, còn lại xem trên web. Viết `/todo`, `/doing`, `/review`, `/done` cũng được |
| `/backlog` | Các ý tưởng trong [backlog](su-dung.md#backlog) chưa đánh dấu xong: số mục, dòng đầu của nội dung, project và các task đã tạo từ mục (bấm `/t12` để mở). Chỉ để xem; sửa, xóa, đánh dấu xong và tạo task từ mục thì làm trên web |
| `/task 12` | Thẻ của task kèm các nút |
| `/new tiêu đề` | Tạo task: dòng đầu là tiêu đề, phần sau là nội dung; rồi chọn người nhận, project, model bằng nút. Ở bước cuối, task giao cho agent hoặc cụm agent có thêm nút **Skill** và **MCP server**: bấm vào để tick những [skill và MCP server](agent.md) agent được dùng, bấm **Chọn xong** để quay lại. Nút **Skill** chỉ hiện khi thư viện có skill; nút **MCP server** chỉ hiện khi đã khai báo server và người nhận chạy bằng Claude Code. Agent dùng được mọi tool của server đã tick; chọn riêng từng tool, hoặc bắt buộc dùng skill, thì làm trên web. Mỗi task chọn lại từ đầu, nút **Như lần trước** không nhớ skill và MCP server |
| `/note nội dung` | Ghi một ý tưởng vào [backlog](su-dung.md#backlog), chưa tạo task. Gõ `/note` không kèm gì thì bot hỏi, tin kế tiếp là nội dung. Dưới tin xác nhận có nút chọn project và nút **Xóa ghi chú**. Viết `/ghichu` cũng được. Xem lại các mục đã ghi bằng `/backlog`; sửa backlog và tạo task từ mục thì làm trên web |
| `/mau` | Tạo task từ [mẫu hoặc chuỗi](su-dung.md#mẫu-task) đã soạn sẵn: bấm một mục để xem trước, rồi **Tạo và chạy ngay** hoặc **Tạo, chưa chạy**. Trước khi tạo, ba nút **Đổi project**, **Đổi người nhận**, **Đổi ưu tiên** cho chọn lại cho riêng lần đó; với một chuỗi đó là lựa chọn chung (project và người nhận chỉ điền vào bước còn trống, ưu tiên áp cho bước chưa chỉnh riêng). Mẫu và chuỗi đã lưu không đổi. Soạn và sửa mẫu, chỉnh riêng từng bước của chuỗi thì làm trên web |
| `/lich` | Các lịch định kỳ kèm giờ chạy kế tiếp; bấm một lịch để xem rồi **Chạy ngay** (tạo một task mới và cho chạy, không đổi giờ chạy kế tiếp). Tạo, sửa, bật tắt lịch thì làm trên web |
| `/homnay` | Tóm tắt hôm nay: task xong, task chờ bạn, task lỗi, số lần agent chạy, token và chi phí |
| `/report` | Báo cáo rút gọn của tuần này, đặt cạnh kỳ trước; `/report thang`, `/report nam` để đổi kỳ. Các nút dưới tin nhắn đổi loại kỳ, lùi về kỳ trước, và gửi file Excel đầy đủ như ở trang Báo cáo |
| `/run 12`, `/stop 12` | Chạy hoặc chạy tiếp; dừng agent hoặc rút khỏi hàng chờ. Dừng agent đang chạy thì task về **Chờ duyệt**, phần đã làm được giữ lại: reply tin nhắn của task để nói tiếp với agent, hoặc `/run 12` để agent làm nốt (xem [Dừng agent đang chạy](su-dung.md#dừng-agent-đang-chạy)) |
| `/approve 12` | Duyệt plan |
| `/accept 12`, `/discard 12` | Nhận kết quả hoặc bỏ task; cả hai đều hỏi lại |
| `/diff 12` | Tóm tắt thay đổi và file diff (thư mục dự án phải dùng git) |
| `/c 12 nội dung` | Gửi bình luận cho task |

**Các chốt an toàn.**

- Bot chỉ nghe đúng một tài khoản đã ghép đôi, trong chat riêng. Tin của người khác và tin trong nhóm bị bỏ qua, không có phản hồi.
- Nhận kết quả và bỏ task luôn qua một bước xác nhận. Nút duyệt plan và nhận kết quả gắn với lần chạy mà tin nhắn mô tả: task đã chạy thêm thì nút cũ bị từ chối, để bạn không duyệt thứ chưa đọc.
- Danh sách của `/mau` và `/lich` chỉ dùng được một lần và hết hạn sau 15 phút. Mẫu, chuỗi hoặc lịch bị sửa trên web sau khi bạn mở phần xem trước thì bot cho xem lại rồi mới tạo task.
- Những gì bạn gửi lúc workbench chưa chạy bị bỏ qua khi workbench mở lại, và tin tới trễ quá 10 phút cũng vậy; bot báo để bạn gửi lại.
- Lệnh làm đổi trạng thái task phải có số task sau một khoảng trắng. Chữ `/lệnh` trong một tin nhắn Telegram bấm vào là gửi đi ngay, nên dạng bấm được chỉ có `/t12`, là lệnh mở thẻ.

**Cần biết.**

- Tài khoản đã ghép đôi cho agent chạy được trên máy này, mà agent có thể có quyền chạy lệnh shell. Hãy bật xác minh 2 bước cho Telegram; mất quyền kiểm soát tài khoản thì bấm **Bỏ ghép đôi** hoặc **Xóa token** trong Cài đặt.
- Mặc định bật “Gửi kèm nội dung”: plan, câu hỏi, trả lời của agent và diff đi qua máy chủ của Telegram (chat với bot không mã hóa đầu cuối). Tắt đi thì tin nhắn chỉ có tên task, trạng thái và các nút; phần xem trước của mẫu và của lịch cũng không kèm nội dung giao việc, và file Excel của báo cáo không gửi được. Tên task, tên mẫu, tên chuỗi, tên lịch và các con số của báo cáo luôn được gửi.
- Token của bot lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện hay ghi vào log. Lộ token thì gửi `/revoke` cho BotFather.
- Bot chỉ hoạt động khi workbench đang chạy và máy gọi được `api.telegram.org`. Mỗi bot chỉ nối được với một workbench.
