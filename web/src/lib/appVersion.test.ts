import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { APP_VERSION } from "./appVersion";

test("APP_VERSION is the repository's VERSION", () => {
  expect(APP_VERSION).toBe(readFileSync(new URL("../../../VERSION", import.meta.url), "utf8").trim());
});
