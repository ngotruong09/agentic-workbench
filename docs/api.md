# API

[← Về trang giới thiệu Workbench](../README.md)

Mọi đường dẫn nằm dưới `/api`. Request thay đổi dữ liệu gửi body JSON (dùng `{}` nếu không có tham số). Lỗi do trạng thái hiện tại không cho phép thao tác trả về 409.

**Project, provider, cài đặt**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/health` | Workbench tự giới thiệu: `app`, `pid`, `exe`, `db`, `build`, `startedAt`, số task và lượt chat đang chạy dở (`runningTasks`, `runningChats`), `canStop`. Một bản workbench vừa được mở đọc nó để biết ai đang giữ cổng |
| POST | `/shutdown` | Tắt workbench đàng hoàng: dừng agent, ghi xong trạng thái rồi thoát. `{"reason"}` tùy chọn, được ghi vào nhật ký. Dùng cho `-restart` và `-stop` |
| GET | `/status` | Số task đang chạy, đang chờ, chờ duyệt; token hôm nay; lý do hàng chờ tạm dừng |
| GET, POST | `/projects` | POST `{"repoPath", "name"}`. `repoPath` là đường dẫn đầy đủ tới một thư mục trên máy, không cần dùng git; thư mục nằm trong một repo git thì lấy gốc của repo đó |
| DELETE | `/projects/{id}` | 409 nếu còn task hoặc lịch dùng |
| POST | `/projects/{id}/open` | Mở thư mục của project trên máy |
| POST | `/projects/{id}/open-vscode` | Mở thư mục của project bằng VS Code. 409 nếu máy không có VS Code |
| GET, POST | `/providers` | POST `{"name", "baseUrl", "apiKey", "models", "efforts", "priceIn", "priceOut", "contextLimit"}`. `efforts` là các mức effort của provider Claude Code (mức đầu là mặc định, mảng rỗng là không gửi mức nào); provider chuẩn OpenAI bỏ qua trường này. `contextLimit` là giới hạn ngữ cảnh tính bằng token: 0 là mặc định 100.000, nhỏ nhất 8.000 |
| PUT, DELETE | `/providers/{id}` | PUT với `apiKey` rỗng thì giữ key cũ |
| POST | `/providers/{id}/test` | `{"model"}`; thử kết nối và khả năng gọi tool |
| GET, PUT | `/settings` | Các giới hạn và quyền của agent; `stallMinutes` (0–1440) và `loopRepeats` (0, hoặc 2–100) là hai ngưỡng cảnh báo agent kẹt, 0 là tắt. `rewriteProviderId` và `rewriteModel` là provider và model viết lại nội dung: `rewriteProviderId` bằng 0 là mặc định (Claude Code, model haiku); khác 0 thì `rewriteModel` phải là một model của provider đó |
| POST | `/rewrite` | `{"text"}`: viết lại một đoạn nội dung đang gõ (đề bài, bình luận, tin nhắn chat) cho rõ, gọn bằng model chọn ở cài đặt. Trả `{"text", "provider", "model"}`. Nội dung không được lưu; mức dùng tính vào trần ngày. 409 nếu nội dung trống, dài quá 20.000 ký tự, đã chạm trần ngày, hoặc model không viết lại được |
| GET | `/usage?days=14` | Tổng theo ngày, theo model, theo task và phiên chat (dòng của phiên chat có `chatId`; dòng không có cả `taskId` lẫn `chatId` là các lần viết lại nội dung) |
| GET | `/reports?period=week&date=2026-12-27&project=1` | Báo cáo của một kỳ. `period` là `week` (mặc định), `month` hoặc `year`; `date` là một ngày bất kỳ trong kỳ, bỏ trống là kỳ đang diễn ra; `project` bỏ trống là mọi project. Trả `period`, `summary`, `previous` (kỳ liền trước), `buckets`, `projects`, `assignees`, `models`, `doneTasks`, `overdueTasks`, `problems` |
| GET | `/reports/export` | Cùng tham số, trả file `.xlsx` của báo cáo |
| GET | `/activity?page=1&pageSize=50` | Một trang nhật ký, mới nhất trước. `pageSize` từ 1 đến 200. Trả `{"activity", "total", "page", "pageSize", "pages"}` |
| GET | `/logs` | Log chi tiết: `?date=YYYY-MM-DD&level=info&q=từ khóa&task=12&limit=200`, mọi tham số đều không bắt buộc. Trả `{"dir", "day", "lines", "matched", "days"}` |
| POST | `/logs/open` | Mở thư mục log trên máy |

**Task và lần chạy**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/tasks` | POST: xem các trường bên dưới |
| GET | `/tasks/search` | Một trang task đã lọc: `{"tasks", "total", "page", "pageSize", "pages"}`. Tham số: `q`, `status` (nhiều giá trị cách nhau bằng dấu phẩy), `project`, `who` (`none`, `me`, `agent`, `crew`, `agent:<id provider>`, `crew:<id cụm>`), `priority`, `createdFrom`, `createdTo`, `dueFrom`, `dueTo` (`YYYY-MM-DD`, giờ của máy), `sort` (`id`, `title`, `status`, `assignee`, `project`, `priority`, `due`, `created`, `updated`, `tokens`), `dir` (`asc`, `desc`), `page`, `pageSize` (tối đa 200) |
| GET | `/tasks/export` | File `.xlsx` gồm mọi task khớp bộ lọc; nhận các tham số lọc và sắp xếp của `/tasks/search`, bỏ qua `page` và `pageSize` |
| GET | `/tasks/import-template` | File `.xlsx` mẫu để điền task: sheet `Task` chỉ có dòng tên cột, sheet `Hướng dẫn` giải thích từng cột |
| POST | `/tasks/import` | Nhập task từ file `.xlsx`. Body: `{"name": "<tên file>", "data": "<nội dung file dạng base64>", "dryRun": true}`. `dryRun` là chỉ kiểm tra: trả về từng dòng kèm lỗi (`rows`, `valid`, `invalid`, `ignoredColumns`) mà chưa tạo gì. Không có `dryRun` thì tạo mọi task ở Cần làm và trả thêm `created`, `firstId`, `lastId`; còn dòng lỗi thì trả 400 và không tạo task nào |
| GET | `/tasks/{id}` | Task, bình luận và các lần chạy. `author` của bình luận là `user`, `agent`, hoặc `system` (lời do workbench ghi vào, ví dụ bản tóm tắt gửi cho agent khi phiên cũ không còn, hoặc dòng “Bạn đã dừng agent ở đây.”). Task đang chạy có thêm `progress`: bước, việc đang làm, lúc có động tĩnh cuối, `stalled`, `looping`. `backlog` là các mục backlog mà task được tạo ra từ đó: `[{"id", "content", "done"}]` |
| PATCH | `/tasks/{id}` | Sửa các trường như POST; trường không gửi thì giữ nguyên. Task agent đã bắt đầu làm vẫn đổi được `model` (model khác của cùng provider), `effort`, `mcpIds`, `mcpTools`, `skills`, `skillsRequired` (có hiệu lực từ lần chạy sau), trừ khi đang chạy hoặc trong hàng chờ. `"status"` chỉ cho task không giao cho agent; `"run": true` để giao luôn cho agent |
| DELETE | `/tasks/{id}` | Chỉ xóa được task chưa từng chạy |
| POST | `/tasks/delete` | Xóa nhiều task một lần: `{"ids": [..]}`, tối đa 500. Trả `{"deleted": [id], "failed": [{"id", "title", "reason"}]}`; task không xóa được thì để nguyên |
| POST | `/tasks/{id}/run`, `/cancel`, `/accept`, `/discard` | `/cancel` dừng agent đang chạy: task về `review`, lần chạy ghi `canceled`, lời agent đã nói được lưu thành bình luận kèm một bình luận `system` đánh dấu chỗ dừng. Với task còn trong hàng chờ thì rút khỏi hàng chờ, task về `canceled` |
| POST | `/tasks/{id}/compact` | Nhờ agent tóm gọn phiên làm việc của task (Claude Code: lệnh `/compact`): phần cũ của phiên được thay bằng một bản tóm tắt để các lần chạy sau tốn ít token hơn. Task tạm sang `running`, tạo một lần chạy có `cause` là `"compact"`, xong thì về đúng trạng thái cũ; không tự nhận kết quả. Kết quả (lời báo kèm bản tóm tắt, hoặc lý do không tóm gọn được) là một bình luận `system` gắn với lần chạy đó. Dừng bằng `/cancel`. Task trả về có `hasSession` (agent đang giữ phiên), `contextTokens` và `contextLimit` (mức đầy ngữ cảnh ở lần gọi model gần nhất, 0 là chưa biết). 409 nếu task không giao cho agent, chưa có phiên, đang chạy hoặc trong hàng chờ, đã đóng, hoặc đã chạm trần token |
| POST | `/tasks/{id}/run-fresh` | `{"recap"}`. Câu trả lời khi phiên làm việc cũ của agent không còn, tức trường `lostSession` của task là `"ask"` (lần chạy trước không nối lại được phiên, và agent đã từng trả lời). `recap: true`: nhờ model của task tóm tắt cuộc trao đổi đã lưu rồi chạy phiên mới với bản tóm tắt đó; `false`: chạy phiên mới chỉ với đề bài và các bình luận của người giao việc. Task vào hàng chờ như `/run`. 409 nếu `lostSession` không phải `"ask"`. Gọi `/run` thay cho địa chỉ này thì như `recap: false` |
| POST | `/tasks/{id}/reopen` | Mở lại task của agent đã xong hoặc đã bỏ: task về chờ duyệt, không có gì tự chạy. Lỗi nếu task chưa đóng, hoặc là task không giao cho agent. Task đã xong vừa mở lại có `"reopened": true` cho tới khi agent chạy tiếp, hoặc task được nhận hay bị bỏ; task đã bỏ mở lại thì không có dấu này và không hoàn tác được |
| POST | `/tasks/{id}/undo-reopen` | Hoàn tác việc mở lại: task về xong với giờ xong cũ. Chỉ được khi task còn `"reopened": true` |
| POST | `/tasks/{id}/approve-plan` | Duyệt plan và cho agent làm; lỗi nếu không có plan nào đang chờ |
| POST | `/tasks/{id}/comments` | `{"body", "run", "files"}`. `files` là các hình đính kèm, mỗi hình `{"name", "data"}` với `data` là nội dung dạng base64: tối đa 10 hình, mỗi hình 10 MB, chỉ png, jpg, gif, webp (xét theo nội dung file). Có hình thì `body` được để trống. Lỗi 400 nếu người nhận của task chỉ đọc được chữ |
| GET | `/tasks/{id}/files/{name}` | Một hình hoặc file đính kèm của task; hình hiện thẳng, file khác trả về để tải xuống. Tên file nằm ở `files` của từng bình luận trong `GET /tasks/{id}`; trường `noImages` ở đó là lý do task không nhận hình và file, rỗng nếu nhận được |
| GET | `/tasks/{id}/diff` | Thay đổi trong thư mục dự án kể từ lần chạy đầu của task; `direct` là `true` với task chạy thẳng trong thư mục dự án; `noGit` là `true` khi thư mục đó không dùng git, lúc này `stat` và `patch` để trống |
| POST | `/tasks/{id}/open` | `{"worktree"}`: `false` mở thư mục dự án của task; `true` mở worktree riêng, chỉ task tạo từ bản cũ mới có |
| POST | `/tasks/{id}/open-session` | Mở phiên Claude Code của task trong một cửa sổ lệnh trên máy: ở thư mục agent đã làm, chạy `claude --resume <mã phiên>`. Trả `{"path"}`. 409 nếu task không chạy bằng Claude Code, chưa có phiên (trường `claudeSession` của task là `false`), đang trong hàng chờ hoặc đang chạy, hoặc không mở được cửa sổ lệnh |
| GET | `/runs/{id}/events?after=` | Log của lần chạy |
| GET | `/runs/{id}/stream` | Log trực tiếp qua SSE, kết thúc bằng sự kiện `done` |

