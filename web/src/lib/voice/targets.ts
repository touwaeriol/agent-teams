// Where voice input writes: by default the composer's own box, or another text field on the page
// (a question card's 其他 line) that registered itself here and was the last thing focused. The
// mic takes focus away from the field (on phones always), so the registry remembers the last
// focused target until the user puts the cursor somewhere else; pressing the mic or its menu
// (marked with VOICE_CONTROL) doesn't count as somewhere else.
import { shallowRef, type ShallowRef } from "vue";

export type VoiceField = HTMLInputElement | HTMLTextAreaElement;

export interface VoiceTarget {
  el: VoiceField;
  get(): string;
  set(value: string): void;
}

/** Something that handles Alt+M / Esc (a composer's voice input). */
export interface VoiceKeys {
  active: () => boolean;
  onKeyDown(e: KeyboardEvent): boolean;
  onKeyUp(e: KeyboardEvent): void;
}

export const VOICE_CONTROL = "data-voice-control";

export function createVoiceTargets(doc: Document | undefined = typeof document === "undefined" ? undefined : document) {
  const targets = new Set<VoiceTarget>();
  const owners: VoiceKeys[] = [];
  let last: VoiceTarget | null = null;
  const active = shallowRef<VoiceTarget | null>(null);

  function track(e: Event) {
    const node = e.target instanceof Element ? e.target : null;
    if (node?.closest(`[${VOICE_CONTROL}]`)) return;
    last = [...targets].find((t) => t.el === node) ?? null;
  }

  function listen(on: boolean) {
    const method = on ? "addEventListener" : "removeEventListener";
    // Capture: a handler that stops propagation must not hide the click from us.
    doc?.[method]("focusin", track, true);
    doc?.[method]("pointerdown", track, true);
  }

  function register(t: VoiceTarget): () => void {
    if (!targets.size) listen(true);
    targets.add(t);
    return () => {
      if (!targets.delete(t)) return;
      if (last === t) last = null;
      if (active.value === t) active.value = null;
      if (!targets.size) listen(false);
    };
  }

  /** The target to record into, or null for the composer's own box. */
  const resolve = (): VoiceTarget | null => (last && targets.has(last) && last.el.isConnected ? last : null);

  function own(k: VoiceKeys): () => void {
    owners.push(k);
    return () => owners.splice(owners.indexOf(k) >>> 0, 1);
  }

  /** Alt+M / Esc pressed in a target: the recording composer handles it, else the newest one. */
  const owner = () => owners.find((o) => o.active()) ?? owners[owners.length - 1];

  return {
    register,
    resolve,
    own,
    /** The target being recorded into (for its highlight); null when idle or writing to a composer. */
    active: active as Readonly<ShallowRef<VoiceTarget | null>>,
    setActive: (t: VoiceTarget | null) => (active.value = t),
    keyDown: (e: KeyboardEvent) => owner()?.onKeyDown(e) ?? false,
    keyUp: (e: KeyboardEvent) => owner()?.onKeyUp(e),
  };
}

export type VoiceTargets = ReturnType<typeof createVoiceTargets>;

/** The page's registry, shared by every composer and target. */
export const voiceTargets = createVoiceTargets();
