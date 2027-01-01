import { test } from "node:test";
import assert from "node:assert/strict";
import { compareConfig, applyConfigChanges } from "./configComparison.ts";

test("selective promotion preserves target URLs, nested siblings, and literal dotted annotation keys", () => {
  const target = {
    url: "https://prod",
    resources: { cpu: "2", memory: "4Gi" },
    annotations: { "example.com/key": "old" },
  };
  const source = {
    url: "https://staging",
    resources: { cpu: "1", memory: "4Gi" },
    annotations: { "example.com/key": "new" },
  };
  const changes = compareConfig(source, target).filter(
    (c) => c.path[0] !== "url",
  );
  const next = applyConfigChanges(target, changes);
  assert.deepEqual(next, {
    url: "https://prod",
    resources: { cpu: "1", memory: "4Gi" },
    annotations: { "example.com/key": "new" },
  });
  assert.equal(target.resources.cpu, "2");
});
test("arrays and map-to-scalar changes are atomic, removals are explicit and null is a value", () => {
  const target = {
    args: ["a", "b"],
    removed: 42,
    nullable: 3,
    shape: { child: true },
  };
  const source = { args: ["c"], nullable: null, shape: false };
  const changes = compareConfig(source, target);
  assert.equal(changes.find((c) => c.path[0] === "removed").remove, true);
  assert.equal(changes.find((c) => c.path[0] === "nullable").remove, false);
  assert.deepEqual(applyConfigChanges(target, changes), source);
  assert.deepEqual(applyConfigChanges(target, []), target);
});
