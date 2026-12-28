import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { checkRequiredPaths, matchGlob, parseStrictJson } from "../scripts/lib/risk-paths.mjs";

const list = parseStrictJson(readFileSync(new URL("../.github/risk-paths.json", import.meta.url), "utf8"));
const boundary = ["internal/updex/service.go", "internal/views/features.go", "internal/views/features_page.go"];

test(`updex authorization: all ${boundary.length} client and gate paths are high risk`, () => {
  for (const path of boundary) {
    assert.ok(existsSync(new URL(`../${path}`, import.meta.url)), `missing ${path}`);
  }
  for (const path of boundary) {
    assert.ok(list.paths.some(({ glob, why }) => matchGlob(glob, path) && why.startsWith("auth: ")), `no auth risk entry for ${path}`);
  }
  assert.deepEqual(checkRequiredPaths(list, boundary), []);

  const withoutClient = { ...list, paths: list.paths.filter((entry) => !matchGlob(entry.glob, boundary[0])) };
  assert.deepEqual(checkRequiredPaths(withoutClient, boundary), [`no glob matches the required path ${boundary[0]}`]);
});
