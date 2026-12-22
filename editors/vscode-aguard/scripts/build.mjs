import { build } from "esbuild";
import { copyFileSync, mkdirSync, statSync } from "node:fs";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const distDir = resolve(root, "dist");
mkdirSync(distDir, { recursive: true });

await build({
  entryPoints: [resolve(root, "src/extension.ts")],
  bundle: true,
  platform: "node",
  target: "node20",
  format: "cjs",
  outfile: resolve(distDir, "extension.js"),
  external: ["vscode"],
  minify: true,
  sourcemap: false,
});

const wasmSrc = resolve(root, "node_modules/sql.js/dist/sql-wasm.wasm");
const wasmDst = resolve(distDir, "sql-wasm.wasm");
copyFileSync(wasmSrc, wasmDst);

const jsSize = statSync(resolve(distDir, "extension.js")).size;
const wasmSize = statSync(wasmDst).size;
console.log(`Built dist/extension.js (${jsSize} bytes) and dist/sql-wasm.wasm (${wasmSize} bytes)`);
