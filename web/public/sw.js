// Service worker của Workbench. Nó không lưu gì vào bộ nhớ đệm: giao diện và dữ liệu luôn lấy thẳng từ workbench đang
// chạy. Việc duy nhất của nó là khi bạn mở ứng dụng mà workbench chưa chạy thì hiện một trang nói rõ điều đó, thay cho
// trang lỗi của trình duyệt, và tự vào lại ngay khi workbench chạy.
const OFFLINE = `<!doctype html>
<html lang="vi">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="theme-color" content="#14171c">
<title>Workbench chưa chạy</title>
<style>
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: #f5f3ee; color: #1b1a17;
         font: 16px/1.55 "Segoe UI", system-ui, sans-serif; }
  main { max-width: 34rem; padding: 2rem; }
  h1 { font-size: 1.5rem; margin: 0 0 .75rem; }
  p { margin: .5rem 0; }
  code { background: #e9e5dc; padding: .1rem .35rem; border-radius: 4px; font: .92em Consolas, monospace; }
  .muted { color: #676257; font-size: .92rem; }
  @media (prefers-color-scheme: dark) { body { background: #101114; color: #ecebe7; } code { background: #23252b; } .muted { color: #a09c93; } }
</style>
</head>
<body>
<main>
  <h1>Workbench chưa chạy</h1>
  <p>Cửa sổ này chỉ là giao diện. Phần làm việc là chương trình <code>workbench.exe</code>, và nó đang không chạy trên máy này.</p>
  <p>Hãy mở <code>workbench.exe</code> (hoặc chạy <code>run.ps1</code> trong thư mục dự án). Trang này tự vào lại ngay khi Workbench chạy.</p>
  <p class="muted" id="state">Đang chờ Workbench…</p>
</main>
<script>
  async function check() {
    try {
      const res = await fetch("/api/health", { cache: "no-store" });
      if (res.ok) { location.reload(); return; }
    } catch (err) { /* vẫn chưa chạy */ }
    setTimeout(check, 2000);
  }
  setTimeout(check, 2000);
</script>
</body>
</html>`;

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));
self.addEventListener("fetch", (event) => {
  // Chỉ can thiệp khi mở trang. Lời gọi API, file tĩnh và luồng log đi thẳng như không có service worker.
  if (event.request.mode !== "navigate") return;
  event.respondWith(
    fetch(event.request).catch(() => new Response(OFFLINE, { status: 503, headers: { "Content-Type": "text/html; charset=utf-8" } })),
  );
});
