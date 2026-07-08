import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// Admin hub в dev проксирует /api, /media на backend hub (:9090).
const HUB = process.env.LEDCAST_HUB ?? "http://localhost:9090";

export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss()],
  server: {
    port: 5175,
    proxy: {
      "/api": { target: HUB, changeOrigin: true },
      "/media": { target: HUB, changeOrigin: true },
    },
  },
  build: { outDir: "dist", emptyOutDir: true },
});
