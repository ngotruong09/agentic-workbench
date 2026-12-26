# workbench

Công cụ cá nhân để giữ danh mục việc cần làm, giao việc cho agent AI, kiểm soát lượng token chúng dùng và duyệt kết quả trước khi đưa vào repo. Backend Go, dữ liệu SQLite, giao diện React; build ra một binary duy nhất.

## Chạy

```powershell
.\run.ps1
```

Lệnh này build giao diện, build `bin\workbench.exe` rồi chạy. Mở `http://127.0.0.1:7900`.

| Tham số | Biến môi trường | Mặc định | Ý nghĩa |
|---|---|---|---|
| `-addr` | `WORKBENCH_ADDR` | `127.0.0.1:7900` | Địa chỉ nghe |
| `-db` | `WORKBENCH_DB` | `data\workbench.db` | File SQLite; worktree của các task nằm cạnh file này, trong `worktrees\` |
| `-claude` | `WORKBENCH_CLAUDE` | `claude` | Lệnh chạy Claude Code |
| `-crew` | `WORKBENCH_CREW` | `crew` | Thư mục chứa `run_crew.py` và `.venv` của môi trường chạy cụm agent |

Cần có `git` trên máy. Muốn dùng provider Claude Code thì cần lệnh `claude` đã đăng nhập.

Muốn dùng **cụm agent** (kể cả cụm chạy bằng Claude Code) thì cài môi trường Python một lần (cần [uv](https://docs.astral.sh/uv/); uv tự lấy Python 3.12 và tải CrewAI từ PyPI):

```powershell
cd crew
uv sync
```

Chưa cài thì các phần khác vẫn chạy bình thường; trang **Cụm agent** hiện nhắc cài.

## Bắt đầu dùng

1. Vào **Cài đặt**, thêm một **project**: đường dẫn tới một repo git trên máy (repo phải có ít nhất một commit).
2. Nếu muốn dùng endpoint chuẩn OpenAI, thêm **provider** (base URL, API key, tên model, đơn giá) rồi bấm **Thử kết nối**. Provider Claude Code có sẵn.
3. Ở trang **Task**, bấm **Task mới**, viết việc cần làm và chọn **người nhận**:
   - **Chưa gán** hoặc **Tôi**: task chỉ nằm trong danh mục, bạn tự chuyển trạng thái.
   - **Agent: tên provider** (ví dụ Claude Code): chọn thêm model và project rồi bấm **Tạo và giao cho agent**. Agent vào hàng chờ và chạy ngay.
   - **Cụm: tên cụm**: giao cho một cụm nhiều agent đã dựng ở trang **Cụm agent** (xem [Cụm agent](#cụm-agent-crewai)).
4. Khi task của agent chuyển sang cột **Chờ duyệt**, mở task để đọc trả lời của agent, xem diff, rồi **Nhận kết quả** (merge vào repo) hoặc **Bỏ kết quả**. Muốn agent sửa thêm thì viết bình luận và bấm **Gửi và chạy tiếp**.

## Cách hoạt động

**Bảng task.** Trang Task là một bảng bốn cột. Mỗi thẻ hiện người nhận, project, độ ưu tiên, hạn chót và số token đã dùng. Lọc được theo project, người nhận, độ ưu tiên, và tìm theo tiêu đề, nội dung hoặc `#số`.

| Cột | Task bạn tự làm | Task giao cho agent |
|---|---|---|
| Cần làm | `Cần làm` | `Cần làm`, `Lỗi`, `Đã hủy` |
| Đang làm | `Đang làm` | `Trong hàng chờ`, `Agent đang chạy` |
| Chờ duyệt | không dùng | `Chờ duyệt` |
| Xong | `Xong` | `Xong` (đã nhận kết quả), `Đã bỏ` (ẩn, trừ khi tích “Hiện task đã bỏ”) |

**Kéo thẻ giữa các cột.**

- Task bạn tự làm: thả vào cột nào thì nhận trạng thái của cột đó. Thả một task chưa gán vào “Đang làm” thì workbench hỏi ai làm.
- Task của agent: thả vào “Đang làm” là cho agent chạy (hoặc chạy tiếp); thả một task đang chờ lượt về “Cần làm” là rút nó khỏi hàng chờ. Dừng agent đang chạy, nhận kết quả và bỏ kết quả thì phải mở task, vì đó là các thao tác khó hoàn tác.

Mọi thao tác kéo thả đều có nút tương ứng trong trang chi tiết của task.

