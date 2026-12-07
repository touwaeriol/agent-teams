import { describe, expect, it } from "vitest";
import { DEFAULT_LOOKS_LAYOUT, resolveLook } from "@/office";
import { LED, planFloor, SCREEN, wallSpans } from "@/office/floorplan";
import { animFrame, paintOffice, sceneAnimates, type PaintScene } from "@/office/paint";

/** A 2D context that records the colours of every filled rect. */
function fakeCtx() {
  const fills: string[] = [];
  const ctx = {
    fillStyle: "",
    globalAlpha: 1,
    imageSmoothingEnabled: true,
    fillRect() {
      fills.push(String(ctx.fillStyle));
    },
    save() {},
    restore() {},
    beginPath() {},
    rect() {},
    clip() {},
  };
  return { ctx: ctx as unknown as CanvasRenderingContext2D, fills };
}

const look = resolveLook(DEFAULT_LOOKS_LAYOUT, { id: "r1", name: "a1", tier: "member", role: "dev", look: null, instance: 1 });

describe("office painter", () => {
  it("paints floors, desks with screen glow, seated people and rack LEDs", () => {
    const plan = planFloor({ leads: 1, runs: 1, racks: 2 });
    const scene: PaintScene = {
      desks: { run0: { screen: "running", person: { look, anim: "typing", raised: false } }, lead0: { screen: "broken" } },
      lounge: [{ look, anim: "stand", raised: false }],
      racks: [
        { slots: [{ led: "on", led2: "on", blink: false }, { led: "queued", led2: "queued", blink: false }, { led: "off", led2: "off", blink: false }, { led: "off", led2: "off", blink: false }] },
        { slots: [{ led: "error", led2: "off", blink: false }, { led: "off", led2: "off", blink: false }, { led: "off", led2: "off", blink: false }, { led: "off", led2: "off", blink: false }] },
      ],
    };
    const { ctx, fills } = fakeCtx();
    paintOffice(ctx, plan, scene, 0);
    for (const c of ["#E9C997", "#CFE7D5", "#F3E9DC", "#343742", SCREEN.running, SCREEN.broken, SCREEN.off, LED.on, LED.queued, LED.error, look.slots.shirt])
      expect(fills).toContain(c);
  });

  it("animates typing frames, thinking nods, and knows when a scene is still", () => {
    expect(animFrame("typing", 0).frame).toBe("typeA");
    expect(animFrame("typing", 200).frame).toBe("typeB");
    expect(animFrame("thinking", 600).bob).toBe(2);
    expect(animFrame("stand", 0)).toEqual({ frame: "stand", bob: 0 });
    expect(sceneAnimates({ desks: { a: { screen: "off", person: { look, anim: "sit", raised: false } } }, lounge: [], racks: [] })).toBe(false);
    expect(sceneAnimates({ desks: {}, lounge: [], racks: [{ slots: [{ led: "on", led2: "on", blink: true }] }] })).toBe(true);
  });

  it("cuts door gaps out of the walls", () => {
    const dev = planFloor({ leads: 0, runs: 0, racks: 0 }).rooms[0];
    const w = dev.rect[2];
    expect(wallSpans(dev, "s")).toEqual([[0, w / 2 - 22], [w / 2 + 22, w]]);
    expect(wallSpans(dev, "n")).toEqual([[0, w]]);
  });
});
