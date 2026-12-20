import { defineConfig } from "vitest/config";

import { MODEL_TESTS } from "./vite.config";

export default defineConfig({
  test: {
    environment: "node",
    include: MODEL_TESTS,
  },
});