**Vòng đời của task giao cho agent.** `Cần làm` → `Trong hàng chờ` → `Agent đang chạy` → `Chờ duyệt` → `Xong` hoặc `Đã bỏ`. Lần chạy lỗi hoặc bị dừng đưa task về `Lỗi` hoặc `Đã hủy`; từ đó chạy tiếp được, phần đã làm vẫn còn. Hàng chờ chạy task ưu tiên cao trước; cùng độ ưu tiên thì task vào hàng trước chạy trước.

**Sửa và xóa task.** Task đang trong hàng chờ hoặc đang chạy thì không sửa được. Khi agent đã bắt đầu làm (task có worktree) hoặc task đã đóng, chỉ còn sửa được tiêu đề, độ ưu tiên và hạn chót: agent nối tiếp phiên cũ nên không đọc lại đề bài, muốn đổi yêu cầu thì viết bình luận. Đổi người nhận đưa task về `Cần làm`. Chỉ xóa được task chưa từng chạy; task đã chạy thì dùng **Bỏ task**, để số token nó đã dùng vẫn được tính vào mức dùng.

**Cách ly bằng git worktree.** Lần chạy đầu của mỗi task tạo một worktree và một nhánh `workbench/task-<id>-<mã>` tách từ commit đang checkout ở repo gốc. Agent chỉ làm việc trong worktree đó. Sau mỗi lần chạy, workbench tự commit thay đổi vào nhánh của task. Repo gốc không bị đụng tới cho tới khi bạn nhận kết quả.

**Nhận và bỏ kết quả.** Nhận kết quả là `git merge --no-ff` nhánh của task vào nhánh đang checkout ở repo gốc, sau đó xóa worktree và nhánh. Nếu merge xung đột, workbench hủy merge, repo giữ nguyên và task vẫn ở trạng thái chờ duyệt. Bỏ kết quả là xóa worktree và nhánh, không đụng repo gốc.

**Bình luận và nối phiên.** Mỗi task giữ một phiên hội thoại với agent. Lần chạy sau nối tiếp phiên cũ và chỉ gửi thêm các bình luận agent chưa đọc, nên không phải nạp lại toàn bộ ngữ cảnh.

**Phụ thuộc.** Task có thể khai báo phải chờ task khác. Nó nằm trong hàng chờ cho tới khi mọi task nó phụ thuộc đã xong (task của agent: bạn đã nhận kết quả; task bạn tự làm: bạn đã đánh dấu xong), nên worktree của nó thấy được kết quả của các task kia.

**Lịch định kỳ.** Mỗi lịch có một biểu thức cron (5 trường, hoặc `@every 2h`, `@daily`), tính theo giờ của máy. Tới giờ, lịch tạo một task mới và đưa vào hàng chờ. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task của lần trước chưa chạy xong.

## Kiểm soát token

Trần tính trên **token mới**: token vào không lấy từ cache cộng token ra. Token đọc từ cache được ghi riêng và không tính vào trần. Cách tính này áp dụng cho cả Claude Code chạy bằng gói subscription, nơi không có hóa đơn theo token.

| Giới hạn | Mặc định | Khi chạm |
|---|---|---|
| Trần token mỗi ngày | 5.000.000 | Agent đang chạy bị dừng, hàng chờ tạm nghỉ tới ngày hôm sau hoặc tới khi nâng trần |
| Trần token cho một task | 1.000.000 | Lần chạy bị dừng, task chuyển sang `Lỗi`; nâng trần mới chạy tiếp được |
| Số agent chạy cùng lúc | 2 | Task còn lại nằm chờ |
| Số lượt tối đa của một lần chạy | 50 | Lần chạy bị dừng, phần đã làm được giữ lại |

Workbench không có nhịp tự chạy nền: agent chỉ chạy khi bạn bấm chạy, gửi bình luận kèm chạy tiếp, hoặc lịch tới giờ.

Trong lúc Claude Code đang chạy, số token ra của tin nhắn đang sinh được ước lượng từ độ dài nội dung; con số chính xác được ghi lại khi lần chạy kết thúc bình thường.

## Hai loại provider

**Claude Code** gọi `claude -p --output-format stream-json` trong worktree của task, dùng phiên đăng nhập sẵn có. Workbench luôn thêm `--strict-mcp-config` để agent chạy không người canh không dùng các MCP server cá nhân của bạn.

**Chuẩn OpenAI** là bất kỳ endpoint nào có `POST <base URL>/chat/completions` và model hỗ trợ gọi tool (function calling). Workbench tự chạy vòng lặp agent với bộ tool `list_files`, `read_file`, `write_file`, `edit_file`, `search`. Mọi đường dẫn bị giới hạn trong worktree, và thư mục `.git` bị chặn. API key lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện.

