# Nối agent khác vào workbench (MCP)

[← Về trang giới thiệu Workbench](../README.md)

Workbench tự là một MCP server. Agent nối vào thì hỏi thẳng được workbench đang có gì và làm việc trong đó (task, cụm agent, skill, lịch, …), thay vì bạn phải mở giao diện. Hai nơi dùng nó:

- **Agent trong trang Chat** được nối sẵn, không cần làm gì. Phiên nào không cần thì bỏ tick **workbench** ở phiên đó, xem [Chat với agent](su-dung.md#chat-với-agent).
- **Agent ngoài** như Codex hay Claude Code chạy ở terminal: nối theo hướng dẫn trong **Cài đặt**, mục **Nối agent khác vào workbench**. Mục đó có sẵn lệnh và đoạn cấu hình đúng với máy của bạn để chép.

| Cách nối | Dùng khi | Cấu hình |
|---|---|---|
| HTTP | Agent nối được MCP qua địa chỉ web | `http://127.0.0.1:7900/mcp`. Claude Code: `claude mcp add --transport http workbench http://127.0.0.1:7900/mcp` |
| Chạy một lệnh (stdio) | Agent chỉ nối MCP bằng cách chạy một lệnh | Lệnh `workbench.exe mcp`. Codex: thêm vào `config.toml` mục `[mcp_servers.workbench]` với `command` là đường dẫn tới `workbench.exe` và `args = ["mcp"]` |

`workbench.exe mcp` chỉ là cầu nối: nó chuyển lời gọi của agent tới workbench đang chạy. Workbench chưa chạy thì agent nhận được lỗi nói rõ điều đó. Nếu workbench nghe ở địa chỉ khác mặc định thì thêm `-addr <địa chỉ>` sau `mcp`.

## Chọn agent được làm gì

Tool của cổng này chia thành 10 nhóm. Trong **Cài đặt**, mục **Nối agent khác vào workbench**, phần **Agent được làm gì**, bạn tick nhóm nào thì agent dùng được tool của nhóm đó. Nhóm bỏ tick thì agent không thấy tool, và có gọi thẳng tên tool cũng bị từ chối.

- Lựa chọn này áp dụng chung cho agent trong trang Chat và mọi agent ngoài (Codex, Claude Code ở terminal, …), có hiệu lực ngay. Agent ngoài đang nối sẵn phải nối lại mới thấy tool của nhóm vừa bật.
- Chỉ bạn đổi được lựa chọn này, trên giao diện. Không có tool nào cho agent tự bật thêm nhóm.
- Bỏ tick hết thì phiên Chat không còn tool nào của workbench. Ô **workbench** của từng phiên chat chỉ bật tắt trong phạm vi này: nhóm đang tắt ở đây thì phiên có tick cũng không dùng được.

| Nhóm | Mặc định | Tool | Việc |
|---|---|---|---|
| **Xem** | Bật | `overview` | Tình trạng chung: số task theo trạng thái, hàng chờ, token hôm nay, tên các project, người nhận việc, skill |
| | | `list_projects`, `list_assignees`, `list_skills`, `list_schedules` | Project; người nhận việc (provider và model, cụm agent); thư viện skill; lịch định kỳ |
| | | `list_templates` | Các mẫu task đã soạn: tên mẫu, tiêu đề và nội dung của task sẽ tạo, người nhận, project; kèm các chuỗi tuần tự, ghi từng bước sẽ tạo task gì; gửi `name` thì lấy riêng một mẫu với nội dung đầy đủ (xem [Mẫu task](su-dung.md#mẫu-task)) |
| | | `list_tasks`, `get_task` | Tìm task theo từ khóa, trạng thái, project, người nhận, độ ưu tiên; đọc một task kèm các lần chạy và bình luận (bình luận có hình thì kèm tên hình ở `images`; nội dung hình không đi qua cổng MCP; bình luận có `author` là `system` là lời do workbench ghi, ví dụ bản tóm tắt gửi cho agent khi phiên cũ không còn, hoặc dòng đánh dấu chỗ người dùng dừng agent) |
| | | `list_backlog` | Các mục trong [backlog](su-dung.md#backlog): số, nội dung, project và các task đã tạo từ mỗi mục; lọc theo project, từ khóa, và lấy cả mục đã xong nếu cần |
| | | `get_crew`, `get_skill` | Định nghĩa đầy đủ của một cụm agent, kèm mức effort của cụm (`effort`), mức riêng của từng agent và các mức chọn được (`efforts`); nội dung một skill |
| | | `get_usage`, `list_activity`, `get_permissions` | Mức dùng token; nhật ký; quyền agent chạy task đang có |
| | | `get_report` | Báo cáo của một tuần, tháng hoặc năm, kèm số của kỳ trước (xem [Báo cáo](su-dung.md#báo-cáo)) |
| | | `get_logs` | Log chi tiết của workbench để tìm lỗi: lọc theo ngày, mức, từ khóa, số task (xem [Log chi tiết](log-bao-mat.md#log-chi-tiết)) |
| **Task** | Bật | `create_task`, `update_task` | Tạo task ở Cần làm (kèm `run` thì chạy ngay; kèm `backlog` là số các mục backlog mà task sinh ra từ đó); sửa task |
| | | `create_task_from_template` | Tạo task ở Cần làm từ một mẫu task, gọi theo tên mẫu; đổi được tiêu đề, nội dung, người nhận (`assignee`), project và ưu tiên (`priority`) riêng cho lần này, mẫu không đổi (kèm `run` thì chạy ngay) |
| | | `create_tasks_from_chain` | Tạo cả dãy task ở Cần làm từ một chuỗi tuần tự, gọi theo tên chuỗi: task sau tự chờ task trước xong nên chạy đúng thứ tự; chọn được project, người nhận, ưu tiên chung cho riêng lần này (kèm `run` thì các bước của agent vào hàng chờ ngay). Chuỗi đã tick “Các bước nối tiếp phiên của nhau” thì các task tạo ra cũng nối tiếp phiên của nhau; trong kết quả, `continueFrom` của một task là số task mà nó nối tiếp phiên. Chuỗi còn tick “Tóm gọn phiên trước mỗi bước” thì các task đó tóm gọn bản sao phiên trước khi làm (`compactSession` của chuỗi trong `list_templates`). Agent chưa tự đặt được việc nối tiếp phiên cho từng task |
| | | `run_task`, `stop_task` | Đưa task vào hàng chờ chạy; dừng agent đang chạy (task về `review`, phiên và phần đã làm được giữ, chạy tiếp được) hoặc rút task khỏi hàng chờ (task về `canceled`) |
| | | `create_template`, `update_template` | Soạn mẫu task mới; sửa mẫu đã có, gọi theo tên mẫu, chỉ trường có gửi mới đổi. Hai tùy chọn tự nhận kết quả và lập plan trước vẫn do bạn chọn ở trang Mẫu task |
| **Duyệt và xóa task** | Tắt | `approve_plan`, `accept_task` | Duyệt plan để agent làm thật; nhận kết quả của task đang chờ duyệt |
| | | `discard_task`, `delete_task` | Bỏ task; xóa hẳn task chưa từng chạy. Cả hai không làm lại được |
| | | `delete_template` | Xóa hẳn một mẫu task, không khôi phục được. Mẫu đang là một bước của chuỗi tuần tự thì không xóa qua đây |
| | | `delete_crew` | Xóa hẳn một cụm agent, không khôi phục được. Cụm còn task, lịch định kỳ hoặc mẫu task giao cho nó thì không xóa qua đây, agent nhận lại lời báo nói rõ thứ nào đang giữ. Cụm khác đang giao việc sang cụm bị xóa thì mất đường giao đó |
| **Cụm agent** | Bật | `create_crew`, `update_crew` | Tạo cụm (project chung, mức effort của cụm và của từng agent, agent, bước việc kể cả bước chạy phiên riêng và bước chấm lặp tới khi đạt, cụm được gọi sang); sửa cụm có sẵn. Mức effort phải là một mức provider Claude Code đang có; khi sửa, không gửi mức thì mức đang có được giữ nguyên, gửi chuỗi rỗng là về mức mặc định. Xóa cụm nằm ở nhóm Duyệt và xóa task |
| **Skill** | Bật | `create_skill`, `update_skill` | Thêm skill vào thư viện; sửa mô tả hoặc nội dung skill |
| **Lịch định kỳ** | Bật | `create_schedule` | Tạo lịch: tới giờ, lịch tự tạo task và cho agent hoặc cụm agent chạy |
| **Project** | Bật | `create_project` | Thêm project trỏ tới một thư mục đã có trên máy (không cần dùng git) |
| **Provider** | Tắt | `create_provider` | Thêm provider chuẩn OpenAI, không kèm API key |
| **MCP server cho agent** | Tắt | `list_mcp_servers`, `create_mcp_server` | Xem và khai báo MCP server cho agent Claude Code, không kèm biến môi trường hay header |
| **Quyền của agent** | Tắt | `update_permissions` | Bật tắt: Claude Code dùng mọi tool, điều khiển Chrome, provider chuẩn OpenAI chạy lệnh shell, tool cấp thêm, tool cấm |

Bốn nhóm tắt sẵn là những nhóm nên cân nhắc trước khi bật:

- **Duyệt và xóa task**: bỏ task, xóa task, xóa mẫu task và xóa cụm agent không làm lại được; duyệt plan và nhận kết quả vốn là chỗ bạn kiểm tra việc của agent.
- **Provider**: task giao cho một provider sẽ gửi nội dung giao việc và file trong project tới địa chỉ của provider đó.
- **MCP server cho agent**: server loại stdio là một lệnh sẽ chạy trên máy bạn. Server do agent khai báo chỉ chạy khi bạn chọn nó cho một task trong hộp thoại task; tool của cổng này không gắn MCP server vào task.
- **Quyền của agent**: bật nhóm này là agent tự mở được quyền cho các task chạy sau đó, ví dụ cho chạy lệnh shell hoặc điều khiển Chrome.

Vài điều giống nhau ở mọi nhóm:

- Agent gọi task bằng số, còn project, người nhận, cụm, skill **bằng tên**, đúng như khi nhập Excel: người nhận là `Tôi`, `Cụm <tên cụm>` hoặc `<tên provider> · <model>`. Tên sai thì agent nhận lại lỗi nói rõ sai ở đâu và không có gì được tạo.
- **API key và token không đi qua cổng này.** `create_provider` tạo provider chưa có key, `create_mcp_server` không nhận biến môi trường hay header, và không tool nào trả các giá trị đó về. Bạn tự điền chúng ở **Cài đặt**, mục Provider và MCP server.
- Cổng này không xóa project, provider, skill, lịch hay MCP server, không sửa lịch và provider đã có, không tạo hay sửa chuỗi tuần tự, và không đổi trần token. Những việc đó vẫn do bạn làm trên giao diện.
- Agent nối vào làm các việc đang bật mà không hỏi lại bạn. Mỗi việc làm thay đổi dữ liệu được ghi ở **Nhật ký** kèm tên agent, ví dụ “Agent ngoài (codex) cho chạy task #12” hay “Agent của phiên chat #3 tạo cụm agent "Dev-UAT"”.
- Agent chỉ đọc được backlog. Không có tool nào để ghi, sửa, xóa hay đánh dấu xong một mục: backlog là của bạn. Khi tạo task từ backlog, agent ghi lại task đó đến từ mục nào.
- Agent chạy task và cụm agent không được nối vào cổng này.
