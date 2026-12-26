import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Khi dev, Vite chạy ở 5173 và chuyển /api sang backend Go ở 7900.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: { "/api": "http://127.0.0.1:7900" },
  },
});
