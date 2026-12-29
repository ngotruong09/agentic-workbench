---
name: build-workbench
description: Build giao diện và file chạy của workbench vào bin\ (workbench.exe, mantis-mcp.exe, redmine-mcp.exe). Dùng khi cần file chạy mới sau khi sửa mã, hoặc khi người dùng hỏi "đã build lại chưa".
---

# Build workbench

Giao diện được nhúng vào file chạy, nên **luôn build giao diện trước, rồi mới build Go**. Build Go mà chưa build giao diện thì file chạy mang giao diện cũ.

Chạy từ thư mục gốc của repo:

```powershell
pnpm --dir web install --frozen-lockfile   # chỉ cần khi chưa có web\node_modules hoặc pnpm-lock.yaml vừa đổi
pnpm --dir web build                       # gồm cả kiểm tra kiểu TypeScript
go build -o bin\workbench.exe .
go build -o bin\mantis-mcp.exe .\cmd\mantis-mcp
go build -o bin\redmine-mcp.exe .\cmd\redmine-mcp
```

Hai file `mantis-mcp.exe` và `redmine-mcp.exe` chỉ cần build lại khi có sửa trong `internal/mantis`, `internal/redmine`, `internal/mcpkit` hoặc `cmd/`.

## Lưu ý

- **Đừng chạy `pnpm --dir web build` trong lúc `go test ./...` đang chạy.** Lệnh build xóa rồi ghi lại `web\dist`, còn test đang nhúng thư mục đó: test sẽ hỏng giữa chừng.
- **`go build` báo không ghi được `bin\workbench.exe`** nghĩa là có một workbench đang chạy từ file đó. Đừng tự tắt nó: hỏi người dùng trước, vì tắt là dừng các agent đang chạy. Người dùng đồng ý thì tắt đàng hoàng bằng `go run . -stop`, rồi build lại.
- `.\run.ps1` làm trọn các bước trên rồi **chạy luôn** workbench ở cổng 7900 (có tắt bản đang chạy). Chỉ dùng khi người dùng muốn chạy thật, không dùng để thử thay đổi: việc thử dùng skill `chay-thu`.
- Không thêm cờ build để giấu cửa sổ console (`-H windowsgui`): workbench cố ý là chương trình console.
- `bin\` không nằm trong git. Đừng đưa file `.exe` vào commit.

## Xong thì báo gì

Nói rõ đã build file nào và lúc nào, và nhắc người dùng: workbench đang chạy vẫn là bản cũ cho tới khi họ tắt và mở lại bằng file mới.
