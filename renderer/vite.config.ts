import { defineConfig } from "vite";
import { resolve } from "node:path";

const dir = import.meta.dirname;

// Renderer обслуживается backend'ом в проде (embed). В dev — Vite dev-сервер
// с проксированием /api, /ws и /media на backend (по умолчанию :8080).
const BACKEND = process.env.LEDCAST_BACKEND ?? "http://localhost:8080";

export default defineConfig({
  base: "./", // относительные пути — корректная отдача из embed.FS
  server: {
    port: 5173,
    proxy: {
      "/api": { target: BACKEND, changeOrigin: true },
      "/ws": { target: BACKEND, ws: true, changeOrigin: true },
      "/media": { target: BACKEND, changeOrigin: true },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      input: {
        main: resolve(dir,"index.html"),
        ad: resolve(dir,"zones/ad.html"),
        info: resolve(dir,"zones/info.html"),
        social: resolve(dir,"zones/social.html"),
      },
    },
  },
});
