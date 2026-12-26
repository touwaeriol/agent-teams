// The static design demo's switches (vite.design.config.ts). The host page sets window.__DESIGN__ before the
// app starts; without it (dev server, the ordinary build) nothing in this folder runs.
export interface DesignOptions {
  /** The address to open. */
  path?: string;
  /** The device being shown: below 1024 the app behaves as on an iPhone / iPad. Left out on a real phone. */
  width?: number;
  dark?: boolean;
  /** A state to show right after the start (scenes.ts). */
  scene?: string;
}

declare global {
  interface Window {
    __DESIGN__?: DesignOptions;
    /** GET an /api file as a data: URL (img and download addresses never reach the patched fetch). */
    __DESIGN_MEDIA__?: (path: string) => string | null;
  }
}

export const designOptions = (): DesignOptions | undefined => (typeof window === "undefined" ? undefined : window.__DESIGN__);
