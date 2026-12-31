import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
export default defineConfig({
  plugins: [tanstackStart(), react()],
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    // Preloaded examples can arrive before Vite has traversed their imports.
    fs: { allow: [".", "../examples"] },
    proxy: {
      "/api": {
        target: "http://127.0.0.1:8090",
        changeOrigin: true,
        configure(proxy) {
          // End the browser stream when a server restart cuts the upstream
          // response short. Otherwise EventSource never gets to reconnect.
          proxy.on("proxyRes", (upstream, request, response) => {
            if (request.url?.split("?")[0] === "/api/events") {
              upstream.once("close", () => {
                if (!upstream.complete) response.destroy();
              });
            }
          });
        },
      },
    },
  },
});
