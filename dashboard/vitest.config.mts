import { defineConfig } from "vitest/config";

// Unit tests only — e2e lives in e2e/ and runs through Playwright (npm test).
export default defineConfig({
  resolve: {
    // Honors the "@/…" / "@components/…" aliases from tsconfig.json.
    tsconfigPaths: true,
  },
  test: {
    environment: "jsdom",
    setupFiles: ["src/testing/vitest.setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
