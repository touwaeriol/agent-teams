import postcss, { type AtRule, type Rule } from "postcss";
import tailwindcss from "tailwindcss";
import { describe, expect, it } from "vitest";
import config from "../../tailwind.config";

/** Compiles `classes` with the app's Tailwind config; returns each matching rule's selector with its enclosing @media params. */
async function rules(classes: string, match: (selector: string) => boolean) {
  const css = await postcss([tailwindcss({ ...config, content: [{ raw: `<div class="${classes}"></div>`, extension: "html" }] })]).process("@tailwind utilities;", { from: undefined });
  const found: { selector: string; media: string[] }[] = [];
  css.root.walkRules((rule: Rule) => {
    if (!match(rule.selector)) return;
    const media: string[] = [];
    for (let p = rule.parent; p && p.type !== "root"; p = p.parent) if (p.type === "atrule" && (p as AtRule).name === "media") media.push((p as AtRule).params);
    found.push({ selector: rule.selector, media });
  });
  return found;
}

describe("hover variants (#120: iOS needs two taps when :hover changes visibility)", () => {
  it("only apply where a fine pointer can hover", async () => {
    const found = await rules("hover:bg-accent group-hover:invisible group-hover:opacity-100", (s) => s.includes(":hover"));
    expect(found).toHaveLength(3);
    for (const r of found) expect(r.media).toEqual(["(hover: hover) and (pointer: fine)"]);
  });

  it("touch: covers the other devices", async () => {
    const found = await rules("touch:opacity-100", (s) => s.includes("touch"));
    expect(found).toEqual([{ selector: ".touch\\:opacity-100", media: ["not all and (hover: hover) and (pointer: fine)"] }]);
  });

  it("touch:group-focus-within:visible overrides group-focus-within:invisible (ThreadRow time beside the ⋯ menu)", async () => {
    const found = await rules("group-focus-within:invisible touch:group-focus-within:visible", (s) => s.includes("focus-within"));
    expect(found).toEqual([
      { selector: ".group:focus-within .group-focus-within\\:invisible", media: [] },
      { selector: ".group:focus-within .touch\\:group-focus-within\\:visible", media: ["not all and (hover: hover) and (pointer: fine)"] },
    ]);
  });
});
