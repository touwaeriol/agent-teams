import { describe, expect, it } from "vitest";
import { checkResult } from "./updateState";

describe("checkResult", () => {
  const url = "https://github.com/x/releases";
  it("is latest when nothing newer is out", () => {
    expect(checkResult("0.1.0", null, true, url)).toEqual({ state: "latest", version: "0.1.0" });
    expect(checkResult("0.1.0", "0.1.0", true, url)).toEqual({ state: "latest", version: "0.1.0" });
  });
  it("downloads when the build can install, else links to the release", () => {
    expect(checkResult("0.1.0", "0.2.0", true, url)).toEqual({ state: "available", version: "0.2.0", downloading: true });
    expect(checkResult("0.1.0", "0.2.0", false, url)).toEqual({ state: "available", version: "0.2.0", url });
  });
});
