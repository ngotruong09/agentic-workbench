# Workbench

Bảng việc cá nhân có agent AI làm thay. Bạn ghi việc cần làm thành task, giao cho Claude Code, cho một model qua endpoint chuẩn OpenAI, hoặc cho một cụm nhiều agent. Agent làm ngay trong thư mục dự án, còn bạn xem thay đổi và duyệt.

Workbench chạy trên máy của bạn: một file chạy duy nhất, dữ liệu nằm trong một file SQLite, chỉ nghe trên localhost.

![Bảng task: bốn cột Cần làm, Đang làm, Chờ duyệt, Xong, có một task agent đang chạy](docs/images/board.png)

Hình trong trang này chụp từ dữ liệu mẫu.

## Mục lục

- [Ý tưởng cốt lõi](#ý-tưởng-cốt-lõi)
- [Chức năng](#chức-năng)
- [Công nghệ](#công-nghệ)
- [Cài đặt nhanh](#cài-đặt-nhanh)
- [Tài liệu](#tài-liệu)

## Ý tưởng cốt lõi

| | |
|---|---|
| **Giao việc như giao cho đồng nghiệp** | Viết việc cần làm thành task, chọn người nhận, rồi để agent chạy. Bạn không phải ngồi canh từng bước. |
| **Ba kiểu người nhận việc** | Claude Code, một model bất kỳ qua endpoint chuẩn OpenAI, hoặc một cụm nhiều agent làm nối tiếp (CrewAI). Task cũng giao được cho chính bạn. |
| **Bạn giữ quyền quyết định** | Agent không bao giờ tự commit. Bạn xem thay đổi rồi mới nhận kết quả; có thể bắt agent lập plan và chờ duyệt trước khi làm. |
| **Chi phí có trần** | Đặt trần token cho mỗi ngày và cho mỗi task. Chạm trần thì agent dừng. |
| **Nối được với công cụ khác** | Agent dùng thêm tool qua MCP server. Ngược lại, agent bên ngoài như Codex nối vào workbench để xem và tạo task. Bot Telegram báo tin và nhận lệnh khi bạn rời máy. |

## Chức năng

### Bảng task

Bốn cột: Cần làm, Đang làm, Chờ duyệt, Xong. Kéo thẻ của agent sang **Đang làm** là agent chạy; task có giờ bắt đầu thì tự chạy khi tới giờ. Thẻ đang chạy hiện agent đang làm gì, đã chạy bao lâu và dùng bao nhiêu token. Task có thể chờ task khác xong rồi mới chạy.

Chi tiết: [Bảng task](docs/su-dung.md#bảng-task) · [Điều khiển việc chạy](docs/su-dung.md#điều-khiển-việc-chạy) · [Theo dõi agent đang chạy](docs/su-dung.md#theo-dõi-agent-đang-chạy)

### Duyệt việc của agent

Mở một task để đọc trả lời của agent. Muốn sửa thêm thì viết bình luận rồi bấm **Gửi và chạy tiếp**; agent làm tiếp trong cùng phiên, vẫn nhớ việc trước đó.

![Trang chi tiết task: phần trao đổi giữa bạn và agent, các nút Nhận kết quả, Bỏ task](docs/images/task-review.png)

Cùng trang đó có phần **Thay đổi** (mọi dòng agent đã sửa trong thư mục dự án), bảng các lần chạy kèm token và chi phí, và log từng bước của mỗi lần chạy.

![Phần Thay đổi dạng diff, bảng các lần chạy và log của một lần chạy](docs/images/task-diff-log.png)

Chi tiết: [Agent làm việc ở đâu](docs/su-dung.md#agent-làm-việc-ở-đâu) · [Phiên làm việc và lịch sử](docs/su-dung.md#phiên-làm-việc-và-lịch-sử)

### Danh sách task

Mọi task dạng lưới có phân trang: lọc theo trạng thái, project, người nhận, độ ưu tiên và khoảng ngày; sắp xếp theo cột; chọn nhiều task để xóa một lần. Xuất ra Excel để báo cáo, và nhập nhiều task từ một file Excel.

![Danh sách task dạng lưới với các bộ lọc](docs/images/list.png)

### Chat với agent

Trò chuyện để làm rõ công việc trước khi giao. Agent trong phiên chat xem được task, project và báo cáo của workbench, tạo và cho task chạy khi bạn yêu cầu, và dùng được các MCP server bạn tick cho phiên. Phiên dài thì phần cũ được tóm gọn để còn chỗ đi tiếp.

![Phiên chat: agent tra task và ticket rồi tạo ba task theo yêu cầu](docs/images/chat.png)

Chi tiết: [Chat với agent](docs/su-dung.md#chat-với-agent)

### Cụm agent

Dựng một nhóm agent làm nối tiếp, mỗi agent một vai và một bộ quyền riêng, ví dụ phân tích, viết code, rồi kiểm thử. Cụm này giao được việc sang cụm khác.

![Trang Cụm agent với ba cụm, mỗi cụm là một chuỗi vai](docs/images/crews.png)

Chi tiết: [Cụm agent](docs/agent.md#cụm-agent)

### Gantt

Các task theo thời gian: kế hoạch từ giờ bắt đầu tới hạn chót, thời gian agent thực chạy, và mũi tên giữa các task phụ thuộc nhau.

![Biểu đồ Gantt nhóm theo project, có vạch Bây giờ và mũi tên phụ thuộc](docs/images/gantt.png)

### Lịch định kỳ

Việc lặp lại theo giờ, viết bằng biểu thức cron hoặc bấm nhãn có sẵn. Tới giờ, lịch tạo một task mới và giao cho agent hoặc cụm agent.

![Trang Lịch định kỳ với ba lịch và ô tạo lịch mới](docs/images/schedules.png)

### Skill và MCP server

**Skill** là bản hướng dẫn cách làm một loại việc, đúng dạng skill của Claude Code; chọn skill cho từng task hoặc từng lịch. **MCP server** cho agent thêm tool, ví dụ tra cứu database hay hệ thống nội bộ; tick server cho từng task hoặc từng phiên chat. Workbench kèm sẵn hai MCP server chạy riêng cho MantisBT và Redmine.

![Thư viện skill](docs/images/skills.png)

Chi tiết: [Skill và MCP server](docs/agent.md#skill-và-mcp-server) · [MCP server cho MantisBT và Redmine](docs/mcp-mantis-redmine.md)

### Báo cáo và mức dùng

Báo cáo theo tuần, tháng hoặc năm, so với kỳ trước: task tạo mới và task xong, lần chạy của agent, token, chi phí, task quá hạn, sự cố. Xuất được ra Excel.

![Báo cáo tuần: các ô số liệu và hai biểu đồ cột](docs/images/reports.png)

Trang **Mức dùng** cho biết token và chi phí theo ngày, theo model, theo task và phiên chat, so với trần bạn đặt.

![Trang Mức dùng: token hôm nay so với trần ngày và bảng theo ngày](docs/images/usage.png)

Chi tiết: [Báo cáo](docs/su-dung.md#báo-cáo) · [Kiểm soát token](docs/su-dung.md#kiểm-soát-token)

### Nối agent khác vào workbench

Workbench tự là một MCP server với 34 tool chia 10 nhóm. Agent bên ngoài như Codex hay Claude Code ở terminal nối vào để xem và tạo task, cụm agent, skill, lịch. Bạn tick nhóm nào thì agent dùng được nhóm đó; các nhóm rủi ro tắt sẵn.

![Cài đặt: tick từng nhóm tool mà agent được dùng](docs/images/settings-mcp.png)

Chi tiết: [Nối agent khác vào workbench (MCP)](docs/mcp-workbench.md)

### Còn nữa

- **Mẫu task**: soạn sẵn những task hay lặp lại, khi cần thì bấm một lần là có task mới; ghép các mẫu thành chuỗi tuần tự để tạo cả dãy task chạy nối nhau. Xem [Mẫu task](docs/su-dung.md#mẫu-task).
- **Bot Telegram**: báo khi agent chạy xong, hỏi lại hoặc gặp sự cố; duyệt và giao việc ngay trong Telegram. Xem [Telegram](docs/telegram.md).
- **Cảnh báo agent kẹt**: báo khi một lần chạy im lặng quá lâu hoặc lặp mãi một thao tác.
- **Log chi tiết**: mỗi ngày một file, tự che API key và token. Xem [Log chi tiết](docs/log-bao-mat.md#log-chi-tiết).
- **Nhật ký**: mọi sự kiện trong workbench, có phân trang.
- **Dùng như một ứng dụng Windows**: Edge hoặc Chrome cài giao diện thành ứng dụng có cửa sổ và icon riêng. Xem [Dùng như một ứng dụng Windows](docs/cai-dat.md#dùng-như-một-ứng-dụng-windows).
- **Quyền của agent**: chọn agent được dùng tool nào, có được chạy lệnh shell hay không. Xem [Provider và quyền của agent](docs/agent.md#provider-và-quyền-của-agent).

## Công nghệ

| Phần | Dùng gì |
|---|---|
| **Backend** | Go 1.26, `net/http` của thư viện chuẩn, không dùng framework |
| **Dữ liệu** | SQLite qua `modernc.org/sqlite` (thuần Go, không cần cgo); một file `data\workbench.db` |
| **Giao diện** | React 19, TypeScript, Vite; build xong được nhúng vào file chạy |
| **Agent** | Claude Code CLI (`claude -p`, đọc luồng stream-json); endpoint chuẩn OpenAI (`/chat/completions` có gọi tool) với vòng lặp agent tự viết; CrewAI trên Python 3.12, cài bằng uv |
| **Giao thức** | MCP qua HTTP và stdio; A2A giữa các cụm agent; SSE cho log trực tiếp; Telegram Bot API |
| **Lịch** | Biểu thức cron qua `robfig/cron` |
| **Excel** | Đọc và ghi `.xlsx` bằng thư viện chuẩn của Go |
| **Đóng gói** | Một file `workbench.exe` cho Windows, gồm cả giao diện và mã Python của cụm agent |

Cấu trúc mã nguồn và cách chạy test: xem [Phát triển](docs/phat-trien.md).

## Cài đặt nhanh

Cần Windows 10 trở lên, bản 64-bit. Mở PowerShell:

```powershell
winget install --id Git.Git -e
winget install --id Anthropic.ClaudeCode -e
winget install --id astral-sh.uv -e
winget install --id GoLang.Go -e
winget install --id OpenJS.NodeJS.LTS -e
```

Mở một cửa sổ PowerShell mới, đăng nhập Claude Code một lần bằng lệnh `claude`, rồi:

```powershell
npm install -g pnpm@9
git clone https://github.com/ngotruong09/agentic-workbench.git workbench
cd workbench
.\run.ps1
```

Mở `http://127.0.0.1:7900` trên trình duyệt. Vào **Cài đặt** thêm một project, rồi tạo task đầu tiên ở trang **Task**.

Đã có sẵn file `workbench.exe` thì không cần Go, Node.js hay pnpm: chép file vào một thư mục riêng rồi chạy. Hướng dẫn đầy đủ, cách cập nhật và lỗi thường gặp: xem [Cài đặt](docs/cai-dat.md).

> Workbench không có đăng nhập và chỉ nhận kết nối từ chính máy bạn. Đừng mở nó ra mạng. Xem [Bảo mật](docs/log-bao-mat.md#bảo-mật).

## Tài liệu

| Trang | Nội dung |
|---|---|
| [Cài đặt](docs/cai-dat.md) | Cài từng bước, chuyển dữ liệu sang máy khác, cập nhật, lỗi thường gặp, tham số dòng lệnh |
| [Hướng dẫn sử dụng](docs/su-dung.md) | Bắt đầu dùng, bảng task, chat, nơi agent làm việc, phiên và lịch sử, điều khiển việc chạy, theo dõi agent, trần token, báo cáo |
| [Provider, skill, MCP server và cụm agent](docs/agent.md) | Thêm provider, quyền của agent, skill, MCP server cho agent, dựng cụm agent |
| [MCP server cho MantisBT và Redmine](docs/mcp-mantis-redmine.md) | Hai chương trình riêng `mantis-mcp.exe` và `redmine-mcp.exe`: cấu hình, tool, lưu ý |
| [Nối agent khác vào workbench (MCP)](docs/mcp-workbench.md) | Cách nối Codex, Claude Code; 34 tool theo 10 nhóm; chọn agent được làm gì |
| [Telegram](docs/telegram.md) | Tạo bot, ghép đôi, các lệnh và thông báo |
| [Log chi tiết và bảo mật](docs/log-bao-mat.md) | File log, đọc log qua MCP, các giới hạn bảo mật |
| [Phát triển](docs/phat-trien.md) | Chạy khi phát triển, test, cấu trúc mã nguồn |
| [API](docs/api.md) | Danh sách địa chỉ REST của workbench |

## Giấy phép

[MIT](LICENSE)
