import { deepEqual } from "./yamlDoc";
import { setAtPath, deleteAtPath } from "./valuesTree";

export interface ConfigDifference {
  path: string[];
  source: unknown;
  target: unknown;
  remove: boolean;
}
const map = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === "object" && !Array.isArray(value);
// Arrays and type changes are atomic. Key arrays preserve literal dots in Helm keys.
export function compareConfig(
  source: Record<string, unknown>,
  target: Record<string, unknown>,
  prefix: string[] = [],
): ConfigDifference[] {
  return [...new Set([...Object.keys(source), ...Object.keys(target)])]
    .sort()
    .flatMap((key) => {
      const path = [...prefix, key];
      if (deepEqual(source[key], target[key])) return [];
      if (map(source[key]) && map(target[key]))
        return compareConfig(source[key], target[key], path);
      return [
        {
          path,
          source: source[key],
          target: target[key],
          remove: !Object.prototype.hasOwnProperty.call(source, key),
        },
      ];
    });
}
export function applyConfigChanges(
  target: Record<string, unknown>,
  changes: ConfigDifference[],
): Record<string, unknown> {
  return changes.reduce(
    (result, change) =>
      change.remove
        ? deleteAtPath(result, change.path)
        : setAtPath(result, change.path, change.source),
    target,
  );
}
