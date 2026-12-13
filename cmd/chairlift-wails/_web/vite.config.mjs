import { readFileSync } from "node:fs";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

const manifest = new URL("./node_modules/@frostyard/frostui/package.json", import.meta.url);
const { version: suiteVersion } = JSON.parse(readFileSync(manifest, "utf8"));

export default defineConfig({
  base: "./",
  define: { __SUITE_VERSION__: JSON.stringify(suiteVersion) },
  plugins: [
    tailwindcss(),
    {
      name: "suite-version",
      generateBundle() {
        this.emitFile({ type: "asset", fileName: "suite-version.txt", source: suiteVersion });
      },
    },
  ],
});
