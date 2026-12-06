// Web Push service worker (web/src/lib/notifications.ts registers it): shows the server's push notifications,
// takes them back (op "dismiss"), keeps the app badge, and opens the page a clicked notification points at.
const DEFAULT_TITLE = "Agent Teams";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

const read = (event) => {
  try {
    return event.data ? event.data.json() : {};
  } catch {
    return { body: event.data.text() };
  }
};

/** An address on this site only (not //host, nor control characters or backslashes browsers rewrite into one: router.ts safeFrom). */
// eslint-disable-next-line no-control-regex
const unsafe = /[\u0000-\u001f\u007f\\]/;
const sameSite = (url) => (typeof url === "string" && url.startsWith("/") && !url.startsWith("//") && !unsafe.test(url) ? url : "/");

const badge = (n) => {
  if (typeof n !== "number" || !self.navigator.setAppBadge) return;
  return (n > 0 ? self.navigator.setAppBadge(n) : self.navigator.clearAppBadge()).catch(() => {});
};

async function dismiss(tag) {
  const shown = await self.registration.getNotifications(tag ? { tag } : undefined);
  shown.forEach((n) => n.close());
}

/** A focused window already showing that page needs no notification (a test always shows). */
async function watching(data) {
  if (data.kind === "test" || !data.url) return false;
  const path = new URL(sameSite(data.url), self.location.origin).pathname;
  const windows = await self.clients.matchAll({ type: "window" });
  return windows.some((c) => c.focused && new URL(c.url).pathname === path);
}

async function show(data) {
  if (await watching(data)) return;
  await self.registration.showNotification(data.title || DEFAULT_TITLE, {
    body: data.body || "",
    tag: data.tag || undefined,
    renotify: Boolean(data.tag),
    data: { url: sameSite(data.url) },
  });
}

self.addEventListener("push", (event) => {
  const data = read(event);
  event.waitUntil(Promise.all([badge(data.unread_total), data.op === "dismiss" ? dismiss(data.tag) : data.op === "badge" ? null : show(data)]));
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const url = sameSite(event.notification.data && event.notification.data.url);
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      const client = windows.find((c) => new URL(c.url).origin === self.location.origin);
      if (!client) return self.clients.openWindow(url);
      await client.focus();
      client.postMessage({ type: "at:navigate", url });
    })(),
  );
});
