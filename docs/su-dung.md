# Hướng dẫn sử dụng

[← Về trang giới thiệu Workbench](../README.md)

**Trong trang này:** [Bắt đầu dùng](#bắt-đầu-dùng) · [Bảng task](#bảng-task) · [Chat với agent](#chat-với-agent) · [Agent làm việc ở đâu](#agent-làm-việc-ở-đâu) · [Phiên làm việc và lịch sử](#phiên-làm-việc-và-lịch-sử) · [Điều khiển việc chạy](#điều-khiển-việc-chạy) · [Theo dõi agent đang chạy](#theo-dõi-agent-đang-chạy) · [Kiểm soát token](#kiểm-soát-token) · [Báo cáo](#báo-cáo)

## Bắt đầu dùng

1. Vào **Cài đặt**, thêm một **project**: đường dẫn tới một thư mục trên máy, có dùng git hay không đều được. Agent sẽ làm việc ngay trong thư mục này. Khi có nhiều project, danh sách cuộn trong khung và có ô tìm theo tên hoặc đường dẫn (gõ không dấu cũng được); danh sách MCP server cũng vậy, tìm được theo tên, lệnh, URL hoặc tên tool. Mỗi thẻ của trang Cài đặt thu gọn được: bấm vào tên thẻ để thu gọn hoặc mở lại, hoặc bấm **Thu gọn tất cả** ở đầu trang; workbench nhớ thẻ nào đang thu gọn cho lần mở sau.
2. Provider **Claude Code** có sẵn, với các model `sonnet`, `haiku`, `opus`, `fable`. Danh sách này sửa được: bấm **Sửa** ở provider Claude Code rồi thêm, bớt hoặc đổi thứ tự trong ô **Model** (model đầu tiên là mặc định). Ô **Effort** ngay bên dưới cũng vậy: đó là các mức suy nghĩ của agent (`low`, `medium`, `high`, `xhigh`, `max`), xem [Mức effort](agent.md#mức-effort-của-claude-code). Muốn dùng endpoint chuẩn OpenAI thì thêm **provider** (base URL, API key, tên model, đơn giá) rồi bấm **Thử kết nối**.
3. Ở trang **Task**, bấm **Task mới**, viết việc cần làm và chọn **người nhận**:
   - **Chưa gán** hoặc **Tôi**: task chỉ nằm trong danh mục, bạn tự chuyển trạng thái.
   - **Agent: tên provider**: chọn thêm model và project.
   - **Cụm: tên cụm**: giao cho một cụm đã dựng ở trang Cụm agent. Ô Project tự lấy project của cụm và khóa lại.

   Ô **Project** ở mọi nơi (hộp tạo task, bộ lọc của các trang, Backlog, Chat, Cụm agent, Lịch) là ô chọn có tìm kiếm: bấm vào thì hiện cả danh sách, gõ vài chữ thì chỉ còn project có tên khớp, gõ không dấu cũng được (`nghien` vẫn ra “Nghiên cứu”). Dùng mũi tên lên xuống để dò, Enter hoặc bấm để chọn, Esc để thôi.
4. Chọn phase ban đầu. Để **Đang làm** rồi bấm **Tạo và chạy ngay** thì agent vào hàng chờ luôn. Để **Cần làm** thì agent chưa chạy cho tới giờ bắt đầu của task, hoặc khi bạn bấm chạy.
5. Khi task sang cột **Chờ duyệt**, mở task để đọc trả lời của agent và xem phần **Thay đổi**. Sau đó:
   - **Nhận kết quả**: đánh dấu task xong.
   - **Gửi và chạy tiếp**: viết bình luận để agent sửa thêm.
   - **Bỏ task**: đóng task lại.

   Phần **Trao đổi** của task nằm trong một khung và xếp như một cuộc trò chuyện, ô viết bình luận ở đáy khung: lời của bạn (lời giao việc, bình luận) nằm bên phải, lời của agent nằm bên trái. Lời của agent thường viết bằng Markdown nên được hiện dạng đã dựng: tiêu đề, danh sách, bảng, khối mã, chữ đậm, liên kết. Lời của bạn hiện đúng như đã gõ. Task bạn tự làm thì phần này vẫn là danh sách ghi chú.

   **Thanh thao tác luôn ở đầu trang.** Hàng nút của task (**Chạy**, **Dừng**, **Nhận kết quả**, **Sửa**, **Quay về**…) và phần chọn model, effort, MCP server, skill nằm chung một thanh. Khi bạn kéo xuống đọc một cuộc trao đổi dài, thanh này dính lại ngay dưới dải tab, nên lúc nào cũng bấm được mà không phải kéo ngược lên. Trên màn hình hẹp (điện thoại) thanh trôi theo trang như bình thường.

   **Nút lên đầu trang và xuống ô bình luận.** Khi trang task dài, góc dưới bên phải có hai nút mũi tên: **↑** cuộn lên đầu trang, **↓** cuộn xuống ô bình luận ở cuối phần Trao đổi và đặt sẵn con trỏ vào đó để gõ. Đang ở sẵn chỗ đó thì nút mờ đi; trang ngắn không cần cuộn thì không có hai nút này.

   **Đổi model, effort, MCP server và skill khi đang trao đổi.** Trên thanh thao tác, ngay dưới hàng nút, có hai ô chọn **Model** và **Effort**, và dòng **MCP server và skill: …**. Bấm vào dòng đó thì danh sách xổ xuống để tick thêm hoặc bỏ MCP server (kèm **Chọn tool** cho từng server) và skill; bấm ra ngoài hoặc nhấn Esc để đóng. Không phải mở hộp thoại **Sửa**: chọn là lưu ngay, agent dùng lựa chọn mới từ lần chạy sau, ví dụ khi bạn bấm **Gửi và chạy tiếp**.

   - Đổi model thì agent vẫn nối tiếp phiên làm việc cũ, chỉ chạy bằng model mới; ví dụ việc khó thì đổi `sonnet` sang `opus`, xong lại đổi về. Chỉ chọn được trong các model của cùng agent. Ô **Effort** chỉ có với Claude Code. Task giao cho cụm agent không có hai ô này vì model nằm trong định nghĩa của cụm.

   - Skill vừa thêm, vừa bỏ hoặc vừa đổi sang bắt buộc được báo cho agent một lần ở lần chạy sau, vì lần đó agent không đọc lại đề bài.
   - Agent đang chạy hoặc task đang trong hàng chờ thì chưa đổi được. Task đã xong hoặc đã bỏ thì không có phần chọn này.
   - Phần MCP server chỉ hiện khi task chạy bằng Claude Code.

   **Câu nhắc nhanh.** Cạnh chữ **Bình luận cho agent** có ba nhãn nhỏ: **Trả lời ngắn nhất có thể**, **Tóm tắt nội dung**, **Giải thích chi tiết**. Bấm một nhãn để thêm câu đó thành một dòng trong ô bình luận, bấm lần nữa để bỏ. Câu chỉ được gửi khi bạn bấm **Gửi và chạy tiếp** hoặc **Chỉ gửi**.

   **Thu gọn phần Thay đổi và phần Lần chạy.** Hai phần này có thể rất dài: bấm vào tiêu đề của từng phần để thu gọn hoặc mở lại. Lựa chọn được nhớ trên trình duyệt này và áp dụng cho mọi task. Phần **Lần chạy** đang thu gọn mà bạn bấm **Xem log đầy đủ** hoặc **log lần chạy #…** ở phần Trao đổi thì nó tự mở ra.

   **Bảng Lần chạy.** Dòng đầu của bảng là dòng **Tổng**: số lần chạy, tổng lượt, token vào, từ cache, token ra và chi phí của mọi lần chạy của task. Task có hơn 20 lần chạy thì bảng chia trang (20, 50, 100 hoặc 200 lần mỗi trang) và mở sẵn trang cuối, nơi có lần chạy mới nhất; dòng Tổng vẫn tính trên mọi trang. Bấm **log lần chạy #…** ở phần Trao đổi thì bảng tự lật tới trang có lần chạy đó.

   **Đính kèm hình khi trao đổi.** Bấm **Đính kèm hình**, kéo thả hình vào ô bình luận, hoặc dán hình vừa chụp màn hình. Hình hiện ngay dưới lời của bạn, bấm vào để xem lớn. Gửi hình không kèm chữ cũng được.

   - Mỗi lần gửi tối đa 10 hình, mỗi hình tối đa 10 MB; nhận png, jpg, gif, webp. Loại file khác chưa đính kèm được ở đây.
   - Chỉ agent Claude Code xem được hình, kể cả khi nó làm từng bước của một cụm (agent trong cụm phải có quyền đọc). Task giao cho provider chuẩn OpenAI, hoặc cho cụm chạy bằng provider đó, không nhận hình: hãy mô tả bằng chữ.
   - Workbench chỉ gửi cho agent đường dẫn của hình, agent tự mở. Lần chạy sau chỉ gửi hình của các bình luận mới; hình đã gửi từ trước không gửi lại. Mỗi hình agent mở ra đều tốn thêm token.
   - Hình nằm trong `data\tasks\<số task>\files\` và được gửi tới provider của task, nên đừng đính kèm hình có mật khẩu, khóa API hay dữ liệu cá nhân của người khác. Xóa task thì hình bị xóa theo; task đã bỏ thì hình vẫn còn.

   **Đính kèm file khi tạo task.** Trong hộp thoại **Task mới**, dưới ô **Nội dung** có nút **Đính kèm file**; cũng có thể kéo thả file hoặc dán hình vào ô Nội dung. Các file này đi cùng đề bài: mở task ra, chúng nằm ở lời đầu tiên của phần Trao đổi (“File đính kèm theo đề bài.”), hình bấm để xem lớn, file khác bấm để tải về.

   - Nhận hình (png, jpg, gif, webp), file PDF, file chữ `.txt` và file Word `.docx`. Mỗi task tối đa 10 file, mỗi file tối đa 10 MB.
   - Agent Claude Code tự mở hình, PDF và file chữ theo đường dẫn. File Word thì workbench chuyển sẵn thành bản chữ cho agent đọc: chỉ phần chữ và bảng trong thân tài liệu, không có hình, đầu trang, chân trang.
   - File Word đã đặt mật khẩu, hoặc bị nhãn bảo mật của công ty mã hóa khi lưu, thì workbench không đọc được và báo ngay lúc tạo. Khi đó hãy chép nội dung vào ô Nội dung, hoặc lưu ra PDF.
   - Cũng như hình khi trao đổi: task giao cho provider chuẩn OpenAI (hoặc cụm chạy bằng provider đó) không nhận file; task bạn tự làm thì file để bạn xem lại. Đừng đính kèm file có mật khẩu, khóa API hay dữ liệu cá nhân của người khác.
   - Chỉ đính kèm được lúc tạo một task mới. Hộp thoại **Sửa** không thêm bớt file; cần thêm hình thì dùng ô bình luận. Mẫu task, chuỗi, lịch định kỳ, nhập Excel, Telegram và cổng MCP chưa nhận file.

Workbench không commit. Khi thấy ổn, bạn tự commit trong thư mục dự án.

**Thu gọn menu bên trái.** Bấm mũi tên cạnh chữ Workbench để menu chỉ còn một dải biểu tượng, nhường chỗ cho nội dung (rê chuột vào biểu tượng để xem tên trang); bấm lần nữa để mở lại. Lựa chọn được nhớ cho lần mở sau.

## Bảng task

Mỗi thẻ hiện người nhận, project, độ ưu tiên, hạn chót và số token đã dùng. Lọc được theo project, người nhận, độ ưu tiên, và tìm theo tiêu đề, nội dung hoặc `#số`. Bảng vừa khít chiều cao màn hình: cột nào nhiều thẻ thì cột đó tự cuộn.

| Cột | Task bạn tự làm | Task giao cho agent hoặc cụm |
|---|---|---|
| Cần làm | `Cần làm` | `Cần làm`, `Lỗi`, `Đã hủy` |
| Đang làm | `Đang làm` | `Trong hàng chờ`, `Agent đang chạy` |
| Chờ duyệt | `Chờ duyệt` | `Chờ duyệt`, hoặc agent đang chờ bạn duyệt plan hay trả lời câu hỏi |
| Xong | `Xong` | `Xong` (đã nhận kết quả), `Đã bỏ` (ẩn, trừ khi tích “Hiện task đã bỏ”) |

**Vòng đời của task giao cho agent.** `Cần làm` → `Trong hàng chờ` → `Agent đang chạy` → `Chờ duyệt` → `Xong` hoặc `Đã bỏ`. Lần chạy lỗi đưa task về `Lỗi`, task bị rút khỏi hàng chờ trước khi chạy thì về `Đã hủy`; từ đó chạy tiếp được, phần đã làm vẫn còn. Bạn dừng agent đang chạy thì task về `Chờ duyệt`, xem [Dừng agent đang chạy](#dừng-agent-đang-chạy). Task đã `Xong` mở lại được về `Chờ duyệt`, xem [Mở lại task đã xong](#mở-lại-task-đã-xong). Hàng chờ chạy task ưu tiên cao trước; cùng độ ưu tiên thì task vào hàng trước chạy trước.

**Kéo thẻ giữa các cột.**

- Task bạn tự làm: thả vào cột nào thì nhận trạng thái của cột đó. Thả một task chưa gán vào “Đang làm” thì workbench hỏi ai làm.
- Task của agent: thả vào “Đang làm” là cho agent chạy hoặc chạy tiếp; thả một task đang chờ lượt về “Cần làm” là rút nó khỏi hàng chờ; thả một task đã xong hoặc đã bỏ về “Chờ duyệt” là mở lại nó, và thả task đã xong vừa mở lại về “Xong” là hoàn tác.
- Dừng agent đang chạy, nhận kết quả, bỏ task, duyệt plan và trả lời câu hỏi của agent thì làm trong trang của task.

### Mở lại task đã xong

Nhận kết quả rồi mới thấy còn chỗ chưa ổn thì không cần tạo task mới: kéo thẻ từ cột **Xong** về **Chờ duyệt**, hoặc mở task rồi bấm **Mở lại**.

- **Mở lại không tự chạy gì.** Task chỉ quay về chờ duyệt, thư mục dự án giữ nguyên. Muốn agent sửa thêm thì viết bình luận rồi bấm **Gửi và chạy tiếp**; agent làm tiếp trong phiên cũ của task nếu phiên đó còn. Phiên không còn thì lần chạy đó báo lỗi và trang task hỏi bạn muốn chạy tiếp thế nào (xem [Khi phiên cũ của agent không còn](#khi-phiên-cũ-của-agent-không-còn)). Xong thì nhận kết quả lại như thường.
- **Task đang chờ nó.** Task xếp sau mà chưa chạy sẽ chờ lại cho tới khi bạn nhận kết quả lần nữa. Task đã chạy rồi thì không bị kéo lùi.
- **Lỡ tay mở lại.** Kéo thẻ về lại **Xong**, hoặc mở task rồi bấm **Hoàn tác mở lại**: task về xong như trước, giờ xong giữ nguyên nên báo cáo không đổi. Chỉ hoàn tác được khi agent chưa chạy thêm lần nào; đã chạy rồi thì mở task, xem thay đổi và bấm **Nhận kết quả** như thường.
- **Báo cáo.** Task mở lại không còn tính là xong; lần nhận kết quả sau mới tính, vào kỳ của lần đó.
- **Phần “Thay đổi”** vẫn tính từ lần chạy đầu của task, nên với task xong đã lâu nó gồm cả những gì bạn hoặc task khác sửa từ đó tới giờ.
- **Tự nhận kết quả.** Task có bật tùy chọn này thì lần chạy sau khi mở lại cũng tự chuyển sang `Xong`.
- **Task đã bỏ cũng mở lại được**, cho lúc bỏ nhầm hoặc đổi ý: tick “Hiện task đã bỏ” rồi kéo thẻ về **Chờ duyệt**, hoặc mở task rồi bấm **Mở lại**. Task về **Chờ duyệt** với cuộc trao đổi như lúc bỏ; agent chưa chạy gì. Viết bình luận rồi **Gửi và chạy tiếp** thì agent làm tiếp trong phiên cũ nếu phiên còn. Task chưa chạy lần nào thì có nút **Chạy** trên thanh thao tác. Lần mở lại này không có hoàn tác: đổi ý thì bấm **Bỏ task** lần nữa. Task cũ từng có worktree riêng thì worktree và nhánh đã bị xóa lúc bỏ, nên agent bắt đầu lại trong thư mục dự án bằng phiên mới.
- Task bạn tự làm thì chuyển trạng thái như cũ.
- Chỉ bạn mở lại được task, trên giao diện. Agent nối qua cổng MCP và bot Telegram không có lệnh này. Mỗi lần mở lại và mỗi lần hoàn tác có một dòng trong Nhật ký.

**Cột Backlog** đứng trước cột Cần làm, viền nét đứt. Đó là nơi ghi ý tưởng chưa thành task, xem mục [Backlog](#backlog) bên dưới.

**Tìm trong từng cột.** Dưới tên mỗi cột có ô **Tìm trong cột**, chỉ lọc các thẻ của cột đó. Ô này dò trong số task, tiêu đề, nội dung giao việc, người nhận, project, trạng thái, độ ưu tiên và skill; gõ nhiều từ thì thẻ phải có đủ các từ đó. Không phân biệt hoa thường và dấu: gõ `nghien cuu` vẫn ra “Nghiên cứu”. Khi đang lọc, số ở góc cột hiện dạng `3 / 11`. Chữ đã gõ được giữ khi bạn mở một task rồi quay lại.

**Chọn nhiều task và xóa một lần.** Mỗi thẻ có một ô tick ở góc trên phải; ô tick cạnh ô tìm của cột chọn mọi thẻ đang hiện trong cột đó (sau khi lọc). Khi có task được chọn, phía trên bảng hiện thanh **Đã chọn N task** với nút **Xóa N task** (bấm thêm một lần để xác nhận) và **Bỏ chọn**.

- Quy tắc xóa giống xóa từng task ở trang chi tiết: không xóa được task đang chạy hoặc trong hàng chờ, task đã từng chạy, và task đang có task khác chờ nó xong.
- Task xóa được thì bị xóa; task không xóa được thì ở lại và được liệt kê kèm lý do. Hai task chờ nhau mà cùng được chọn thì xóa được cả hai.
- Thẻ đã tick mà bị bộ lọc ẩn đi vẫn được tính là đã chọn.

**Chỉ xem task agent đang chạy.** Trên thanh lọc có nút **Agent đang chạy (n)**, n là số task mà agent đang chạy. Bấm vào thì bảng chỉ còn các task đó; bấm lần nữa, hoặc bấm **Xóa bộ lọc**, để hiện lại mọi task. Task còn chờ lượt trong hàng chờ không tính là đang chạy.
- Trang Danh sách cũng có cột tick để chọn nhiều và xóa; task đã tick được giữ khi lật trang.

**Trang Danh sách.** Cùng các task đó ở dạng lưới, hợp cho việc tra cứu và làm báo cáo.

- Lọc theo từ khóa (tiêu đề, nội dung, `#số`), trạng thái (chọn nhiều), project, người nhận (kể cả từng provider, từng cụm), độ ưu tiên, khoảng ngày tạo và khoảng hạn chót. Lọc theo hạn chót thì task không có hạn bị loại.
- Bấm tiêu đề cột để sắp xếp, bấm lần nữa để đảo chiều. Mỗi trang 20, 50, 100 hoặc 200 task.
- **Xuất Excel** tải về file `.xlsx` gồm mọi task khớp bộ lọc (không chỉ trang đang xem), theo thứ tự đang sắp xếp. File có thêm các cột giờ bắt đầu, lúc agent chạy, chi phí, skill, lỗi và nội dung giao việc; ngày giờ là ô ngày thật của Excel nên lọc và sắp xếp tiếp được.
- **Nhập Excel** tạo nhiều task một lúc từ file `.xlsx`. Bấm **Tải file mẫu**, điền mỗi dòng một task ở sheet `Task` (sheet `Hướng dẫn` giải thích từng cột và liệt kê các tên project, cụm agent, provider, skill đang có), rồi chọn file. Workbench cho xem trước từng dòng kèm lỗi; bấm **Tạo N task** thì mới tạo.
  - Các cột: `Tiêu đề` (bắt buộc), `Nội dung giao việc`, `Người nhận` (để trống, `Tôi`, `Cụm <tên cụm>` hoặc `<tên provider> · <model>`), `Project`, `Ưu tiên` (`Cao`, `Thường`, `Thấp`), `Giờ bắt đầu` và `Hạn chót` (dạng `27/12/2027 14:05`, hoặc ô ngày của Excel), `Skill` (cách nhau bằng dấu phẩy).
  - Cột được nhận theo tên, trùng với tên cột của file Xuất Excel, nên file xuất ra sửa lại rồi nhập vào được; cột khác bị bỏ qua.
  - Task nhập vào nằm ở **Cần làm** và chưa chạy. Task giao cho agent hoặc cụm agent có giờ bắt đầu thì tới giờ tự chạy; giờ bắt đầu đã qua bị báo lỗi.
  - File còn dòng lỗi thì không task nào được tạo. Nhập chỉ tạo task mới, không sửa task cũ. Mỗi file tối đa 500 task và 5 MB.
  - File phải là `.xlsx` không mã hóa. Nếu Excel của bạn tự mã hóa file khi lưu (đặt mật khẩu, hoặc nhãn bảo mật của công ty), workbench báo lỗi và không đọc được file đó.
- Bộ lọc được giữ khi bạn mở một task rồi quay lại, cho tới khi đóng tab.

Mở một task từ trang nào thì nút quay về ở đầu trang chi tiết, và nút **Quay về** nằm cuối hàng nút của task, đưa về đúng trang đó (Bảng task, Danh sách, Gantt, Sơ đồ, Mức dùng hay Nhật ký), và địa chỉ cũng theo trang đó, ví dụ `#/list/12`.

**Mở nhiều task cùng lúc.** Mỗi task bạn mở thành một **tab** trên dải tab ở đầu mọi trang, nên làm song song nhiều task mà không phải đóng task này mới mở được task kia.

- Bấm một tab để sang task đó. Chữ đang gõ trong ô bình luận, hình đang đính kèm, log đang mở và chỗ đang cuộn tới của từng tab được giữ nguyên khi bạn sang tab khác hoặc sang trang khác.
- Chấm màu trên tab là trạng thái của task, tự cập nhật: đang làm task này vẫn thấy agent của task kia đã chạy xong hay đang hỏi bạn.
- Bấm dấu **×** (hoặc bấm nút giữa của chuột vào tab) để đóng tab. Đóng tab đang xem thì sang tab bên cạnh; hết tab thì về trang đã mở task. Đóng tab không ảnh hưởng gì tới task; chữ đang gõ dở trong tab đó thì mất.
- Nút **Quay về** đưa về trang đã mở task và vẫn giữ tab. Xóa task thì tab của nó tự đóng.
- Các tab được nhớ trong trình duyệt, nên còn nguyên khi tải lại trang hoặc mở lại workbench; riêng chữ đang gõ dở thì không còn sau khi tải lại.

**Sửa và xóa.**

- Task đang trong hàng chờ hoặc đang chạy thì không sửa được. Riêng việc [nối tiếp phiên](#nối-tiếp-phiên-của-task-khác) thì task đang chờ lượt mà chưa chạy lần nào vẫn đổi được.
- Khi agent đã bắt đầu làm, không đổi được nội dung, người nhận và project. Agent nối tiếp phiên cũ nên không đọc lại đề bài; muốn đổi yêu cầu thì viết bình luận. Model (trong các model của cùng agent), effort, MCP server và skill vẫn đổi được, có hiệu lực từ lần chạy sau. Task đã đóng thì không đổi được cả model.
- Đổi người nhận đưa task về `Cần làm`.
- Chỉ xóa được task chưa từng chạy. Task đã chạy thì dùng **Bỏ task**, để số token nó đã dùng vẫn được tính vào mức dùng.

### Nhờ model viết lại nội dung

Cạnh các ô nhập gửi cho agent có một nút nhỏ hình ngôi sao. Bấm vào thì chữ bạn đang gõ được gửi cho một model để viết lại cho rõ, gọn, dễ hiểu, và bản viết lại **thay cho** nội dung trong ô.

| Ô | Nút nằm ở đâu |
|---|---|
| **Nội dung** khi tạo, sửa task và khi soạn mẫu task | Bên phải tên ô |
| **Bình luận cho agent** trong trang task | Cuối hàng tên ô, sau các câu nhắc nhanh |
| Ô tin nhắn ở trang **Chat** | Cạnh nút Đính kèm |

- **Lấy lại bản cũ.** Ngay sau khi viết lại, nút đổi thành mũi tên quay lại: bấm là ô trở về đúng chữ bạn đã gõ. Bạn sửa tiếp nội dung thì nút trở lại như đầu và bản cũ không lấy lại được nữa.
- **Model chỉ sửa câu chữ.** Nó giữ nguyên ý, ngôn ngữ, tên file, đường dẫn, lệnh và số liệu; không thêm yêu cầu mới, không trả lời và không làm việc được nhờ trong nội dung. Nó không đọc file đính kèm và không biết gì về project. Bạn vẫn nên đọc lại bản viết lại trước khi gửi.
- **Trong lúc chờ** nút đổi thành vòng tròn quay, ô bị khóa tạm và chưa gửi, chưa lưu được. Với Claude Code mỗi lần mất khoảng 10 giây, phần lớn là thời gian Claude Code khởi động.
- **Chọn model** ở **Cài đặt**, mục **Giới hạn**, phần “Viết lại nội dung”. Mặc định là Claude Code với model Haiku, vì việc này nhẹ nên model rẻ là đủ; đổi được sang provider và model khác đã khai báo.
- **Token.** Mỗi lần viết lại bằng Claude Code Haiku gửi đi khoảng 3.000 token, một phần lấy từ cache. Số token mới tính vào trần ngày và hiện thành dòng “Viết lại nội dung” ở trang **Mức dùng**. Đã chạm trần ngày thì nút báo lỗi chứ không gọi model.
- Nội dung được gửi tới provider đã chọn, như mọi lời giao việc khác: đừng gõ mật khẩu, khóa API hay dữ liệu cá nhân của người khác.

## Backlog

Cột **Backlog** trên Bảng task là nơi ghi ý tưởng, user story, việc cần nhớ mà chưa thành task. Mỗi mục là chữ tự do, gắn project hoặc không.

Mục backlog **không phải task**: không có người nhận, hạn chót hay trạng thái, không bao giờ chạy, và không tính vào Danh sách, Gantt hay Báo cáo. Một mục có thể tách thành nhiều task, và nhiều mục có thể gộp thành một task.

**Ghi và sửa.**

- Gõ vào ô trên đầu cột, chọn project nếu muốn, rồi bấm **Ghi** (hoặc Ctrl+Enter). Mục mới đứng trên cùng.
- Trên mỗi mục có **Sửa** (đổi nội dung, project), **Đã xong** và **Xóa** (bấm thêm một lần để xác nhận). Mục dài được thu gọn, bấm **Xem hết** để mở.
- Ô **Tìm trong cột** lọc theo nội dung, project và task đã tạo. Bộ lọc **Project** và ô tìm chung của bảng cũng áp dụng cho backlog: đang lọc một project thì chỉ thấy mục gắn project đó.

**Tạo task từ backlog.**

- Bấm **Tạo task** trên mục, hoặc kéo mục sang cột **Cần làm** hay **Đang làm**. Hộp thoại task mở ra với nội dung và project của mục điền sẵn; bạn sửa lại, chọn người nhận rồi bấm **Tạo task**. Chưa bấm thì chưa có gì được tạo; bấm **Thôi** thì mục không đổi.
- Gộp nhiều mục: tick các mục rồi bấm **Tạo một task**. Nội dung các mục được ghép vào ô nội dung, task tạo ra được ghi là đến từ tất cả các mục đó. Kéo một mục đang tick thì kéo theo mọi mục đang tick.
- Tách một mục thành nhiều task: bấm **Tạo task** nhiều lần, mỗi lần sửa nội dung cho một phần việc.
- Kéo mục sang **Chờ duyệt** hay **Xong** bị từ chối, vì hai cột đó là kết quả của việc làm task. Kéo một task về Backlog cũng bị từ chối.

**Mục không tự biến mất.** Tạo task xong, mục vẫn nằm trong backlog và ghi **Đã tạo: #12, #15** (bấm vào số để mở task). Trang của task có phần **Từ backlog** ghi các mục nó đến từ đó. Khi ý tưởng đã xử lý xong, bấm **Đã xong**: mục ẩn đi; tick **Hiện mục đã xong** ở cuối cột để xem lại, và bấm **Mở lại** nếu cần. Xóa một mục không xóa các task đã tạo từ nó.

**Cùng agent lập task từ backlog.** Trong trang [Chat](#chat-với-agent), với phiên đang tick **workbench**, bảo agent đọc backlog, ví dụ “đọc backlog của project X rồi đề xuất cách chia thành task”. Agent đọc được mọi mục kèm các task đã tạo từ từng mục. Khi tạo task (tạo thẳng, hoặc qua **Chốt danh sách task**), agent ghi task đó đến từ mục nào, và bảng đề xuất hiện dòng “Từ backlog: mục …”. Agent chỉ đọc backlog: nó không sửa, không xóa và không đánh dấu xong mục nào. Agent ngoài nối qua [cổng MCP](mcp-workbench.md) cũng đọc được như vậy.

**Ghi từ điện thoại.** Gửi `/note nội dung` cho [bot Telegram](telegram.md) để ghi một mục vào backlog; gửi `/backlog` để xem lại các mục chưa xong.

## Mẫu task

Task nào hay lặp lại thì soạn một lần thành mẫu ở trang **Mẫu task**, lần sau không phải điền lại.

Trang có hai lưới, đổi qua lại bằng hai nút **Mẫu độc lập** và **Chuỗi tuần tự** ở đầu trang. Mỗi lưới có ô tìm kiếm, bấm tiêu đề cột để sắp xếp, và lật trang ở dưới, nên trang không dài ra khi có nhiều mẫu. Bấm tên một dòng để sửa; rê chuột lên tên mẫu để xem nội dung giao việc, lên cột **Các bước** để xem đủ các bước của chuỗi. Cửa sổ hẹp thì các cột chữ dài thu lại và cắt bằng dấu ba chấm (rê chuột để xem đủ), và lưới Mẫu độc lập tạm ẩn cột **Cập nhật**; mở rộng cửa sổ hoặc thu gọn menu bên trái thì cột hiện lại.

- **Mẫu giữ gì.** Tiêu đề, nội dung, người nhận (bạn, một agent hoặc một cụm agent), model, project, độ ưu tiên và các tùy chọn cho agent: duyệt plan trước, tự nhận kết quả, skill, MCP server (kèm các tool đã chọn riêng của từng server). Mẫu không giữ giờ bắt đầu, hạn chót và thứ tự giữa các task, vì mỗi lần mỗi khác.
- **Tạo task từ mẫu.** Bấm **Tạo task** trên mẫu thì hiện một hộp nhỏ có ba ô **Project**, **Người nhận**, **Ưu tiên**, điền sẵn theo mẫu. Giữ nguyên hoặc đổi rồi bấm **Tạo task**: task mới nằm ở cột `Cần làm` và không tự chạy. Giao cho agent hoặc cụm agent thì có thêm nút **Tạo và chạy**. Thứ bạn đổi chỉ áp cho task đó, mẫu giữ nguyên.
- **Đổi cả tiêu đề, nội dung trước khi tạo.** Mở **Task mới** ở trang Task rồi chọn mẫu ở ô **Dùng mẫu**: các ô được điền sẵn, bạn sửa rồi tạo.
- **Lưu task có sẵn thành mẫu.** Trong trang của task, bấm **Lưu thành mẫu**.
- **Nhờ agent tạo.** Trong Chat, nói “tạo task từ mẫu …” là agent tạo giúp, đổi được tiêu đề, nội dung, project, người nhận và ưu tiên riêng cho lần đó. Agent ngoài nối qua [cổng MCP](mcp-workbench.md) cũng làm được.
- **Nhờ agent soạn và sửa mẫu.** Nói “lưu việc này thành mẫu …” hoặc “sửa mẫu … thành …” là agent soạn hoặc sửa giúp: tên mẫu, tiêu đề, nội dung, người nhận, project, ưu tiên, skill. Hai tùy chọn duyệt plan trước và tự nhận kết quả, cùng MCP server của mẫu, vẫn do bạn chọn ở trang Mẫu task; mẫu agent sửa thì giữ nguyên những thứ đó. Agent chỉ xóa được mẫu khi bạn bật nhóm **Duyệt và xóa task** ở Cài đặt, và không xóa được mẫu đang nằm trong một chuỗi. Chuỗi tuần tự thì agent không soạn hay sửa, chỉ tạo task từ chuỗi đã có.
- Sửa hay xóa mẫu không đụng tới các task đã tạo từ nó. Tên mẫu không được trùng nhau; để trống thì mẫu lấy tên theo tiêu đề.
- **Mẫu được để trống project**, kể cả khi giao cho agent hoặc cụm agent. Project chỉ bắt buộc lúc tạo task: hộp tạo task yêu cầu bạn chọn project rồi mới tạo. Trong lưới, cột Project của mẫu như vậy ghi “Chọn khi tạo task”.
- Project, agent hoặc cụm agent của mẫu bị xóa thì mẫu hiện nhãn **Cần sửa**. Bấm **Sửa** để chọn lại cho mẫu, hoặc bấm **Tạo task** rồi chọn lại trong hộp tạo task cho riêng lần đó.

**Chuỗi tuần tự.** Việc gồm nhiều bước nối nhau (ví dụ viết code, rồi review, rồi tự kiểm tra) thì ghép các mẫu thành một chuỗi, ở phần **Chuỗi tuần tự** của trang Mẫu task.

- **Soạn chuỗi.** Bấm **Chuỗi mới**, đặt tên, rồi thêm từng bước: mỗi bước là một mẫu độc lập đã có, xếp lên xuống được. Một chuỗi có từ 2 tới 20 bước; một mẫu dùng được trong nhiều chuỗi và lặp lại trong một chuỗi.
- **Chọn chung cho cả chuỗi.** Trong hộp soạn chuỗi có ba ô **Project**, **Người nhận**, **Ưu tiên** cho cả chuỗi. Project và người nhận chọn ở đây chỉ điền vào bước còn trống thứ đó; bước mà mẫu đã có sẵn thì giữ nguyên. Ví dụ chọn chung project B cho ba bước đang có project A, trống, trống thì kết quả là A, B, B. Riêng ưu tiên thì mẫu nào cũng có sẵn, nên ưu tiên chung áp cho mọi bước, trừ bước chỉnh ưu tiên riêng.
- **Chỉnh riêng từng bước.** Bấm **Chỉnh riêng** ở một bước để chọn project, người nhận, ưu tiên cho riêng bước đó. Thứ chọn ở đây thay cho giá trị của mẫu, chỉ trong chuỗi này; mẫu gốc không đổi. Dưới mỗi bước có dòng **Task sẽ tạo** ghi người nhận, project và ưu tiên sau khi tính cả hai mức.
- **Tạo task.** Bấm **Tạo task** trên chuỗi thì hiện hộp cho chọn lại ba ô chung (mở ra theo lựa chọn đã lưu trong chuỗi), kèm danh sách task sẽ tạo. Bấm **Tạo N task**: mỗi bước thành một task ở `Cần làm`, task sau đặt chạy sau task trước, không task nào tự chạy. Thứ chọn lại chỉ dùng cho lần tạo đó, chuỗi đã lưu không đổi. Muốn đổi riêng từng bước thì sửa chuỗi.
- **Tạo và chạy.** Nút thứ hai trong hộp đó: tạo như trên, rồi cho chạy luôn. Bước đầu chạy ngay, các bước sau nằm hàng chờ và tự chạy khi bước trước đã `Xong`. Bước bạn tự làm thì chuỗi chờ bạn đánh dấu xong.
- **Chạy liền mạch.** Mặc định bước sau chỉ chạy khi bạn đã nhận kết quả của bước trước, tức là chuỗi dừng ở từng bước chờ bạn duyệt. Tick **Chạy liền mạch** trên chuỗi thì các bước của agent trước bước cuối tự nhận kết quả và chuỗi chạy một mạch; bước cuối vẫn theo cài đặt của mẫu.
- **Bước sau thấy gì.** Các bước làm chung một thư mục project thì bước sau thấy file bước trước đã sửa, nhưng không thấy cuộc trò chuyện của bước trước. Cần gì thì viết rõ trong nội dung của mẫu, hoặc tick ô nối tiếp phiên dưới đây. Các bước đặt ở project khác nhau thì không thấy file của nhau.
- **Các bước nối tiếp phiên của nhau.** Tick ô này trên chuỗi thì agent của mỗi bước bắt đầu với một bản sao những gì nó đã tìm hiểu và đã làm ở bước trước, thay vì bắt đầu lại từ đầu (xem [Nối tiếp phiên của task khác](#nối-tiếp-phiên-của-task-khác)). Mỗi bước nối phiên của bước gần nhất trước nó có cùng agent và cùng project; bước của cụm agent, của người, hoặc không có bước nào như vậy đứng trước thì chạy phiên mới. Các bước càng về sau càng tốn token vì mang theo trí nhớ của các bước trước.
- **Tóm gọn phiên trước mỗi bước.** Ô này hiện ra khi đã tick ô nối tiếp phiên. Tick thì bước nào nối tiếp phiên sẽ nhận một bản tóm tắt thay cho toàn bộ cuộc trò chuyện của bước trước (xem “Tóm gọn trước khi làm” ở [Nối tiếp phiên của task khác](#nối-tiếp-phiên-của-task-khác)). Các bước sau nhẹ token hơn, đổi lại mỗi bước tốn thêm một lượt tóm gọn lúc bắt đầu và agent không còn nhớ từng chi tiết. Bước chạy phiên mới thì không có gì để tóm gọn. Mặc định không tick.
- **Trong form Task mới.** Ô **Dùng mẫu** chia hai nhóm: *Mẫu độc lập* điền sẵn form; *Chuỗi tuần tự* đổi form thành ba ô chọn chung và danh sách task sẽ tạo, kèm nút **Tạo N task** và **Tạo và chạy**.
- Một bước trỏ tới mẫu đã bị xóa, hoặc tới mẫu đang hỏng, thì chuỗi hiện nhãn **Cần sửa** và không tạo task nào cho tới khi bạn sửa chuỗi hoặc chọn lại lúc tạo.
- Chuỗi có bước giao cho agent mà chưa có project thì vẫn lưu được và không bị coi là hỏng; lưới ghi chú “chọn project chung khi tạo task”. Lúc tạo task, bạn chọn project chung trong hộp tạo task; còn bước nào thiếu project thì hộp báo rõ bước đó và không tạo task nào. Sửa mẫu là sửa luôn bước tương ứng của mọi chuỗi dùng nó; task đã tạo thì không đổi.

**Nhờ agent tạo task từ chuỗi.** Trong Chat, nói “tạo task từ chuỗi …” là agent tạo cả dãy task giúp; task sau tự được đặt chạy sau task trước, đúng như khi bạn bấm trên giao diện. Agent chọn được project, người nhận, ưu tiên chung cho riêng lần đó, và cho chạy luôn nếu bạn bảo. Agent ngoài nối qua [cổng MCP](mcp-workbench.md) cũng làm được.

**Qua Telegram.** Gửi `/mau` cho bot để chọn một mẫu hoặc một chuỗi, xem trước, chọn lại project, người nhận, ưu tiên nếu cần, rồi tạo task (và cho chạy luôn nếu muốn). Xem [Telegram](telegram.md).

Việc lặp lại theo giờ cố định thì dùng [lịch định kỳ](#điều-khiển-việc-chạy) thay cho mẫu: lịch tự tạo task và cho chạy khi tới giờ.

## Chat với agent

Trang **Chat** dùng để trao đổi với agent trước khi giao việc: làm rõ yêu cầu, đưa tài liệu, rồi để agent soạn danh sách task cho bạn duyệt.

**Mở phiên.** Bấm **Phiên mới**, chọn agent (Claude Code hoặc một provider), model, [mức effort](agent.md#mức-effort-của-claude-code) (chỉ có với Claude Code; đổi được giữa chừng ở đầu phiên, có hiệu lực từ tin nhắn sau), và project nếu muốn agent đọc code của project đó. Agent và project giữ nguyên suốt phiên; model và MCP server đổi được giữa chừng. Các phiên được lưu lại ở cột bên trái, đổi tên và xóa được.

**Thu gọn danh sách phiên.** Bấm mũi tên cạnh nút **Phiên mới** để khung danh sách phiên bên trái thu lại thành một dải hẹp, nhường chỗ cho cuộc trò chuyện; dải đó vẫn có nút mở lại, nút tạo phiên mới và số phiên đang trả lời. Lựa chọn được nhớ cho lần mở sau.

**Agent trong phiên chat không sửa file.** Nó đọc được file bạn đính kèm và thư mục của project đã gắn, không sửa file và không chạy lệnh. Với Claude Code, nếu **Cài đặt** đang bật “dùng mọi tool” thì agent tra thêm được web. Trong lúc agent trả lời, các bước nó làm hiện ngay trong khung chat; bấm **Dừng** để ngắt.

**Agent biết workbench đang có gì.** Phiên chat mở ra với ô **workbench** tick sẵn, tức là được nối vào [cổng MCP của workbench](mcp-workbench.md#nối-agent-khác-vào-workbench-mcp), nên bạn hỏi thẳng được: “có project X không”, “task nào đang lỗi”, “hôm nay dùng bao nhiêu token”. Agent cũng tạo, sửa, cho chạy và dừng task khi bạn bảo, ví dụ “tạo task … giao cho Claude Code, project Demo, rồi cho chạy luôn”; tạo và sửa cụm agent, skill, tạo lịch, thêm project cũng được. Agent được làm những gì là do bạn tick ở **Cài đặt**, xem [Chọn agent được làm gì](mcp-workbench.md#chọn-agent-được-làm-gì).

Phiên nào chỉ cần trò chuyện hoặc đọc code thì bỏ tick **workbench**, lúc mở phiên hoặc ở nút **MCP: …** trên đầu phiên: agent của phiên đó không còn thấy task, project hay làm được gì trong workbench, và mỗi tin nhắn đỡ tốn token cho phần mô tả tool. Tick lại giữa chừng được; thay đổi có hiệu lực từ tin nhắn sau và agent được báo. Nút **Chốt danh sách task** vẫn dùng được khi bỏ tick.

- Agent làm các việc đó ngay, không hỏi lại. Mỗi việc nó làm đều được ghi ở **Nhật ký**, kèm số của phiên chat.
- Cho task chạy nghĩa là một agent khác sẽ sửa file thật trong project của task.
- Phiên chat mở từ bản workbench cũ cũng có các tool này từ tin nhắn kế tiếp.

**Nối thêm MCP server.** Phiên chạy bằng Claude Code dùng được các [MCP server bạn đã khai báo](agent.md#skill-và-mcp-server) ở **Cài đặt**, ví dụ một MCP server của Kubernetes để hỏi “có pod nào đang lỗi không”. Tick server lúc mở phiên, hoặc bấm **MCP: …** trên đầu phiên để tick và bỏ giữa chừng; thay đổi có hiệu lực từ tin nhắn sau. Phiên nào không tick thì không có server nào, và phiên mới không tự lấy lại lựa chọn của phiên trước: nó mở ra với riêng **workbench** được tick.

- Agent được dùng tool của server đã tick mà không hỏi lại, kể cả tool làm thay đổi hệ thống thật; mặc định là **mọi tool** của server. Workbench không biết tool nào chỉ xem, tool nào thay đổi, nên việc “agent trong phiên chat không sửa file” không che được phần này. Nếu chỉ cần tra cứu, hãy cấp cho server tài khoản chỉ xem, hoặc chọn riêng tool như dưới đây.
- **Chọn riêng vài tool.** Dưới mỗi server đang tick có nút **Chọn tool**: chỉ tick những tool cần, agent sẽ không thấy các tool còn lại, nên đỡ tốn token khi server có cả trăm tool. Trong phiên đang mở, tick xong bấm **Áp dụng**. Chi tiết ở [Skill và MCP server](agent.md#skill-và-mcp-server).
- Mỗi tin nhắn gửi đi kèm một lời dặn agent: chỉ gọi tool làm thay đổi khi bạn yêu cầu rõ, việc không làm lại được thì chờ bạn đồng ý. Đây là lời dặn, không phải khóa cứng.
- Server bị xóa ở **Cài đặt** thì các phiên đang tick nó tự bỏ qua. Phiên chạy bằng provider chuẩn OpenAI không nối được MCP server bạn khai báo; nó chỉ có ô **workbench**.

**Đính kèm.** Bấm **Đính kèm**, kéo thả file vào ô nhập, hoặc dán ảnh. Mỗi tin nhắn tối đa 10 file, mỗi file tối đa 10 MB.

- Claude Code nhận file chữ, ảnh, PDF và Excel.
- Provider chuẩn OpenAI chỉ nhận file chữ và Excel, mỗi file tối đa 200 KB chữ.
- File Excel phải không mã hóa, giống như ở Nhập Excel.
- File nằm trong `data\chats\<số phiên>\` và bị xóa cùng phiên. Nội dung tin nhắn và file được gửi tới provider của phiên, nên đừng đính kèm mật khẩu, khóa API hay dữ liệu cá nhân của người khác.

**Trả lời nhanh OK.** Khi agent hỏi bạn có đồng ý không, bấm nút **OK** cạnh nút Chốt danh sách task: workbench gửi ngay chữ “OK” cho agent, khỏi phải gõ. Tin nhắn và file bạn đang soạn dở vẫn giữ nguyên.

**Chốt thành task.**

1. Khi đã trao đổi xong, bấm **Chốt danh sách task**. Agent tổng hợp cuộc trò chuyện thành một bảng task: tiêu đề, nội dung giao việc, người nhận, project, độ ưu tiên, giờ bắt đầu, hạn chót, skill, và các mục [backlog](#backlog) mà task đến từ đó (nếu có).
2. Workbench kiểm tra từng task theo đúng quy tắc của Nhập Excel và ghi lỗi ngay trên dòng. Muốn sửa thì nhắn agent rồi chốt lại; bảng mới nhất nằm ở cuối.
3. Bỏ tick những task chưa muốn tạo, rồi bấm **Tạo N task**. Chưa bấm thì chưa có task nào được tạo.
4. Task vào cột **Cần làm** và chưa chạy; khung chat ghi lại số của từng task kèm đường dẫn. Task giao cho agent hoặc cụm agent có giờ bắt đầu thì tới giờ tự chạy.

Mỗi task trong một bảng chỉ tạo được một lần. Một bảng tối đa 100 task. File đính kèm trong phiên chat không tự đi theo task: điều gì task cần biết thì phải nằm trong nội dung giao việc.

**Phiên dài.** Cạnh tên model có dòng **Ngữ cảnh N%**: agent đang mang theo bao nhiêu phần sức chứa của nó; rê chuột để xem số token. Gần đầy thì phần trò chuyện cũ được tự tóm gọn, và khung chat hiện một dòng báo tại đúng chỗ đó. Bạn cũng bấm **Tóm gọn** được bất cứ lúc nào, ví dụ trước khi chuyển sang chủ đề khác. Tin nhắn trên trang vẫn còn đủ để đọc lại; chỉ thứ agent mang theo là gọn đi. Chi tiết ở mục [Khi phiên quá dài](#khi-phiên-quá-dài-tóm-gọn-ngữ-cảnh).

**Token.** Chat chạy ngay, không xếp vào hàng chờ của task. Token của chat tính vào trần token mỗi ngày và hiện ở **Mức dùng**; chạm trần thì lượt trả lời đang chạy bị dừng và không gửi thêm được cho tới ngày hôm sau hoặc tới khi nâng trần.

## Agent làm việc ở đâu

Mọi task, kể cả task của cụm, chạy thẳng trong thư mục của project. Thư mục có dùng git thì agent làm trên nhánh đang checkout; workbench không tạo worktree hay nhánh riêng và **không commit**: thay đổi của agent nằm đó ở dạng chưa commit, lẫn với phần bạn đang sửa dở, để bạn tự xem và commit.

Hệ quả cần biết:

- **Mỗi project chỉ chạy một task một lúc.** Task khác của cùng project nằm chờ trong hàng cho tới khi task đang chạy dừng. Task của project khác vẫn chạy song song.
- **Không có lớp cách ly.** Agent sửa file thật của bạn ngay khi chạy, trước khi bạn duyệt. Muốn an toàn thì commit việc của bạn trước khi cho agent chạy, hoặc bật “Duyệt plan trước”.
- **Phần “Thay đổi” của task** là mọi thay đổi trong thư mục dự án kể từ lần chạy đầu của task: phần đã commit sau mốc đó, phần chưa commit và file mới. Nó gồm cả phần bạn hoặc task khác sửa trong thời gian đó.
- **Nhận kết quả** chỉ đánh dấu task `Xong`, để task phụ thuộc chạy được. Không merge, không commit.
- **Bỏ task** chỉ đóng task lại. Workbench không hoàn tác phần agent đã sửa, vì nó nằm lẫn với việc của bạn; muốn bỏ phần đó thì bạn tự làm bằng git.

**Thư mục không dùng git.** Project không bắt buộc là repo git: thư mục tài liệu, thư mục ghi chú hay bất cứ thư mục nào trên máy đều thêm được (trừ cả một ổ đĩa). Thư mục nằm trong một repo git thì project trỏ tới gốc của repo đó. Với thư mục không dùng git:

- Agent chạy, hàng chờ, nhận kết quả, bỏ task, mở lại đều như thường.
- **Phần “Thay đổi” không liệt kê được gì**, trên trang của task lẫn lệnh `/diff` của Telegram: workbench dùng git để so thư mục với lúc task bắt đầu. Bạn đọc tóm tắt của agent (agent được dặn kể rõ file đã tạo, sửa, xóa) rồi mở thư mục để kiểm tra.
- **Không có cách quay lui** khi agent sửa hỏng. Nên giữ bản sao của file quan trọng, hoặc bật “Duyệt plan trước”.
- Sau này bạn chạy `git init` trong thư mục thì task tạo từ đó trở đi xem được thay đổi; task đã chạy từ trước thì vẫn không, vì không có mốc để so.

Task tạo từ bản workbench cũ, đã có worktree riêng trong `data\worktrees\`, vẫn theo cách cũ: làm tiếp trong worktree đó, tự commit sau mỗi lần chạy, merge khi nhận kết quả, xóa worktree và nhánh khi bỏ.

## Phiên làm việc và lịch sử

Mỗi task là một phiên trò chuyện riêng với agent, giống mỗi lần bạn mở một chat mới trong Claude Code.

| Việc trong workbench | Tương đương khi dùng Claude Code trực tiếp |
|---|---|
| Tạo task mới | Mở một chat mới |
| Bình luận rồi **Gửi và chạy tiếp**, hoặc chạy lại task | Mở lại chat cũ để nói tiếp |
| Task b chạy sau task a trên cùng project | Chat mới: không nhớ chat cũ, chỉ thấy file trong thư mục |
| Task b **nối tiếp phiên** của task a | Chép chat cũ thành một chat mới rồi nói tiếp ở chat mới |

**Task của Claude Code.**

- Claude Code tự lưu phiên, tại `~/.claude/projects/<đường dẫn thư mục dự án>/<id phiên>.jsonl`. Trong tên thư mục, các ký tự không phải chữ và số của đường dẫn được thay bằng `-`, ví dụ `D:\GITHUB\hana` thành `D--GITHUB-hana`. Đây cũng là nơi lưu các phiên bạn mở bằng Claude Code (terminal hoặc VS Code) ở thư mục đó.
- Workbench chỉ giữ id phiên của từng task. Lần chạy sau của task, workbench gọi `claude -p --resume <id phiên>` và chỉ gửi thêm các bình luận agent chưa đọc; Claude Code tự nạp lại cuộc trò chuyện cũ.
- Task càng nhiều lượt thì mỗi lượt sau càng tốn token, vì lịch sử cũ được nạp lại. Việc mới không liên quan thì nên tạo task mới. Để task nghỉ quá 1 giờ rồi mới chạy tiếp thì lượt đầu còn tốn hơn nữa; xem [Chạy tiếp một task cũ tốn bao nhiêu](#chạy-tiếp-một-task-cũ-tốn-bao-nhiêu).
- Muốn task b biết việc task a đã làm: cho task b nối tiếp phiên của task a (mục dưới), bình luận tiếp vào task a, hoặc ghi rõ trong đề bài của task b.
- Nối tiếp một phiên của workbench từ terminal: chạy `claude --resume <id phiên>` trong thư mục dự án. Giao diện chưa hiện id phiên; id là tên file `.jsonl` trong thư mục nói trên. Chưa kiểm chứng việc các phiên này có hiện trong danh sách lịch sử của plugin VS Code hay không.

**Task của provider chuẩn OpenAI.** Workbench tự lưu cuộc trò chuyện của task trong file database và gửi lại cả cuộc trò chuyện ở mỗi lần gọi model.

**Task của cụm agent.** Cụm chạy bằng Claude Code giữ một phiên chung: các agent của cụm nối tiếp nhau trong phiên đó, và lần chạy sau nối tiếp phiên của lần chạy trước, chỉ nhận ghi chú mới (xem [Cụm agent](agent.md#cụm-agent)). Cụm chạy bằng provider chuẩn OpenAI không nối phiên: mỗi lần chạy lại, cụm nhận lại cả đề bài kèm mọi bình luận của bạn.

**Phiên chat** lưu và nối phiên theo đúng cách của task: Claude Code giữ phiên của nó và workbench chỉ giữ id phiên; với provider chuẩn OpenAI thì workbench giữ cả cuộc trò chuyện.

### Trao đổi được giữ bao lâu

Workbench không tự xóa cuộc trao đổi nào theo thời gian: chúng nằm trong file database cho tới khi bạn tự xóa.

| Thứ | Giữ bao lâu | Mất khi nào |
|---|---|---|
| Trao đổi trong task: lời của bạn, lời của agent, hình và file đính kèm | Không giới hạn | Bạn xóa task. Task agent đã chạy thì không xóa được, chỉ **Bỏ task** được; task đã bỏ vẫn giữ nguyên trao đổi |
| Phiên chat và tin nhắn | Không giới hạn | Bạn xóa phiên chat |
| Lần chạy, token, chi phí, Nhật ký | Không giới hạn | Không tự mất. Trang **Nhật ký** chỉ hiện 300 sự kiện gần nhất |
| [Log chi tiết](log-bao-mat.md#log-chi-tiết) ở `data\logs` | 14 ngày | Workbench tự xóa file cũ hơn |
| Phiên của Claude Code (trí nhớ của agent) | 30 ngày, theo mặc định của Claude Code | Claude Code tự dọn, không phải workbench |

**Chữ còn nhưng trí nhớ của agent thì không.** Dòng cuối của bảng là thứ dễ nhầm: chữ trên trang task và trang Chat giữ mãi, còn thứ giúp agent nhớ việc đã làm là file phiên do Claude Code quản lý (xem ở trên). Theo tài liệu của Claude Code, nó tự xóa file phiên cũ hơn 30 ngày.

- **Task.** Phiên đã bị xóa mà bạn bình luận tiếp vào task cũ: lần chạy đó báo lỗi vì không nối lại được phiên, workbench bỏ phiên cũ và hỏi bạn muốn chạy tiếp thế nào. Xem mục [Khi phiên cũ của agent không còn](#khi-phiên-cũ-của-agent-không-còn) ngay dưới.
- **Chat.** Tin nhắn đó báo không nối lại được phiên; tin nhắn sau bắt đầu phiên mới, bạn nhắc lại ý chính.
- **Muốn giữ lâu hơn** thì đặt `cleanupPeriodDays` (số ngày, nhỏ nhất là 1; `0` không hợp lệ) trong `~/.claude/settings.json`. Cài đặt này của Claude Code nên áp cho mọi phiên Claude Code trên máy, không riêng workbench. Chưa kiểm chứng Claude Code tính số ngày từ lúc tạo phiên hay từ lần dùng cuối.
- Task và phiên chat của provider chuẩn OpenAI không bị ảnh hưởng: workbench tự giữ cả cuộc trò chuyện trong database.

### Khi phiên cũ của agent không còn

Bạn mở lại một task cũ, viết bình luận rồi bấm **Gửi và chạy tiếp**, nhưng phiên của agent đã bị dọn: lần chạy đó báo lỗi. Nếu agent đã từng trả lời trong task, ngay trên ô bình luận hiện một câu hỏi với hai nút:

| Nút | Agent nhận được gì ở phiên mới | Tốn thêm |
|---|---|---|
| **Tóm tắt rồi chạy tiếp** | Đề bài, một bản tóm tắt phần đã trao đổi, vài lời gần nhất nguyên văn, và các bình luận mới của bạn | Một lần gọi model để tóm tắt |
| **Chạy tiếp, không tóm tắt** | Đề bài và mọi bình luận của bạn. Không có những gì agent đã trả lời | Không |

- **Tóm tắt lấy từ đâu.** Từ cuộc trao đổi workbench còn lưu: lời của bạn và lời của agent, tới câu trả lời gần nhất của agent. Bình luận bạn viết sau đó được coi là ghi chú mới và gửi nguyên văn. Việc tóm tắt dùng model đang chọn của task, không dùng tool nào, và tính vào token của lần chạy.
- **Bản tóm tắt nằm ở đâu.** Trong phần Trao đổi có thêm một dòng của **Workbench**; bấm vào để đọc bản tóm tắt đã gửi cho agent.
- **Cuộc trao đổi rất dài** thì các lời ở giữa được lược bớt trước khi tóm tắt, giữ phần đầu và phần gần nhất; mỗi lời quá dài bị cắt bớt.
- **Không tóm tắt được** (model lỗi, hoặc không trả về gì): task vẫn chạy tiếp bằng phiên mới không có bản tóm tắt, và log của lần chạy ghi rõ lý do.
- **Workbench không tự chọn.** Nó không tự chạy lại và không tự tóm tắt. Bỏ qua câu hỏi và bấm chạy như thường thì giống “Chạy tiếp, không tóm tắt”.
- File agent đã tạo hoặc sửa trước đây vẫn nằm trong thư mục dự án; thứ mất chỉ là trí nhớ của agent về cuộc trò chuyện.
- Agent chưa từng trả lời trong task thì không có gì để tóm tắt: workbench không hỏi, lần chạy sau bắt đầu phiên mới từ đề bài.
- Câu hỏi này chỉ có trên trang task. Qua bot Telegram và cổng MCP, task chỉ báo lỗi; cho chạy lại từ đó thì là chạy tiếp không tóm tắt. Trang Chat chưa có: tin nhắn sau bắt đầu phiên mới như nói ở trên.

### Nối tiếp phiên của task khác

Một task có thể bắt đầu bằng trí nhớ của một task khác thay vì bắt đầu từ đầu. Hợp khi nhiều task nối nhau làm một việc lớn: task sau không phải tìm hiểu lại những gì task trước đã biết.

- **Chép, không dùng chung.** Ở lần chạy đầu, task sau nhận một **bản sao** phiên của task trước rồi đi tiếp trên bản sao đó. Phiên của task trước giữ nguyên: chạy lại task trước sau này, nó không thấy phần của task sau. Từ lần chạy thứ hai, task sau dùng phiên của riêng nó như mọi task khác.
- **Điều kiện.** Hai task cùng giao cho **một agent** (cùng provider) và cùng **project**. Task giao cho cụm agent hoặc do người làm thì không nối phiên được.
- **Cũng là chờ.** Nối tiếp phiên của task nào thì tự chờ task đó xong mới chạy. Bỏ việc chờ là bỏ luôn việc nối phiên.
- **Chọn ở đâu.** Trong hộp thoại task, mục **Chạy sau task khác**, ô **Phiên làm việc của agent**: “Phiên mới” (mặc định) hoặc “Nối tiếp phiên của #…”, kể cả task đã xong. Hoặc kéo thả trên trang **Sơ đồ**. Với chuỗi mẫu thì tick **Các bước nối tiếp phiên của nhau** (và **Tóm gọn phiên trước mỗi bước** nếu muốn tóm gọn).
- **Nhiều task nối nhau.** Task 3 nối phiên task 2, task 2 nối phiên task 1 thì task 3 nhớ cả task 1 và task 2. Một task có thể được nhiều task khác nối vào (rẽ nhánh), nhưng mỗi task chỉ nối phiên của một task.
- **Đã chạy thì khóa.** Agent đã bắt đầu làm task thì phiên đã chép xong, không đổi được nữa. Task đã bấm chạy nhưng còn chờ lượt trong hàng chờ, chưa chạy lần nào, thì vẫn nối, bỏ nối và tick tóm gọn được: phiên chỉ được chép lúc task bắt đầu chạy. Nối xong task ở nguyên trong hàng chờ và chờ thêm task kia.
- **Không nối được thì vẫn chạy.** Task trước chưa từng chạy, phiên của nó đã bị Claude Code xóa (Claude Code tự dọn phiên cũ), hoặc hai task không còn cùng agent và project: task sau chạy bằng phiên mới, và log của lần chạy cùng Nhật ký ghi rõ lý do.
- **Cái giá.** Task nối tiếp phiên mang theo cả cuộc trò chuyện của task trước, nên tốn token hơn phiên mới. Phiên dài quá thì được tóm gọn như mục dưới, và chi tiết của các task đầu có thể mờ đi.
- **Tóm gọn trước khi làm.** Tick ô **Tóm gọn phiên đó trước khi làm** (ngay dưới ô Phiên làm việc của agent, hoặc bấm vào đường nối trên trang Sơ đồ) thì ở lần chạy đầu workbench chép phiên của task trước, cho agent tóm gọn **bản chép** thành một bản tóm tắt, rồi mới giao việc. Task sau nhẹ token hơn, đổi lại tốn thêm một lượt tóm gọn lúc bắt đầu và agent không còn nhớ từng chi tiết. Phiên của task trước vẫn giữ nguyên, đầy đủ. Bản tóm tắt hiện trong log của lần chạy. Không tóm gọn được (ví dụ phiên còn quá ngắn) thì task vẫn chạy với bản sao đầy đủ, và log ghi rõ lý do. Mặc định không tick.

Lịch định kỳ, bot Telegram và cổng MCP chưa đặt được việc nối tiếp phiên; task tạo từ đó chạy phiên mới. Task tạo từ chuỗi mẫu (kể cả qua Telegram và MCP) thì theo hai ô tick của chuỗi: nối tiếp phiên và tóm gọn.

**Trang Sơ đồ.** Mỗi task là một ô, xếp từ trái sang phải theo thứ tự chạy. Kéo nút tròn ở mép phải của một task rồi thả vào task khác để nối: task được thả vào chờ task kia xong và nối tiếp phiên của nó. Không tiện kéo thì bấm nút tròn rồi bấm task đích. Nét liền là chờ và nối tiếp phiên, nét đứt là chỉ chờ. Bấm vào một đường nối để đổi giữa hai kiểu, bật tắt việc tóm gọn phiên trước khi làm, hoặc xóa. Kéo giữa hai task không nối phiên được thì trang báo lý do và không nối gì. Trang lọc theo project; task đã xong ẩn sẵn, trừ task mà một task còn mở đang nối tới. Sơ đồ không lưu gì riêng: nó chỉ hiển thị và ghi đúng hai thông tin nằm trên task, là “chờ task nào” và “nối phiên của task nào”.

### Khi phiên quá dài: tóm gọn ngữ cảnh

Mỗi model chỉ nhận được một lượng chữ nhất định trong một lần gọi (ngữ cảnh). Phiên càng dài thì càng gần giới hạn đó. Tóm gọn là thay phần trò chuyện cũ bằng một bản tóm tắt, phần gần nhất giữ nguyên văn, để phiên đi tiếp được. Việc này áp dụng cho cả phiên chat và task.

| | Claude Code | Provider chuẩn OpenAI |
|---|---|---|
| Ai tóm gọn | Claude Code tự làm khi gần đầy | Workbench làm, vì provider không tự làm |
| Khi nào | Do Claude Code quyết định | Khi cuộc trò chuyện chiếm quá khoảng 70% chỗ dành cho nó trong giới hạn ngữ cảnh của provider |
| Cách làm | Tóm tắt phần cũ | Nấc 1: thay kết quả tool cũ bằng một dòng ghi chú, không tốn lần gọi model nào. Nấc 2, nếu vẫn dài: nhờ chính model đó tóm tắt phần cũ |
| Nút **Tóm gọn** ở Chat, nút **Tóm gọn phiên** ở trang task | Gửi lệnh `/compact` vào phiên | Tóm tắt ngay phần cũ |

**Tóm gọn phiên của một task.** Task trao đổi lâu thì mỗi lần chạy tiếp agent phải mang theo cả cuộc trao đổi, nên càng về sau càng tốn token. Ở trang task, cuối hàng nút dưới ô bình luận có dòng **Ngữ cảnh N%** (agent đang mang theo bao nhiêu phần sức chứa của nó; rê chuột để xem số token) và nút **Tóm gọn phiên**. Bấm nút thì:

- Agent chỉ tóm gọn, không làm thêm việc gì. Trong lúc đó task nằm ở cột **Đang làm** như khi agent chạy; xong thì task về đúng trạng thái trước đó (ví dụ Chờ duyệt). Workbench không tự nhận kết quả và không cho task đang chờ nó chạy.
- Phần Trao đổi có thêm một dòng của Workbench: “Đã tóm gọn phần cũ của phiên (khoảng … → … token)”. Bấm vào dòng đó để đọc bản tóm tắt agent giữ lại. Dòng **Ngữ cảnh N%** giảm theo.
- Lượt tóm gọn là một dòng trong bảng **Lần chạy** (ghi “tóm gọn phiên”), tính token như mọi lần chạy. Muốn ngừng giữa chừng thì bấm **Dừng agent**: phiên giữ nguyên như trước khi tóm gọn.
- Phiên còn quá ngắn thì agent không tóm gọn. Khi đó không có gì thay đổi, và phần Trao đổi có một dòng nói lý do.
- Nút chỉ có khi agent của task đang giữ một phiên (đã chạy ít nhất một lần) và mờ đi khi agent đang chạy. Task giao cho cụm agent chạy bằng Claude Code cũng có nút này; cụm chạy bằng provider chuẩn OpenAI thì không. Bot Telegram và cổng MCP không tóm gọn phiên của task.

Điều cần biết:

- **Trang Chat, phần Trao đổi và log của task vẫn giữ đủ.** Chỉ thứ agent mang theo là gọn đi. Tại chỗ tóm gọn có một dòng báo kèm số token trước và sau; ở Chat, bấm **Xem bản tóm tắt agent đang giữ** để đọc đúng thứ agent còn nhớ.
- **Sau khi tóm gọn, agent chỉ còn nhớ bản tóm tắt của phần cũ.** Bản tóm tắt được dặn giữ yêu cầu của bạn, các quyết định đã chốt, danh sách task đang bàn, tên file và việc đang làm dở; chi tiết từng câu chữ có thể không còn. Điều gì quan trọng mà bạn thấy thiếu trong bản tóm tắt thì nhắn lại cho agent.
- **Tóm gọn tốn token.** Mỗi lần tóm tắt là một lần gọi model, tính vào mức dùng của phiên hoặc task và vào trần ngày.
- **Giới hạn ngữ cảnh của provider chuẩn OpenAI** đặt ở **Cài đặt**, mục provider, ô **Giới hạn ngữ cảnh (token)**. Để trống là 100.000. Model có ngữ cảnh nhỏ hơn thì nhập đúng con số của nó, nếu không endpoint sẽ từ chối trước khi workbench kịp tóm gọn. Trong trường hợp đó workbench tóm gọn rồi gửi lại một lần.
- **Workbench đếm token của provider chuẩn OpenAI bằng số endpoint báo về**, phần chưa có số thì ước lượng khoảng 3 byte một token. Con số ở dòng **Ngữ cảnh N%** vì thế là gần đúng.
- **Cụm agent** không nối phiên nên không có gì để tóm gọn.

## Điều khiển việc chạy

Agent chỉ chạy khi bạn bấm chạy, gửi bình luận kèm chạy tiếp, duyệt plan (trên web hoặc qua Telegram), hoặc khi tới giờ bắt đầu của task hay giờ của lịch. Workbench không có nhịp tự chạy nền.

**Giờ bắt đầu.** Task ở cột “Cần làm” có thể hẹn giờ bắt đầu, mịn tới phút. Tới giờ, task giao cho agent hoặc cụm tự vào hàng chờ; task bạn tự làm chuyển sang “Đang làm”. Giờ đã lỡ lúc workbench tắt được chạy bù khi mở lại. Task còn phải chờ task khác thì vẫn chờ, dù đã tới giờ.

**Phụ thuộc.** Task có thể khai báo phải chờ task khác. Nó nằm trong hàng chờ cho tới khi mọi task nó phụ thuộc đã xong: task của agent thì kết quả đã được nhận, task bạn tự làm thì bạn đã đánh dấu xong. Workbench không cho tạo vòng chờ lẫn nhau. Task chờ một task khác còn có thể [nối tiếp phiên](#nối-tiếp-phiên-của-task-khác) của task đó; trang **Sơ đồ** vẽ các quan hệ này và cho nối bằng kéo thả.

**Duyệt plan trước khi làm.** Tùy chọn cho task giao cho một agent; cụm không có. Cho tới khi bạn duyệt, mỗi lần chạy agent chỉ có tool đọc và tìm kiếm (thêm tra cứu web nếu đang bật “dùng mọi tool”), không được cấp MCP server hay Chrome, và kết thúc bằng một bản plan. Bấm **Duyệt plan** để agent làm thật, hoặc viết bình luận rồi **Gửi và chạy tiếp** để agent sửa plan.

**Agent hỏi lại.** Agent được dặn không đoán khi thiếu thông tin mà dừng lại, kết thúc câu trả lời bằng một dòng `CẦN HỎI:`. Workbench thấy dòng đó thì đưa task sang cột “Chờ duyệt” để bạn trả lời bằng bình luận và **Gửi và chạy tiếp**.

**Tự nhận kết quả.** Tùy chọn cho task của agent hoặc cụm: chạy xong thì task chuyển luôn sang `Xong`, không chờ bạn duyệt. Hợp với chuỗi task phụ thuộc nhau. Task đang chờ duyệt plan hoặc chờ trả lời thì chưa được nhận. Task của cụm có [bước chấm](agent.md#cụm-agent) mà hết số vòng sửa vẫn chưa đạt thì cũng không tự nhận: nó ở lại chờ bạn duyệt.

**Lịch định kỳ.** Mỗi lịch có một biểu thức cron (5 trường, hoặc `@every 2h`, `@daily`), tính theo giờ của máy. Tới giờ, lịch tạo một task mới giao cho **người nhận** của lịch, là một agent (provider và model) hoặc một cụm agent, rồi đưa vào hàng chờ. Lịch cũng chọn được skill cho task của nó, giống hộp thoại task; skill bị xóa khỏi thư viện sau đó thì được bỏ qua. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task của lần trước chưa chạy xong. Qua [Telegram](telegram.md), lệnh `/lich` liệt kê các lịch và cho một lịch chạy ngay.

**Biểu đồ Gantt.** Vẽ kế hoạch (giờ bắt đầu tới hạn chót), lần agent chạy thực tế và mũi tên phụ thuộc. Xem theo giờ, ngày hoặc tuần, lọc theo project. Task chưa có mốc thời gian nào được liệt kê riêng bên dưới.

**Mở thư mục.** Nút mở thư mục của project có ở Cài đặt và ở trang của task; thư mục mở bằng trình quản lý file của máy. Ở Cài đặt, mỗi project còn có nút **Mở bằng VS Code** để mở thẳng thư mục đó trong VS Code; máy chưa cài VS Code thì workbench báo là không tìm thấy.

**Mở phiên của agent để đọc và gõ tiếp.** Task giao cho agent Claude Code, sau khi đã chạy ít nhất một lần, có một nút nhỏ hình cửa sổ lệnh: trên thẻ của task ở bảng (cạnh ô tick) và cạnh chữ **Trao đổi** ở trang của task. Phiên chat với agent Claude Code có nút đó ở đầu phiên. Bấm vào thì workbench mở một cửa sổ lệnh ở đúng thư mục agent đã làm và chạy `claude --resume` với mã phiên đó: Claude Code hiện lại mọi thứ agent đã làm và bạn gõ tiếp ngay tại đó.

- Những gì bạn gõ tiếp nhập vào chính phiên đó: lần sau task chạy lại (hoặc bạn nhắn tiếp ở Chat), agent nhớ cả đoạn đó. Vì vậy nút bị khóa khi agent đang chạy; đừng cho task chạy lại khi cửa sổ lệnh còn đang trả lời.
- Trong cửa sổ lệnh, Claude Code chạy với quyền của một phiên thường trên máy bạn, không theo các giới hạn workbench đặt cho agent (ví dụ phiên chat chỉ đọc).
- Phiên chat không gắn project chạy trong một thư mục riêng của workbench, nên cửa sổ lệnh mở ở thư mục đó chứ không phải một dự án của bạn.
- Phiên do workbench chạy không mở được trong tiện ích Claude Code của VS Code (tiện ích chỉ mở phiên do chính nó hoặc dòng lệnh tạo), nên workbench dùng cửa sổ lệnh.
- Chỉ có với agent Claude Code và cụm agent chạy bằng Claude Code. Agent và cụm dùng provider chuẩn OpenAI không có phiên kiểu này. Nút chỉ có trên giao diện, không có qua Telegram hay cổng MCP.

### Dừng agent đang chạy

Bấm **Dừng agent** để ngắt agent giữa chừng, giống nút dừng trong một khung chat. Nút có ở hai chỗ trên trang task: thanh thao tác ở đầu trang, và ngay dưới ô bình luận.

- **Dừng chỉ là dừng.** Task về **Chờ duyệt** và không bị coi là lỗi. Viết bình luận rồi bấm **Gửi và chạy tiếp** thì agent làm tiếp trong phiên cũ, vẫn nhớ việc đang làm. Không cần dặn gì thêm thì bấm **Chạy tiếp** trên thanh thao tác.
- **Lời agent đã nói tới lúc bị dừng được giữ lại** trong phần Trao đổi, theo sau là dòng “Bạn đã dừng agent ở đây”. Từng bước agent đã làm xem ở log của lần chạy; lần chạy đó ghi là “bạn dừng”.
- **File agent đã sửa vẫn nằm trong thư mục dự án**, có thể còn dở dang. Workbench không hoàn tác; nên xem phần **Thay đổi** trước khi cho chạy tiếp.
- **Token đã dùng vẫn được tính.**
- **Nhận kết quả sau khi dừng** nghĩa là bạn chấp nhận phần đã làm tới đó là đủ: task sang `Xong` và các task đang chờ nó chạy ngay, trên phần việc còn dở. Chỉ nên bấm khi phần còn lại không cần nữa.
- **Task bật tự nhận kết quả** mà bị dừng thì không tự xong, và task chờ nó vẫn chờ, cho tới khi bạn cho chạy tiếp tới xong hoặc tự bấm **Nhận kết quả**.
- **Task còn trong hàng chờ, chưa chạy** thì nút là **Rút khỏi hàng chờ**: task về `Đã hủy` ở cột Cần làm, bấm **Chạy tiếp** để xếp hàng lại.
- Dừng qua [Telegram](telegram.md) (`/stop`, nút **Dừng agent**) và qua cổng MCP (`stop_task`) cũng như vậy.

## Theo dõi agent đang chạy

Một lần chạy lâu có thể là agent đang làm thật, cũng có thể là đang kẹt.

**Ngay trong phần Trao đổi.** Trong lúc task chạy, cuối phần **Trao đổi** của trang task (ngay trên ô bình luận) có một dòng viền đứt, tự cập nhật:

> ● Agent đang chạy · 4 phút · 12 lượt · Đang: gọi Bash {"command":"go test ./..."}

- Bấm vào dòng đó để bung ra **các bước agent đã làm trong lần chạy này** (lời agent nói giữa chừng, tool nó gọi, bước của cụm, lỗi), mỗi bước một dòng; bấm lần nữa để thu lại. Danh sách tự cuộn bên trong nên không đẩy ô bình luận đi xa.
- **Xem log đầy đủ** trong khung đó mở log của lần chạy ở phần **Lần chạy**, có cả kết quả của từng tool.
- Task còn trong hàng chờ thì dòng ghi “Đang trong hàng chờ…”, hoặc đang chờ task nào xong. Agent chạy xong thì dòng biến mất và câu trả lời của agent hiện vào chỗ đó.

**Dòng tình trạng.** Thẻ của task trên bảng hiện một dòng tình trạng, tự cập nhật; trang của task hiện dòng này ở đầu trang **khi có cảnh báo**:

> Bước 2/3 · Người review · Chạy 4 phút · động tĩnh cuối 20 giây trước · 12 lượt · 35.000 token · Đang: gọi Bash {"command":"go test ./..."}

- **Bước** và vai trò chỉ có ở task giao cho cụm agent; task giao cho một agent thì dòng bắt đầu từ thời gian chạy.
- **Động tĩnh cuối** là lúc gần nhất agent có một sự kiện: gọi tool, nhận kết quả, viết trả lời, hoặc dùng thêm token.

Workbench cảnh báo trong hai trường hợp:

| Cảnh báo | Mặc định | Khi nào |
|---|---|---|
| Im lặng | 10 phút | Lần chạy không có động tĩnh nào trong ngần ấy phút |
| Lặp | 5 lần | Agent gọi cùng một thao tác (cùng tool, cùng tham số) ngần ấy lần liên tiếp |

Cảnh báo hiện ngay trên dòng tình trạng (đổi sang màu vàng), thành một dòng ở **Nhật ký** (`run.stalled`, `run.looping`), và gửi qua Telegram nếu đã ghép đôi, kèm nút **Dừng agent**. Mỗi loại chỉ báo một lần cho một lần chạy.

- **Workbench chỉ báo, không tự dừng agent.** Một lệnh build hay test dài cũng im lặng như một agent bị treo, nên lời cảnh báo nói “có thể đang kẹt”. Bạn xem log của lần chạy rồi quyết định bấm **Dừng agent** hay để chạy tiếp.
- Hai ngưỡng đổi được ở **Cài đặt**, mục **Giới hạn**, phần “Cảnh báo khi agent có vẻ kẹt”; đặt 0 là tắt cảnh báo đó. Số mới áp dụng từ lần chạy sau.
- Agent nối qua MCP đọc được tình trạng này bằng `get_task` (trường `progress`).

## Kiểm soát token

Trần tính trên **token mới**: token vào không lấy từ cache cộng token ra. Token đọc từ cache được ghi riêng và không tính vào trần. Cách tính này áp dụng cho cả Claude Code chạy bằng gói subscription, nơi không có hóa đơn theo token.

| Giới hạn | Mặc định | Khi chạm |
|---|---|---|
| Trần token mỗi ngày | 5.000.000 | Agent đang chạy bị dừng (kể cả lượt trả lời trong Chat), hàng chờ tạm nghỉ tới ngày hôm sau hoặc tới khi nâng trần; nút [viết lại nội dung](#nhờ-model-viết-lại-nội-dung) cũng ngừng |
| Trần token cho một task | 1.000.000 | Lần chạy bị dừng, task chuyển sang `Lỗi`; nâng trần mới chạy tiếp được |
| Số agent chạy cùng lúc | 2 | Task còn lại nằm chờ |
| Số lượt tối đa của một lần chạy | 50 | Lần chạy bị dừng, phần đã làm được giữ lại |

Trong lúc Claude Code đang chạy, số token ra của tin nhắn đang sinh được ước lượng từ độ dài nội dung; con số chính xác được ghi lại khi lần chạy kết thúc bình thường.

### So với hỏi đáp bằng Claude trong VS Code

Cùng một thư mục dự án, cùng một câu hỏi thì mỗi lượt trong VS Code tốn nhiều token hơn một lượt của task trong workbench. Việc lớn giao cho task thì tổng token thường cao hơn, vì agent tự chạy nhiều lượt.

| | VS Code + Claude | Task trong workbench |
|---|---|---|
| Phần nạp sẵn mỗi lượt, trước khi hỏi gì | khoảng 47.000–60.000 token | khoảng 32.000–45.000 token |
| Cùng model Haiku, cùng thư mục | khoảng 51.600 | khoảng 37.500 |
| Vì sao chênh | nạp thêm công cụ của VS Code, file đang mở, đoạn đang chọn | chỉ nạp phần gốc của Claude Code và lời giao việc |
| Khi phiên dài ra | một phiên hỏi mãi, lượt sau mang theo cả lịch sử | mỗi task một phiên mới, bắt đầu lại từ phần nạp sẵn |
| Số lượt cho một việc | ít: hỏi câu nào tính câu đó | nhiều: agent tự đọc file, sửa, chạy thử |

- **Hỏi đáp ngắn:** task trong workbench nhẹ hơn mỗi lượt; VS Code nặng hơn khoảng 40%.
- **Việc lớn:** task thường tốn hơn về tổng, do số lượt agent tự chạy chứ không do mỗi lượt nặng hơn.
- **Hỏi lâu trong một phiên VS Code** là kiểu tốn nhất. Đổi chủ đề thì mở phiên mới.
- Từ lượt thứ hai, phần lớn token là đọc lại từ cache, rẻ hơn nhiều so với lượt đầu và không tính vào trần của workbench. Điều này chỉ đúng khi lượt sau đến trong vòng khoảng 1 giờ; xem mục ngay dưới.

Các con số trên là ước lượng, đo từ nhật ký phiên của Claude Code trên một máy với một dự án (8 phiên VS Code, 12 phiên chạy theo cách của workbench). Máy của bạn sẽ khác tùy số plugin, skill, MCP server và độ dài file `CLAUDE.md` đang dùng.

### Chạy tiếp một task cũ tốn bao nhiêu

Bình luận rồi bấm **Gửi và chạy tiếp** tốn token theo cùng một cách với việc nhắn tiếp vào một chat cũ trong VS Code. Ở cả hai nơi, mỗi lượt agent đều nhận lại cả cuộc trò chuyện từ đầu. Thứ làm việc đó rẻ là cache: phần đã gửi gần đây được đọc lại với giá thấp. Cache của Claude Code giữ được khoảng 1 giờ kể từ lượt gần nhất.

Bảng dưới là phần của cuộc trò chuyện cũ được đọc từ cache ở lượt đầu sau khi bạn nhắn tiếp:

| Bạn quay lại sau | Task trong workbench | VS Code + Claude |
|---|---|---|
| Dưới 5 phút | khoảng 88% | khoảng 98% |
| 5 đến 60 phút | khoảng 90% | khoảng 96% |
| 1 đến 24 giờ | khoảng 7% | khoảng 22% |

- **Trong vòng 1 giờ:** chạy tiếp rẻ, dù mỗi lần chạy của task là một lần mở lại Claude Code. Phần lớn cuộc trò chuyện cũ được đọc từ cache.
- **Quá 1 giờ:** cache đã hết hạn, nên ở lượt đầu cả cuộc trò chuyện cũ được tính như token mới. Theo bảng giá API của Anthropic, đọc từ cache có giá bằng 1/10 token vào thường, còn ghi cache mới có giá gấp 2 lần; phần trò chuyện cũ ở lượt đó vì thế đắt hơn khoảng 20 lần. Các lượt sau của cùng lần chạy lại đọc từ cache.
- **Phần tính lại này đi vào trần token.** Trần của workbench tính trên token mới, và token ghi cache mới là token mới. Ví dụ task đã có 100.000 token trò chuyện, để qua đêm rồi chạy tiếp: lượt đầu dùng ngay khoảng 100.000 token của trần task và trần ngày.
- **Đổi model giữa chừng cũng mất cache.** Cache tính riêng theo từng model, nên lượt đầu sau khi đổi model tính lại cả cuộc trò chuyện, kể cả khi agent vừa chạy xong. Chưa đo việc đổi MCP server hoặc skill có làm mất cache hay không.
- **Nên làm gì.** Còn điều muốn dặn thêm thì dặn trong vòng 1 giờ sau khi agent xong. Task đã dài mà để lâu mới quay lại, và việc tiếp theo không cần agent nhớ từng chi tiết, thì tạo task mới và ghi rõ trong đề bài sẽ nhẹ hơn.

Các con số trên đo từ nhật ký phiên của Claude Code trên một máy: 70 lượt chạy theo cách của workbench và 1.555 lượt trong VS Code. Cột workbench gồm mọi lần chạy `claude -p --resume` trên máy đó, không riêng của workbench, và dòng “1 đến 24 giờ” của cột này chỉ có 6 lượt. Chưa rõ vì sao trong vòng 1 giờ workbench thấp hơn VS Code vài điểm. Thời hạn 1 giờ là điều thấy được trên máy đo; loại tài khoản khác có thể có thời hạn khác.

## Báo cáo

Trang **Báo cáo** tổng hợp kết quả của một kỳ để bạn xem lại hoặc mang đi báo cáo. Chọn **Tuần**, **Tháng** hoặc **Năm**, bấm mũi tên để lùi về kỳ trước hay tới kỳ sau, và lọc theo project nếu cần. Tuần tính từ thứ hai tới chủ nhật, theo giờ của máy.

| Phần | Nội dung |
|---|---|
| **Tổng quan** | Task xong (đúng hạn, trễ hạn, thời gian hoàn thành trung bình), task tạo mới, task bị bỏ, task còn mở và quá hạn, lần chạy của agent và tỷ lệ thành công, token mới, chi phí, thời gian agent chạy, số sự cố, số lần agent cần bạn (hỏi lại, plan chờ duyệt). Mỗi số kèm mức tăng giảm so với kỳ liền trước |
| **Theo thời gian** | Hai biểu đồ cột (task tạo mới và task xong; token mới) kèm bảng số liệu. Kỳ tuần và tháng chia theo ngày, kỳ năm chia theo tháng |
| **Theo project** | Mỗi project một dòng: task tạo mới, xong, trễ hạn, còn mở, quá hạn, lần chạy, tỷ lệ thành công, token, chi phí, thời gian agent chạy |
| **Theo người nhận** | Cùng các cột đó cho từng người nhận: bạn, từng agent (provider và model), từng cụm agent, và một dòng riêng cho trang Chat |
| **Theo model** | Lần chạy, lượt chat, token vào, ra, từ cache và chi phí của từng model |
| **Task xong trong kỳ** | Từng task: xong lúc nào, mất bao lâu, đúng hay trễ hạn, token đã dùng |
| **Task quá hạn chưa xong** | Task còn mở mà đã qua hạn chót, trễ nhiều nhất đứng trước |
| **Sự cố** | Lần chạy lỗi, lần bị ngắt giữa chừng, cảnh báo agent im lặng hoặc lặp, lần chạm trần token |

**Xuất Excel.** Nút **Xuất Excel** tải file `.xlsx` của kỳ đang xem, mỗi phần ở trên là một sheet (8 sheet), sheet đầu đặt số của kỳ này cạnh kỳ trước và mức chênh lệch. Ngày giờ và con số là ô ngày, ô số thật của Excel nên lọc, sắp xếp và tính tiếp được.

**Nhờ agent viết báo cáo.** Agent trong trang Chat và agent ngoài đã nối đọc được báo cáo bằng tool `get_report` (nhóm **Xem**, bật sẵn), với tham số `period` (`week`, `month`, `year`), `date` (một ngày trong kỳ) và `project` (tên project). Ví dụ hỏi trong Chat: “tổng kết tuần này giúp tôi, so với tuần trước” hay “viết báo cáo tháng 11 của project Demo”. Tool trả cùng số liệu với trang Báo cáo; danh sách task xong, task quá hạn và sự cố mỗi loại tối đa 50 dòng.

**Qua Telegram.** Gửi `/report` cho bot để xem các số tổng của tuần này (hoặc `/report thang`, `/report nam`) và nhận file Excel; gửi `/homnay` để xem tóm tắt trong ngày, hoặc đặt giờ để bot tự gửi mỗi ngày. Xem [Telegram](telegram.md).

Cần biết khi đọc số:

- Một task tính là **xong** ở thời điểm nó chuyển sang cột Xong (bạn nhận kết quả, hoặc tự đánh dấu xong). Với database tạo từ bản cũ, task đã xong từ trước lấy giờ của dòng nhật ký nhận kết quả, không có thì lấy lần sửa cuối.
- **Còn mở** và **quá hạn** tính ở cuối kỳ; kỳ đang diễn ra thì tính ở lúc lập báo cáo. Task đã xong rồi được mở lại coi như chưa từng xong.
- Lần chạy tính vào kỳ theo lúc nó bắt đầu. Tỷ lệ thành công tính trên các lần chạy có kết quả (thành công hoặc lỗi), không tính lần bạn bấm dừng.
- Token và chi phí gồm cả lượt trả lời trong trang Chat. “Token mới” là token vào không lấy từ cache cộng token ra, như ở trang Mức dùng.
- Task đã xóa không còn trong báo cáo, kể cả báo cáo của kỳ cũ.
