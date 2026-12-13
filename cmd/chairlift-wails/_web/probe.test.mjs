import assert from "node:assert/strict";
import { test } from "node:test";
import { readProbe } from "./probe.ts";

test("reads both candidate modes and the suite version from the host URL", () => {
  assert.deepEqual(readProbe("?mode=first-run&go=v0.12.0"), {
    heading: "First-run setup",
    goVersion: "v0.12.0",
  });
  assert.deepEqual(readProbe("?mode=main&go=v0.12.0"), {
    heading: "Command center",
    goVersion: "v0.12.0",
  });
});
