import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// In development the hub serves the API and Vite serves the client; the
// built client is embedded into the hub (go build -tags embedweb).
const hub = process.env.TETHER_HUB ?? "http://127.0.0.1:47900";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    tsconfigPaths: true,
    // monaco-editor's exports map only resolves .js paths; editor features also import .css.
    alias: {
      "monaco-esm": new URL("./node_modules/monaco-editor/esm/vs", import.meta.url).pathname,
    },
  },
  worker: {
    format: "es",
  },
  server: {
    host: process.env.HOST ?? "127.0.0.1",
    port: Number(process.env.PORT ?? 5733),
    strictPort: true,
    proxy: {
      "/tether.hub.v1.": hub,
      "/nodes/": { target: hub, ws: true },
    },
  },
  build: {
    outDir: "../server/hub/webui/dist",
    emptyOutDir: true,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: "monaco",
              test: /monaco-editor[\\/]esm[\\/]vs[\\/](editor|base|platform|common|features)[\\/]/,
            },
          ],
        },
      },
    },
  },
});
