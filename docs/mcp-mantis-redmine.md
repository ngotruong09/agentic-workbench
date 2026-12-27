# MCP server có sẵn cho MantisBT và Redmine

[← Về trang giới thiệu Workbench](../README.md)

**Trong trang này:** [MCP server có sẵn cho MantisBT](#mcp-server-có-sẵn-cho-mantisbt) · [MCP server có sẵn cho Redmine](#mcp-server-có-sẵn-cho-redmine)

## MCP server có sẵn cho MantisBT

Repo này kèm một MCP server cho [MantisBT](https://www.mantisbt.org/): agent xem project và ticket, và khi bạn cho phép thì tạo ticket và thêm ghi chú. Nó là một chương trình riêng, `bin\mantis-mcp.exe`, không cần workbench đang chạy, nên agent ngoài như Codex hay Claude Code cũng dùng được. Nó gọi REST API của Mantis (bản 2.x) bằng API token của bạn, nên agent chỉ thấy và làm được những gì tài khoản đó được phép.

**Cấu hình một lần.** Địa chỉ trang và token nằm trong một file dùng chung, mặc định là `C:\Users\<bạn>\.mantis-mcp\config.json` (ngoài mọi repo). Nơi nào cần dùng chỉ việc gọi lệnh, không phải chép token vào từng chỗ.

1. Trên Mantis, vào **My Account → API Tokens** và tạo một token.
2. Chạy `.\bin\mantis-mcp.exe -init` để tạo file mẫu, rồi mở file và điền:

   ```json
   {
     "url": "https://địa-chỉ-trang-mantis",
     "token": "<token vừa tạo>"
   }
   ```

3. Chạy `.\bin\mantis-mcp.exe -check`. Nó in ra tài khoản, quyền và số project xem được; token không bao giờ được in.

File lưu token dạng chữ thường. Không muốn vậy thì thay dòng `token` bằng `"token_env": "TÊN_BIẾN"` và đặt token vào biến môi trường Windows có tên đó. Đừng dán token vào chat, và đừng để file này trong thư mục có git.

**Khai báo ở nơi dùng.** Trong **Cài đặt** của workbench, mục MCP server, thêm một server loại “Lệnh trên máy”, rồi tick nó cho task hoặc phiên chat cần dùng:

| Ô | Chỉ xem | Được tạo ticket |
|---|---|---|
| Tên | `mantis` | `mantis-ghi` |
| Lệnh | Đường dẫn đầy đủ tới `mantis-mcp.exe` | Như bên trái |
| Tham số | Để trống | `-write` |
| Biến môi trường | Để trống | Để trống |

Với agent ngoài cũng vậy: lệnh là `mantis-mcp.exe`, thêm tham số `-write` nếu cho tạo ticket. Ví dụ trong `config.toml` của Codex:

```toml
[mcp_servers.mantis]
command = "D:\\GITHUB\\workbench\\bin\\mantis-mcp.exe"
```

**Mặc định chỉ xem.** Không có `-write` thì hai tool ghi không tồn tại. Workbench cho agent dùng mọi tool của server đã tick, nên đây là khóa thật; vì vậy nên khai báo hai server như bảng trên và chỉ tick `mantis-ghi` khi cần tạo ticket. Quyền ghi không đặt được trong file cấu hình.

| Tham số | Biến môi trường | Ý nghĩa |
|---|---|---|
| `-config <file>` | `MANTIS_CONFIG` | Dùng file cấu hình khác thay cho file mặc định |
| `-url <địa chỉ>` | `MANTIS_URL` | Địa chỉ trang Mantis; thắng giá trị trong file |
| | `MANTIS_TOKEN` | API token; thắng giá trị trong file. Token không có tham số dòng lệnh |
| `-write` | `MANTIS_WRITE=1` | Cho tạo ticket và thêm ghi chú |
| `-init` | | Tạo file cấu hình mẫu rồi thoát; file đã có thì giữ nguyên |
| `-check` | | Thử kết nối bằng cấu hình hiện tại rồi thoát |

Lệnh `workbench.exe mantis-mcp` làm đúng những việc trên với cùng tham số và cùng file cấu hình, cho máy chỉ có `workbench.exe`.

| Tool | Làm gì |
|---|---|
| `whoami` | Token thuộc tài khoản nào, quyền gì, server có được ghi không. Dùng để kiểm tra kết nối |
| `list_projects`, `get_project` | Project xem được; category, phiên bản và trường tùy chỉnh (trường nào bắt buộc) của một project |
| `list_filters` | Các bộ lọc đã lưu trên Mantis |
| `list_issues` | Một trang ticket theo project và bộ lọc (`assigned`, `reported`, `monitored`, `unassigned`, hoặc id bộ lọc đã lưu) |
| `search_issues` | Tìm ticket theo cụm chữ, không phân biệt hoa thường và dấu tiếng Việt |
| `get_issue` | Toàn bộ một ticket: mô tả, trường tùy chỉnh, ghi chú, tên file đính kèm, ticket liên quan, link |
| `create_issue` | Tạo ticket (chỉ khi có `-write`) |
| `add_note` | Thêm ghi chú công khai hoặc riêng tư vào ticket (chỉ khi có `-write`) |

- **Tìm theo chữ là đọc rồi lọc.** REST API của Mantis không tìm theo từ khóa, nên `search_issues` đọc lần lượt từng trang 50 ticket (mặc định 5 trang, nhiều nhất 20) và lọc ở máy bạn. Kết quả ghi rõ đã đọc bao nhiêu ticket và còn ticket chưa đọc hay không; thu hẹp bằng project hoặc bộ lọc thì nhanh và đủ hơn.
- **Tạo ticket là việc người khác nhìn thấy**, và Mantis có thể gửi email cho người liên quan. Tool không xóa, không đổi trạng thái, không giao lại người xử lý và không tải file lên. Trường bắt buộc do trang Mantis của bạn quy định; Mantis từ chối thì lời báo của nó được trả nguyên cho agent.
- Nội dung file đính kèm và lịch sử thay đổi của ticket không được trả về; mô tả và ghi chú quá dài bị cắt bớt, ticket nhiều hơn 60 ghi chú thì chỉ hiện 60 ghi chú mới nhất.
- Nội dung ticket là dữ liệu của tổ chức bạn và được gửi tới model mà agent đang dùng. Hãy hỏi người phụ trách hệ thống trước khi nối, và ưu tiên token của tài khoản chỉ xem khi chỉ cần tra cứu.
- Cấu hình thiếu hoặc hỏng thì server vẫn chạy và mỗi lời gọi tool báo rõ thiếu gì, để agent nói lại được cho bạn.

## MCP server có sẵn cho Redmine

Repo này cũng kèm một MCP server cho [Redmine](https://www.redmine.org/), làm theo đúng cách của server Mantis ở trên: một chương trình riêng `bin\redmine-mcp.exe`, không cần workbench đang chạy, mặc định chỉ xem. Nó gọi REST API của Redmine bằng API key của bạn, nên agent chỉ thấy và làm được những gì tài khoản đó được phép. Trang Redmine phải bật REST API (quản trị bật ở **Administration → Settings → API**).

**Cấu hình một lần.** File dùng chung mặc định là `C:\Users\<bạn>\.redmine-mcp\config.json`.

1. Trên Redmine, vào **My account**, phần **API access key** ở cột bên phải, bấm **Show** để lấy key.
2. Chạy `.\bin\redmine-mcp.exe -init` để tạo file mẫu, rồi mở file và điền:

   ```json
   {
     "url": "https://địa-chỉ-trang-redmine",
     "api_key": "<key vừa lấy>"
   }
   ```

3. Chạy `.\bin\redmine-mcp.exe -check`. Nó in ra tài khoản và số project xem được; key không bao giờ được in.

File lưu key dạng chữ thường. Không muốn vậy thì thay dòng `api_key` bằng `"api_key_env": "TÊN_BIẾN"` và đặt key vào biến môi trường Windows có tên đó. Đừng dán key vào chat, và đừng để file này trong thư mục có git.

**Khai báo ở nơi dùng** giống hệt Mantis: trong **Cài đặt** thêm server loại “Lệnh trên máy” tên `redmine` với lệnh là đường dẫn đầy đủ tới `redmine-mcp.exe`; muốn cho tạo issue thì thêm một server nữa tên `redmine-ghi` với tham số `-write` và chỉ tick nó khi cần. Agent ngoài cũng dùng đúng lệnh đó.

| Tham số | Biến môi trường | Ý nghĩa |
|---|---|---|
| `-config <file>` | `REDMINE_CONFIG` | Dùng file cấu hình khác thay cho file mặc định |
| `-url <địa chỉ>` | `REDMINE_URL` | Địa chỉ trang Redmine; thắng giá trị trong file |
| | `REDMINE_API_KEY` | API key; thắng giá trị trong file. Key không có tham số dòng lệnh |
| `-write` | `REDMINE_WRITE=1` | Cho tạo issue và thêm ghi chú |
| `-init` | | Tạo file cấu hình mẫu rồi thoát; file đã có thì giữ nguyên |
| `-check` | | Thử kết nối bằng cấu hình hiện tại rồi thoát |

| Tool | Làm gì |
|---|---|
| `whoami` | Key thuộc tài khoản nào, server có được ghi không. Dùng để kiểm tra kết nối |
| `list_projects`, `get_project` | Project xem được; tracker, category, phiên bản, trường tùy chỉnh và thành viên của một project |
| `list_options` | Tracker, trạng thái, mức ưu tiên và bộ lọc đã lưu của trang Redmine |
| `list_issues` | Một trang issue kèm tổng số, lọc theo project, trạng thái, người xử lý, người tạo, tracker, mức ưu tiên, bộ lọc đã lưu hoặc chữ trong tiêu đề. Mặc định chỉ lấy issue đang mở |
| `search_issues` | Tìm theo từ khóa trong tiêu đề, mô tả và ghi chú, bằng ô tìm kiếm của chính Redmine |
| `get_issue` | Toàn bộ một issue: mô tả, trường tùy chỉnh, ghi chú và lịch sử thay đổi, tên file đính kèm, issue con, issue liên quan, link |
| `create_issue` | Tạo issue (chỉ khi có `-write`) |
| `add_note` | Thêm ghi chú công khai hoặc riêng tư vào issue (chỉ khi có `-write`) |

- **Gọi bằng tên là được.** Project nhận tên, mã hoặc id; trạng thái, tracker, mức ưu tiên, category, phiên bản và bộ lọc đã lưu nhận tên hoặc id. Người xử lý nhận `me`, id, hoặc tên một thành viên của project (khi đó phải cho biết project).
- **Tìm theo chữ do Redmine làm**, nên nhanh và có tổng số, nhưng có khớp chữ không dấu với chữ có dấu hay không là tùy máy chủ Redmine. Redmine cũ hơn 3.3 không tìm được qua API; khi đó dùng `list_issues` với `subject`.
- **Tạo issue là việc người khác nhìn thấy**, và Redmine có thể gửi email cho người liên quan. Tool không xóa, không đổi trạng thái, không giao lại người xử lý, không ghi giờ làm và không tải file lên. Trường bắt buộc do trang Redmine của bạn quy định; Redmine từ chối thì lời báo của nó được trả nguyên cho agent.
- Nội dung file đính kèm không được trả về; mô tả và ghi chú quá dài bị cắt bớt, issue có hơn 60 lần sửa thì chỉ hiện 60 lần mới nhất. API key và email mà Redmine trả kèm thông tin tài khoản không bao giờ được chuyển cho agent.
- Giá trị được chọn và trường nào bắt buộc của trường tùy chỉnh chỉ hiện khi tài khoản là quản trị; tài khoản thường chỉ thấy tên trường.
- Nội dung issue là dữ liệu của tổ chức bạn và được gửi tới model mà agent đang dùng. Hãy hỏi người phụ trách hệ thống trước khi nối.
