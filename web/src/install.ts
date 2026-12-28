import { useEffect, useState } from "react";

/** Sự kiện trình duyệt bắn ra khi trang cài được thành ứng dụng (Edge, Chrome). Giữ lại để gọi khi bạn bấm nút cài. */
interface InstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

let pending: InstallPromptEvent | null = null;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((fn) => fn());

/** Workbench đang chạy trong cửa sổ ứng dụng riêng, không phải trong một tab trình duyệt. */
const standalone = () => window.matchMedia("(display-mode: standalone)").matches || window.matchMedia("(display-mode: window-controls-overlay)").matches;

/** Gọi một lần lúc mở trang: đăng ký service worker và nghe sự kiện cài đặt. */
export function setupInstall() {
  window.addEventListener("beforeinstallprompt", (event) => {
    event.preventDefault(); // không để trình duyệt tự hiện lời mời; mục Cài đặt có nút riêng
    pending = event as InstallPromptEvent;
    changed();
  });
  window.addEventListener("appinstalled", () => {
    pending = null;
    changed();
  });
  // Chỉ ở bản đã build: khi dev, Vite phục vụ trang ở cổng khác và service worker chỉ gây vướng.
  if (import.meta.env.PROD && "serviceWorker" in navigator) {
    void navigator.serviceWorker.register("/sw.js").catch(() => undefined);
  }
}

/** Tình trạng cài đặt, cho mục Ứng dụng ở trang Cài đặt. */
export function useInstall() {
  const [, bump] = useState(0);
  useEffect(() => {
    const fn = () => bump((n) => n + 1);
    listeners.add(fn);
    const media = window.matchMedia("(display-mode: standalone)");
    media.addEventListener("change", fn);
    return () => {
      listeners.delete(fn);
      media.removeEventListener("change", fn);
    };
  }, []);
  return {
    standalone: standalone(),
    /** Trình duyệt sẵn sàng cài ngay khi bấm nút. */
    canPrompt: pending !== null,
    async install() {
      const event = pending;
      if (!event) return;
      await event.prompt();
      const choice = await event.userChoice;
      if (choice.outcome === "accepted") pending = null;
      changed();
    },
  };
}
