/// <reference types="vite/client" />
/** Set at build time (vite.config.ts): what the cache on disk is valid for. */
declare const __BUILD_ID__: string;
/** Set at build time (vite.config.ts) from the repository's VERSION file. */
declare const __APP_VERSION__: string;
declare module "*.vue" {
  import type { DefineComponent } from "vue";
  const component: DefineComponent<object, object, unknown>;
  export default component;
}
