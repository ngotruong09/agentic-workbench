# Cài đặt

[← Về trang giới thiệu Workbench](../README.md)

Hướng dẫn cho một máy Windows mới: Windows 10 trở lên, bản 64-bit, có internet. Làm lần lượt ba bước.

## Bước 1: Cài các thành phần

| Thành phần | Workbench dùng để làm gì | Có cần không |
|---|---|---|
| **Git** | Đọc thay đổi của agent trong thư mục dự án | Bắt buộc |
| **Claude Code** | Chạy agent bằng lệnh `claude` | Cần nếu giao việc cho Claude Code |
| **uv** | Tải Python và CrewAI cho cụm agent | Cần nếu dùng trang Cụm agent |

Không cần tự cài Python; uv tự tải bản phù hợp.

Mở PowerShell rồi chạy từng dòng:

```powershell
winget install --id Git.Git -e
winget install --id Anthropic.ClaudeCode -e
winget install --id astral-sh.uv -e
```

Đóng PowerShell và mở một cửa sổ mới, để máy nhận các lệnh vừa cài. Kiểm tra:

```powershell
git --version
claude --version
uv --version
```

Cả ba lệnh in ra số phiên bản là được. Sau đó đăng nhập Claude Code một lần: gõ `claude`, làm theo hướng dẫn mở ra trên trình duyệt, xong thì thoát. Claude Code cần gói Claude trả phí hoặc tài khoản Console; gói miễn phí không dùng được.

Máy không có `winget` thì cài theo cách khác:

| Thành phần | Cách cài không dùng winget |
|---|---|
| Git | Tải bộ cài tại [git-scm.com/download/win](https://git-scm.com/download/win) |
| Claude Code | `irm https://claude.ai/install.ps1 \| iex` ([hướng dẫn](https://code.claude.com/docs/en/setup)) |
| uv | `powershell -ExecutionPolicy ByPass -c "irm https://astral.sh/uv/install.ps1 \| iex"` ([hướng dẫn](https://docs.astral.sh/uv/getting-started/installation/)) |

## Bước 2: Lấy workbench về máy

Chọn một trong hai cách.

**Cách A: đã có file `workbench.exe`** (chép từ một máy đã build). Tạo một thư mục riêng, ví dụ `D:\workbench`, rồi chép file vào đó. Không cần cài gì thêm.

**Cách B: build từ mã nguồn.** Cần thêm Go, Node.js và pnpm:

```powershell
winget install --id GoLang.Go -e
winget install --id OpenJS.NodeJS.LTS -e
```

Mở một cửa sổ PowerShell mới rồi chạy:

```powershell
npm install -g pnpm@9
git clone https://github.com/ngotruong09/agentic-workbench.git workbench
cd workbench
.\run.ps1
```

`run.ps1` build giao diện, build `bin\workbench.exe` rồi chạy luôn. Mỗi lần đổi code thì chạy lại lệnh này. File `bin\workbench.exe` tạo ra ở đây chính là file để chép sang máy khác theo cách A.

## Bước 3: Chạy và thiết lập lần đầu

1. Mở PowerShell tại thư mục chứa workbench rồi chạy `.\workbench.exe` (cách A) hoặc `.\run.ps1` (cách B). Giữ cửa sổ này mở; bấm `Ctrl+C` để tắt workbench.
2. Mở `http://127.0.0.1:7900` trên trình duyệt.
3. Nếu dùng cụm agent: vào trang **Cụm agent**, bấm **Cài môi trường** và chờ lệnh cài xong. Lần đầu tải khoảng 600 MB nên mất vài phút. Việc này chỉ làm một lần trên mỗi máy.
4. Làm tiếp theo mục [Bắt đầu dùng](su-dung.md#bắt-đầu-dùng).

Workbench tạo hai thư mục ngay tại nơi bạn đứng khi chạy lệnh: `data` (task, project, cấu hình) và `crew` (môi trường của cụm agent). Vì vậy hãy luôn chạy từ cùng một thư mục; chạy từ chỗ khác thì workbench mở ra trống.

## Chuyển dữ liệu từ máy cũ

Task, project, cụm agent và cấu hình đều nằm trong thư mục `data`, không nằm trong file exe. Muốn mang theo thì chép cả thư mục `data` sang, đặt cạnh `workbench.exe`.

- Đường dẫn project trong đó là của máy cũ. Nếu máy mới để repo ở chỗ khác thì thêm lại project trong **Cài đặt**.
- `data\workbench.db` chứa token bot Telegram và API key của provider, không mã hóa. Đừng gửi file này qua kênh không an toàn.
- Không chạy cùng một bot Telegram trên hai máy cùng lúc: Telegram chỉ giao tin của một bot cho một nơi nhận.

## Cập nhật bản mới

Tắt workbench, chép đè file `workbench.exe` mới (cách A) hoặc `git pull` rồi chạy lại `.\run.ps1` (cách B). Thư mục `data` được giữ nguyên.

Bản mới có thể nâng cấp `data\workbench.db` ở lần chạy đầu. Sau đó bản workbench cũ không mở được database này nữa, nên nếu định quay lại bản cũ thì chép thư mục `data` ra một chỗ trước khi cập nhật.

Nếu trang Cụm agent báo môi trường cần cập nhật thì bấm **Cài môi trường** lần nữa. Điều này xảy ra khi bản mới dùng thư viện Python khác bản cũ.

## Lỗi thường gặp

| Hiện tượng | Cách xử lý |
|---|---|
| Gõ `git`, `claude` hoặc `uv` thì báo không tìm thấy lệnh | Đóng PowerShell rồi mở cửa sổ mới. Vẫn lỗi thì cài lại thành phần đó |
| PowerShell báo “running scripts is disabled” khi chạy `.\run.ps1` hoặc `pnpm` | Chạy một lần: `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`, rồi thử lại |
| Windows chặn `workbench.exe` với thông báo SmartScreen | File không có chữ ký số. Bấm **More info** rồi **Run anyway** |
| Báo cổng 7900 đang được dùng | Workbench đang chạy ở cửa sổ khác, hoặc đổi cổng: `.\workbench.exe -addr 127.0.0.1:7901` |
| Trang Cụm agent báo máy chưa có `uv` | Cài uv theo bước 1; nút **Cài môi trường** tự bật lên |
| Cài môi trường báo lỗi | Đọc phần kết quả hiện ngay dưới nút, thường là lỗi mạng; bấm **Cài lại** |
| Mở workbench thấy trống, mất task cũ | Bạn đang chạy từ thư mục khác. Chạy lại từ thư mục có sẵn `data` |

## Tham số dòng lệnh

Thêm sau `.\workbench.exe` hoặc `.\run.ps1`, hoặc đặt bằng biến môi trường.

| Tham số | Biến môi trường | Mặc định | Ý nghĩa |
|---|---|---|---|
| `-addr` | `WORKBENCH_ADDR` | `127.0.0.1:7900` | Địa chỉ nghe |
| `-db` | `WORKBENCH_DB` | `data\workbench.db` | File SQLite. Thư viện skill nằm cạnh file này, trong `skills\` |
| `-claude` | `WORKBENCH_CLAUDE` | `claude` | Lệnh chạy Claude Code |
| `-crew` | `WORKBENCH_CREW` | `crew` | Thư mục chứa mã Python và `.venv` của cụm agent |
| `-uv` | `WORKBENCH_UV` | `uv` | Lệnh chạy uv, dùng khi bấm **Cài môi trường** |
