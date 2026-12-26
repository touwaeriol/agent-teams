// First import of the static demo: stand-ins for what a sandboxed page (an opaque origin) may not touch. Storage and
// cookies throw there, so they live in memory; and the few Node names the mock API uses (Buffer, node:crypto).
import { designOptions } from "./env";
import { NodeBuffer } from "./nodeShim";

function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    key: (i) => [...data.keys()][i] ?? null,
    getItem: (k) => data.get(String(k)) ?? null,
    setItem: (k, v) => void data.set(String(k), String(v)),
    removeItem: (k) => void data.delete(String(k)),
    clear: () => data.clear(),
  };
}

const define = (target: object, name: string, d: PropertyDescriptor) => {
  try {
    Object.defineProperty(target, name, { configurable: true, ...d });
  } catch {
    /* the browser keeps its own: the callers guard their access */
  }
};

// The demo's clock starts at the same moment every time, so 刚刚 / 20 分钟前 agree with the dates written in the plan.
const RealDate = Date;
const shift = new RealDate(2026, 11, 25, 9, 40).getTime() - RealDate.now();
class DemoDate extends RealDate {
  constructor(...args: unknown[]) {
    super(...((args.length ? args : [RealDate.now() + shift]) as [number]));
  }
  static now() {
    return RealDate.now() + shift;
  }
}
define(globalThis, "Date", { value: DemoDate, writable: true });

const options = (window.__DESIGN__ ??= {});
define(window, "localStorage", { value: memoryStorage() });
define(window, "sessionStorage", { value: memoryStorage() });
define(window, "indexedDB", { value: undefined });
define(navigator, "serviceWorker", { value: undefined });
define(navigator, "languages", { value: ["zh-CN"] });
define(document, "cookie", { get: () => "agent_teams_csrf=csrf-mock", set: () => {} });
// No push in the demo: the settings page then says this browser cannot, instead of failing on a service worker.
delete (window as { PushManager?: unknown }).PushManager;
class QuietNotification extends EventTarget {
  static permission = "default";
  static requestPermission = async () => (QuietNotification.permission = "granted");
  close() {}
}
define(window, "Notification", { value: QuietNotification });
// Chromium's tab crashes when a view transition leaves a page with an embedded prototype inside these nested, scaled
// frames; without it the incoming page slides in alone (lib/transitions.ts slideIn).
define(Document.prototype, "startViewTransition", { value: undefined });
define(globalThis, "Buffer", { value: NodeBuffer, writable: true });

localStorage.setItem("locale", "zh-CN");
if (designOptions()?.dark) localStorage.setItem("theme", "dark");

const IOS = "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";
if (options.width && options.width < 1024) {
  const device = options.width < 700 ? "iPhone; CPU iPhone OS 18_0 like Mac OS X" : "iPad; CPU OS 18_0 like Mac OS X";
  define(navigator, "userAgent", { get: () => `Mozilla/5.0 (${device}) ${IOS}` });
  define(navigator, "userAgentData", { get: () => undefined });
}
