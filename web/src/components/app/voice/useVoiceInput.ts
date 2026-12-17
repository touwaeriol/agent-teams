// Voice input for one composer: wires a VoiceController to the composer's text and input element.
// Shown only when the admin enabled voice (GET /api/voice/config).
import { computed, nextTick, onBeforeUnmount, reactive, ref, shallowRef, watch, type Ref } from "vue";
import { useMe } from "@/api/queries";
import { useVoiceConfig, voice as voiceApi } from "@/api/voice";
import { toast } from "@/lib/toast";
import { openMic, startMeter } from "@/lib/voice/audio";
import { VoiceController, type VoiceDeps, type VoiceState } from "@/lib/voice/controller";
import { connectOpenAI } from "@/lib/voice/openai";
import { connectRelay, relaySession } from "@/lib/voice/relay";
import { onPrefsChange, readPrefs, writePrefs, type LanguageOption, type VoicePrefs } from "@/lib/voice/prefs";
import { voiceTargets as pageTargets, type VoiceField as Field, type VoiceTarget } from "@/lib/voice/targets";
import type { Part, Transcript } from "@/lib/voice/transcript";

export interface VoiceInput {
  enabled: Readonly<Ref<boolean>>;
  languages: Readonly<Ref<LanguageOption[]>>;
  state: VoiceState;
  prefs: VoicePrefs;
  /** Text with grey partial runs while speech is being recognised (null: nothing pending). */
  parts: Readonly<Ref<Part[] | null>>;
  active: Readonly<Ref<boolean>>;
  /** Push-to-talk: a press (pointer or Alt+M) is currently held. */
  holding: Readonly<Ref<boolean>>;
  /** Push-to-talk: a tap (released within TAP_MS) left the recording on; the next press ends it. */
  latched: Readonly<Ref<boolean>>;
  setPrefs(patch: Partial<VoicePrefs>): void;
  /** Click mode: start, or end whatever is going on. focus=false keeps the soft keyboard down (touch). */
  toggle(focus?: boolean): void;
  /** Push-to-talk: held down (starts, or keeps a recording that is still going; ends a latched one). */
  press(focus?: boolean): void;
  /**
   * Push-to-talk: let go. After a hold (≥ TAP_MS) it stops (a press released while connecting stops
   * once connected); after a tap the recording stays on until the next press. lost: the release
   * never came (window blur, tab hidden, pointer cancelled): always stops.
   */
  release(lost?: boolean): void;
  /** Stops and waits for the last transcripts (before sending). */
  finish(): Promise<void>;
  cancel(): void;
  /** Alt+M: toggles, or press/release in push-to-talk mode. Returns true when handled. */
  onKeyDown(e: KeyboardEvent): boolean;
  onKeyUp(e: KeyboardEvent): void;
}

/** Push-to-talk: a press let go sooner than this is a tap (toggles on), longer is a hold (talk, let go to stop). */
export const TAP_MS = 300;

export const isVoiceKey = (e: KeyboardEvent) => e.altKey && !e.ctrlKey && !e.metaKey && e.code === "KeyM";

/**
 * Real browser dependencies; tests build a VoiceController with fakes instead. transport() is the
 * admin's choice: "relay" (default, audio through our server) or "webrtc" (browser → OpenAI).
 */
export function browserDeps(onText: (t: Transcript) => void, transport: () => string = () => "relay"): VoiceDeps {
  return {
    mint: async (language) => (transport() === "webrtc" ? voiceApi.session(language) : relaySession(language)),
    openMic,
    connect: (session, stream, h) => (session.transport === "webrtc" ? connectOpenAI(session, stream, h) : connectRelay(session, stream, h)),
    meter: startMeter,
    now: () => Date.now(),
    onText,
    onNotice: (m) => toast.warning(m),
  };
}

