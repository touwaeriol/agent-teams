// Fonts an office layout may ask for (layout.fonts.googleFonts), self-hosted like the app's own.
// Inter and JetBrains Mono are always loaded (styles/fonts.css); other names fall back to the next
// family in the layout's font stack.
const BUNDLED = new Map<string, () => Promise<unknown>>([
  ["Silkscreen", () => import("@fontsource/silkscreen/400.css")],
]);

/** Loads the bundled fonts among `families`; repeated calls are free (module cache). */
export function loadLayoutFonts(families: string[] | undefined): void {
  for (const f of families ?? []) void BUNDLED.get(f)?.().catch(() => undefined);
}
