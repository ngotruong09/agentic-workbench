---
name: kiem-tra
description: Chạy đủ các bước kiểm tra của workbench (gofmt, go vet, go test, kiểu TypeScript, build giao diện, test Python của cụm agent) và báo lại kết quả thật. Dùng sau khi sửa mã, trước khi nói "xong", và trước khi commit.
---

# Kiểm tra trước khi coi là xong

Chạy từ thư mục gốc của repo. Bước nào lỗi thì sửa rồi chạy lại bước đó, không bỏ qua.

## 1. Go

```powershell
gofmt -l .          # không in ra file nào mới là đạt
go vet ./...
go test ./...       # mất khoảng 5 đến 7 phút trên Windows
```

- Đang sửa dở thì chạy riêng gói vừa sửa cho nhanh, ví dụ `go test ./internal/api/ -run TestMCP`. **Trước khi commit vẫn phải chạy trọn `go test ./...` một lần.**
- Bộ test đầy đủ chạy lâu: cho chạy nền rồi làm việc khác, đừng ngồi chờ.
- Test không gọi model thật và không cần mạng. Test nào đòi mạng hay model thật là viết sai: xem các bản giả mô tả trong `docs/phat-trien.md`.

## 2. Giao diện

```powershell
pnpm --dir web build      # gồm tsc --noEmit rồi vite build
```

- Chỉ cần kiểm tra kiểu cho nhanh: vào `web` chạy `npx tsc --noEmit -p .`.
- **Không chạy lệnh build này khi `go test ./...` đang chạy** (build ghi lại `web\dist` mà test đang nhúng). Chờ test xong đã.

## 3. Cụm agent (Python)

Chỉ cần khi có sửa trong `crew/`:

```powershell
cd crew; .venv\Scripts\python.exe -X utf8 -m unittest discover -s tests
```

Chưa có `crew\.venv` thì các bài test Go liên quan tới cụm tự bỏ qua, và lệnh trên không chạy được. Khi đó nói rõ với người dùng là phần cụm agent **chưa được kiểm tra**, đừng báo là đạt.

## 4. Nhìn tận mắt

Test qua chưa có nghĩa là tính năng chạy đúng. Thay đổi nào người dùng thấy được (giao diện, API, tool MCP, lệnh Telegram) thì thử trên một bản chạy riêng bằng skill `chay-thu`.

## Báo kết quả

- Nêu từng bước đã chạy và kết quả của nó. Bước nào không chạy thì nói là không chạy và vì sao.
- Test lỗi thì chép phần lỗi ra, không tóm lại thành "có vài lỗi nhỏ".
- Nói rõ phần nào chưa thử được, ví dụ: chưa thử với bot Telegram thật, chưa thử với agent thật, chưa xem màn hình hẹp.
- Không sửa hay xóa một bài test chỉ để nó qua. Test cũ sai vì quy tắc đã đổi thì sửa test và nói rõ quy tắc nào đổi.
