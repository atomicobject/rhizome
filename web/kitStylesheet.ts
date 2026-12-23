import { compile, optimize } from "@tailwindcss/node";
import { Scanner } from "@tailwindcss/oxide";
import { readFileSync } from "node:fs";
import path from "node:path";

// The kit's precompiled stylesheet (SPEC-0136 R5), built by vite.kit.config.ts.

const web = import.meta.dirname;

const kitDir = path.join(web, "kit");

const read = (file: string) => readFileSync(file, "utf8");

// The host loads the Ledger's file as it is. Here it joins the kit's other
// components in their layer, so a view's utilities win over it.
const ledger = ["src/ledger.css", "src/panel-resize.css"]
  .map((file) => read(path.join(web, file)))
  .join("\n");

// The theme every frame starts from: fonts, tokens, the shadcn mapping, and the
// kit's components. tailwind.js hands the same text to the runtime compiler.
export const kitTheme = [
  read(path.join(web, "src/fonts.css")),
  read(path.join(web, "src/tokens.css")),
  read(path.join(kitDir, "theme.css")),
  read(path.join(kitDir, "components.css")),
  `@layer components {\n${ledger}\n}`,
  read(path.join(web, "src/markdown.css")),
  read(path.join(web, "src/diagram.css")),
  read(path.join(web, "src/request-button.css")),
  read(path.join(web, "src/indexing.css")),
].join("\n");

// Utilities come from the kit, bundled views, and the bundled starters' views,
// so experiences with `tailwind: false` need no runtime compiler.
const sources = `
@source "./";
@source not "./**/*.test.{ts,tsx}";
@source "../bundled-views/**/*";
@source not "../bundled-views/**/*.test.{ts,tsx}";
@source not "../bundled-views/**/__fixtures__/**/*";
@source "../../pkg/app/cli/init/templates/starters/*/module/views/**/*";
`;

async function kitCompiler() {
  return compile(`${kitTheme}\n${sources}`, { base: kitDir, onDependency: () => {} });
}

export async function kitCandidates() {
  return new Scanner({ sources: (await kitCompiler()).sources }).scan();
}

export async function buildKitStylesheet() {
  const compiler = await kitCompiler();

  const candidates = new Scanner({ sources: compiler.sources }).scan();

  return optimize(compiler.build(candidates), { minify: true }).code;
}