Các trường của `POST /tasks`:

| Trường | Giá trị |
|---|---|
| `title`, `prompt` | Tiêu đề và đề bài |
| `assignee` | `""`, `"me"`, `"agent"` (cần `projectId`, `providerId`) hoặc `"crew"` (cần `projectId`, `crewId`) |
| `model` | Tên model của provider |
| `effort` | Mức effort khi giao cho provider Claude Code, ví dụ `high`; bỏ trống là mức đầu trong `efforts` của provider. Với người nhận khác thì luôn rỗng |
| `priority` | `low`, `normal`, `high` |
| `dueDate` | `YYYY-MM-DD` hoặc `YYYY-MM-DDTHH:MM` |
| `startAt` | RFC 3339; rỗng là không hẹn |
| `dependsOn` | Id các task phải xong trước |
| `continueFrom` | Id task mà task này nối tiếp phiên làm việc: ở lần chạy đầu, agent bắt đầu với một bản sao phiên của task đó. `0` (khi đọc là `null`) là phiên mới. Hai task phải cùng giao cho một agent (cùng provider) và cùng project, không thì trả 409. Task đó tự được thêm vào `dependsOn`; gửi `dependsOn` không còn task đó thì việc nối phiên bị bỏ. Task đang chờ lượt (`queued`) mà chưa chạy lần nào vẫn đổi được `continueFrom` và `continueCompact`, và ở nguyên trong hàng chờ. Task đang chạy, hoặc agent đã bắt đầu làm, thì không đổi được nữa (409) |
| `continueCompact` | `true`: ở lần chạy đầu, bản sao phiên của task trong `continueFrom` được tóm gọn rồi agent mới nhận việc; phiên của task đó giữ nguyên. Chỉ dùng được khi task đang nối tiếp phiên: tạo task có `continueCompact` mà không có `continueFrom` trả 400, bật cho task không nối phiên trả 409. Bỏ nối phiên thì trường này tự về `false`. Agent đã bắt đầu làm task thì không đổi được nữa (409) |
| `planFirst`, `autoAccept` | Duyệt plan trước; tự nhận kết quả |
| `mcpIds`, `skills`, `skillsRequired` | Id MCP server; tên skill; bắt buộc dùng skill |
| `mcpTools` | Tool được chọn của từng server trong `mcpIds`: `{"<id server>": ["tên tool", …]}`. Server không có ở đây thì agent dùng mọi tool của nó; server có danh sách rỗng thì bị bỏ khỏi `mcpIds`. Gửi `{}` để mọi server trở về dùng mọi tool |
| `status` | Phase ban đầu: `todo`, `doing`, `review`, `done`. Task của agent chỉ nhận `todo`, hoặc `doing` để chạy ngay |
| `backlogIds` | Chỉ khi tạo: id các mục backlog mà task này sinh ra từ đó. Mục không tồn tại thì trả 400 và không tạo task. Mục vẫn nằm trong backlog |
| `run` | `true`: đưa vào hàng chờ ngay |
| `files` | Chỉ khi tạo: file đính kèm theo đề bài, mỗi file `{"name", "data"}` với `data` là nội dung dạng base64. Tối đa 10 file, mỗi file 10 MB; nhận hình (png, jpg, gif, webp) và PDF xét theo nội dung file, file chữ `.txt` (UTF-8) và file Word `.docx`. Các file được lưu thành bình luận đầu tiên của task trước khi task vào hàng chờ. Lỗi 400 và không tạo task nếu có file không nhận được, file Word bị mã hóa, hoặc người nhận của task chỉ đọc được chữ |

