# Phát triển

[← Về trang giới thiệu Workbench](../README.md)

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

**Phát triển cùng Claude Code.** Thư mục `.claude` chứa hướng dẫn chung của dự án (`.claude/CLAUDE.md`, Claude Code tự đọc khi mở repo) và các skill cho việc hay làm. Gõ `/` kèm tên skill, hoặc cứ nói việc cần làm:

| Skill | Dùng khi |
|---|---|
| `/build-workbench` | Build giao diện và file chạy vào `bin\` |
| `/kiem-tra` | Chạy đủ các bước kiểm tra trước khi coi là xong |
| `/chay-thu` | Chạy một bản workbench riêng ở cổng khác với database tạm, để thử thay đổi mà không đụng dữ liệu thật |
| `/them-tinh-nang` | Thêm hoặc sửa một tính năng đi qua nhiều tầng: database, API, giao diện, cổng MCP, Telegram, tài liệu |
| `/them-tool-mcp` | Thêm hoặc sửa một tool của cổng MCP của workbench |
| `/gui-thay-doi` | Soát lại, commit và gửi pull request. Chỉ chạy khi bạn tự gõ |

Không dùng Claude Code thì các file đó vẫn đọc được như tài liệu: quy ước của dự án, những việc không được làm, và trình tự từng việc.

**Cấu trúc mã nguồn.**

| Đường dẫn | Nội dung |
|---|---|
| `main.go` | Đọc tham số, xử lý chuyện đã có một workbench đang chạy (mở nó, thay nó, `-restart`, `-stop`), rồi giao cho `internal/app` |
| `internal/app` | Dựng và chạy workbench: giữ cổng trước rồi mới mở database, khởi động engine, bot, server; nhận ra workbench đang chạy sẵn qua `/api/health` và tắt nó qua `/api/shutdown` (`instance.go`); lệnh con `mcp` và `mantis-mcp` (`subcommand.go`) |
| `internal/store` | SQLite: migration và truy vấn |
| `internal/skills` | Thư viện skill: đọc, ghi, nhập, chép vào thư mục làm việc |
| `internal/xlsx` | Ghi và đọc file Excel bằng thư viện chuẩn, dùng cho báo cáo task và nhập task |
| `internal/docx` | Lấy phần chữ của file Word bằng thư viện chuẩn, dùng cho file đính kèm lúc tạo task |
| `internal/gitx` | Các lệnh git: đọc thay đổi trong thư mục dự án; worktree, commit, merge cho task tạo từ bản cũ |
| `internal/runner` | Ba cách chạy (Claude Code, chuẩn OpenAI, cụm agent), bộ tool của runner chuẩn OpenAI, và phần bung mã, cài môi trường cho cụm agent (`crewenv.go`) |
| `internal/engine` | Hàng chờ, phụ thuộc, giờ bắt đầu, trần token, duyệt plan và kết quả, lịch định kỳ, giao việc giữa các cụm, lượt trả lời của phiên chat (`chat.go`), tiến độ và cảnh báo kẹt của lần chạy (`progress.go`), viết lại nội dung đang gõ bằng một lượt hỏi đáp một lần (`rewrite.go`) |
| `internal/telegram` | Bot Telegram: thông báo, ghép đôi, lệnh và nút bấm |
| `internal/mcpkit` | Phần chung của các MCP server chạy riêng: giao thức MCP trên stdio, đọc file cấu hình và biến môi trường, `-init`, `-check`, `-write` |
| `internal/mcpclient` | Nối tới một MCP server (stdio, HTTP, SSE) chỉ để hỏi danh sách tool của nó, cho phần chọn riêng tool của từng server |
| `internal/mantis` | MCP server cho MantisBT: gọi REST API của Mantis, tool xem và tool ghi |
| `internal/redmine` | MCP server cho Redmine: gọi REST API của Redmine, tool xem và tool ghi |
| `cmd/mantis-mcp`, `cmd/redmine-mcp` | Chương trình riêng `mantis-mcp.exe` và `redmine-mcp.exe` |
| `internal/applog` | Log chi tiết ra file (`log/slog`, ghi bất đồng bộ): mỗi ngày một file, tự xóa file cũ, che API key và token, đọc lại theo bộ lọc |
| `internal/api` | REST API, luồng log SSE, địa chỉ A2A của các cụm, MCP server của workbench (`mcp.go`, các tool ngoài phần task ở `mcpmore.go`, cầu nối stdio ở `mcpbridge.go`), báo cáo theo kỳ và xuất Excel (`report.go`) và phục vụ giao diện |
| `crew/` | Python: dựng và chạy cụm CrewAI (`workbench_crew`), tool `call_crew` gọi cụm khác qua A2A, và test. `embed.go` nhúng mã này vào binary |
| `web/` | Giao diện React + Vite; `web/dist` được nhúng vào binary. `web/public` chứa phần để trình duyệt cài giao diện thành ứng dụng: `manifest.json`, các icon, và `sw.js` (service worker không lưu đệm gì, chỉ hiện trang “Workbench chưa chạy” khi không gọi được server) |
| `docs/` | Tài liệu chi tiết; `docs/images` là hình chụp dùng trong `README.md`, chụp từ dữ liệu mẫu |
