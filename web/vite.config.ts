import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";

// Builds two HTML entry points with Vite:
//   - index.html: the human-facing documentation UI
//   - host.html:  the dana dashboard host shell (header, default dashboard frame, data browsers)
// The hosted browser modules imported by uploaded dashboards are produced by
// vite.react.config.ts and vite.vendor.config.ts.
export default defineConfig({
  build: {
    outDir: "dist",
    emptyOutDir: false,
    assetsDir: "assets",
    sourcemap: false,
    rollupOptions: {
      input: {
        index: fileURLToPath(new URL("./index.html", import.meta.url)),
        host: fileURLToPath(new URL("./host.html", import.meta.url)),
      },
    },
  },
  server: {
    proxy: {
      "/v1": "http://localhost:8080",
      "/docs": "http://localhost:8080",
      "/llms.txt": "http://localhost:8080",
    },
  },
});
