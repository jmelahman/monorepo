import { defineConfig } from "vite";
import { fileURLToPath, URL } from "node:url";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    // The server reads these maps to symbolicate frontend error tickets.
    // See REGRESSIONS.md: "Error tickets are only symbolicated while the build embeds source maps".
    sourcemap: true,
    rollupOptions: {
      output: {
        // Pull the big, stable vendor libraries out of the entry chunk into
        // long-lived, separately-cacheable chunks so a one-line app change
        // doesn't re-download all of React/TanStack/dnd-kit. These are all in
        // the *eager* import graph already (Board, Overview, the query client),
        // so grouping them only reorganizes the initial bundle — it never pulls
        // the lazy chunks (DiffPanel → @pierre/diffs + Shiki grammars, the
        // ghostty terminal) eager. Deliberately NOT grouped: anything Shiki
        // touches (e.g. hast-util-to-html, shared with react-markdown), since
        // forcing a Shiki dependency into an eager group would partly un-split
        // the diff chunk. Verify with a build that DiffPanel-*, wasm-* and the
        // per-language grammar chunks stay separate after changing this.
        codeSplitting: {
          groups: [
            {
              name: "react-vendor",
              test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
              priority: 100,
            },
            {
              name: "query-vendor",
              test: /node_modules[\\/]@tanstack[\\/]/,
              priority: 90,
            },
            {
              name: "dnd-vendor",
              test: /node_modules[\\/](@dnd-kit[\\/]|react-rnd[\\/]|react-draggable[\\/]|re-resizable[\\/])/,
              priority: 90,
            },
          ],
        },
      },
    },
  },
  server: {
    proxy: {
      "/api": {
        target: `http://${process.env.KANBAN_BACKEND ?? "127.0.0.1:7474"}`,
        // The API checks the browser's Origin against Host for mutations.
        // Vite's string shorthand changes Host to the backend's address.
        changeOrigin: false,
      },
      "/ws": { target: `ws://${process.env.KANBAN_BACKEND ?? "127.0.0.1:7474"}`, ws: true },
    },
  },
});
