import path from "node:path";
import { defineConfig } from "vite";

import { rhizomeDevProxyPlugin } from "./devProxyConfig";
import { themeBootstrapPlugin } from "./themeBootstrap";

// Exhaustive state-space walks that take minutes; `npm run test:models` runs them.
export const MODEL_TESTS = [
  "src/components/paneStackMachine.test.ts",
  "src/components/noteTabsMachine.test.ts",
];

export default defineConfig(({ command }) => {
  return {
    root: path.resolve(__dirname),
    plugins: [
      themeBootstrapPlugin,
      ...(command === "serve" ? [rhizomeDevProxyPlugin({ cwd: __dirname })] : []),
    ],
    // React's profiling build lets the desktop app turn on <Profiler> render
    // regions at runtime (SPEC-0116). The kit build is separate.
    resolve:
      command === "build"
        ? { alias: [{ find: /^react-dom\/client$/, replacement: "react-dom/profiling" }] }
        : undefined,
    build: {
      outDir: path.resolve(__dirname, "../pkg/app/web/assets/dist"),
      emptyOutDir: true,
      reportCompressedSize: false,
    },
    test: {
      environment: "jsdom",
      globals: true,
      setupFiles: ["./vitest.setup.ts"],
      include: [
        "src/**/*.test.ts",
        "src/**/*.test.tsx",
        "kit/**/*.test.ts",
        "kit/**/*.test.tsx",
        "bundled-views/**/*.test.ts",
        "bundled-views/**/*.test.tsx",
        "*.test.ts",
      ],
      exclude: ["tests/e2e/**", ...MODEL_TESTS],
      // Bundled views import the kit by its import-map names, as the browser
      // resolves them; tests resolve those names to the kit sources.
      alias: {
        "@rhizome/kit/markdown": path.resolve(__dirname, "kit/entries/markdown.ts"),
        "@rhizome/kit": path.resolve(__dirname, "kit/index.tsx"),
        "@rhizome/ui": path.resolve(__dirname, "kit/ui/index.ts"),
      },
      server: {
        deps: {
          // @atomic-editor/editor publishes extensionless internal ESM
          // imports. Inline it so Vitest lets Vite rewrite those imports.
          inline: ["@atomic-editor/editor"],
        },
      },
      deps: {
        optimizer: {
          web: {
            include: ["@atomic-editor/editor"],
          },
        },
      },
    },
  };
});
