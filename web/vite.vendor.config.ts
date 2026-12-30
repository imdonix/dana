import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL(".", import.meta.url));

// Browser modules that share React through the import map. React itself is
// external here, so these bundles emit imports of the bare specifier "react".
//
// Rolldown leaves CommonJS require("react") inside bundled react-dom code as a
// runtime __require shim, which cannot run in a browser without a bundler. This
// small post-transform turns those calls into a real ESM namespace import.
function externalReactImport() {
  return {
    name: "dana-external-react-import",
    enforce: "post",
    renderChunk(code) {
      if (!code.includes('__require("react")')) return null;
      return {
        code: 'import * as __dana_react from "react";\n' + code.replaceAll('__require("react")', "__dana_react"),
        map: null,
      };
    },
  };
}

export default {
  root,
  plugins: [externalReactImport()],
  build: {
    outDir: "dist",
    emptyOutDir: false,
    minify: true,
    sourcemap: false,
    rollupOptions: {
      preserveEntrySignatures: "strict",
      input: {
        "react-dom-client": fileURLToPath(new URL("./src/vendor/react-dom-client-entry.ts", import.meta.url)),
        recharts: fileURLToPath(new URL("./src/vendor/recharts-entry.ts", import.meta.url)),
        "htm-react": fileURLToPath(new URL("./src/vendor/htm-react-entry.ts", import.meta.url)),
        "dana-dashboard": fileURLToPath(new URL("./src/sdk/dashboard.ts", import.meta.url)),
        "dana-ui": fileURLToPath(new URL("./src/ui/index.tsx", import.meta.url)),
      },
      external: (id) => id === "react" || id.startsWith("react/"),
      output: {
        format: "es",
        entryFileNames: "vendor/[name].js",
        chunkFileNames: "vendor/chunks/[name]-[hash].js",
        assetFileNames: "vendor/[name]-[hash][extname]",
      },
    },
  },
};
