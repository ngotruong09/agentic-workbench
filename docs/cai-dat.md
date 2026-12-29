# Cài đặt

[← Về trang giới thiệu Workbench](../README.md)

Hướng dẫn cho một máy Windows mới: Windows 10 trở lên, bản 64-bit, có internet. Làm lần lượt ba bước.

## Bước 1: Cài các thành phần

| Thành phần | Workbench dùng để làm gì | Có cần không |
|---|---|---|
| **Git** | Liệt kê thay đổi của agent trong thư mục dự án có dùng git | Nên có. Không có git thì workbench vẫn chạy, chỉ không xem được thay đổi của agent |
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

1. Bấm đúp vào `workbench.exe`, hoặc mở PowerShell tại thư mục chứa workbench rồi chạy `.\workbench.exe` (cách A) hoặc `.\run.ps1` (cách B). Giữ cửa sổ này mở; bấm `Ctrl+C` hoặc đóng cửa sổ để tắt workbench.
2. Mở `http://127.0.0.1:7900` trên trình duyệt. Muốn có cửa sổ và icon riêng thì xem [Dùng như một ứng dụng Windows](#dùng-như-một-ứng-dụng-windows).
3. Nếu dùng cụm agent: vào trang **Cụm agent**, bấm **Cài môi trường** và chờ lệnh cài xong. Lần đầu tải khoảng 600 MB nên mất vài phút. Việc này chỉ làm một lần trên mỗi máy.
4. Làm tiếp theo mục [Bắt đầu dùng](su-dung.md#bắt-đầu-dùng).

Workbench giữ mọi thứ trong hai thư mục: `data` (task, project, cấu hình) và `crew` (môi trường của cụm agent). Lần chạy đầu nó tạo hai thư mục này ngay tại nơi bạn đứng khi chạy lệnh. Những lần sau nó tìm thư mục `data` đã có theo thứ tự: nơi bạn đang đứng, cạnh file `workbench.exe`, rồi thư mục chứa thư mục của file đó (bố cục `bin\workbench.exe` nằm cạnh `data`). Nhờ vậy bấm đúp vào file hay mở từ shortcut vẫn ra đúng dữ liệu cũ.

## Dùng như một ứng dụng Windows

Edge và Chrome cài được giao diện Workbench thành một ứng dụng: cửa sổ riêng không có thanh địa chỉ, icon trong Start Menu, ghim được xuống taskbar, tạo được shortcut ở Desktop.

1. Chạy workbench rồi mở `http://127.0.0.1:7900` bằng Edge hoặc Chrome.
2. Vào **Cài đặt**, mục **Dùng như một ứng dụng**, bấm **Cài Workbench thành ứng dụng**. Không thấy nút thì cài từ menu của trình duyệt: ở Edge là **…**, **Apps**, **Install this site as an app**.
3. Từ đó mở Workbench từ Start Menu như mọi ứng dụng khác.

Cửa sổ ứng dụng chỉ là giao diện; phần làm việc vẫn là `workbench.exe`, nên nó phải đang chạy. Mở ứng dụng lúc workbench chưa chạy thì bạn thấy trang **Workbench chưa chạy**, và trang đó tự vào lại khi workbench chạy. Đóng cửa sổ ứng dụng không tắt workbench: agent, lịch và Telegram chạy tiếp cho tới khi bạn tắt `workbench.exe`.

Ứng dụng gắn với địa chỉ lúc cài. Chạy workbench ở cổng khác bằng `-addr` thì phải cài lại từ địa chỉ đó. Gỡ ứng dụng không ảnh hưởng tới thư mục `data`.

## Khi workbench đã chạy sẵn

Mỗi địa chỉ chỉ có một workbench chạy. Mở `workbench.exe` lần nữa thì:

| Tình huống | Workbench làm gì |
|---|---|
| Chính bản này đang chạy sẵn | Mở giao diện của bản đang chạy rồi thoát |
| Bản đang chạy là một bản build khác (bạn vừa build hoặc chép bản mới) và nó đang rảnh | Bảo bản kia tắt đàng hoàng, chờ nó ghi xong, rồi chạy thay |
| Bản build khác, đang chạy dở task hoặc lượt chat | Hỏi bạn trước; tắt nó thì các việc đó bị dừng và task được đánh dấu lỗi. Chạy từ script thì không hỏi và không tắt |
| Bản đang chạy dùng thư mục `data` khác | Báo lỗi, không tắt bản kia |
| Cổng do một chương trình không phải workbench giữ | Báo tên chương trình đó, không bao giờ tắt nó |

Hai tham số để làm chủ động: `-restart` tắt bản đang chạy rồi chạy bản này mà không hỏi; `-stop` chỉ tắt bản đang chạy. `run.ps1` tự gọi `-stop` trước khi build, vì Windows không cho ghi đè file exe đang chạy.

## Chuyển dữ liệu từ máy cũ

Task, project, cụm agent và cấu hình đều nằm trong thư mục `data`, không nằm trong file exe. Muốn mang theo thì chép cả thư mục `data` sang, đặt cạnh `workbench.exe`.

- Đường dẫn project trong đó là của máy cũ. Nếu máy mới để repo ở chỗ khác thì thêm lại project trong **Cài đặt**.
- `data\workbench.db` chứa token bot Telegram và API key của provider, không mã hóa. Đừng gửi file này qua kênh không an toàn.
- Không chạy cùng một bot Telegram trên hai máy cùng lúc: Telegram chỉ giao tin của một bot cho một nơi nhận.

## Cập nhật bản mới

Tắt workbench (đóng cửa sổ của nó, hoặc chạy `.\workbench.exe -stop`), chép đè file `workbench.exe` mới (cách A), rồi chạy lại. Với cách B thì `git pull` rồi chạy lại `.\run.ps1`: nó tự tắt bản đang chạy trước khi build. Thư mục `data` được giữ nguyên.

Bản mới có thể nâng cấp `data\workbench.db` ở lần chạy đầu. Sau đó bản workbench cũ không mở được database này nữa, nên nếu định quay lại bản cũ thì chép thư mục `data` ra một chỗ trước khi cập nhật.

Nếu trang Cụm agent báo môi trường cần cập nhật thì bấm **Cài môi trường** lần nữa. Điều này xảy ra khi bản mới dùng thư viện Python khác bản cũ.

## Lỗi thường gặp

| Hiện tượng | Cách xử lý |
|---|---|
| Gõ `git`, `claude` hoặc `uv` thì báo không tìm thấy lệnh | Đóng PowerShell rồi mở cửa sổ mới. Vẫn lỗi thì cài lại thành phần đó |
| PowerShell báo “running scripts is disabled” khi chạy `.\run.ps1` hoặc `pnpm` | Chạy một lần: `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`, rồi thử lại |
| Windows chặn `workbench.exe` với thông báo SmartScreen | File không có chữ ký số. Bấm **More info** rồi **Run anyway** |
| Báo cổng 7900 đang bị một chương trình khác dùng | Thông báo có tên chương trình đó. Tắt nó, hoặc đổi cổng: `.\workbench.exe -addr 127.0.0.1:7901` |
| Ứng dụng hiện trang **Workbench chưa chạy** | Mở `workbench.exe`; trang tự vào lại |
| Trang Cụm agent báo máy chưa có `uv` | Cài uv theo bước 1; nút **Cài môi trường** tự bật lên |
| Cài môi trường báo lỗi | Đọc phần kết quả hiện ngay dưới nút, thường là lỗi mạng; bấm **Cài lại** |
| Mở workbench thấy trống, mất task cũ | Workbench không tìm thấy thư mục `data` cũ nên đã tạo cái mới. Chạy lại từ thư mục có sẵn `data`, hoặc chỉ rõ bằng `-db` |

## Tham số dòng lệnh

Thêm sau `.\workbench.exe` hoặc `.\run.ps1`, hoặc đặt bằng biến môi trường.

| Tham số | Biến môi trường | Mặc định | Ý nghĩa |
|---|---|---|---|
| `-addr` | `WORKBENCH_ADDR` | `127.0.0.1:7900` | Địa chỉ nghe |
| `-db` | `WORKBENCH_DB` | `data\workbench.db` | File SQLite. Thư viện skill nằm cạnh file này, trong `skills\`. Không chỉ định thì workbench tìm thư mục `data` đã có như mô tả ở bước 3 |
| `-claude` | `WORKBENCH_CLAUDE` | `claude` | Lệnh chạy Claude Code |
| `-crew` | `WORKBENCH_CREW` | `crew` | Thư mục chứa mã Python và `.venv` của cụm agent |
| `-uv` | `WORKBENCH_UV` | `uv` | Lệnh chạy uv, dùng khi bấm **Cài môi trường** |
| `-restart` | | | Đã có workbench chạy ở địa chỉ này thì tắt nó (agent đang chạy bị dừng) rồi chạy bản này |
| `-stop` | | | Tắt workbench đang chạy ở địa chỉ này rồi thoát |
