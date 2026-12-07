import { defineConfig } from "@playwright/test";

// The test runs in a container that shares the Depot container's network,
// so Depot is on localhost:8080, a secure context for passkeys.
export default defineConfig({
  testDir: ".",
  timeout: 120_000,
  retries: 0,
  reporter: "list",
  use: {
    baseURL: "http://localhost:8080",
    browserName: "chromium",
  },
});
