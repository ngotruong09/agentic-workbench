---
name: gui-thay-doi
description: Soát lại thay đổi, commit theo quy ước của repo workbench và gửi pull request (hoặc push thẳng nếu là người có quyền ghi). Chỉ chạy khi người dùng tự gọi.
disable-model-invocation: true
---

# Gửi thay đổi

Chỉ commit và push khi người dùng bảo. Mỗi lần được bảo chỉ áp dụng cho lần đó.

## 1. Kiểm tra trước

Chạy skill `kiem-tra`. Còn bước nào lỗi thì dừng lại báo người dùng, không commit.

## 2. Xem mình sắp gửi gì

```powershell
git fetch
git status -sb
git diff --stat
```

- Nhánh đang chậm hơn `origin` thì cập nhật trước (`git pull --rebase`), có xung đột thì báo người dùng.
- **File đổi mà mình không sửa:** có thể người khác đang làm cùng thư mục. Không gom vào commit; nêu tên file và hỏi người dùng.

## 3. Soát thứ không được lên git

Repo này **công khai**. Xem lại toàn bộ phần sắp gửi (`git diff` và các file mới), tìm:

- Token, API key, mật khẩu, chuỗi trông giống khóa bí mật.
- File `.env`, `config.json` có token, file `.db`, file `.exe`, thư mục `data\`, `bin\`.
- Tên công ty, tên máy chủ hay địa chỉ nội bộ.
- Đường dẫn thư mục cá nhân, tên đăng nhập Windows, email, tên người thật trong dữ liệu mẫu.
- Hình chụp màn hình lộ các thứ trên. Hình trong `docs/images` phải chụp từ dữ liệu mẫu.

Thấy gì nghi ngờ thì dừng lại hỏi người dùng. Đã lỡ commit một bí mật thì xóa ở commit sau là **không đủ**: báo người dùng để họ đổi khóa đó.

## 4. Commit

- Thêm file **theo tên từng file** thuộc việc đang làm. Không dùng `git add -A` hay `git add .`.
- Lời nhắn commit: **tiếng Việt, chữ thường, một dòng**, nói thay đổi gì theo cách người dùng thấy. Nhiều ý thì ngăn bằng dấu chấm phẩy. Ví dụ:

  ```
  mẫu task được để trống project, chỉ bắt project lúc tạo task từ mẫu hoặc chuỗi; mcp workbench thêm tool create_tasks_from_chain
  ```

- Không bỏ qua hook (`--no-verify`). Không sửa lại commit đã push (`--amend`, `--force`).

## 5. Gửi đi

**Người đóng góp (không có quyền ghi vào repo gốc):**

1. Làm trên một nhánh riêng trong bản fork của mình, đặt tên theo việc, ví dụ `them-loc-theo-nhan`.
2. `git push -u origin <tên nhánh>`.
3. Mở pull request vào nhánh `main` của repo gốc (`gh pr create`). Phần mô tả viết tiếng Việt, gồm: thay đổi gì và vì sao; đã kiểm tra những gì, kết quả ra sao; phần nào chưa thử được; hình chụp nếu có đổi giao diện.
4. Một pull request cho một việc. Việc lớn thì mở issue bàn trước khi viết mã.

**Người có quyền ghi vào repo gốc:** repo này commit thẳng lên `main`, `git push` là xong. Không tự gộp pull request của người khác khi người dùng chưa bảo.

## 6. Báo lại

Nêu mã commit, số file, nhánh, đường dẫn pull request nếu có, và kết quả bước soát ở mục 3. Có file bị để lại ngoài commit thì nêu tên.
