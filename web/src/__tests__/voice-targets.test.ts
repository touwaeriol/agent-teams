// @vitest-environment jsdom
// Voice input targets: the page registry (which field the mic writes into: the last focused
// registered field, kept while the mic is pressed, dropped when the user goes elsewhere) and, end to
// end, a composer's mic writing into a question card's 其他 line at its cursor.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import type { AskChoice, AskItem } from "@/api/views";
import AskBlock from "@/components/app/chatcards/AskBlock.vue";
import VoiceButton from "@/components/app/voice/VoiceButton.vue";
import { useVoiceInput, type VoiceInput } from "@/components/app/voice/useVoiceInput";
import type { VoiceDeps } from "@/lib/voice/controller";
import type { Transport, TransportHandlers } from "@/lib/voice/openai";
import { prefsKey } from "@/lib/voice/prefs";
import { relaySession } from "@/lib/voice/relay";
import { createVoiceTargets, VOICE_CONTROL, type VoiceTarget } from "@/lib/voice/targets";
import type { Transcript } from "@/lib/voice/transcript";

const focus = (el: HTMLElement) => el.dispatchEvent(new FocusEvent("focusin", { bubbles: true }));
const press = (el: HTMLElement) => el.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true }));

afterEach(() => {
  document.body.innerHTML = "";
});

describe("voice target registry", () => {
  function setup() {
    const t = createVoiceTargets(document);
    const input = document.createElement("input");
    const other = document.createElement("input");
    const mic = document.createElement("span");
    mic.setAttribute(VOICE_CONTROL, "");
    const micButton = mic.appendChild(document.createElement("button"));
    document.body.append(input, other, mic);
    let value = "";
    const target: VoiceTarget = { el: input, get: () => value, set: (v) => (value = v) };
    return { t, input, other, micButton, target };
  }

  it("resolves to the focused registered field, and to nothing once it is unregistered", () => {
    const { t, input, target } = setup();
    expect(t.resolve()).toBeNull();
    const off = t.register(target);
    focus(input);
    expect(t.resolve()).toBe(target);
    off();
    expect(t.resolve()).toBeNull();
    // Unregistered: focusing it again doesn't pick it.
    focus(input);
    expect(t.resolve()).toBeNull();
  });

  it("keeps the target while the mic (or its menu) is pressed or focused", () => {
    const { t, input, micButton, target } = setup();
    t.register(target);
    focus(input);
    press(micButton);
    focus(micButton);
    expect(t.resolve()).toBe(target);
  });

  it("drops back to the composer's own box when the user goes elsewhere", () => {
    const { t, input, other, target } = setup();
    t.register(target);
    focus(input);
    focus(other);
    expect(t.resolve()).toBeNull();
    focus(input);
    press(document.body);
    expect(t.resolve()).toBeNull();
  });

  it("ignores a field that left the page", () => {
    const { t, input, target } = setup();
    t.register(target);
    focus(input);
    input.remove();
    expect(t.resolve()).toBeNull();
  });

  it("unregistering the active target clears the highlight", () => {
    const { t, target } = setup();
    const off = t.register(target);
    t.setActive(target);
    expect(t.active.value).toBe(target);
    off();
    expect(t.active.value).toBeNull();
  });

  it("routes keys to the recording composer, else the newest one", () => {
    const { t } = setup();
    const calls: string[] = [];
    const keys = (name: string, active: boolean) => ({ active: () => active, onKeyDown: () => (calls.push(name), true), onKeyUp: () => {} });
    t.own(keys("a", true));
    const offB = t.own(keys("b", false));
    t.keyDown(new KeyboardEvent("keydown"));
    offB();
    t.own(keys("c", false));
    t.keyDown(new KeyboardEvent("keydown"));
    expect(calls).toEqual(["a", "a"]);
    const u = createVoiceTargets(document);
    u.own(keys("x", false));
    u.own(keys("y", false));
    u.keyDown(new KeyboardEvent("keydown"));
    expect(calls.at(-1)).toBe("y");
  });
});

