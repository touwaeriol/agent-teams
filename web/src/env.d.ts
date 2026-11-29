/// <reference types="vite/client" />
/** Set at build time (vite.config.ts): what the cache on disk is valid for. */
declare const __BUILD_ID__: string;
declare module "*.vue" {
  import type { DefineComponent } from "vue";
  const component: DefineComponent<object, object, unknown>;
  export default component;
}