**Quyền của Claude Code.** Mặc định bật “Cho agent Claude Code dùng mọi tool”: workbench chạy `--permission-mode acceptEdits` kèm `--allowedTools` liệt kê mọi tool (danh sách `claudeTools` trong `internal/runner/claude.go`), nên agent không bị từ chối giữa chừng. Danh sách gồm lệnh shell (`Bash`, `PowerShell`), web (`WebSearch`, `WebFetch`), agent con, hẹn giờ, và các tool đưa nội dung ra dịch vụ bên ngoài bằng tài khoản Claude của bạn. Lệnh shell chạy với quyền của bạn và không bị giới hạn trong worktree; nội dung trang web là dữ liệu bên ngoài, có thể chứa chỉ dẫn gài sẵn. Tắt cài đặt này thì agent chỉ đọc và sửa file. Nếu sau khi nâng cấp Claude Code mà log lại báo “requested permissions to use X”, thêm `X` vào `claudeTools`.

**Claude Code điều khiển Chrome.** Mặc định tắt. Bật “Cho agent Claude Code điều khiển Chrome” trong Cài đặt thì workbench thêm cờ `--chrome` và cấp sẵn các tool `mcp__claude-in-chrome`; agent mở tab, bấm, gõ và đọc trang trong Chrome của bạn qua extension Claude in Chrome, bằng các phiên bạn đang đăng nhập. Cần Chrome đang mở, extension đã cài và đăng nhập cùng tài khoản Claude; trang nào extension chưa được phép vào thì bạn cho phép trong Chrome. Các MCP server cá nhân khác vẫn không được nạp (`--strict-mcp-config`). Nội dung trang và tin nhắn là dữ liệu bên ngoài, có thể chứa chỉ dẫn gài sẵn, nên chỉ bật khi task cần trình duyệt.

**Quyền chạy lệnh của provider chuẩn OpenAI.** Mặc định tắt. Bật “Cho agent của provider chuẩn OpenAI chạy lệnh shell” thì agent có thêm tool `run_command`, chạy với quyền của bạn và không bị giới hạn trong worktree. Provider chuẩn OpenAI chưa có tool web.

## Cụm agent (CrewAI)