describe("composer mic writing into a card's 其他 line", () => {
  const item = (q: string): AskItem => ({ question: q, header: "", options: [{ label: "A" }, { label: "B" }] }) as AskItem;

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "performance"] });
    localStorage.setItem(prefsKey("u1"), JSON.stringify({ deviceId: "", language: "auto", pushToTalk: false }));
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input instanceof Request ? input.url : input);
      const body = url.includes("/api/voice/config") ? { enabled: true, transport: "relay", languages: [] } : { id: "u1", email: "a@b.c", role: "user" };
      return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    });
  });
  const mounted: { unmount(): void }[] = [];
  afterEach(() => {
    for (const w of mounted.splice(0)) w.unmount(); // a composer left recording would take the next test's keys
    vi.useRealTimers();
    vi.restoreAllMocks();
    localStorage.clear();
  });

  async function rig(others: string[]) {
    let handlers: TransportHandlers | null = null;
    const makeDeps = (onText: (t: Transcript) => void): VoiceDeps => ({
      mint: async (language) => relaySession(language),
      openMic: async () => ({ getTracks: () => [{ stop: () => {} }] }) as unknown as MediaStream,
      connect: async (_s, _st, hs) => {
        handlers = hs;
        return { send: () => {}, close: () => {}, clientCommits: true } satisfies Transport;
      },
      meter: () => () => {},
      now: () => Date.now(),
      onText,
      tailMs: 0,
    });
    const text = ref("");
    const choices = ref<AskChoice[]>(others.map((o) => ({ selected: [], other: o || undefined }) as AskChoice));
    let v!: VoiceInput;
    const Host = defineComponent({
      setup() {
        const field = ref<HTMLTextAreaElement | null>(null);
        v = useVoiceInput(text, field, makeDeps);
        return () =>
          h("div", [
            ...choices.value.map((c, i) =>
              h(AskBlock, {
                item: item(`q${i}`),
                choice: c,
                busy: false,
                onOther: (t: string) => (choices.value = choices.value.map((x, j) => (j === i ? { ...x, other: t } : x))),
              }),
            ),
            h("textarea", { ref: field, "data-testid": "main" }),
            h(VoiceButton, { v }),
          ]);
      },
    });
    const wrapper = mount(Host, {
      global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], ElementPlus] as never[] },
      attachTo: document.body,
    });
    mounted.push(wrapper);
    await flushPromises();
    const inputs = () => wrapper.findAll("input").map((w) => w.element as HTMLInputElement);
    const mic = () => wrapper.find("[data-testid=voice-mic]").element as HTMLButtonElement;
    const settle = async (ms = 0) => {
      await vi.advanceTimersByTimeAsync(ms);
      await flushPromises();
    };
    const say = (id: string, delta: string) => handlers!.onEvent({ type: "conversation.item.input_audio_transcription.delta", item_id: id, delta });
    const done = (id: string, transcript: string) => handlers!.onEvent({ type: "conversation.item.input_audio_transcription.completed", item_id: id, transcript });
    /** The mic is clicked the way a mouse does it: pointerdown (focus moves away), click. */
    const clickMic = async () => {
      press(mic());
      mic().focus();
      mic().dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 }));
      await settle(400); // past the double-click guard
    };
    return { wrapper, text, choices, inputs, mic, settle, say, done, clickMic, v };
  }

  it("inserts at the cursor of the focused 其他 line, partial text live, then final; the main box is untouched", async () => {
    const r = await rig(["前面后面", ""]);
    const [first] = r.inputs();
    first.focus();
    first.setSelectionRange(2, 2);
    await r.clickMic();
    expect(r.v.state.phase).toBe("recording");
    expect(first.readOnly).toBe(true);
    expect(first.closest("label")?.dataset.listening).toBe("true");
    expect(r.wrapper.find("[data-testid=ask-other-voice]").exists()).toBe(true);
    r.say("i1", "中间");
    await r.settle();
    expect(r.choices.value[0].other).toBe("前面中间后面");
    expect(r.v.parts.value).toBeNull(); // no grey overlay over the composer
    r.done("i1", "中间的");
    await r.settle();
    expect(r.choices.value[0].other).toBe("前面中间的后面");
    expect(first.selectionStart).toBe(5);
    await r.clickMic();
    await r.settle(10);
    expect(r.v.state.phase).toBe("idle");
    expect(r.text.value).toBe("");
    expect(first.readOnly).toBe(false);
    expect(r.wrapper.find("[data-listening]").exists()).toBe(false);
  });

  it("replaces a selection in the second question's 其他 line", async () => {
    const r = await rig(["", "abc xyz"]);
    const second = r.inputs()[1];
    second.focus();
    second.setSelectionRange(4, 7);
    await r.clickMic();
    r.done("i1", "def");
    await r.settle();
    expect(r.choices.value).toMatchObject([{ other: undefined }, { other: "abc def" }]);
  });

  it("scrolls an unfocused 其他 line to the spoken text (jsdom has no layout: sizes stubbed)", async () => {
    const r = await rig(["很长的一段已经打好的文字"]);
    const [first] = r.inputs();
    let left = 0;
    Object.defineProperties(first, {
      scrollWidth: { get: () => 1000 },
      clientWidth: { get: () => 200 },
      scrollLeft: { get: () => left, set: (v: number) => (left = Math.max(0, Math.min(v, 1000 - 200))) },
    });
    first.focus();
    first.setSelectionRange(first.value.length, first.value.length);
    await r.clickMic();
    first.blur(); // a touch on the mic leaves no field focused
    r.say("i1", "继续说的话");
    await r.settle();
    expect(left).toBe(800); // the end of the text is in view
  });

  it("after the user clicks into the main box the mic writes there again", async () => {
    const r = await rig([""]);
    const [first] = r.inputs();
    first.focus();
    const main = r.wrapper.find("[data-testid=main]").element as HTMLTextAreaElement;
    press(main);
    main.focus();
    await r.clickMic();
    r.done("i1", "你好");
    await r.settle();
    expect(r.text.value).toBe("你好");
    expect(r.choices.value[0].other).toBeUndefined();
  });

  it("Alt+M in the 其他 line starts and stops recording into it", async () => {
    const r = await rig([""]);
    const [first] = r.inputs();
    first.focus();
    first.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, altKey: true, code: "KeyM", key: "m" }));
    await r.settle();
    expect(r.v.state.phase).toBe("recording");
    r.done("i1", "好的");
    await r.settle();
    first.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, key: "Escape" }));
    await r.settle(10);
    expect(r.v.state.phase).toBe("idle");
    expect(r.choices.value[0].other).toBe("好的");
  });
});
