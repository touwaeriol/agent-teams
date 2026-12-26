// window.agentTeamsHost for the Capacitor shell (clients/connect/README.md). Both the Vue SPA
// (`index.html`) and the connection/settings pages (`connect.html`, `settings.html`, `offline.html`)
// run locally at `capacitor://localhost` (iOS) / `https://localhost` (Android). The SPA calls the
// chosen remote server with `Authorization: Bearer <token>` (`web/src/lib/runtimeOrigin.ts`), while
// `/healthz` probes go through the native CapacitorHttp plugin.
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var BUILD = window.AgentTeamsBuild || { version: "0.0.0" };
  var KEY = "agentTeams.server";
  var AUTH_KEY = "agentTeams.auth";
  var IDB_NAME = "agent-teams-cache";
  var plugins = (window.Capacitor || {}).Plugins || {};
  var quiet = function () {};

  function server() {
    try {
      return S.normalizeState(JSON.parse(localStorage.getItem(KEY) || "null")).server;
    } catch (e) {
      return null;
    }
  }

  function loadAuth(srv) {
    if (!srv) return { token: null, ticket: null };
    try {
      var raw = JSON.parse(localStorage.getItem(AUTH_KEY) || "null");
      if (!raw || raw.server !== srv) return { token: null, ticket: null };
      return {
        token: typeof raw.token === "string" && raw.token ? raw.token : null,
        ticket: typeof raw.ticket === "string" && raw.ticket ? raw.ticket : null,
      };
    } catch (e) {
      return { token: null, ticket: null };
    }
  }

  function saveAuth(srv, auth) {
    try {
      var tok = auth && typeof auth.token === "string" && auth.token ? auth.token : null;
      var tkt = auth && typeof auth.ticket === "string" && auth.ticket ? auth.ticket : null;
      if (!srv || !tok) localStorage.removeItem(AUTH_KEY);
      else localStorage.setItem(AUTH_KEY, JSON.stringify({ server: srv, token: tok, ticket: tkt || "" }));
    } catch (e) {
      // In-memory runtime state still holds for this session.
    }
  }

  function clearSiteCache() {
    try {
      if (typeof indexedDB !== "undefined") indexedDB.deleteDatabase(IDB_NAME);
    } catch (e) {
      // ignore
    }
  }

  function saveServer(origin) {
    try {
      localStorage.setItem(KEY, JSON.stringify({ server: origin }));
    } catch (e) {
      // The choice still holds for this run.
    }
  }

  // The SPA page to come back to ({ server, path }): saved when the SPA goes to the background or opens the
  // settings / server page; 返回 to the same server and the next cold start open it again, another server
  // starts at home.
  var LAST_PAGE_KEY = "agentTeams.lastPage";
  var STARTED_KEY = "agentTeams.started";

  function rememberPage() {
    var srv = server();
    var path = safeNotificationUrl(location.pathname + location.search + location.hash);
    if (localPage || !srv || !path) return;
    try {
      localStorage.setItem(LAST_PAGE_KEY, JSON.stringify({ server: srv, path: path }));
    } catch (e) {
      // 返回 then starts at home.
    }
  }

  function forgetPage() {
    try {
      localStorage.removeItem(LAST_PAGE_KEY);
    } catch (e) {
      // lastPage() checks the server anyway.
    }
  }

  /** The page saved for the current server, else null. */
  function lastPage() {
    try {
      var saved = JSON.parse(localStorage.getItem(LAST_PAGE_KEY) || "null");
      return saved && saved.server === server() ? safeNotificationUrl(saved.path) : null;
    } catch (e) {
      return null;
    }
  }

  /** Cold start (the first SPA load of this WebView session) at home: the router starts on the saved page instead. */
  function resumeOnStart() {
    try {
      if (sessionStorage.getItem(STARTED_KEY)) return;
      sessionStorage.setItem(STARTED_KEY, "1");
    } catch (e) {
      return;
    }
    var path = lastPage();
    if (path && location.pathname === "/" && !location.search && !location.hash) history.replaceState(null, "", path);
  }

  function goApp() {
    location.replace(lastPage() || "/");
  }

  // Native extras for the SPA (web/src/lib/host.ts): the status bar follows the theme, haptics, and
  // display() — the keyboard height (Keyboard plugin, resize "none": the WebView never moves) and, on
  // Android, the fold (AgentTeamsDisplay: Jetpack WindowManager). Every change fires DISPLAY_EVENT.
  var DISPLAY_EVENT = "agentteams:display";
  var FS_KEY = "agentTeams.fs";
  var keyboard = 0;
  // iOS (resize "none"): the keyboard covers the WebView; Android: the WebView shrinks above it.
  var KEYBOARD_OVERLAYS = !!window.Capacitor && typeof window.Capacitor.getPlatform === "function" && window.Capacitor.getPlatform() === "ios";
  var android = null; // AgentTeamsDisplay.get(): { fontScale, fold: { left, top, right, bottom, vertical, separating, halfOpened } | null }

  var HAPTICS = {
    light: ["impact", { style: "LIGHT" }],
    medium: ["impact", { style: "MEDIUM" }],
    heavy: ["impact", { style: "HEAVY" }],
    success: ["notification", { type: "SUCCESS" }],
    warning: ["notification", { type: "WARNING" }],
    error: ["notification", { type: "ERROR" }],
  };

  function haptic(kind) {
    var h = plugins.Haptics;
    if (!h) return;
    if (kind === "selection") {
      // A selection tick only sounds between selectionStart and selectionEnd.
      h.selectionStart()
        .then(function () {
          return h.selectionChanged();
        })
        .then(function () {
          return h.selectionEnd();
        })
        .catch(quiet);
      return;
    }
    var call = HAPTICS[kind];
    if (call) h[call[0]](call[1]).catch(quiet);
  }

  /** The two viewport segments around a separating fold (CSS px of the WebView), else none. */
  function segmentsOf(fold, width, height) {
    if (!fold || !fold.separating) return [];
    if (fold.vertical) {
      return [
        { x: 0, y: 0, width: fold.left, height: height },
        { x: fold.right, y: 0, width: width - fold.right, height: height },
      ];
    }
    return [
      { x: 0, y: 0, width: width, height: fold.top },
      { x: 0, y: fold.bottom, width: width, height: height - fold.bottom },
    ];
  }

  function display() {
    var d = {};
    if (plugins.Keyboard) d.keyboard = { height: keyboard, overlays: KEYBOARD_OVERLAYS };
    if (android) {
      d.segments = segmentsOf(android.fold, window.innerWidth, window.innerHeight);
      d.posture = android.fold && android.fold.halfOpened ? "folded" : "continuous";
    }
    return d;
  }

  /** Status bar text for the page theme: light text on the dark theme. */
  function setTheme(theme) {
    if (plugins.SystemBars) plugins.SystemBars.setStyle({ style: theme === "dark" ? "DARK" : "LIGHT" }).catch(quiet);
  }

  function changed() {
    window.dispatchEvent(new Event(DISPLAY_EVENT));
  }

  /** Android system font scale → --fs (styles/base.css); remembered so the next start paints at the right size. */
  function setFontScale(scale) {
    if (!(scale > 0)) return;
    document.documentElement.style.setProperty("--fs", String(scale));
    try {
      localStorage.setItem(FS_KEY, String(scale));
    } catch (e) {
      // ignore
    }
  }

  function onAndroidDisplay(info) {
    android = info || null;
    if (android) setFontScale(android.fontScale);
    changed();
  }

  function onKeyboard(info) {
    keyboard = Math.max(0, Math.round((info && info.keyboardHeight) || 0));
    // The connect / settings pages keep their content above an overlaying keyboard (page.css); the SPA reads display().
    document.documentElement.style.setProperty("--keyboard-inset", (KEYBOARD_OVERLAYS ? keyboard : 0) + "px");
    if (keyboard === 0 && (window.scrollX || window.scrollY)) {
      if (typeof window.scrollTo === "function") window.scrollTo(0, 0);
    }
    changed();
  }

  if (plugins.Keyboard) {
    ["keyboardWillShow", "keyboardDidShow", "keyboardWillHide", "keyboardDidHide"].forEach(function (event) {
      plugins.Keyboard.addListener(event, onKeyboard);
    });
  }
  if (plugins.AgentTeamsDisplay) {
    try {
      setFontScale(Number(localStorage.getItem(FS_KEY)));
    } catch (e) {
      // ignore
    }
    plugins.AgentTeamsDisplay.addListener("change", onAndroidDisplay);
    plugins.AgentTeamsDisplay.get().then(onAndroidDisplay, quiet);
  }

  /** Android's back button and back gesture (@capacitor/app): while subscribed the page decides (web/src/lib/edgeBack.ts). */
  function onBackButton(cb) {
    if (!plugins.App) return quiet;
    var sub = Promise.resolve(plugins.App.addListener("backButton", function () {
      cb();
    }));
    return function () {
      sub.then(function (s) {
        return s && s.remove();
      }).catch(quiet);
    };
  }

  function exitApp() {
    if (plugins.App) plugins.App.exitApp().catch(quiet);
  }

  // Native push notifications (@capacitor/push-notifications + local AgentTeamsPush plugin on iOS).
  var PUSH_REGISTER_TIMEOUT_MS = 15000;
  var latestPushToken = null;
  var tokenListeners = [];
  var registrationWaiters = [];
  var openListeners = [];
  var pendingNotificationUrl = null;

  function normalizePermission(receive) {
    if (receive === "granted") return "granted";
    if (receive === "denied") return "denied";
    return "prompt";
  }

  function buildBundleId() {
    return typeof BUILD.appId === "string" ? BUILD.appId : "";
  }

  function getPushEnv() {
    var fallback = { apnsEnv: "production", bundleId: buildBundleId() };
    var ap = plugins.AgentTeamsPush;
    if (!ap || typeof ap.getEnvironment !== "function") return Promise.resolve(fallback);
    return Promise.resolve(ap.getEnvironment()).then(
      function (res) {
        return {
          apnsEnv: res && res.apnsEnv === "sandbox" ? "sandbox" : "production",
          bundleId: (res && typeof res.bundleId === "string" && res.bundleId) || buildBundleId(),
        };
      },
      function () {
        return fallback;
      },
    );
  }

  function withPushEnv(base, env) {
    var out = Object.assign({}, base, { apnsEnv: env.apnsEnv });
    if (env.bundleId) out.bundleId = env.bundleId;
    return out;
  }

  function safeNotificationUrl(raw) {
    if (typeof raw !== "string" || raw.charAt(0) !== "/") return null;
    var second = raw.charAt(1);
    if (second === "/" || second === "\\") return null;
    if (/[\u0000-\u001f\u007f]/.test(raw)) return null;
    return raw;
  }

  function handlePushRegistration(event) {
    var tok = event && typeof event.value === "string" ? event.value : "";
    if (!tok) return;
    latestPushToken = tok;
    var waiters = registrationWaiters.splice(0, registrationWaiters.length);
    var subs = tokenListeners.slice();
    if (!waiters.length && !subs.length) return;
    getPushEnv().then(function (env) {
      waiters.forEach(function (w) {
        w.resolveToken(tok, env);
      });
      subs.forEach(function (sub) {
        if (sub.active) sub.cb(withPushEnv({ token: tok }, env));
      });
    });
  }

  function handlePushRegistrationError(event) {
    var errMsg = (event && typeof event.error === "string" && event.error) || "Push registration failed";
    var waiters = registrationWaiters.splice(0, registrationWaiters.length);
    waiters.forEach(function (w) {
      w.resolveError(errMsg);
    });
  }

  function handleNotificationAction(event) {
    if (event && event.actionId === "dismiss") return;
    var url = safeNotificationUrl(event && event.notification && event.notification.data && event.notification.data.url);
    if (!url) return;
    if (!openListeners.length) {
      pendingNotificationUrl = url;
      return;
    }
    openListeners.slice().forEach(function (cb) {
      cb(url);
    });
  }

  if (plugins.PushNotifications) {
    if (typeof plugins.PushNotifications.addListener === "function") {
      plugins.PushNotifications.addListener("registration", handlePushRegistration);
      plugins.PushNotifications.addListener("registrationError", handlePushRegistrationError);
      plugins.PushNotifications.addListener("pushNotificationActionPerformed", handleNotificationAction);
    }
    if (typeof plugins.PushNotifications.checkPermissions === "function" && typeof plugins.PushNotifications.register === "function") {
      Promise.resolve(plugins.PushNotifications.checkPermissions())
        .then(function (res) {
          if (res && normalizePermission(res.receive) === "granted") {
            return plugins.PushNotifications.register();
          }
        })
        .catch(quiet);
    }
  }

  function pushStatus() {
    var pn = plugins.PushNotifications;
    if (!pn || typeof pn.checkPermissions !== "function") {
      return Promise.resolve({ supported: false, permission: "denied" });
    }
    return Promise.all([Promise.resolve(pn.checkPermissions()), getPushEnv()]).then(
      function (pair) {
        var perm = normalizePermission(pair[0] && pair[0].receive);
        return withPushEnv({ supported: true, permission: perm }, pair[1]);
      },
      function () {
        return { supported: false, permission: "denied" };
      },
    );
  }

  function waitForPushRegistration(pn) {
    return new Promise(function (resolve) {
      var settled = false;
      var timer = null;
      var waiter = {
        resolveToken: function (tok, env) {
          if (settled) return;
          settled = true;
          if (timer !== null && typeof clearTimeout === "function") clearTimeout(timer);
          resolve(withPushEnv({ permission: "granted", token: tok }, env));
        },
        resolveError: function (errMsg) {
          if (settled) return;
          settled = true;
          if (timer !== null && typeof clearTimeout === "function") clearTimeout(timer);
          resolve({ permission: "granted", error: errMsg });
        },
      };
      registrationWaiters.push(waiter);
      if (typeof setTimeout === "function") {
        timer = setTimeout(function () {
          var idx = registrationWaiters.indexOf(waiter);
          if (idx >= 0) registrationWaiters.splice(idx, 1);
          if (latestPushToken) {
            getPushEnv().then(function (env) {
              waiter.resolveToken(latestPushToken, env);
            });
            return;
          }
          waiter.resolveError("Push registration timed out");
        }, PUSH_REGISTER_TIMEOUT_MS);
      }
      Promise.resolve(pn.register()).catch(function (err) {
        var idx = registrationWaiters.indexOf(waiter);
        if (idx >= 0) registrationWaiters.splice(idx, 1);
        waiter.resolveError((err && err.message) || String(err));
      });
    });
  }

  function requestPushPermission() {
    var pn = plugins.PushNotifications;
    if (!pn || typeof pn.checkPermissions !== "function") {
      return Promise.resolve({ permission: "denied" });
    }
    return Promise.resolve(pn.checkPermissions())
      .then(function (status) {
        var perm = normalizePermission(status && status.receive);
        if (perm === "prompt") {
          return Promise.resolve(pn.requestPermissions()).then(function (next) {
            return normalizePermission(next && next.receive);
          });
        }
        return perm;
      })
      .then(function (perm) {
        if (perm !== "granted") return { permission: "denied" };
        return waitForPushRegistration(pn);
      })
      .catch(function () {
        return { permission: "denied" };
      });
  }

  function onPushToken(cb) {
    if (typeof cb !== "function") return quiet;
    var sub = { cb: cb, active: true };
    tokenListeners.push(sub);
    if (latestPushToken) {
      var cached = latestPushToken;
      getPushEnv().then(function (env) {
        if (sub.active) cb(withPushEnv({ token: cached }, env));
      });
    }
    return function () {
      sub.active = false;
      var idx = tokenListeners.indexOf(sub);
      if (idx >= 0) tokenListeners.splice(idx, 1);
    };
  }

  function onNotificationOpen(cb) {
    if (typeof cb !== "function") return quiet;
    openListeners.push(cb);
    if (pendingNotificationUrl !== null) {
      var pending = pendingNotificationUrl;
      pendingNotificationUrl = null;
      cb(pending);
    }
    return function () {
      var idx = openListeners.indexOf(cb);
      if (idx >= 0) openListeners.splice(idx, 1);
    };
  }

  function syncNotifications(opts) {
    var o = opts || {};
    var pn = plugins.PushNotifications;
    var ap = plugins.AgentTeamsPush;
    var dismissTag = typeof o.dismissTag === "string" && o.dismissTag ? o.dismissTag : "";
    var hasBadge = typeof o.badge === "number" && isFinite(o.badge);
    var badge = hasBadge ? Math.max(0, Math.floor(o.badge)) : null;
    var clearAll = badge === 0;
    var tasks = [];

    if (clearAll && pn && typeof pn.removeAllDeliveredNotifications === "function") {
      tasks.push(Promise.resolve(pn.removeAllDeliveredNotifications()).catch(quiet));
    } else if (dismissTag && pn && typeof pn.getDeliveredNotifications === "function" && typeof pn.removeDeliveredNotifications === "function") {
      tasks.push(
        Promise.resolve(pn.getDeliveredNotifications())
          .then(function (res) {
            var list = res && Array.isArray(res.notifications) ? res.notifications : [];
            var matched = list.filter(function (n) {
              return Boolean(n && n.data && n.data.tag === dismissTag);
            });
            if (matched.length) return pn.removeDeliveredNotifications({ notifications: matched });
          })
          .catch(quiet),
      );
    }

    if (badge !== null && ap && typeof ap.setBadge === "function") {
      tasks.push(Promise.resolve(ap.setBadge({ count: badge })).catch(quiet));
    }

    return Promise.all(tasks).then(quiet);
  }

  // Android in-app updates (local AgentTeamsUpdate plugin, android/.../UpdatePlugin.java; iOS has no such plugin and
  // keeps updates: "store"). The settings page (clients/connect/settings-page.js) drives it like the desktop's
  // automatic updates: 检查更新 starts the download, onUpdateStatus pushes the progress, installUpdate opens the
  // system installer. The SPA hears of a new version from onUpdateAvailable: at start and every 6 hours.
  var updater = plugins.AgentTeamsUpdate;
  var SETTINGS_KEY = "agentTeams.settings";
  var WEB_VERSION_KEY = "agentTeams.webVersion";
  var UPDATE_EVERY_MS = 6 * 60 * 60 * 1000;
  var UNITS = ["B", "KB", "MB", "GB"];
  var updateStatus = { state: "idle" };
  var statusListeners = [];
  var availableListeners = [];
  var announced = null;

  function getSettings() {
    try {
      var s = JSON.parse(localStorage.getItem(SETTINGS_KEY) || "null");
      return Promise.resolve({ autoUpdate: !(s && s.autoUpdate === false) });
    } catch (e) {
      return Promise.resolve({ autoUpdate: true });
    }
  }

  function setSettings(s) {
    try {
      localStorage.setItem(SETTINGS_KEY, JSON.stringify({ autoUpdate: !(s && s.autoUpdate === false) }));
    } catch (e) {
      // ignore
    }
    return Promise.resolve();
  }

  /** 1536 → "1.5 KB" (desktop/src/updateState.ts formatBytes). */
  function formatBytes(n) {
    var v = Math.max(0, n || 0);
    var i = 0;
    for (; v >= 1024 && i < UNITS.length - 1; i++) v /= 1024;
    return (i === 0 || v >= 100 ? Math.round(v) : v.toFixed(1)) + " " + UNITS[i];
  }

  /** The plugin's status (byte counts) → the settings page's ({ progress: { percent, done, total } }). */
  function pageStatus(s) {
    if (!s || !s.state) return { state: "idle" };
    if (s.state !== "downloading") return s;
    var percent = s.total > 0 ? Math.min(100, Math.floor((s.done * 100) / s.total)) : 0;
    return { state: "downloading", version: s.version, progress: { percent: percent, done: formatBytes(s.done), total: formatBytes(s.total) } };
  }

  function setUpdateStatus(s) {
    updateStatus = pageStatus(s);
    statusListeners.slice().forEach(function (cb) {
      cb(updateStatus);
    });
  }

  function errorText(err) {
    return (err && err.message) || String(err);
  }

  function checkForUpdates() {
    return Promise.resolve(updater.check())
      .then(function (r) {
        if (!r.available) return { state: "latest", version: r.current && r.current.version };
        return Promise.resolve(updater.download()).then(function () {
          return { state: "available", version: r.version, downloading: true };
        });
      })
      .catch(function (err) {
        return { state: "error", message: errorText(err) };
      });
  }

  /** Opens the system installer; refused 安装未知应用 keeps the download and says why (needsPermission). */
  function installUpdate() {
    return Promise.resolve(updater.install())
      .then(function (r) {
        if (r && r.installing === false && r.reason === "permission") setUpdateStatus({ state: "downloaded", version: updateStatus.version, needsPermission: true });
      })
      .catch(function (err) {
        setUpdateStatus({ state: "failed", version: updateStatus.version, message: errorText(err) });
      });
  }

  function onUpdateStatus(cb) {
    statusListeners.push(cb);
  }

  /** New versions for the SPA's prompt; one found before the SPA subscribed is replayed. */
  function onUpdateAvailable(cb) {
    if (typeof cb !== "function") return quiet;
    availableListeners.push(cb);
    if (announced) cb({ version: announced });
    return function () {
      var idx = availableListeners.indexOf(cb);
      if (idx >= 0) availableListeners.splice(idx, 1);
    };
  }

  /** A background check (automatic updates on): announces each new version once per page. */
  function checkInBackground() {
    return getSettings()
      .then(function (s) {
        if (!s.autoUpdate) return;
        return Promise.resolve(updater.check()).then(function (r) {
          if (!r.available || r.version === announced) return;
          announced = r.version;
          availableListeners.slice().forEach(function (cb) {
            cb({ version: announced });
          });
        });
      })
      .catch(quiet);
  }

  /** The bundled SPA reports its version (web/src/lib/appVersion.ts) for the settings page, which cannot read it. */
  function setWebVersion(version) {
    try {
      if (typeof version === "string" && version) localStorage.setItem(WEB_VERSION_KEY, version);
    } catch (e) {
      // ignore
    }
  }

  function getInfo() {
    var web = null;
    try {
      web = localStorage.getItem(WEB_VERSION_KEY);
    } catch (e) {
      // ignore
    }
    var base = web ? { version: BUILD.version, webVersion: web } : { version: BUILD.version };
    if (!updater) return Promise.resolve(Object.assign(base, { updates: "store" }));
    return Promise.resolve(updater.status()).then(
      function (s) {
        return Object.assign(base, { updates: "android", status: pageStatus(s) });
      },
      function () {
        return Object.assign(base, { updates: "android" });
      },
    );
  }

  var localPage = /\/(connect|settings|offline)\.html$/.test(location.pathname);
  if (updater) {
    updater.addListener("status", setUpdateStatus);
    if (!localPage) {
      checkInBackground();
      setInterval(checkInBackground, UPDATE_EVERY_MS);
    }
  }

  var updates = updater
    ? { checkForUpdates: checkForUpdates, installUpdate: installUpdate, onUpdateStatus: onUpdateStatus, onUpdateAvailable: onUpdateAvailable, getSettings: getSettings, setSettings: setSettings }
    : {};

  var api = {
    getState: function () {
      var s = server();
      var a = loadAuth(s);
      return Promise.resolve({ server: s, token: a.token, ticket: a.ticket });
    },
    setAuth: function (auth) {
      var a = auth || {};
      saveAuth(server(), a);
      if (typeof a.token !== "string" || !a.token) return syncNotifications({ badge: 0 });
      return Promise.resolve();
    },
    probe: function (origin) {
      var target = S.toOrigin(origin).origin;
      if (!target) return Promise.resolve({ error: "invalid address" });
      if (!plugins.CapacitorHttp) return Promise.resolve({ error: "CapacitorHttp unavailable" });
      return plugins.CapacitorHttp.get({ url: target + "/healthz", responseType: "text", connectTimeout: 10000, readTimeout: 10000 }).then(
        function (res) {
          var body = typeof res.data === "string" ? res.data : JSON.stringify(res.data);
          return { status: res.status, body: String(body).slice(0, 4096), url: res.url || target + "/healthz" };
        },
        function (err) {
          return { error: (err && err.message) || String(err) };
        },
      );
    },
    open: function (origin) {
      var next = S.normalizeState({ server: origin }).server;
      if (!next) return Promise.resolve();
      var previous = server();
      saveServer(next);
      var switched = previous !== next;
      if (switched) {
        saveAuth(null, null);
        forgetPage();
        clearSiteCache();
      }
      var clearCookies = previous && switched && plugins.CapacitorCookies ? Promise.resolve(plugins.CapacitorCookies.clearCookies({ url: previous })).catch(quiet) : Promise.resolve();
      var clearPush = switched ? syncNotifications({ badge: 0 }) : Promise.resolve();
      return Promise.all([clearCookies, clearPush]).then(function () {
        goApp();
      });
    },
    showConnect: function () {
      rememberPage();
      location.replace("/connect.html?switch=1");
    },
    /** Client settings (更新与版本); { check: true } checks for updates right away. */
    showSettings: function (opts) {
      rememberPage();
      location.replace("/settings.html" + (opts && opts.check ? "?check=1" : ""));
    },
    /** Local SPA home for offline retry. */
    homeUrl: function () {
      return server() ? "/" : "/connect.html";
    },
    getInfo: getInfo,
    setWebVersion: setWebVersion,
    setTheme: setTheme,
    haptic: haptic,
    display: display,
    onBackButton: onBackButton,
    exitApp: exitApp,
    pushStatus: pushStatus,
    requestPushPermission: requestPushPermission,
    onPushToken: onPushToken,
    onNotificationOpen: onNotificationOpen,
    syncNotifications: syncNotifications,
  };
  window.agentTeamsHost = Object.freeze(Object.assign(api, updates));

  // The connect / settings / offline pages follow the system appearance (page.css: color-scheme light dark);
  // the SPA calls setTheme itself (web/src/lib/theme.ts).
  if (localPage && typeof window.matchMedia === "function") {
    var darkScheme = window.matchMedia("(prefers-color-scheme: dark)");
    var followScheme = function () {
      setTheme(darkScheme.matches ? "dark" : "light");
    };
    if (darkScheme.addEventListener) darkScheme.addEventListener("change", followScheme);
    followScheme();
  }

  if (!localPage) {
    resumeOnStart();
    if (typeof document.addEventListener === "function") {
      document.addEventListener("visibilitychange", function () {
        if (document.visibilityState === "hidden") rememberPage();
      });
    }
  }

  var onConnectPage = /\/connect\.html$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  if (onConnectPage && !switching && server()) goApp();
})();