export function useVoiceInput(text: Ref<string>, field: Ref<Field | null>, makeDeps = browserDeps, targets = pageTargets): VoiceInput {
  const config = useVoiceConfig();
  const me = useMe();
  const userId = computed(() => me.data.value?.id ?? "");
  const prefs = reactive<VoicePrefs>(readPrefs(userId.value));
  let loadedFor = userId.value;
  const state = reactive<VoiceState>({ phase: "idle", level: 0, error: "" });
  const parts = shallowRef<Part[] | null>(null);
  const enabled = computed(() => Boolean(config.data.value?.enabled));
  const languages = computed<LanguageOption[]>(() => config.data.value?.languages ?? []);
  const holding = ref(false);
  const latched = ref(false);
  /** The other field this recording writes into (a card's 其他 line); null: our own box. */
  let target: VoiceTarget | null = null;

  // Only a focused field gets its caret moved: WebKit focuses a field on setSelectionRange, and that
  // focus (no user gesture) shows no keyboard, nor does the tap that follows (it is focused already).
  // An unfocused field (the mic took focus, always on phones) is scrolled to where the caret is,
  // estimated by its share of the text (centred; the browser clamps at the ends).
  const caretAt = (el: Field | null | undefined, caret: number) =>
    void nextTick(() => {
      if (!el) return;
      if (el === el.ownerDocument.activeElement) el.setSelectionRange(caret, caret);
      else el.scrollLeft = (el.scrollWidth * caret) / Math.max(1, el.value.length) - el.clientWidth / 2;
    });

  function render(t: Transcript) {
    // Another field has no grey overlay: its partial text goes straight into the value.
    if (target) return (target.set(t.value), caretAt(target.el, t.caret));
    text.value = t.value;
    parts.value = t.pending ? t.parts : null;
    caretAt(field.value, t.caret);
  }

  const deps = makeDeps(render, () => config.data.value?.transport ?? "relay");
  const ctl = new VoiceController(state, deps);
  const active = computed(() => state.phase === "connecting" || state.phase === "recording" || state.phase === "stopping");
  watch(active, (on) => {
    if (on) return;
    latched.value = false;
    untarget();
  });
  function untarget() {
    if (target && targets.active.value === target) targets.setActive(null);
    target = null;
  }

  function syncPrefs() {
    if (loadedFor === userId.value) return;
    loadedFor = userId.value;
    Object.assign(prefs, readPrefs(loadedFor));
  }
  // The button shows and follows the signed-in user's prefs from the start (not only once a
  // recording starts: the mode must not change between the press and the release), and every
  // composer follows a change made in another one (or another tab).
  watch(userId, syncPrefs);
  // Same page: take the written value as is (storage may be unavailable, so reading it back could
  // lose this session's changes). Another tab: read storage again.
  const unsubscribe = onPrefsChange((c) => {
    if (!c) Object.assign(prefs, readPrefs(userId.value));
    else if (c.userId === userId.value) Object.assign(prefs, c.prefs);
  });

  function setPrefs(patch: Partial<VoicePrefs>) {
    syncPrefs();
    writePrefs(userId.value, { ...prefs, ...patch }); // every composer on the page (this one too) takes it
  }

  function start(focus = true) {
    syncPrefs();
    ctl.reset();
    target = targets.resolve();
    targets.setActive(target);
    const el = target ? target.el : field.value;
    const value = target ? target.get() : text.value;
    const selStart = el?.selectionStart ?? value.length;
    const selEnd = el?.selectionEnd ?? selStart;
    // focus=false (touch): no keyboard while recording; a focused field would stay focused but
    // readonly, and on iOS the next tap on it would not bring the keyboard back.
    if (focus) el?.focus();
    else if (el && el === el.ownerDocument.activeElement) el.blur();
    const language = languages.value.some((l) => l.code === prefs.language) ? prefs.language : "auto";
    void ctl.start({ text: value, selStart, selEnd, language, deviceId: prefs.deviceId }).then(() => {
      if (state.phase === "error") toast.error(state.error);
      // Released before the connection was up: stop now.
      if (prefs.pushToTalk && !holding.value && !latched.value && state.phase === "recording") void ctl.stop();
    });
  }

  /** Start, or end whatever is going on: cancel while connecting, stop while recording, stop waiting while stopping. */
  function toggle(focus = true) {
    if (state.phase === "stopping") ctl.hurry();
    else if (active.value) void ctl.stop();
    else start(focus);
  }

  // While held, losing the window (alt-tab, a permission prompt taking focus, the tab hidden) ends
  // the press: the key-up or pointer-up that would have ended it will never come.
  const lose = () => release(true);
  const onHidden = () => document.visibilityState === "hidden" && lose();
  function watchLoss(on: boolean) {
    if (typeof window === "undefined") return;
    const method = on ? "addEventListener" : "removeEventListener";
    window[method]("blur", lose);
    document[method]("visibilitychange", onHidden);
  }

  /**
   * Pressed while the previous recording is still settling its last words: start again once it
   * is done, if still held (rather than dropping the press or cutting the previous text short).
   */
  let queued: boolean | null = null;
  watch(
    () => state.phase,
    (phase) => {
      if (queued === null || phase === "stopping") return;
      const focus = queued;
      queued = null;
      if (holding.value && !active.value) start(focus);
    },
  );

  /** When the current press went down (deps.now), to tell a tap from a hold on release. */
  let pressedAt = 0;

  function press(focus = true) {
    if (latched.value) return toggle(); // a tap left it on: this press is the click that ends it
    if (!holding.value) watchLoss(true);
    holding.value = true;
    pressedAt = deps.now();
    if (state.phase === "stopping") queued = focus;
    else if (!active.value) start(focus);
  }

  function release(lost = false) {
    if (!holding.value) return;
    holding.value = false;
    queued = null;
    watchLoss(false);
    const tap = !lost && deps.now() - pressedAt < TAP_MS;
    latched.value = tap && (state.phase === "connecting" || state.phase === "recording");
    if (!latched.value && state.phase === "recording") void ctl.stop();
  }

  function onKeyDown(e: KeyboardEvent): boolean {
    if (active.value && e.key === "Escape") {
      e.preventDefault();
      void ctl.stop();
      return true;
    }
    if (!enabled.value || !isVoiceKey(e)) return false;
    e.preventDefault();
    if (e.repeat) return true;
    if (prefs.pushToTalk) press();
    else toggle();
    return true;
  }

  function onKeyUp(e: KeyboardEvent) {
    // A hold ends on release whatever the mode is now (the switch may have changed while held).
    if (holding.value && (e.code === "KeyM" || e.key === "Alt")) release();
  }

  const disown = targets.own({ active: () => active.value, onKeyDown, onKeyUp });

  onBeforeUnmount(() => {
    unsubscribe();
    disown();
    untarget();
    if (holding.value) watchLoss(false);
    holding.value = false;
    latched.value = false;
    if (ctl.active) ctl.cancel();
  });

  return {
    enabled,
    languages,
    state,
    prefs,
    parts,
    active,
    holding,
    latched,
    setPrefs,
    toggle,
    press,
    release,
    finish: () => ctl.stop(),
    cancel: () => ctl.cancel(),
    onKeyDown,
    onKeyUp,
  };
}
