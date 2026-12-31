# Workbench

Công cụ giao việc cho AI agent, chạy trên máy của người dùng: bảng task, chat với agent, cụm agent, lịch định kỳ, bot Telegram và cổng MCP. Một file chạy duy nhất cho Windows, gồm cả giao diện.

- Backend: Go, `net/http` của thư viện chuẩn, SQLite qua `modernc.org/sqlite` (không cần cgo).
- Giao diện: React + TypeScript + Vite ở `web/`, build xong được nhúng vào file chạy.
- Cụm agent: Python (CrewAI) ở `crew/`, cũng được nhúng vào file chạy.

Cấu trúc mã nguồn và cách test: đọc `docs/phat-trien.md` trước khi sửa. Danh sách địa chỉ REST: `docs/api.md`.

## Việc thường làm

Mỗi việc dưới đây có một skill trong `.claude/skills/`:

| Skill | Dùng khi |
|---|---|
| `build-workbench` | Build giao diện và file chạy vào `bin\` |
| `kiem-tra` | Chạy đủ các bước kiểm tra trước khi coi là xong |
| `chay-thu` | Chạy một bản workbench riêng để thử thay đổi, không đụng dữ liệu thật |
| `them-tinh-nang` | Thêm hoặc sửa một tính năng đi qua nhiều tầng (database, API, giao diện, MCP, Telegram, tài liệu) |
| `them-tool-mcp` | Thêm hoặc sửa một tool của cổng MCP của workbench |
| `gui-thay-doi` | Soát lại, commit và gửi pull request |

## Quy ước

- **Tiếng Việt** cho mọi thứ người dùng và người đọc mã thấy: chữ trên giao diện, thông báo lỗi, chú thích trong mã, tên test, tài liệu, lời nhắn commit. Tên biến, tên hàm bằng tiếng Anh như mã hiện có.
- **Chữ trên giao diện và thông báo lỗi viết cho người không rành kỹ thuật**: nói điều gì xảy ra và người dùng nên làm gì tiếp, không dùng từ chuyên ngành khi có từ thường.
- Go: không thêm framework hay thư viện mới khi thư viện chuẩn làm được. Chạy `gofmt` trước khi xong.
- Giao diện: không thêm thư viện giao diện; dùng các thành phần sẵn có trong `web/src/ui.tsx` và kiểu trong `web/src/styles.css`.
- Database: chỉ **thêm migration vào cuối** mảng `migrations` trong `internal/store/store.go`, không sửa migration đã có.
- Mỗi thay đổi hành vi đi kèm test. Test không gọi model thật (xem các bản giả trong `docs/phat-trien.md`).
- Sửa hành vi thì sửa luôn tài liệu trong `docs/`. `README.md` chỉ là trang giới thiệu có hình; chi tiết nằm ở `docs/`. Hình trong `docs/images` phải chụp từ dữ liệu mẫu, không chụp từ workbench đang dùng thật.

## Không được làm

- **Không đụng dữ liệu thật.** `data\workbench.db` chứa token bot Telegram và API key của provider, không mã hóa. Không đọc, không chép, không chạy bản thử trên file này hay bản sao của nó. Thử nghiệm dùng database tạm (skill `chay-thu`).
- **Không tắt workbench đang chạy ở cổng 7900** khi chưa hỏi: đó là bản người dùng đang làm việc, tắt nó sẽ dừng các agent đang chạy.
- **Không đưa vào git:** token, API key, mật khẩu, file `.env`, file cấu hình có token, file `.db`, file `.exe`, tên máy chủ nội bộ của công ty, đường dẫn thư mục cá nhân, tên đăng nhập Windows.
- **Không hỏi và không nhận token hay API key qua chat.** Người dùng tự điền trong trang Cài đặt hoặc file cấu hình của họ.
- **Không build workbench thành chương trình chạy ẩn không có cửa sổ.** Workbench cố ý là chương trình console: phần mềm diệt virus ở một số công ty xóa file exe tự build chạy ẩn.
- **Không mở workbench ra mạng.** Nó không có đăng nhập và chỉ nhận kết nối từ chính máy đang chạy.

## Những thứ đã cố ý không làm

Các ý sau đã được cân nhắc và bỏ. Muốn thêm thì mở issue bàn với chủ dự án trước, đừng tự làm:

- Agent tự chấm điểm kết quả của mình.
- Tự chạy lại task khi lỗi.
- Tự chọn người nhận cho task.
- Đồng bộ với GitHub Issues.
- Nhắc tên (`@`) trong bình luận.
- Chat với agent qua Telegram; đổi cài đặt hoặc quyền qua Telegram.
- Thu hẹp bộ tool của Claude Code (`claudeTools`).

Một ngoại lệ đã được chủ dự án duyệt: **bước chấm trong cụm agent**. Một agent của cụm chấm kết quả của agent khác, và cụm lặp “sửa rồi chấm lại” tới khi đạt, tối đa 5 vòng, trong cùng một lần chạy. Hai ý đầu danh sách (agent tự chấm chính mình, tự chạy lại task khi lỗi) vẫn không làm.
