import type { ChatFile } from "./api";

/** Trùng với giới hạn của backend, để báo ngay mà không phải gửi cả file lên. */
export const MAX_FILES = 10;
export const MAX_FILE_BYTES = 10 * 1024 * 1024;
/** Các loại hình trình duyệt hiện thẳng được và Claude Code mở được. */
export const IMAGE = /\.(png|jpe?g|gif|webp)$/i;
/** Các loại file không phải hình mà đề bài của task nhận thêm: PDF, file chữ và file Word. */
export const DOC = /\.(pdf|txt|docx)$/i;

/** Một file đang chờ gửi: nội dung dạng base64, kèm hình xem trước nếu là ảnh. */
export type Attachment = ChatFile & { size: number; preview?: string };

export function readAttachment(file: File, name: string) {
  return new Promise<Attachment>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error(`Không đọc được file ${name} trên máy.`));
    reader.onload = () => {
      const url = String(reader.result);
      resolve({ name, data: url.split(",")[1] ?? "", size: file.size, preview: file.type.startsWith("image/") ? url : undefined });
    };
    reader.readAsDataURL(file);
  });
}

/** Tên để lưu một file người dùng đưa vào. Ảnh dán từ clipboard thường không có tên riêng nên được đặt tên theo giờ dán. */
export function attachmentName(f: File) {
  if (f.name && f.name !== "image.png") return f.name;
  return `anh-dan-${new Date().toLocaleTimeString("vi-VN", { hour12: false }).replace(/\D/g, "")}.${f.type.split("/")[1] || "png"}`;
}
