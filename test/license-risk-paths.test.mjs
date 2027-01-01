import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { checkRequiredPaths, matchGlob, parseStrictJson } from "../scripts/lib/risk-paths.mjs";

const config = new URL("../.goreleaser.yaml", import.meta.url);
const list = parseStrictJson(readFileSync(new URL("../.github/risk-paths.json", import.meta.url), "utf8"));

test("licence generation is covered as part of release publication", () => {
  const builds = readFileSync(config, "utf8");
  const scripts = [...new Set(Array.from(builds.matchAll(/python3 (scripts\/[^\s]+)/g), ([, script]) => script))];
  const generator = "scripts/license-notices.py";
  assert.ok(scripts.includes(generator), ".goreleaser.yaml must invoke the licence generator");
  const required = [".goreleaser.yaml", ...scripts];
  assert.deepEqual(checkRequiredPaths(list, required), []);
  for (const script of scripts) {
    assert.ok(readFileSync(new URL(`../${script}`, import.meta.url)).length > 0, script);
    assert.ok(list.paths.some((entry) =>
      entry.level === "L1" && matchGlob(entry.glob, script) && entry.why.startsWith("publication:")), script);
  }
  const withoutGenerator = { ...list, paths: list.paths.filter((entry) => !matchGlob(entry.glob, generator)) };
  assert.match(checkRequiredPaths(withoutGenerator, [generator]).join("\n"), /scripts\/license-notices\.py/);
});
