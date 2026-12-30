import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { checkRequiredPaths, matchGlob, parseStrictJson } from "../scripts/lib/risk-paths.mjs";

const root = new URL("../", import.meta.url);
const list = parseStrictJson(readFileSync(new URL(".github/risk-paths.json", root), "utf8"));
const required = [
  "internal/bootc/rollback.go",
  "internal/bootc/stage.go", // owns the fixed socket
  "internal/varlink/client.go",
  "internal/sysupdate/deployments.go",
  "internal/views/maintenance.go",
  "internal/views/maintenance_view.go",
  "internal/views/maintenance_rollback.go",
  "internal/views/pageview/rollback.go",
  "internal/views/snow_rollback_state.go",
  "internal/views/system.go",
  "internal/views/system_watch.go",
];
const markers = /\b(?:rollbackMethod|rollbackJob|bootc\.RollBack|sysupdate\.DeploymentsPath|ExchangeSingle|GoBackConfirmation)\b/;
const marked = readdirSync(new URL("internal/", root), { recursive: true })
  .filter(path => path.endsWith(".go") && !path.endsWith("_test.go"))
  .map(path => `internal/${path}`)
  .filter(path => markers.test(readFileSync(new URL(path, root), "utf8")));
const covered = [...new Set([...required, ...marked])];

test(`Snow rollback: ${covered.length} boundary files and ${marked.length} marker hits have L1 coverage`, () => {
  assert.ok(marked.includes("internal/bootc/rollback.go"));
  for (const path of covered) {
    assert.ok(readFileSync(new URL(path, root)).length > 0);
    assert.ok(list.paths.some(({ glob, level, why }) =>
      level === "L1" && matchGlob(glob, path) && /^(auth|boot chain): /.test(why)
    ), `no L1 rollback boundary entry for ${path}`);
  }
  assert.deepEqual(checkRequiredPaths(list, covered), []);

  const missing = covered[0];
  const degraded = { ...list, paths: list.paths.filter(({ glob }) => !matchGlob(glob, missing)) };
  assert.deepEqual(checkRequiredPaths(degraded, covered), [`no glob matches the required path ${missing}`]);
});
