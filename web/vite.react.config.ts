import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL(".", import.meta.url));

// React and the JSX runtime are bundled here and are the single shared React
// instance exposed through /vendor/react.js and /vendor/react-jsx-runtime.js.
export default {
  root,
  build: {
    outDir: "dist",
    emptyOutDir: false,
    minify: true,
    sourcemap: false,
    rollupOptions: {
      preserveEntrySignatures: "strict",
      input: {
        react: fileURLToPath(new URL("./src/vendor/react-entry.ts", import.meta.url)),
        "react-jsx-runtime": fileURLToPath(new URL("./src/vendor/react-jsx-runtime-entry.ts", import.meta.url)),
      },
      output: {
        format: "es",
        entryFileNames: "vendor/[name].js",
        chunkFileNames: "vendor/chunks/[name]-[hash].js",
        assetFileNames: "vendor/[name]-[hash][extname]",
      },
    },
  },
};