**Backlog**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/backlog` | Trả `{"items"}`, mục mới ghi đứng trước; thêm `?done=1` để lấy cả mục đã đánh dấu xong. Mỗi mục: `{"id", "content", "projectId", "projectName", "done", "doneAt", "tasks": [{"id", "title", "status"}], "createdAt", "updatedAt"}`; `tasks` là các task đã tạo từ mục |
| POST | `/backlog` | `{"content", "projectId"}`. `content` là chữ tự do, tối đa 20.000 ký tự; `projectId` 0 hoặc không gửi là không gắn project |
| PATCH | `/backlog/{id}` | `{"content", "projectId", "done"}`; trường không gửi thì giữ nguyên. `projectId` 0 hoặc `null` là bỏ project; `done` đánh dấu xong hoặc mở lại |
| DELETE | `/backlog/{id}` | Xóa mục. Task đã tạo từ mục vẫn còn, chỉ mất mối liên hệ |

Mục backlog không phải task: không có người nhận, không chạy, không nằm trong `/tasks`, Gantt hay báo cáo. Tạo task từ mục bằng POST `/tasks` kèm `backlogIds`.

**Cụm agent, lịch, skill, MCP server, Telegram**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/crews` | GET trả `{"crews", "runtime"}`, với `runtime` như ở `/crews/runtime`. POST `{"name", "description", "providerId", "projectId", "model", "effort", "agents": [{"key", "role", "goal", "backstory", "model", "effort", "tools"}], "steps": [{"agent", "description", "expectedOutput", "fresh", "rounds"}], "calls"}`. `rounds` (bỏ trống là 0): lớn hơn 0 thì bước là bước chấm với chừng đó vòng sửa tối đa (1 tới 5); câu trả lời của bước mở đầu bằng `ĐẠT` thì cụm dừng, chưa đạt thì các bước sau nó chạy rồi bước này chạy lại. Chỉ một bước được đặt và không phải bước cuối, sai thì trả 400. `tools`: `read`, `write`, `commands`; `fresh` (bỏ trống là `false`): bước chạy bằng một phiên Claude Code riêng thay vì nối vào phiên chung của cụm, chỉ có với cụm chạy bằng Claude Code, cụm khác thì bị bỏ; `calls`: id các cụm được giao việc sang. `projectId`: project chung của cụm, task giao cho cụm tự lấy project này thay cho `projectId` gửi lên; 0 là không chọn, task tự chọn project. `effort` chỉ có khi provider của cụm là Claude Code: ở cụm là mức mặc định (bỏ trống là mức đầu của provider), ở agent bỏ trống là theo cụm |
| PUT, DELETE | `/crews/{id}` | PUT đổi `projectId` thì các task chưa chạy của cụm chuyển sang project mới. DELETE trả 409 nếu còn task hoặc lịch dùng cụm |
| GET | `/crews/runtime` | Tình trạng môi trường chạy cụm: `{"ready", "message", "installing", "canInstall", "uvMissing", "failed", "log"}`. `log` là phần cuối những gì uv in ra ở lần cài gần nhất |
| POST | `/crews/runtime/install` | Bắt đầu cài môi trường ở nền (`uv sync --frozen`) rồi trả tình trạng. 400 nếu đang cài dở, máy chưa có uv, hoặc thư mục crew không có mã nguồn |
| GET, POST | `/task-templates` | Mẫu task. GET trả `{"templates"}` theo tên; mỗi mẫu có `problem`, khác rỗng khi project, provider hoặc cụm của mẫu đã bị xóa, và `needsProject`, là `true` khi mẫu giao cho agent hoặc cụm agent mà để trống project. POST `{"name", "title", "prompt", "assignee", "priority", "projectId", "providerId", "crewId", "model", "effort", "autoAccept", "planFirst", "mcpIds", "skills", "skillsRequired"}`, kiểm tra như một task mới, trừ việc giao cho agent mà để trống project vẫn lưu được (project chỉ bắt buộc lúc tạo task từ mẫu, thiếu thì trả 400); `name` bỏ trống thì lấy theo `title`, trùng tên trả 409 |
| PUT, DELETE | `/task-templates/{id}` | PUT nhận các trường như POST, trường không gửi thì giữ nguyên |
| POST | `/task-templates/{id}/tasks` | Tạo một task mới từ mẫu ở `todo`; trả task như POST `/tasks`. Body không bắt buộc: `{"projectId", "assignee", "providerId", "crewId", "model", "priority", "run"}`. Trường gửi lên thay cho giá trị của mẫu ở riêng task này, kể cả khi rỗng (`projectId` 0 là không có project, `assignee` rỗng là chưa gán; riêng `priority` rỗng là theo mẫu); trường không gửi thì theo mẫu. Mức `effort` của mẫu đi theo task khi vẫn giao cho đúng provider của mẫu; giao sang người nhận khác thì dùng mức mặc định của người nhận đó. `run` đưa task của agent hoặc cụm vào hàng chờ luôn. 400 nếu kết quả không hợp lệ (thứ mẫu trỏ tới đã bị xóa, giao cho agent mà thiếu project) |
| GET, POST | `/task-chains` | Chuỗi task tuần tự. GET trả `{"chains"}` theo tên; mỗi chuỗi có `problem`, khác rỗng khi một bước trỏ tới mẫu đã xóa hoặc mẫu đang hỏng, và `needsProject`, là `true` khi còn bước giao cho agent mà chưa có project (tạo task thì phải gửi `projectId` chung, thiếu thì trả 400). POST `{"name", "steps", "autoAccept", "shareSession", "compactSession", "choice", "stepChoices"}`: `steps` là id các mẫu task theo thứ tự chạy (2 tới 20, lặp lại được); `autoAccept` là chạy liền mạch (các bước của agent trước bước cuối tự nhận kết quả); `shareSession` là nối tiếp phiên (task của mỗi bước có `continueFrom` là task của bước gần nhất trước nó cùng agent và cùng project, bước không có bước nào như vậy thì chạy phiên mới); `compactSession` là tóm gọn trước mỗi bước (task nào có `continueFrom` thì cũng có `continueCompact`), chỉ dùng được cùng `shareSession`: gửi `true` khi chuỗi không nối tiếp phiên trả 400, tắt `shareSession` thì trường này tự về `false`. `choice` là lựa chọn chung cho cả chuỗi và `stepChoices` là lựa chọn riêng của từng bước (đúng một mục cho mỗi bước); mỗi lựa chọn là `{"projectId", "assignee", "providerId", "crewId", "model", "priority"}`, giá trị rỗng (0, `""`) là không chọn. Thứ tự ưu tiên của một bước: lựa chọn riêng, rồi mẫu, rồi lựa chọn chung (project và người nhận chung chỉ điền vào bước còn trống; `priority` chung áp cho mọi bước không có `priority` riêng). Trùng tên trả 409 |
| PUT, DELETE | `/task-chains/{id}` | PUT nhận các trường như POST, trường không gửi thì giữ nguyên; gửi `steps` mà không gửi `stepChoices` thì lựa chọn riêng cũ bị bỏ |
| POST | `/task-chains/{id}/tasks` | Tạo mỗi bước một task ở `todo`, task sau phụ thuộc task trước; trả `{"tasks"}` theo thứ tự. Body không bắt buộc: `run` đưa các task của agent và cụm vào hàng chờ luôn; `projectId`, `priority`, và người nhận (`assignee` cùng `providerId`, `crewId`, `model`) gửi kèm thì thay cho `choice` đã lưu, chỉ ở lần tạo này. 400 và không tạo task nào nếu có bước không hợp lệ |
| GET, POST | `/schedules` | POST `{"name", "cron", "prompt", "projectId", "providerId", "model", "crewId", "skills", "skillsRequired", "enabled"}`. Có `crewId` thì lịch giao cho cụm đó, bỏ qua `providerId` và `model`; cụm có project chung thì bỏ qua cả `projectId`. `skills`: tên các skill trong thư viện |
| PUT, DELETE | `/schedules/{id}` | |
| POST | `/schedules/{id}/run` | Chạy ngay một lần |
| GET, POST | `/skills` | POST `{"name", "description", "body"}` |
| GET, PUT, DELETE | `/skills/{name}` | PUT `{"description", "body"}`; các file đi kèm được giữ nguyên |
| GET, POST | `/skill-imports` | GET: skill có thể nhập từ Claude Code. POST `{"names"}` để nhập |
| GET, POST | `/mcp-servers` | POST `{"name", "kind", "command", "args", "url", "vars"}`. `kind`: `stdio` (dùng `command`, `args`), `http` hoặc `sse` (dùng `url`); `vars`: biến môi trường hoặc header. GET chỉ trả tên biến (`varKeys`), kèm `tools` (mảng `{"name", "description"}` của lần hỏi gần nhất) và `toolsAt` (`null` nếu chưa hỏi) |
| PUT, DELETE | `/mcp-servers/{id}` | PUT: biến có giá trị rỗng thì giữ giá trị cũ, biến không gửi thì bị xóa. Đổi `kind`, `command`, `args` hoặc `url` thì `tools` bị bỏ |
| POST | `/mcp-servers/{id}/tools` | Workbench nối tới server (với stdio là chạy lệnh của server), hỏi danh sách tool, lưu lại rồi trả về server. Chờ tối đa 60 giây. 400 kèm lý do nếu server không chạy được, từ chối, hoặc không trả lời |
| GET, PUT, DELETE | `/telegram` | GET: trạng thái kết nối, không bao giờ có token. PUT `{"token", "enabled", "details", "starts", "digestAt"}` (`starts`: báo cả khi agent tự bắt đầu chạy; `digestAt`: giờ gửi tóm tắt cuối ngày dạng `HH:MM`, rỗng là tắt); token rỗng thì giữ token cũ, đổi token thì phải ghép đôi lại. DELETE: xóa token và ghép đôi |
| POST | `/telegram/pair`, `/telegram/unpair`, `/telegram/test` | Tạo mã ghép đôi; bỏ ghép đôi; gửi một tin thử |

