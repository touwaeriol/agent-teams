// @vitest-environment jsdom
// Voice input from a touch screen leaves the field ready for the keyboard: on iOS (WebKit) a
// setSelectionRange on an unfocused field focuses it without a keyboard, and the tap that follows
// on the already focused field brings none either. The real Composer (and a question card's 其他
// line) with a fake microphone and relay; setSelectionRange is spied and behaves like WebKit.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import type { AskChoice, AskItem } from "@/api/views";
import AskBlock from "@/components/app/chatcards/AskBlock.vue";
import Composer from "@/components/app/Composer.vue";
import { TAP_MS } from "@/components/app/voice/useVoiceInput";
import type { TransportHandlers } from "@/lib/voice/openai";
import { prefsKey } from "@/lib/voice/prefs";

const relay = vi.hoisted(() => ({ handlers: null as TransportHandlers | null }));
vi.mock("@/lib/voice/audio", async (orig) => ({
  ...(await orig<typeof import("@/lib/voice/audio")>()),
  openMic: async () => ({ getTracks: () => [{ stop: () => {} }] }) as unknown as MediaStream,
  startMeter: () => () => {},
}));
vi.mock("@/lib/voice/relay", async (orig) => ({
  ...(await orig<typeof import("@/lib/voice/relay")>()),
  connectRelay: async (_s: unknown, _st: unknown, hs: TransportHandlers) => {
    relay.handlers = hs;
    return { send: () => {}, close: () => {}, clientCommits: true };
  },
}));

type Field = HTMLInputElement | HTMLTextAreaElement;
/** Fields setSelectionRange was called on while not focused (WebKit would focus them, keyboard down). */
let unfocused: Field[] = [];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "performance"] });
  unfocused = [];
  for (const proto of [HTMLInputElement.prototype, HTMLTextAreaElement.prototype]) {
    const real = proto.setSelectionRange;
    vi.spyOn(proto, "setSelectionRange").mockImplementation(function (this: Field, ...args: Parameters<Field["setSelectionRange"]>) {
      if (this !== document.activeElement) {
        unfocused.push(this);
        this.focus(); // WebKit bug 224425
      }
      return real.apply(this, args);
    });
  }
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = String(input instanceof Request ? input.url : input);
    const body = url.includes("/api/voice/config") ? { enabled: true, transport: "relay", languages: [] } : { id: "u1", email: "a@b.c", role: "user" };
    return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
});
const mounted: { unmount(): void }[] = [];
afterEach(() => {
  for (const w of mounted.splice(0)) w.unmount();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
  document.body.innerHTML = "";
});

type Which = "composer" | "inline" | "other";

async function rig(which: Which, pushToTalk: boolean) {
  localStorage.setItem(prefsKey("u1"), JSON.stringify({ deviceId: "", language: "auto", pushToTalk }));
  const choice = ref<AskChoice>({ selected: [], other: "前面" } as AskChoice);
  const item = { question: "q", header: "", options: [{ label: "A" }] } as AskItem;
  const Host = defineComponent({
    setup: () => () =>
      h("div", [
        h(AskBlock, { item, choice: choice.value, busy: false, onOther: (t: string) => (choice.value = { ...choice.value, other: t }) }),
        h(Composer, { label: "x", placeholder: "x", onSend: () => {}, variant: which === "inline" ? "inline" : "large" }),
      ]),
  });
  const wrapper = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], ElementPlus] as never[] }, attachTo: document.body });
  mounted.push(wrapper);
  await flushPromises();
  const field = (which === "other" ? wrapper.find("fieldset input") : wrapper.find("form textarea, form input")).element as Field;
  const mic = wrapper.find("[data-testid=voice-mic]").element as HTMLButtonElement;
  const settle = async (ms = 0) => {
    await vi.advanceTimersByTimeAsync(ms);
    await flushPromises();
  };
  /** jsdom has no PointerEvent: same-named MouseEvents carrying pointerType "touch". */
  const touch = (type: string) =>
    mic.dispatchEvent(Object.assign(new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, detail: 1 }), { pointerId: 1, pointerType: "touch", isPrimary: true }));
  const tap = async () => {
    touch("pointerdown");
    touch("pointerup");
    touch("click");
    await settle(400); // past the double-click guard
  };
  const say = (text: string) => relay.handlers!.onEvent({ type: "conversation.item.input_audio_transcription.completed", item_id: "i1", transcript: text });
  return { field, mic, touch, tap, settle, say, wrapper };
}

const cases = (["composer", "inline", "other"] as const).flatMap((which) =>
  [false, true].flatMap((pushToTalk) => ["你好", ""].map((spoken) => ({ which, pushToTalk, spoken }))),
);

describe("touch voice input leaves the field ready for the keyboard", () => {
  it.each(cases)("$which, push-to-talk $pushToTalk, spoken '$spoken'", async ({ which, pushToTalk, spoken }) => {
    const r = await rig(which, pushToTalk);
    if (which === "other") {
      r.field.focus(); // the 其他 line was used, then the mic took the touch
      r.field.blur();
    }
    if (pushToTalk) r.touch("pointerdown");
    else await r.tap();
    await r.settle(TAP_MS + 50);
    expect(r.field.readOnly).toBe(true);
    if (spoken) r.say(spoken);
    await r.settle();
    if (pushToTalk) r.touch("pointerup");
    else await r.tap();
    await r.settle(5000);
    expect(r.field.value.includes("你好")).toBe(Boolean(spoken));
    expect(unfocused).toEqual([]);
    expect(document.activeElement).not.toBe(r.field);
    expect(r.field.readOnly).toBe(false);
    // The user's tap focuses it natively (a focus event: the keyboard comes up).
    const focused = vi.fn();
    r.field.addEventListener("focus", focused);
    r.field.focus();
    expect(focused).toHaveBeenCalledOnce();
  });

  it.each(["composer", "inline", "other"] as const)("%s focused, then a touch hold: not focused (and readonly) while recording", async (which) => {
    const r = await rig(which, true);
    r.field.focus();
    r.touch("pointerdown");
    await r.settle(TAP_MS + 50);
    expect(r.field.readOnly).toBe(true);
    expect(document.activeElement).not.toBe(r.field);
    r.say("好的");
    await r.settle();
    r.touch("pointerup");
    await r.settle(5000);
    expect(r.field.value).toContain("好的");
    expect(document.activeElement).not.toBe(r.field);
  });
});