Một **cụm** là một nhóm agent có tên riêng, cùng làm một task theo các bước nối tiếp, ví dụ lập trình viên → người review → người bàn giao. [CrewAI](https://docs.crewai.com) điều phối thứ tự các bước và chuyển kết quả bước trước cho bước sau. Cụm chạy được bằng một trong hai loại provider:

| Provider của cụm | Mỗi bước chạy thế nào | Tool của agent |
|---|---|---|
| **Claude Code** | Một phiên `claude -p` riêng trong worktree của task, dùng gói đăng nhập sẵn có | Tool của chính Claude Code, giới hạn theo quyền của agent |
| **Chuẩn OpenAI** | CrewAI gọi thẳng endpoint; model phải hỗ trợ gọi tool (function calling) | Bộ tool file của workbench, giới hạn trong worktree |

**Dựng cụm** ở trang **Cụm agent**:

- **Agent**: vai trò, mục tiêu, bối cảnh, model (trống thì dùng model mặc định của cụm) và quyền: đọc file, ghi file, chạy lệnh. Quyền chạy lệnh chỉ có hiệu lực khi cài đặt tương ứng của provider đang bật: “Cho agent Claude Code dùng mọi tool” hoặc “Cho agent của provider chuẩn OpenAI chạy lệnh shell”.
- **Bước**: mỗi bước giao cho một agent, chạy theo thứ tự từ trên xuống; bước sau nhận kết quả của bước trước. Viết `{yeu_cau}` trong mô tả bước để chèn đề bài của task vào đó; nếu không bước nào có `{yeu_cau}` thì đề bài được gắn vào bước đầu.
- Nút **Điền mẫu** tạo sẵn cụm code → review → bàn giao để sửa lại.

**Giao task cho cụm.** Ở Task mới, chọn người nhận **Cụm: tên cụm** và project. Task của cụm đi đúng vòng đời của task giao cho agent: hàng chờ, worktree riêng, chờ duyệt, nhận hoặc bỏ kết quả. Log của lần chạy chia theo từng bước, kèm số token của bước; kết quả ghi vào task là phần trả lời của từng bước. Khác với agent đơn, cụm không nối phiên: mỗi lần chạy lại, cụm nhận lại cả đề bài kèm mọi bình luận của bạn.

**Các cụm gọi nhau (A2A).** Trong phần “Cụm được giao việc sang” của một cụm, chọn các cụm mà nó được phép giao việc. Agent của cụm đó có thêm tool `call_crew`; khi agent gọi, workbench chạy cụm kia theo giao thức [A2A](https://a2a-protocol.org) (JSON-RPC `message/send`) rồi trả kết quả về cho agent đã gọi. Hãy viết trong mô tả bước khi nào cần giao việc và giao cho cụm nào.

- Cụm được giao làm việc trong cùng worktree của task. Log của nó hiện trong cùng lần chạy, mang tên cụm; token của nó cộng vào lần chạy, nên các trần token vẫn có hiệu lực.
- Mỗi cụm chạy bằng provider và model của chính nó.
- Một chuỗi giao việc dài tối đa 3 cụm, một cụm không nhận việc từ chuỗi đang chờ chính nó, và mỗi lần chạy giao việc tối đa 10 lần.
- Mỗi cụm có thẻ A2A ở `/a2a/crews/{id}/.well-known/agent-card.json`. Chỉ cụm đang chạy một task mới giao việc được: workbench cấp cho nó một token dùng riêng cho lần chạy đó. Chương trình bên ngoài không khởi động được cụm qua A2A.

**Cụm chạy bằng Claude Code.** Với mỗi bước, tiến trình của cụm gửi đề bài của bước (vai trò, mục tiêu, việc cần làm, kết quả các bước trước) về workbench; workbench chạy một phiên Claude Code và trả câu trả lời cuối về cho CrewAI. Log, token và trần token của phiên được tính như một task Claude Code thường.

| Quyền của agent | Tool Claude Code có trong phiên |
|---|---|
| Đọc file | `Read`, `Glob`, `Grep` |
| Sửa file | `Edit`, `Write`, `NotebookEdit` |
| Chạy lệnh (cần bật “dùng mọi tool”) | `Bash`, `PowerShell`, `Monitor` |
| Bật “dùng mọi tool” | Thêm `WebSearch`, `WebFetch` cho mọi agent; agent có đủ ba quyền được mọi tool như một task Claude Code thường |

Tool nằm ngoài danh sách thì không tồn tại trong phiên (cờ `--tools`), nên agent chỉ có quyền đọc không sửa được file. Cụm được giao việc sang cụm khác thì phiên có thêm tool `mcp__workbench__call_crew`, do một server MCP nhỏ của workbench cung cấp (`crew/call_crew_mcp.py`); các MCP server cá nhân của bạn vẫn không được nạp. Cấu hình MCP của phiên, có chứa token của lần chạy, nằm trong một file tạm và bị xóa khi phiên kết thúc. Mỗi bước là một phiên mới phải nạp lại ngữ cảnh, nên cụm tốn token hơn một agent đơn làm cùng việc.

**Cách chạy.** Mỗi lần chạy cụm là một tiến trình Python riêng (`crew/run_crew.py`), khởi động mất khoảng 10 giây. Với provider chuẩn OpenAI, bộ tool file giống agent đơn: bị giới hạn trong worktree, chặn `.git`; API key được truyền cho tiến trình qua stdin, không ghi ra file. Telemetry và trace của CrewAI bị tắt.

## Bảo mật

API chỉ nhận request tới localhost và từ origin localhost; request thay đổi dữ liệu phải có `Content-Type: application/json`. Workbench không có đăng nhập, nên đừng đổi `-addr` sang địa chỉ mà máy khác truy cập được. Địa chỉ A2A của các cụm (`/a2a/...`) chịu cùng giới hạn này.

## Phát triển

Chạy hai tiến trình, giao diện tự nạp lại khi sửa code:

```powershell
go run .                # backend ở 127.0.0.1:7900
pnpm --dir web dev      # giao diện ở http://localhost:5173, chuyển /api sang backend
```

Kiểm tra:

```powershell
go test ./...
pnpm --dir web build    # gồm cả kiểm tra kiểu TypeScript
cd crew; .venv\Scripts\python.exe -X utf8 -m unittest discover -s tests
```

Test không gọi model thật: runner Claude Code được thử với một lệnh `claude` giả phát lại các sự kiện stream-json, runner chuẩn OpenAI được thử với một server HTTP giả, engine được thử với một runner giả trên repo git tạm. Cụm agent được thử với CrewAI thật và một LLM giả (`crew/tests/fake_llm.py`) trả lời theo chỉ thị trong prompt; cụm chạy bằng Claude Code được thử với một runner Claude Code giả. Các bài này tự bỏ qua khi chưa có `crew\.venv`.

## Cấu trúc

| Đường dẫn | Nội dung |
|---|---|
| `main.go` | Đọc cấu hình, khởi động engine và server |
| `internal/store` | SQLite: migration và truy vấn |
| `internal/gitx` | Các lệnh git: worktree, commit, diff, merge |
| `internal/runner` | Ba cách chạy (Claude Code, chuẩn OpenAI, cụm agent) và bộ tool của runner chuẩn OpenAI |
| `internal/engine` | Hàng chờ, phụ thuộc, trần token, duyệt kết quả, lịch định kỳ, giao việc giữa các cụm |
| `internal/api` | REST API, luồng log SSE, địa chỉ A2A của các cụm và phục vụ giao diện |
| `crew/` | Python: dựng và chạy cụm CrewAI (`workbench_crew`), tool `call_crew` gọi cụm khác qua A2A, và test |
| `web/` | Giao diện React + Vite; `web/dist` được nhúng vào binary |

## API

Mọi đường dẫn nằm dưới `/api`. Request thay đổi dữ liệu gửi body JSON (dùng `{}` nếu không có tham số).

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/health`, `/status` | `status`: số task đang chạy, đang chờ, chờ duyệt; token hôm nay; lý do hàng chờ tạm dừng |
| GET, POST | `/projects` | POST `{"repoPath", "name"}` |
| DELETE | `/projects/{id}` | 409 nếu còn task hoặc lịch dùng |
| GET, POST | `/providers` | POST `{"name", "baseUrl", "apiKey", "models", "priceIn", "priceOut"}` |
| PUT, DELETE | `/providers/{id}` | PUT với `apiKey` rỗng thì giữ key cũ |
| POST | `/providers/{id}/test` | `{"model"}`; thử kết nối và khả năng gọi tool |
| GET, POST | `/crews` | GET trả `{"crews", "runtime": {"ready", "message"}}`. POST `{"name", "description", "providerId", "model", "agents": [{"key", "role", "goal", "backstory", "model", "tools"}], "steps": [{"agent", "description", "expectedOutput"}], "calls"}`. `tools`: `read`, `write`, `commands`; `calls`: id các cụm được giao việc sang |
| PUT, DELETE | `/crews/{id}` | 409 nếu còn task dùng cụm |
| GET, POST | `/tasks` | POST `{"title", "prompt", "assignee", "priority", "dueDate", "projectId", "providerId", "model", "crewId", "dependsOn", "run"}`. `assignee`: `""`, `"me"`, `"agent"` (cần `projectId`, `providerId`) hoặc `"crew"` (cần `projectId`, `crewId`); `priority`: `low`, `normal`, `high`; `dueDate`: `YYYY-MM-DD`; `run`: đưa vào hàng chờ ngay |
| GET | `/tasks/{id}` | Task, bình luận và các lần chạy |
| PATCH | `/tasks/{id}` | Sửa các trường như POST (trường không gửi thì giữ nguyên). Thêm `"status"`: `todo`, `doing` hoặc `done` cho task không giao cho agent; `"run": true` để giao luôn cho agent. 409 nếu trạng thái hiện tại không cho sửa |
| DELETE | `/tasks/{id}` | Chỉ xóa được task chưa từng chạy; 409 trong các trường hợp khác |
| POST | `/tasks/{id}/run`, `/cancel`, `/accept`, `/discard` | |
| POST | `/tasks/{id}/comments` | `{"body", "run"}` |
| GET | `/tasks/{id}/diff` | Thay đổi so với lúc tách nhánh |
| GET | `/runs/{id}/events?after=` | Log của lần chạy |
| GET | `/runs/{id}/stream` | Log trực tiếp qua SSE, kết thúc bằng sự kiện `done` |
| GET, POST | `/schedules` | POST `{"name", "cron", "prompt", "projectId", "providerId", "model", "enabled"}` |
| PUT, DELETE | `/schedules/{id}` | |
| POST | `/schedules/{id}/run` | Chạy ngay một lần |
| GET | `/usage?days=14` | Tổng theo ngày, theo model, theo task |
| GET | `/activity` | 300 sự kiện gần nhất |
| GET, PUT | `/settings` | Các giới hạn và quyền chạy lệnh |

Ngoài `/api`, mỗi cụm agent có địa chỉ theo giao thức A2A:

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/a2a/crews/{id}/.well-known/agent-card.json` | Thẻ của cụm: tên, mô tả, địa chỉ nhận việc |
| POST | `/a2a/crews/{id}` | JSON-RPC 2.0, chỉ có `message/send`; cần `Authorization: Bearer <token của lần chạy>`. Trả lời một lần khi cụm làm xong, không streaming |
| POST | `/api/crew-runs/claude` | Nội bộ: tiến trình của một cụm chạy bằng Claude Code gọi để chạy một bước, `{"agent", "prompt"}`; cần token của lần chạy |
