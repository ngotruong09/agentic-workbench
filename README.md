# workbench

Bảng việc cá nhân có agent AI làm thay. Bạn ghi việc cần làm thành task, giao cho Claude Code, cho một model qua endpoint chuẩn OpenAI, hoặc cho một cụm nhiều agent; agent làm ngay trong thư mục dự án, còn bạn xem thay đổi và duyệt. Workbench giới hạn lượng token agent được dùng và không bao giờ tự commit.

Backend Go, dữ liệu SQLite, giao diện React; build ra một file chạy duy nhất, chỉ nghe trên localhost.

## Mục lục

- [Tính năng](#tính-năng)
- [Cài và chạy](#cài-và-chạy)
- [Bắt đầu dùng](#bắt-đầu-dùng)
- [Bảng task](#bảng-task)
- [Agent làm việc ở đâu](#agent-làm-việc-ở-đâu)
- [Phiên làm việc và lịch sử](#phiên-làm-việc-và-lịch-sử)
- [Điều khiển việc chạy](#điều-khiển-việc-chạy)
- [Kiểm soát token](#kiểm-soát-token)
- [Provider và quyền của agent](#provider-và-quyền-của-agent)
- [Skill và MCP server](#skill-và-mcp-server)
- [Cụm agent](#cụm-agent)
- [Telegram](#telegram)
- [Bảo mật](#bảo-mật)
- [Phát triển](#phát-triển)
- [API](#api)

## Tính năng

| Trang | Việc làm được |
|---|---|
| **Task** | Bảng bốn cột (Cần làm, Đang làm, Chờ duyệt, Xong); tạo task, giao cho bạn, cho agent hoặc cho cụm agent; xem log, thay đổi và trả lời của agent; bình luận để agent làm tiếp |
| **Gantt** | Các task theo thời gian: kế hoạch, lần agent chạy thực tế, mũi tên phụ thuộc |
| **Cụm agent** | Dựng nhóm agent làm việc nối tiếp (CrewAI); các cụm giao việc cho nhau qua A2A |
| **Skill** | Thư viện skill của workbench: tạo, sửa, xóa, nhập từ `~/.claude/skills` |
| **Lịch** | Tạo task định kỳ theo biểu thức cron |
| **Mức dùng** | Token theo ngày, theo model, theo task |
| **Nhật ký** | 300 sự kiện gần nhất |
| **Cài đặt** | Project, provider, MCP server, trần token, quyền của agent, bot Telegram |

## Cài và chạy

Cần có trên máy: `git`, Go, Node.js với `pnpm`. Muốn dùng provider Claude Code thì cần lệnh `claude` đã đăng nhập.

```powershell
.\run.ps1
```

Lệnh này build giao diện, build `bin\workbench.exe` rồi chạy. Mở `http://127.0.0.1:7900`. Mỗi lần đổi code thì chạy lại lệnh này để có bản mới. Tham số thêm sau `.\run.ps1` được chuyển cho `workbench.exe`.

| Tham số | Biến môi trường | Mặc định | Ý nghĩa |
|---|---|---|---|
| `-addr` | `WORKBENCH_ADDR` | `127.0.0.1:7900` | Địa chỉ nghe |
| `-db` | `WORKBENCH_DB` | `data\workbench.db` | File SQLite. Thư viện skill nằm cạnh file này, trong `skills\` |
| `-claude` | `WORKBENCH_CLAUDE` | `claude` | Lệnh chạy Claude Code |
| `-crew` | `WORKBENCH_CREW` | `crew` | Thư mục chứa `run_crew.py` và `.venv` của môi trường chạy cụm agent. Chưa có thì workbench tự bung mã nguồn ra đó |
| `-uv` | `WORKBENCH_UV` | `uv` | Lệnh chạy uv, dùng khi bấm **Cài môi trường** ở trang Cụm agent |

**Môi trường cho cụm agent.** Chỉ cần khi dùng trang Cụm agent, kể cả cụm chạy bằng Claude Code. Cài một lần trên mỗi máy, cần [uv](https://docs.astral.sh/uv/); uv tự lấy Python 3.12 và tải CrewAI từ PyPI (khoảng 600 MB). Có hai cách:

- Mở trang **Cụm agent** rồi bấm **Cài môi trường**. workbench chạy `uv sync --frozen` trong thư mục `crew` và hiện kết quả của lệnh ngay trên trang.
- Hoặc tự chạy trong terminal:

```powershell
cd crew
uv sync
```

`run.ps1` chỉ khởi động tiến trình Go. Python chỉ chạy khi một cụm được chạy, mỗi lần một tiến trình riêng. Chưa cài môi trường này thì các phần khác vẫn chạy bình thường; trang Cụm agent hiện nhắc cài.

### Mang sang máy khác

`bin\workbench.exe` chạy một mình được: giao diện, SQLite và mã Python của cụm agent đều nằm trong file. Máy kia cần Windows 10 trở lên, bản 64-bit, và không cần Go, Node.js hay `pnpm`.

1. Cài trên máy kia: `git`, lệnh `claude` đã đăng nhập (nếu dùng Claude Code), và `uv` (nếu dùng cụm agent).
2. Chép `workbench.exe` vào một thư mục riêng, mở terminal tại đó rồi chạy `.\workbench.exe`. Thư mục `data` và `crew` được tạo ngay cạnh, theo thư mục đang đứng khi chạy.
3. Nếu dùng cụm agent: mở trang **Cụm agent**, bấm **Cài môi trường** và chờ lệnh cài xong.

Vài điều cần biết:

- **Dữ liệu không nằm trong exe.** Task, project, cụm agent và cấu hình ở trong `data`. Muốn mang theo thì chép cả thư mục này; đường dẫn project trong đó là của máy cũ nên phải sửa lại nếu khác. File `data\workbench.db` chứa token bot Telegram và API key của provider, đừng gửi qua kênh không an toàn.
- **Không chạy cùng một bot Telegram trên hai máy cùng lúc.** Telegram chỉ giao tin của một bot cho một nơi nhận.
- **Thư mục `crew` do exe bung ra bị ghi đè mỗi lần khởi động** để khớp với bản exe đang chạy; `.venv` thì được giữ. Thư mục này có file `.workbench-embedded` để workbench nhận ra. Thư mục `crew` của mã nguồn (không có file đó) thì workbench không đụng vào.
- **Đổi sang bản exe mới có thư viện Python khác** thì trang Cụm agent báo môi trường cần cập nhật; bấm **Cài môi trường** lần nữa.

## Bắt đầu dùng

1. Vào **Cài đặt**, thêm một **project**: đường dẫn tới một repo git trên máy. Agent sẽ làm việc ngay trong thư mục này.
2. Provider **Claude Code** có sẵn. Muốn dùng endpoint chuẩn OpenAI thì thêm **provider** (base URL, API key, tên model, đơn giá) rồi bấm **Thử kết nối**.
3. Ở trang **Task**, bấm **Task mới**, viết việc cần làm và chọn **người nhận**:
   - **Chưa gán** hoặc **Tôi**: task chỉ nằm trong danh mục, bạn tự chuyển trạng thái.
   - **Agent: tên provider**: chọn thêm model và project.
   - **Cụm: tên cụm**: giao cho một cụm đã dựng ở trang Cụm agent.
4. Chọn phase ban đầu. Để **Đang làm** rồi bấm **Tạo và chạy ngay** thì agent vào hàng chờ luôn. Để **Cần làm** thì agent chưa chạy cho tới giờ bắt đầu của task, hoặc khi bạn bấm chạy.
5. Khi task sang cột **Chờ duyệt**, mở task để đọc trả lời của agent và xem phần **Thay đổi**. Sau đó:
   - **Nhận kết quả**: đánh dấu task xong.
   - **Gửi và chạy tiếp**: viết bình luận để agent sửa thêm.
   - **Bỏ task**: đóng task lại.

Workbench không commit. Khi thấy ổn, bạn tự commit trong thư mục dự án.

## Bảng task

Mỗi thẻ hiện người nhận, project, độ ưu tiên, hạn chót và số token đã dùng. Lọc được theo project, người nhận, độ ưu tiên, và tìm theo tiêu đề, nội dung hoặc `#số`.

| Cột | Task bạn tự làm | Task giao cho agent hoặc cụm |
|---|---|---|
| Cần làm | `Cần làm` | `Cần làm`, `Lỗi`, `Đã hủy` |
| Đang làm | `Đang làm` | `Trong hàng chờ`, `Agent đang chạy` |
| Chờ duyệt | `Chờ duyệt` | `Chờ duyệt`, hoặc agent đang chờ bạn duyệt plan hay trả lời câu hỏi |
| Xong | `Xong` | `Xong` (đã nhận kết quả), `Đã bỏ` (ẩn, trừ khi tích “Hiện task đã bỏ”) |

**Vòng đời của task giao cho agent.** `Cần làm` → `Trong hàng chờ` → `Agent đang chạy` → `Chờ duyệt` → `Xong` hoặc `Đã bỏ`. Lần chạy lỗi hoặc bị dừng đưa task về `Lỗi` hoặc `Đã hủy`; từ đó chạy tiếp được, phần đã làm vẫn còn. Hàng chờ chạy task ưu tiên cao trước; cùng độ ưu tiên thì task vào hàng trước chạy trước.

**Kéo thẻ giữa các cột.**

- Task bạn tự làm: thả vào cột nào thì nhận trạng thái của cột đó. Thả một task chưa gán vào “Đang làm” thì workbench hỏi ai làm.
- Task của agent: thả vào “Đang làm” là cho agent chạy hoặc chạy tiếp; thả một task đang chờ lượt về “Cần làm” là rút nó khỏi hàng chờ.
- Dừng agent đang chạy, nhận kết quả, bỏ task, duyệt plan và trả lời câu hỏi của agent thì làm trong trang của task.

**Sửa và xóa.**

- Task đang trong hàng chờ hoặc đang chạy thì không sửa được.
- Khi agent đã bắt đầu làm, hoặc task đã đóng, không đổi được nội dung, người nhận, model và project. Agent nối tiếp phiên cũ nên không đọc lại đề bài; muốn đổi yêu cầu thì viết bình luận.
- Đổi người nhận đưa task về `Cần làm`.
- Chỉ xóa được task chưa từng chạy. Task đã chạy thì dùng **Bỏ task**, để số token nó đã dùng vẫn được tính vào mức dùng.

## Agent làm việc ở đâu

Mọi task, kể cả task của cụm, chạy thẳng trong thư mục repo của project, trên nhánh đang checkout. Workbench không tạo worktree hay nhánh riêng và **không commit**: thay đổi của agent nằm đó ở dạng chưa commit, lẫn với phần bạn đang sửa dở, để bạn tự xem và commit.

Hệ quả cần biết:

- **Mỗi project chỉ chạy một task một lúc.** Task khác của cùng project nằm chờ trong hàng cho tới khi task đang chạy dừng. Task của project khác vẫn chạy song song.
- **Không có lớp cách ly.** Agent sửa file thật của bạn ngay khi chạy, trước khi bạn duyệt. Muốn an toàn thì commit việc của bạn trước khi cho agent chạy, hoặc bật “Duyệt plan trước”.
- **Phần “Thay đổi” của task** là mọi thay đổi trong thư mục dự án kể từ lần chạy đầu của task: phần đã commit sau mốc đó, phần chưa commit và file mới. Nó gồm cả phần bạn hoặc task khác sửa trong thời gian đó.
- **Nhận kết quả** chỉ đánh dấu task `Xong`, để task phụ thuộc chạy được. Không merge, không commit.
- **Bỏ task** chỉ đóng task lại. Workbench không hoàn tác phần agent đã sửa, vì nó nằm lẫn với việc của bạn; muốn bỏ phần đó thì bạn tự làm bằng git.

Task tạo từ bản workbench cũ, đã có worktree riêng trong `data\worktrees\`, vẫn theo cách cũ: làm tiếp trong worktree đó, tự commit sau mỗi lần chạy, merge khi nhận kết quả, xóa worktree và nhánh khi bỏ.

## Phiên làm việc và lịch sử

Mỗi task là một phiên trò chuyện riêng với agent, giống mỗi lần bạn mở một chat mới trong Claude Code.

| Việc trong workbench | Tương đương khi dùng Claude Code trực tiếp |
|---|---|
| Tạo task mới | Mở một chat mới |
| Bình luận rồi **Gửi và chạy tiếp**, hoặc chạy lại task | Mở lại chat cũ để nói tiếp |
| Task b chạy sau task a trên cùng project | Chat mới: không nhớ chat cũ, chỉ thấy file trong thư mục |

**Task của Claude Code.**

- Claude Code tự lưu phiên, tại `~/.claude/projects/<đường dẫn thư mục dự án>/<id phiên>.jsonl`. Trong tên thư mục, các ký tự không phải chữ và số của đường dẫn được thay bằng `-`, ví dụ `D:\GITHUB\hana` thành `D--GITHUB-hana`. Đây cũng là nơi lưu các phiên bạn mở bằng Claude Code (terminal hoặc VS Code) ở thư mục đó.
- Workbench chỉ giữ id phiên của từng task. Lần chạy sau của task, workbench gọi `claude -p --resume <id phiên>` và chỉ gửi thêm các bình luận agent chưa đọc; Claude Code tự nạp lại cuộc trò chuyện cũ.
- Task càng nhiều lượt thì mỗi lượt sau càng tốn token, vì lịch sử cũ được nạp lại. Việc mới không liên quan thì nên tạo task mới.
- Muốn task b biết việc task a đã làm: bình luận tiếp vào task a, hoặc ghi rõ trong đề bài của task b.
- Nối tiếp một phiên của workbench từ terminal: chạy `claude --resume <id phiên>` trong thư mục dự án. Giao diện chưa hiện id phiên; id là tên file `.jsonl` trong thư mục nói trên. Chưa kiểm chứng việc các phiên này có hiện trong danh sách lịch sử của plugin VS Code hay không.

**Task của provider chuẩn OpenAI.** Workbench tự lưu cuộc trò chuyện của task trong file database và gửi lại ở lần chạy sau.

**Task của cụm agent.** Cụm không nối phiên: mỗi lần chạy lại, cụm nhận lại cả đề bài kèm mọi bình luận của bạn.

## Điều khiển việc chạy

Agent chỉ chạy khi bạn bấm chạy, gửi bình luận kèm chạy tiếp, duyệt plan (trên web hoặc qua Telegram), hoặc khi tới giờ bắt đầu của task hay giờ của lịch. Workbench không có nhịp tự chạy nền.

**Giờ bắt đầu.** Task ở cột “Cần làm” có thể hẹn giờ bắt đầu, mịn tới phút. Tới giờ, task giao cho agent hoặc cụm tự vào hàng chờ; task bạn tự làm chuyển sang “Đang làm”. Giờ đã lỡ lúc workbench tắt được chạy bù khi mở lại. Task còn phải chờ task khác thì vẫn chờ, dù đã tới giờ.

**Phụ thuộc.** Task có thể khai báo phải chờ task khác. Nó nằm trong hàng chờ cho tới khi mọi task nó phụ thuộc đã xong: task của agent thì kết quả đã được nhận, task bạn tự làm thì bạn đã đánh dấu xong. Workbench không cho tạo vòng chờ lẫn nhau.

**Duyệt plan trước khi làm.** Tùy chọn cho task giao cho một agent; cụm không có. Cho tới khi bạn duyệt, mỗi lần chạy agent chỉ có tool đọc và tìm kiếm (thêm tra cứu web nếu đang bật “dùng mọi tool”), không được cấp MCP server hay Chrome, và kết thúc bằng một bản plan. Bấm **Duyệt plan** để agent làm thật, hoặc viết bình luận rồi **Gửi và chạy tiếp** để agent sửa plan.

**Agent hỏi lại.** Agent được dặn không đoán khi thiếu thông tin mà dừng lại, kết thúc câu trả lời bằng một dòng `CẦN HỎI:`. Workbench thấy dòng đó thì đưa task sang cột “Chờ duyệt” để bạn trả lời bằng bình luận và **Gửi và chạy tiếp**.

**Tự nhận kết quả.** Tùy chọn cho task của agent hoặc cụm: chạy xong thì task chuyển luôn sang `Xong`, không chờ bạn duyệt. Hợp với chuỗi task phụ thuộc nhau. Task đang chờ duyệt plan hoặc chờ trả lời thì chưa được nhận.

**Lịch định kỳ.** Mỗi lịch có một biểu thức cron (5 trường, hoặc `@every 2h`, `@daily`), tính theo giờ của máy. Tới giờ, lịch tạo một task mới và đưa vào hàng chờ. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task của lần trước chưa chạy xong.

**Biểu đồ Gantt.** Vẽ kế hoạch (giờ bắt đầu tới hạn chót), lần agent chạy thực tế và mũi tên phụ thuộc. Xem theo giờ, ngày hoặc tuần, lọc theo project. Task chưa có mốc thời gian nào được liệt kê riêng bên dưới.

**Mở thư mục.** Nút mở thư mục của project có ở Cài đặt và ở trang của task; thư mục mở bằng trình quản lý file của máy.

## Kiểm soát token

Trần tính trên **token mới**: token vào không lấy từ cache cộng token ra. Token đọc từ cache được ghi riêng và không tính vào trần. Cách tính này áp dụng cho cả Claude Code chạy bằng gói subscription, nơi không có hóa đơn theo token.

| Giới hạn | Mặc định | Khi chạm |
|---|---|---|
| Trần token mỗi ngày | 5.000.000 | Agent đang chạy bị dừng, hàng chờ tạm nghỉ tới ngày hôm sau hoặc tới khi nâng trần |
| Trần token cho một task | 1.000.000 | Lần chạy bị dừng, task chuyển sang `Lỗi`; nâng trần mới chạy tiếp được |
| Số agent chạy cùng lúc | 2 | Task còn lại nằm chờ |
| Số lượt tối đa của một lần chạy | 50 | Lần chạy bị dừng, phần đã làm được giữ lại |

Trong lúc Claude Code đang chạy, số token ra của tin nhắn đang sinh được ước lượng từ độ dài nội dung; con số chính xác được ghi lại khi lần chạy kết thúc bình thường.

## Provider và quyền của agent

**Claude Code** gọi `claude -p --output-format stream-json` trong thư mục dự án, dùng phiên đăng nhập sẵn có. Workbench luôn thêm `--strict-mcp-config`, nên agent không dùng các MCP server cá nhân của bạn; muốn cấp server nào thì khai báo riêng (xem [Skill và MCP server](#skill-và-mcp-server)).

**Chuẩn OpenAI** là bất kỳ endpoint nào có `POST <base URL>/chat/completions` và model hỗ trợ gọi tool (function calling). Workbench tự chạy vòng lặp agent với bộ tool `list_files`, `read_file`, `write_file`, `edit_file`, `search`. Mọi đường dẫn bị giới hạn trong thư mục dự án, và thư mục `.git` bị chặn. API key lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện.

Các quyền chỉnh trong **Cài đặt**:

| Cài đặt | Mặc định | Tác dụng |
|---|---|---|
| Cho agent Claude Code dùng mọi tool | Bật | Chạy `--permission-mode acceptEdits` kèm `--allowedTools` liệt kê mọi tool, nên agent không bị từ chối giữa chừng. Tắt thì agent chỉ đọc và sửa file |
| Tool được cấp thêm | Trống | Ví dụ `Bash(git log *), Bash(npm test)`: cho phép vài lệnh khi đã tắt “dùng mọi tool”. Không áp dụng cho các bước của cụm |
| Tool bị cấm | Trống | Ví dụ `WebSearch, Bash(rm *)`: luôn bị từ chối, kể cả khi bật “dùng mọi tool”. Áp dụng cho cả các bước của cụm |
| Cho agent Claude Code điều khiển Chrome | Tắt | Thêm cờ `--chrome` và cấp các tool `mcp__claude-in-chrome` |
| Cho agent của provider chuẩn OpenAI chạy lệnh shell | Tắt | Thêm tool `run_command` |

Hai ô tool viết theo cú pháp quyền của Claude Code, cách nhau bằng dấu phẩy.

**Khi bật “dùng mọi tool”.** Danh sách tool là `claudeTools` trong `internal/runner/claude.go`. Nó gồm lệnh shell (`Bash`, `PowerShell`), web (`WebSearch`, `WebFetch`), agent con, hẹn giờ, và các tool đưa nội dung ra dịch vụ bên ngoài bằng tài khoản Claude của bạn. Lệnh shell chạy với quyền của bạn và không bị giới hạn trong thư mục dự án. Nội dung trang web là dữ liệu bên ngoài, có thể chứa chỉ dẫn gài sẵn. Nếu sau khi nâng cấp Claude Code mà log báo “requested permissions to use X”, thêm `X` vào `claudeTools`.

**Khi bật điều khiển Chrome.** Agent mở tab, bấm, gõ và đọc trang trong Chrome của bạn qua extension Claude in Chrome, bằng các phiên bạn đang đăng nhập. Cần Chrome đang mở, extension đã cài và đăng nhập cùng tài khoản Claude; trang nào extension chưa được phép vào thì bạn cho phép trong Chrome. Nội dung trang và tin nhắn là dữ liệu bên ngoài, nên chỉ bật khi task cần trình duyệt.

**Lệnh shell của provider chuẩn OpenAI.** `run_command` chạy với quyền của bạn và không bị giới hạn trong thư mục dự án. Provider chuẩn OpenAI chưa có tool web.

## Skill và MCP server

Cả hai được chọn cho từng task trong hộp thoại task, phần **Tùy chọn cho agent**. Chúng là kho riêng của workbench, tách khỏi skill và MCP server bạn cài cho Claude Code: thêm ở bên này thì bên kia không thấy.

**Skill** là bản hướng dẫn cách làm một loại việc: một thư mục có file `SKILL.md`, đúng dạng skill của Claude Code. Trang **Skill** quản lý thư viện: tạo mới, sửa, xóa, hoặc nhập từ `~/.claude/skills` (bản nhập là bản sao, thay bản trùng tên trong thư viện). Mặc định agent tự chọn skill phù hợp trong các skill của task; tích “Bắt buộc dùng skill đã chọn” thì đề bài yêu cầu agent phải dùng.

- Claude Code: skill được chép vào `.claude/skills` của thư mục dự án trong lúc chạy và gỡ ra ngay khi chạy xong. Repo đã có skill cùng tên thì dùng bản của repo.
- Provider chuẩn OpenAI: nội dung hướng dẫn được ghép vào đề bài; các file đi kèm skill không dùng được.

**MCP server** cho agent thêm tool, ví dụ tra cứu database hay gọi hệ thống nội bộ. Chỉ dùng được khi task chạy bằng Claude Code, kể cả cụm. Khai báo trong **Cài đặt**: chạy một lệnh trên máy (stdio) hoặc nối tới server từ xa (HTTP, SSE).

- Lúc chạy, workbench ghi các server của task vào một file cấu hình tạm và truyền cho `claude -p` bằng `--mcp-config`. File bị xóa khi phiên kết thúc.
- Agent chỉ thấy các server mà task chọn, và được dùng **mọi tool** của chúng mà không hỏi lại. Hãy cân nhắc quyền của tài khoản mà server dùng, nhất là với database.
- Biến môi trường và header lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện.

## Cụm agent

Một **cụm** là một nhóm agent có tên riêng, cùng làm một task theo các bước nối tiếp, ví dụ lập trình viên → người review → người bàn giao. [CrewAI](https://docs.crewai.com) điều phối thứ tự các bước và chuyển kết quả bước trước cho bước sau.

| Provider của cụm | Mỗi bước chạy thế nào | Tool của agent |
|---|---|---|
| **Claude Code** | Một phiên `claude -p` riêng trong thư mục dự án, dùng gói đăng nhập sẵn có | Tool của chính Claude Code, giới hạn theo quyền của agent |
| **Chuẩn OpenAI** | CrewAI gọi thẳng endpoint; model phải hỗ trợ gọi tool | Bộ tool file của workbench, giới hạn trong thư mục dự án |

**Dựng cụm** ở trang **Cụm agent**:

- **Agent**: vai trò, mục tiêu, bối cảnh, model (trống thì dùng model mặc định của cụm) và quyền: đọc file, ghi file, chạy lệnh. Quyền chạy lệnh chỉ có hiệu lực khi cài đặt tương ứng của provider đang bật: “Cho agent Claude Code dùng mọi tool” hoặc “Cho agent của provider chuẩn OpenAI chạy lệnh shell”.
- **Bước**: mỗi bước giao cho một agent, chạy theo thứ tự từ trên xuống; bước sau nhận kết quả của bước trước. Viết `{yeu_cau}` trong mô tả bước để chèn đề bài của task vào đó; nếu không bước nào có `{yeu_cau}` thì đề bài được gắn vào bước đầu.
- Nút **Điền mẫu** tạo sẵn cụm code → review → bàn giao để sửa lại.

**Giao task cho cụm.** Ở Task mới, chọn người nhận **Cụm: tên cụm** và project. Task của cụm đi đúng vòng đời của task giao cho agent. Log của lần chạy chia theo từng bước, kèm số token của bước; kết quả ghi vào task là phần trả lời của từng bước.

**Các cụm gọi nhau (A2A).** Trong phần “Cụm được giao việc sang” của một cụm, chọn các cụm mà nó được phép giao việc. Agent của cụm đó có thêm tool `call_crew`; khi agent gọi, workbench chạy cụm kia theo giao thức [A2A](https://a2a-protocol.org) (JSON-RPC `message/send`) rồi trả kết quả về cho agent đã gọi. Hãy viết trong mô tả bước khi nào cần giao việc và giao cho cụm nào.

- Cụm được giao làm việc trong cùng thư mục dự án với cụm gọi nó. Log của nó hiện trong cùng lần chạy, mang tên cụm; token của nó cộng vào lần chạy, nên các trần token vẫn có hiệu lực.
- Mỗi cụm chạy bằng provider và model của chính nó.
- Một chuỗi giao việc dài tối đa 3 cụm, một cụm không nhận việc từ chuỗi đang chờ chính nó, và mỗi lần chạy giao việc tối đa 10 lần.
- Mỗi cụm có thẻ A2A ở `/a2a/crews/{id}/.well-known/agent-card.json`. Chỉ cụm đang chạy một task mới giao việc được: workbench cấp cho nó một token dùng riêng cho lần chạy đó. Chương trình bên ngoài không khởi động được cụm qua A2A.

**Cụm chạy bằng Claude Code.** Với mỗi bước, tiến trình của cụm gửi đề bài của bước (vai trò, mục tiêu, việc cần làm, kết quả các bước trước) về workbench; workbench chạy một phiên `claude -p` và trả câu trả lời cuối về cho CrewAI. Không cần dịch vụ trung gian nào khác. Log, token và trần token của phiên được tính như một task Claude Code thường.

| Quyền của agent | Tool Claude Code có trong phiên |
|---|---|
| Đọc file | `Read`, `Glob`, `Grep` |
| Sửa file | `Edit`, `Write`, `NotebookEdit` |
| Chạy lệnh (cần bật “dùng mọi tool”) | `Bash`, `PowerShell`, `Monitor` |
| Bật “dùng mọi tool” | Thêm `WebSearch`, `WebFetch` cho mọi agent; agent có đủ ba quyền được mọi tool như một task Claude Code thường |

- Tool nằm ngoài danh sách thì không tồn tại trong phiên (cờ `--tools`), nên agent chỉ có quyền đọc không sửa được file.
- Cụm được giao việc sang cụm khác thì phiên có thêm tool `mcp__workbench__call_crew`, do một server MCP nhỏ của workbench cung cấp (`crew/call_crew_mcp.py`). Cấu hình MCP của phiên, có chứa token của lần chạy, nằm trong một file tạm và bị xóa khi phiên kết thúc.
- Mỗi bước là một phiên mới phải nạp lại ngữ cảnh, nên cụm tốn token hơn một agent đơn làm cùng việc.

**Cách chạy.** Mỗi lần chạy cụm là một tiến trình Python riêng (`crew/run_crew.py`), khởi động mất khoảng 10 giây. Với provider chuẩn OpenAI, API key được truyền cho tiến trình qua stdin, không ghi ra file. Telemetry và trace của CrewAI bị tắt.

## Telegram

Workbench có thể báo cho bạn qua một bot Telegram khi task cần bạn, và nhận lệnh từ điện thoại. Workbench tự gọi ra Telegram (long polling) nên không mở cổng nào trên máy; bot không gọi model nên không tốn thêm token.

**Thiết lập.**

1. Trong Telegram, mở chat với **@BotFather** (tài khoản có dấu tick), gửi `/newbot` để tạo bot và nhận token. Nên gửi thêm `/setjoingroups` rồi chọn **Disable** để bot không bị thêm vào nhóm.
2. Trong **Cài đặt** của workbench, mục **Telegram**: dán token, tích **Bật Telegram**, bấm **Lưu**. Trạng thái chuyển sang “Đã nối @tên_bot”.
3. Bấm **Tạo mã ghép đôi**, rồi gửi mã đó cho bot từ tài khoản Telegram của bạn (hoặc bấm link “Mở Telegram và gửi mã”). Mã dùng một lần, hết hạn sau 10 phút, và bị hủy sau 5 lần gửi sai.
4. Bấm **Gửi thử** để kiểm tra.

**Bot báo khi nào.** Agent lập xong plan, agent hỏi lại, agent chạy xong (chờ duyệt, hoặc đã tự nhận kết quả), lần chạy lỗi hoặc chạm trần token, hàng chờ tạm dừng vì trần ngày, và khi tới giờ bắt đầu một task bạn tự làm. Việc bạn đã xử lý trên web thì bot không báo lại. Không gửi được (mất mạng) thì bot thử lại trong 15 phút rồi bỏ.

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

## Bảo mật

- API chỉ nhận request tới localhost và từ origin localhost; request thay đổi dữ liệu phải có `Content-Type: application/json`. Địa chỉ A2A của các cụm (`/a2a/...`) chịu cùng giới hạn này.
- Workbench không có đăng nhập, nên đừng đổi `-addr` sang địa chỉ mà máy khác truy cập được.
- Kênh duy nhất nhận lệnh từ ngoài máy là bot Telegram, nếu bạn bật.
- API key của provider, biến của MCP server và token của bot Telegram nằm trong file database, không mã hóa. Thư mục `data\` đã nằm trong `.gitignore`; đừng đưa nó vào nơi đồng bộ hoặc chia sẻ chung.

## Phát triển

Chạy hai tiến trình, giao diện tự nạp lại khi sửa code:

```powershell
go run .                # backend ở 127.0.0.1:7900
pnpm --dir web dev      # giao diện ở http://localhost:5173, chuyển /api sang backend
```

Kiểm tra:

```powershell
go test ./...           # mất khoảng 5 đến 7 phút trên Windows
pnpm --dir web build    # gồm cả kiểm tra kiểu TypeScript
cd crew; .venv\Scripts\python.exe -X utf8 -m unittest discover -s tests
```

Test không gọi model thật:

- Runner Claude Code: một lệnh `claude` giả phát lại các sự kiện stream-json.
- Runner chuẩn OpenAI: một server HTTP giả.
- Engine: một runner giả trên repo git tạm.
- Bot Telegram: một máy chủ Telegram giả.
- Cụm agent: CrewAI thật với một LLM giả (`crew/tests/fake_llm.py`) trả lời theo chỉ thị trong prompt; cụm chạy bằng Claude Code dùng một runner Claude Code giả. Các bài này tự bỏ qua khi chưa có `crew\.venv`.

**Cấu trúc mã nguồn.**

| Đường dẫn | Nội dung |
|---|---|
| `main.go` | Đọc cấu hình, khởi động engine và server |
| `internal/store` | SQLite: migration và truy vấn |
| `internal/skills` | Thư viện skill: đọc, ghi, nhập, chép vào thư mục làm việc |
| `internal/gitx` | Các lệnh git: đọc thay đổi trong thư mục dự án; worktree, commit, merge cho task tạo từ bản cũ |
| `internal/runner` | Ba cách chạy (Claude Code, chuẩn OpenAI, cụm agent), bộ tool của runner chuẩn OpenAI, và phần bung mã, cài môi trường cho cụm agent (`crewenv.go`) |
| `internal/engine` | Hàng chờ, phụ thuộc, giờ bắt đầu, trần token, duyệt plan và kết quả, lịch định kỳ, giao việc giữa các cụm |
| `internal/telegram` | Bot Telegram: thông báo, ghép đôi, lệnh và nút bấm |
| `internal/api` | REST API, luồng log SSE, địa chỉ A2A của các cụm và phục vụ giao diện |
| `crew/` | Python: dựng và chạy cụm CrewAI (`workbench_crew`), tool `call_crew` gọi cụm khác qua A2A, và test. `embed.go` nhúng mã này vào binary |
| `web/` | Giao diện React + Vite; `web/dist` được nhúng vào binary |

## API

Mọi đường dẫn nằm dưới `/api`. Request thay đổi dữ liệu gửi body JSON (dùng `{}` nếu không có tham số). Lỗi do trạng thái hiện tại không cho phép thao tác trả về 409.

**Project, provider, cài đặt**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/health`, `/status` | `status`: số task đang chạy, đang chờ, chờ duyệt; token hôm nay; lý do hàng chờ tạm dừng |
| GET, POST | `/projects` | POST `{"repoPath", "name"}` |
| DELETE | `/projects/{id}` | 409 nếu còn task hoặc lịch dùng |
| POST | `/projects/{id}/open` | Mở thư mục repo trên máy |
| GET, POST | `/providers` | POST `{"name", "baseUrl", "apiKey", "models", "priceIn", "priceOut"}` |
| PUT, DELETE | `/providers/{id}` | PUT với `apiKey` rỗng thì giữ key cũ |
| POST | `/providers/{id}/test` | `{"model"}`; thử kết nối và khả năng gọi tool |
| GET, PUT | `/settings` | Các giới hạn và quyền của agent |
| GET | `/usage?days=14` | Tổng theo ngày, theo model, theo task |
| GET | `/activity` | 300 sự kiện gần nhất |

**Task và lần chạy**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/tasks` | POST: xem các trường bên dưới |
| GET | `/tasks/{id}` | Task, bình luận và các lần chạy |
| PATCH | `/tasks/{id}` | Sửa các trường như POST; trường không gửi thì giữ nguyên. `"status"` chỉ cho task không giao cho agent; `"run": true` để giao luôn cho agent |
| DELETE | `/tasks/{id}` | Chỉ xóa được task chưa từng chạy |
| POST | `/tasks/{id}/run`, `/cancel`, `/accept`, `/discard` | |
| POST | `/tasks/{id}/approve-plan` | Duyệt plan và cho agent làm; lỗi nếu không có plan nào đang chờ |
| POST | `/tasks/{id}/comments` | `{"body", "run"}` |
| GET | `/tasks/{id}/diff` | Thay đổi trong thư mục dự án kể từ lần chạy đầu của task; `direct` là `true` với task chạy thẳng trong thư mục dự án |
| POST | `/tasks/{id}/open` | `{"worktree"}`: `false` mở thư mục dự án của task; `true` mở worktree riêng, chỉ task tạo từ bản cũ mới có |
| GET | `/runs/{id}/events?after=` | Log của lần chạy |
| GET | `/runs/{id}/stream` | Log trực tiếp qua SSE, kết thúc bằng sự kiện `done` |

Các trường của `POST /tasks`:

| Trường | Giá trị |
|---|---|
| `title`, `prompt` | Tiêu đề và đề bài |
| `assignee` | `""`, `"me"`, `"agent"` (cần `projectId`, `providerId`) hoặc `"crew"` (cần `projectId`, `crewId`) |
| `model` | Tên model của provider |
| `priority` | `low`, `normal`, `high` |
| `dueDate` | `YYYY-MM-DD` hoặc `YYYY-MM-DDTHH:MM` |
| `startAt` | RFC 3339; rỗng là không hẹn |
| `dependsOn` | Id các task phải xong trước |
| `planFirst`, `autoAccept` | Duyệt plan trước; tự nhận kết quả |
| `mcpIds`, `skills`, `skillsRequired` | Id MCP server; tên skill; bắt buộc dùng skill |
| `status` | Phase ban đầu: `todo`, `doing`, `review`, `done`. Task của agent chỉ nhận `todo`, hoặc `doing` để chạy ngay |
| `run` | `true`: đưa vào hàng chờ ngay |

**Cụm agent, lịch, skill, MCP server, Telegram**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/crews` | GET trả `{"crews", "runtime"}`, với `runtime` như ở `/crews/runtime`. POST `{"name", "description", "providerId", "model", "agents": [{"key", "role", "goal", "backstory", "model", "tools"}], "steps": [{"agent", "description", "expectedOutput"}], "calls"}`. `tools`: `read`, `write`, `commands`; `calls`: id các cụm được giao việc sang |
| PUT, DELETE | `/crews/{id}` | 409 nếu còn task dùng cụm |
| GET | `/crews/runtime` | Tình trạng môi trường chạy cụm: `{"ready", "message", "installing", "canInstall", "uvMissing", "failed", "log"}`. `log` là phần cuối những gì uv in ra ở lần cài gần nhất |
| POST | `/crews/runtime/install` | Bắt đầu cài môi trường ở nền (`uv sync --frozen`) rồi trả tình trạng. 400 nếu đang cài dở, máy chưa có uv, hoặc thư mục crew không có mã nguồn |
| GET, POST | `/schedules` | POST `{"name", "cron", "prompt", "projectId", "providerId", "model", "enabled"}` |
| PUT, DELETE | `/schedules/{id}` | |
| POST | `/schedules/{id}/run` | Chạy ngay một lần |
| GET, POST | `/skills` | POST `{"name", "description", "body"}` |
| GET, PUT, DELETE | `/skills/{name}` | PUT `{"description", "body"}`; các file đi kèm được giữ nguyên |
| GET, POST | `/skill-imports` | GET: skill có thể nhập từ Claude Code. POST `{"names"}` để nhập |
| GET, POST | `/mcp-servers` | POST `{"name", "kind", "command", "args", "url", "vars"}`. `kind`: `stdio` (dùng `command`, `args`), `http` hoặc `sse` (dùng `url`); `vars`: biến môi trường hoặc header. GET chỉ trả tên biến (`varKeys`) |
| PUT, DELETE | `/mcp-servers/{id}` | PUT: biến có giá trị rỗng thì giữ giá trị cũ, biến không gửi thì bị xóa |
| GET, PUT, DELETE | `/telegram` | GET: trạng thái kết nối, không bao giờ có token. PUT `{"token", "enabled", "details"}`; token rỗng thì giữ token cũ, đổi token thì phải ghép đôi lại. DELETE: xóa token và ghép đôi |
| POST | `/telegram/pair`, `/telegram/unpair`, `/telegram/test` | Tạo mã ghép đôi; bỏ ghép đôi; gửi một tin thử |

**Ngoài `/api`**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/a2a/crews/{id}/.well-known/agent-card.json` | Thẻ của cụm: tên, mô tả, địa chỉ nhận việc |
| POST | `/a2a/crews/{id}` | JSON-RPC 2.0, chỉ có `message/send`; cần `Authorization: Bearer <token của lần chạy>`. Trả lời một lần khi cụm làm xong, không streaming |
| POST | `/api/crew-runs/claude` | Nội bộ: tiến trình của một cụm chạy bằng Claude Code gọi để chạy một bước, `{"agent", "prompt"}`; cần token của lần chạy |
