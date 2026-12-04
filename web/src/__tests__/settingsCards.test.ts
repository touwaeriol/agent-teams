// @vitest-environment jsdom
// #107 t29: the settings and admin pages draw their cards with Card / Panel (.at-card), so the phone's grouped-list
// look (styles/index.css, [data-single] .at-settings) is defined once; a toned card says so for its border to stay.
import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import Card from "@/components/app/Card.vue";
import Panel from "@/components/common/Panel.vue";

const sources = import.meta.glob(["../pages/settings/**/*.vue", "../pages/admin/**/*.vue"], { query: "?raw", import: "default", eager: true }) as Record<string, string>;
// Flow drawings and the skill drawer's blocks are not page sections.
const NOT_SECTIONS = ["workflows/StepNode.vue", "workflows/FlowCard.vue", "workflows/FlowEditor.vue", "workflows/TemplateDialog.vue", "capabilities/SkillDrawer.vue"];

describe("settings cards", () => {
  it("no hand-made bordered panel boxes left on the settings and admin pages", () => {
    expect(Object.keys(sources).length).toBeGreaterThan(30);
    const offenders = Object.entries(sources)
      .filter(([path]) => !NOT_SECTIONS.some((n) => path.endsWith(n)))
      .filter(([, src]) => [...src.matchAll(/class="([^"]*)"/g)].some(([, c]) => /(^|\s)border(\s|$)/.test(c) && /(^|\s)bg-panel(\s|$)/.test(c)))
      .map(([path]) => path);
    expect(offenders).toEqual([]);
  });

  it("Card and Panel mark a tone with data-tone, nothing when plain", () => {
    expect(mount(Card).attributes()).not.toHaveProperty("data-tone");
    expect(mount(Card, { props: { tone: "ask" } }).attributes("data-tone")).toBe("ask");
    expect(mount(Panel).attributes()).not.toHaveProperty("data-tone");
    expect(mount(Panel, { props: { tone: "danger" } }).attributes("data-tone")).toBe("danger");
    expect(mount(Card).classes()).toContain("at-card");
  });
});
