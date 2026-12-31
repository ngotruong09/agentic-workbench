# Workbench

Bảng việc cá nhân có agent AI làm thay. Bạn ghi việc cần làm thành task, giao cho Claude Code, cho một model qua endpoint chuẩn OpenAI, hoặc cho một cụm nhiều agent. Agent làm ngay trong thư mục dự án, còn bạn xem thay đổi và duyệt.

Workbench chạy trên máy của bạn: một file chạy duy nhất, dữ liệu nằm trong một file SQLite, chỉ nghe trên localhost.

![Bảng task: năm cột Backlog, Cần làm, Đang làm, Chờ duyệt, Xong, có một task agent đang chạy](docs/images/board.png)

Hình trong trang này chụp từ dữ liệu mẫu.

## Mục lục

- [Ý tưởng cốt lõi](#ý-tưởng-cốt-lõi)
- [Chức năng](#chức-năng)
- [Công nghệ](#công-nghệ)
- [Cài đặt nhanh](#cài-đặt-nhanh)
- [Tài liệu](#tài-liệu)
- [Đóng góp](#đóng-góp)

## Ý tưởng cốt lõi

| | |
|---|---|
| **Giao việc như giao cho đồng nghiệp** | Viết việc cần làm thành task, chọn người nhận, rồi để agent chạy. Bạn không phải ngồi canh từng bước. |
| **Từ ý tưởng tới task** | Ghi ý tưởng vào backlog, trò chuyện với agent để chia thành task, hoặc bấm một lần để tạo task từ mẫu đã soạn sẵn. |
| **Ba kiểu người nhận việc** | Claude Code, một model bất kỳ qua endpoint chuẩn OpenAI, hoặc một cụm nhiều agent làm nối tiếp (CrewAI). Task cũng giao được cho chính bạn. |
| **Bạn giữ quyền quyết định** | Agent không bao giờ tự commit. Bạn xem thay đổi rồi mới nhận kết quả; có thể bắt agent lập plan và chờ duyệt trước khi làm. |
| **Chi phí có trần** | Đặt trần token cho mỗi ngày và cho mỗi task. Chạm trần thì agent dừng. |
| **Nối được với công cụ khác** | Agent dùng thêm tool qua MCP server, bạn chọn tới từng tool. Ngược lại, agent bên ngoài như Codex nối vào workbench để xem và tạo task. Bot Telegram báo tin và nhận lệnh khi bạn rời máy. |

## Chức năng

### Bảng task

Năm cột: Backlog, Cần làm, Đang làm, Chờ duyệt, Xong. Kéo thẻ của agent sang **Đang làm** là agent chạy; task có giờ bắt đầu thì tự chạy khi tới giờ. Thẻ đang chạy hiện agent đang làm gì, đã chạy bao lâu và dùng bao nhiêu token. Task có thể chờ task khác xong rồi mới chạy. Mỗi cột có ô tìm riêng, nút **Agent đang chạy** lọc ra những task agent đang làm, và chọn được nhiều task để xóa một lần. Task đã xong mà còn chỗ chưa ổn thì kéo về **Chờ duyệt** để mở lại.

Chi tiết: [Bảng task](docs/su-dung.md#bảng-task) · [Mở lại task đã xong](docs/su-dung.md#mở-lại-task-đã-xong) · [Điều khiển việc chạy](docs/su-dung.md#điều-khiển-việc-chạy)

### Backlog

Cột đầu tiên của bảng là nơi ghi ý tưởng và user story chưa thành task: chữ tự do, gắn project hoặc không. Mục trong backlog không phải task, không có người nhận và không chạy. Khi đã rõ việc, tạo task từ một hoặc nhiều mục; mỗi mục nhớ những task đã sinh ra từ nó. Agent trong trang Chat đọc được backlog để cùng bạn chia việc, và bạn ghi thêm mục từ Telegram bằng lệnh `/note`.

Chi tiết: [Backlog](docs/su-dung.md#backlog)

### Duyệt việc của agent

Mở một task để đọc cuộc trao đổi giữa bạn và agent, xếp như một cuộc trò chuyện. Muốn sửa thêm thì viết bình luận, đính kèm hình nếu cần, rồi bấm **Gửi và chạy tiếp**; agent làm tiếp trong cùng phiên, vẫn nhớ việc trước đó. Hàng nút thao tác luôn nằm ở đầu trang dù bạn cuộn tới đâu, kèm chỗ đổi model, effort, MCP server và skill cho lần chạy sau. Mỗi task bạn mở thành một tab ở đầu mọi trang, nên làm song song nhiều task được. Task nào hay lặp lại thì bấm **Lưu thành mẫu**.

![Trang task: dải tab các task đang mở, thanh nút thao tác kèm chỗ chọn model, effort, MCP server và skill, phần trao đổi dạng trò chuyện và các câu nhắc nhanh cạnh ô bình luận](docs/images/task-review.png)

Trong lúc agent chạy, ngay trong phần trao đổi có một dòng cho biết agent đang làm gì; bấm vào để xem từng bước.

![Task đang chạy: khung Agent đang chạy trong phần trao đổi, đã bung ra danh sách các bước](docs/images/task-live.png)

Cùng trang đó có phần **Thay đổi** (mọi dòng agent đã sửa trong thư mục dự án), bảng các lần chạy kèm token và chi phí, và log từng bước của mỗi lần chạy. Phần nào dài thì thu gọn được.

![Phần Thay đổi dạng diff, bảng các lần chạy và log của một lần chạy](docs/images/task-diff-log.png)

Task của Claude Code còn có nút mở đúng phiên đó trong một cửa sổ lệnh để bạn đọc và gõ tiếp. Để lâu, phiên cũ có thể đã bị Claude Code dọn: khi đó workbench hỏi bạn có muốn tóm tắt cuộc trao đổi đã lưu rồi chạy tiếp không.

Chi tiết: [Agent làm việc ở đâu](docs/su-dung.md#agent-làm-việc-ở-đâu) · [Phiên làm việc và lịch sử](docs/su-dung.md#phiên-làm-việc-và-lịch-sử) · [Theo dõi agent đang chạy](docs/su-dung.md#theo-dõi-agent-đang-chạy) · [Khi phiên cũ của agent không còn](docs/su-dung.md#khi-phiên-cũ-của-agent-không-còn)

### Danh sách task

Mọi task dạng lưới có phân trang: lọc theo trạng thái, project, người nhận, độ ưu tiên và khoảng ngày; sắp xếp theo cột; chọn nhiều task để xóa một lần. Xuất ra Excel để báo cáo, và nhập nhiều task từ một file Excel.

![Danh sách task dạng lưới với các bộ lọc](docs/images/list.png)

### Mẫu task và chuỗi tuần tự

Soạn sẵn những task hay lặp lại; khi cần thì bấm **Tạo task**, chọn lại project, người nhận và ưu tiên nếu muốn. Mẫu được để trống project để dùng chung cho nhiều dự án: project chỉ phải chọn lúc tạo task.

![Trang Mẫu task: lưới các mẫu độc lập, mẫu để trống project ghi Chọn khi tạo task](docs/images/templates.png)

Ghép các mẫu thành **chuỗi tuần tự** để tạo cả dãy task một lần: task sau tự chờ task trước xong, nên chạy đúng thứ tự. Chuỗi có lựa chọn chung cho cả dãy và lựa chọn riêng cho từng bước, cho các bước nối tiếp phiên của nhau được, và có thể chạy liền mạch không chờ bạn duyệt giữa chừng.

![Tab Chuỗi tuần tự: ba chuỗi, mỗi chuỗi là một dãy mẫu nối nhau](docs/images/chains.png)

Chi tiết: [Mẫu task](docs/su-dung.md#mẫu-task)

### Sơ đồ và nối tiếp phiên

Việc lớn thường chia thành nhiều task nối nhau. Task sau có thể **nối tiếp phiên** của task trước: nó bắt đầu bằng trí nhớ của task trước thay vì tìm hiểu lại từ đầu, và có thể tóm gọn phần đó trước khi làm để đỡ tốn token. Trang **Sơ đồ** vẽ các task theo thứ tự chạy; kéo từ task này thả vào task kia để nối.

![Trang Sơ đồ: các task xếp theo thứ tự chạy, nét liền là chờ và nối tiếp phiên, nét đứt là chỉ chờ](docs/images/flow.png)

Chi tiết: [Nối tiếp phiên của task khác](docs/su-dung.md#nối-tiếp-phiên-của-task-khác)

### Chat với agent

Trò chuyện để làm rõ công việc trước khi giao. Agent trong phiên chat xem được task, backlog, project và báo cáo của workbench, tạo và cho task chạy khi bạn yêu cầu, và dùng được các MCP server bạn tick cho phiên. Trao đổi xong, bấm **Chốt danh sách task** để agent gom cuộc trò chuyện thành một bảng task cho bạn duyệt rồi tạo. Phiên dài thì phần cũ được tóm gọn để còn chỗ đi tiếp.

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

**Skill** là bản hướng dẫn cách làm một loại việc, đúng dạng skill của Claude Code; chọn skill cho từng task hoặc từng lịch. **MCP server** cho agent thêm tool, ví dụ tra cứu database hay hệ thống nội bộ; tick server cho từng task, từng mẫu task hoặc từng phiên chat, và chọn riêng những tool cần dùng của mỗi server để đỡ tốn token. Workbench kèm sẵn hai MCP server chạy riêng cho MantisBT và Redmine.

![Thư viện skill](docs/images/skills.png)

Chi tiết: [Skill và MCP server](docs/agent.md#skill-và-mcp-server) · [MCP server cho MantisBT và Redmine](docs/mcp-mantis-redmine.md)

### Báo cáo và mức dùng

Báo cáo theo tuần, tháng hoặc năm, so với kỳ trước: task tạo mới và task xong, lần chạy của agent, token, chi phí, task quá hạn, sự cố. Xuất được ra Excel.

![Báo cáo tháng: các ô số liệu và hai biểu đồ cột](docs/images/reports.png)

Trang **Mức dùng** cho biết token và chi phí theo ngày, theo model, theo task và phiên chat, so với trần bạn đặt.

![Trang Mức dùng: token hôm nay so với trần ngày và bảng theo ngày](docs/images/usage.png)

Chi tiết: [Báo cáo](docs/su-dung.md#báo-cáo) · [Kiểm soát token](docs/su-dung.md#kiểm-soát-token)

### Nối agent khác vào workbench

Workbench tự là một MCP server với 40 tool chia 10 nhóm. Agent bên ngoài như Codex hay Claude Code ở terminal nối vào để xem và tạo task (kể cả từ mẫu và chuỗi), soạn mẫu task, cụm agent, skill, lịch, và đọc backlog. Bạn tick nhóm nào thì agent dùng được nhóm đó; các nhóm rủi ro tắt sẵn.

![Cài đặt: tick từng nhóm tool mà agent được dùng](docs/images/settings-mcp.png)

Chi tiết: [Nối agent khác vào workbench (MCP)](docs/mcp-workbench.md)

### Còn nữa

- **Bot Telegram**: báo khi agent chạy xong, hỏi lại hoặc gặp sự cố; duyệt và giao việc, xem task theo từng cột của bảng (`/canlam`, `/danglam`, `/choduyet`, `/xong`), tạo task từ mẫu (`/mau`) và ghi ý tưởng vào backlog (`/note`) ngay trong Telegram. Xem [Telegram](docs/telegram.md).
- **Cảnh báo agent kẹt**: báo khi một lần chạy im lặng quá lâu hoặc lặp mãi một thao tác.
- **Log chi tiết**: mỗi ngày một file, tự che API key và token. Xem [Log chi tiết](docs/log-bao-mat.md#log-chi-tiết).
- **Nhật ký**: mọi sự kiện trong workbench, có phân trang.
- **Thu gọn menu**: menu bên trái và danh sách phiên chat thu lại được, nhường chỗ cho nội dung.
- **Dùng như một ứng dụng Windows**: Edge hoặc Chrome cài giao diện thành ứng dụng có cửa sổ và icon riêng. Xem [Dùng như một ứng dụng Windows](docs/cai-dat.md#dùng-như-một-ứng-dụng-windows).
- **Quyền của agent**: chọn agent được dùng tool nào, có được chạy lệnh shell hay không. Xem [Provider và quyền của agent](docs/agent.md#provider-và-quyền-của-agent).
- **Model và effort theo từng việc**: chọn model và mức suy nghĩ (effort) của Claude Code cho từng task, mẫu task, phiên chat và cụm agent; việc khó thì nâng lên, việc dễ thì hạ xuống cho đỡ tốn. Xem [Mức effort của Claude Code](docs/agent.md#mức-effort-của-claude-code).
- **Thư mục nào cũng làm project được**: không bắt buộc là repo git. Có git thì xem được từng dòng agent đã sửa. Xem [Agent làm việc ở đâu](docs/su-dung.md#agent-làm-việc-ở-đâu).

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

Cần Windows 10 trở lên, bản 64-bit. Chọn một trong hai cách.

### Cách 1: đã có file `workbench.exe`

Không cần Go, Node.js hay pnpm. Mở PowerShell, cài ba thành phần workbench dùng tới:

```powershell
winget install --id Git.Git -e
winget install --id Anthropic.ClaudeCode -e
winget install --id astral-sh.uv -e
```

Git để xem thay đổi của agent, Claude Code để chạy agent, uv chỉ cần khi dùng trang Cụm agent. Sau đó:

1. Mở một cửa sổ PowerShell mới, gõ `claude` và đăng nhập Claude Code một lần.
2. Tạo một thư mục riêng, ví dụ `D:\workbench`, rồi chép file `workbench.exe` vào đó.
3. Bấm đúp vào `workbench.exe`. Giữ cửa sổ hiện ra luôn mở; đóng nó là tắt workbench.
4. Mở `http://127.0.0.1:7900` trên trình duyệt. Vào **Cài đặt** thêm một project, rồi tạo task đầu tiên ở trang **Task**.

Lần chạy đầu workbench tạo thư mục `data` ngay cạnh file exe để giữ task và cấu hình. Cập nhật bản mới: tắt workbench, chép đè file `workbench.exe` mới, chạy lại; thư mục `data` được giữ nguyên.

### Cách 2: build từ mã nguồn

Mở PowerShell:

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

Mở `http://127.0.0.1:7900` trên trình duyệt. Vào **Cài đặt** thêm một project, rồi tạo task đầu tiên ở trang **Task**. File `bin\workbench.exe` vừa build ra chính là file để chép sang máy khác theo cách 1.

Hướng dẫn đầy đủ, cách dùng như một ứng dụng Windows, chuyển dữ liệu từ máy cũ và lỗi thường gặp: xem [Cài đặt](docs/cai-dat.md).

> Workbench không có đăng nhập và chỉ nhận kết nối từ chính máy bạn. Đừng mở nó ra mạng. Xem [Bảo mật](docs/log-bao-mat.md#bảo-mật).

## Tài liệu

| Trang | Nội dung |
|---|---|
| [Cài đặt](docs/cai-dat.md) | Cài từng bước, chuyển dữ liệu sang máy khác, cập nhật, lỗi thường gặp, tham số dòng lệnh |
| [Hướng dẫn sử dụng](docs/su-dung.md) | Bắt đầu dùng, bảng task, backlog, mẫu task, chat, nơi agent làm việc, phiên và lịch sử, nối tiếp phiên và sơ đồ, điều khiển việc chạy, theo dõi agent, trần token, báo cáo |
| [Provider, skill, MCP server và cụm agent](docs/agent.md) | Thêm provider, quyền của agent, skill, MCP server cho agent, dựng cụm agent |
| [MCP server cho MantisBT và Redmine](docs/mcp-mantis-redmine.md) | Hai chương trình riêng `mantis-mcp.exe` và `redmine-mcp.exe`: cấu hình, tool, lưu ý |
| [Nối agent khác vào workbench (MCP)](docs/mcp-workbench.md) | Cách nối Codex, Claude Code; 40 tool theo 10 nhóm; chọn agent được làm gì |
| [Telegram](docs/telegram.md) | Tạo bot, ghép đôi, các lệnh và thông báo |
| [Log chi tiết và bảo mật](docs/log-bao-mat.md) | File log, đọc log qua MCP, các giới hạn bảo mật |
| [Phát triển](docs/phat-trien.md) | Chạy khi phát triển, test, các skill Claude Code cho người đóng góp, cấu trúc mã nguồn |
| [API](docs/api.md) | Danh sách địa chỉ REST của workbench |

## Đóng góp

Mọi đóng góp đều được chào đón: làm trên bản fork của bạn rồi gửi pull request vào nhánh `main`. Việc lớn thì mở issue bàn trước khi viết mã.

Repo có sẵn thư mục `.claude` cho người dùng Claude Code: hướng dẫn chung của dự án và các skill cho việc hay làm (build, kiểm tra, chạy thử trên dữ liệu tạm, thêm tính năng, gửi thay đổi). Xem [Phát triển](docs/phat-trien.md).

## Giấy phép

[MIT](LICENSE)
