import { resolve } from "node:path";
import { build } from "vite";

await build({
  root: import.meta.dirname,
  configFile: false,
  publicDir: false,
  resolve: { alias: { "/fonts": resolve(import.meta.dirname, "../public/fonts") } },
  build: { assetsInlineLimit: 0 },
});
