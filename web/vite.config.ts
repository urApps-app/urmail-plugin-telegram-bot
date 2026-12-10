import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";

export default defineConfig({
  // Public URL of the static route: /_plugin/<plugin_id> + manifest routes[].path.
  base: "/_plugin/telegram-bot/app/",
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
      ...(process.env.VITEST
        ? {
            "@urmail/i18n": path.resolve(
              import.meta.dirname,
              "./src/plugin/__mocks__/urmail-i18n.ts",
            ),
            "@urmail/ui": path.resolve(
              import.meta.dirname,
              "./src/plugin/__mocks__/urmail-ui.ts",
            ),
          }
        : {}),
    },
  },
  server: {
    port: 5174,
    proxy: {
      "/_plugin/telegram-bot/app/api": {
        target: process.env.URMAIL_DEV_API ?? "http://127.0.0.1:8080",
        changeOrigin: false,
      },
      "/api": {
        target: process.env.URMAIL_DEV_API ?? "http://127.0.0.1:8080",
        changeOrigin: false,
      },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  test: {
    environment: "jsdom",
    globals: true,
    include: ["src/**/*.test.{ts,tsx}"],
    testTimeout: 20000,
    setupFiles: ["src/test-setup.ts"],
  },
});