**Chat**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/chats` | GET trả `{"chats", "total"}`, phiên vừa hoạt động đứng trước; thêm `?limit=30` thì chỉ trả chừng đó phiên đầu, `total` vẫn là tổng số phiên. POST `{"title", "providerId", "model", "effort", "projectId", "workbenchMcp", "mcpIds"}`; `effort` là mức effort của phiên chạy bằng Claude Code: bỏ trống là mức đầu của provider, mức không có trong danh sách của provider trả 400. `title`, `projectId`, `workbenchMcp` và `mcpIds` bỏ trống được. `workbenchMcp` (bỏ trống là `true`): phiên được dùng tool của chính workbench, trong các nhóm đang bật ở Cài đặt. `mcpIds` là id các MCP server của phiên, chỉ nhận khi provider là Claude Code (400 nếu không); id không tồn tại thì bị bỏ. `mcpTools` (bỏ trống được) là tool được chọn của từng server, viết như ở task; PATCH `/chats/{id}` cũng nhận `mcpIds` và `mcpTools` |
| GET | `/chats/{id}?after=<id tin nhắn>` | `{"chat", "messages"}`; có `after` thì chỉ trả tin nhắn mới hơn. `chat` có `contextTokens`, `contextLimit` (mức đầy ngữ cảnh, 0 là chưa biết) và `hasSession`. `kind` của tin nhắn: `user`, `text`, `tool`, `tool_result`, `system`, `error`, `tasks_created`, `compact` (ngữ cảnh vừa được tóm gọn: dòng đầu là lời báo, sau một dòng trống là bản tóm tắt). Tin nhắn có danh sách task mang thêm `proposal` (`rows`, `valid`, `invalid`, `error`), tin `tasks_created` mang `created` (`messageId`, `tasks`) |
| PATCH | `/chats/{id}` | `{"title", "model", "effort", "workbenchMcp", "mcpIds"}`; trường không gửi thì giữ nguyên. `mcpIds` thay cả danh sách; `workbenchMcp` và `mcpIds` có hiệu lực từ tin nhắn sau |
| DELETE | `/chats/{id}` | Xóa phiên cùng file đính kèm. 409 nếu agent đang trả lời |
| POST | `/chats/{id}/messages` | `{"text", "files": [{"name", "data": "<base64>"}], "finalize"}`. `finalize: true` là nhờ agent chốt danh sách task. Trả tin nhắn của bạn ngay; câu trả lời của agent đọc qua GET. 409 nếu agent đang trả lời hoặc đã chạm trần token ngày |
| POST | `/chats/{id}/stop` | Dừng lượt trả lời đang chạy; trả `{"stopped"}` |
| POST | `/chats/{id}/open-session` | Mở phiên Claude Code của phiên chat trong một cửa sổ lệnh trên máy, ở thư mục của project gắn với phiên hoặc thư mục riêng của phiên. Trả `{"path"}`. 409 nếu phiên không dùng Claude Code, chưa có lượt trả lời nào, agent đang trả lời, hoặc không mở được cửa sổ lệnh |
| POST | `/chats/{id}/compact` | Nhờ agent tóm gọn ngữ cảnh của phiên; chạy ở nền như một lượt trả lời và trả về phiên. 409 nếu agent đang trả lời, phiên chưa có gì để tóm gọn, hoặc đã chạm trần token ngày |
| POST | `/chats/{id}/tasks` | `{"messageId", "lines"}`: tạo các task có số thứ tự trong `lines` từ danh sách ở tin nhắn `messageId`, vào Cần làm. Còn task lỗi hoặc đã tạo rồi thì trả 400 và không tạo task nào. Task nào agent ghi kèm mục backlog (`backlog` trong danh sách) thì được nối với các mục đó; số không phải mục nào thì bị bỏ qua |
| GET | `/chats/{id}/files/{name}` | Một file đính kèm của phiên |

**Ngoài `/api`**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/a2a/crews/{id}/.well-known/agent-card.json` | Thẻ của cụm: tên, mô tả, địa chỉ nhận việc |
| POST | `/mcp` | MCP server của workbench (Streamable HTTP): mỗi request một tin JSON-RPC 2.0, trả lời bằng JSON, không có luồng SSE. Hỗ trợ `initialize`, `ping`, `tools/list`, `tools/call`. Thêm `?from=chat-<id>` để nhật ký ghi là phiên chat đó gọi |
| GET | `/api/mcp-info` | Cách nối agent ngoài vào MCP server và các nhóm tool: `{"name", "url", "command", "args", "tools", "groups"}`. `tools` là tên các tool đang bật; mỗi nhóm có `key`, `label`, `description`, `risky`, `enabled`, `tools` |
| PUT | `/api/mcp-groups` | Đặt các nhóm tool đang bật: `{"groups": ["view", "task", …]}`. Các nhóm: `view`, `task`, `decide`, `crew`, `skill`, `schedule`, `project`, `provider`, `mcp`, `permission`. Trả về như `/api/mcp-info`. `PUT /api/settings` không đổi được lựa chọn này |
| POST | `/a2a/crews/{id}` | JSON-RPC 2.0, chỉ có `message/send`; cần `Authorization: Bearer <token của lần chạy>`. Trả lời một lần khi cụm làm xong, không streaming |
| POST | `/api/crew-runs/claude` | Nội bộ: tiến trình của một cụm chạy bằng Claude Code gọi để chạy một bước, `{"agent", "prompt", "step"}` (`step` là số thứ tự của bước, từ 1); cần token của lần chạy |
