// The server's own words for the tests and the mock: phases.json and waiting.json are written by the Go
// tests from PhaseOf and WaitingItems (server/internal/core/golden_test.go), never by hand.
import phases from "./phases.json" with { type: "json" };
import waiting from "./waiting.json" with { type: "json" };

const render = (text) => Object.entries(text.params ?? {}).reduce((s, [k, v]) => s.replaceAll(`{${k}}`, v), text.key);
/** A message of the server and its Chinese: said("title", key, params) → { title, title_text }. */
export const said = (field, key, params = {}) => {
  const text = filled({ key }, params);
  return { [field]: render(text), [`${field}_text`]: text };
};
const filled = (text, params) => {
  const all = Object.fromEntries(Object.entries({ ...text.params, ...params }).map(([k, v]) => [k, String(v)]));
  return Object.keys(all).length ? { ...text, params: all } : text;
};
const pick = (all, name) => {
  if (!all[name]) throw new Error(`the Go tests give no "${name}"`);
  return { ...all[name] };
};

/** The phase of the Go case `name`, its note with other values in it. */
export function serverPhase(name, params) {
  const p = pick(phases, name);
  if (!params) return p;
  const note_text = filled(p.note_text, params);
  return { ...p, note: render(note_text), note_text };
}

/** The waiting item the Go test saw as `name` (its kind, " failed", " coordinator"), its detail with other values in it. */
export function serverWaiting(name, params) {
  const it = pick(waiting, name);
  const detail_text = filled(it.detail_text, params);
  return { ...it, detail: render(detail_text), detail_text };
}
