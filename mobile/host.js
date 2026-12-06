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

  function goApp() {
    location.replace("/");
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
    var quiet = function () {};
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
    if (plugins.SystemBars) plugins.SystemBars.setStyle({ style: theme === "dark" ? "DARK" : "LIGHT" }).catch(function () {});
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
    plugins.AgentTeamsDisplay.get().then(onAndroidDisplay, function () {});
  }

  /** Android's back button and back gesture (@capacitor/app): while subscribed the page decides (web/src/lib/edgeBack.ts). */
  function onBackButton(cb) {
    if (!plugins.App) return function () {};
    var sub = Promise.resolve(plugins.App.addListener("backButton", function () {
      cb();
    }));
    return function () {
      sub.then(function (s) {
        return s && s.remove();
      }).catch(function () {});
    };
  }

  function exitApp() {
    if (plugins.App) plugins.App.exitApp().catch(function () {});
  }

  window.agentTeamsHost = Object.freeze({
    getState: function () {
      var s = server();
      var a = loadAuth(s);
      return Promise.resolve({ server: s, token: a.token, ticket: a.ticket });
    },
    setAuth: function (auth) {
      saveAuth(server(), auth || {});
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
      if (previous !== next) {
        saveAuth(null, null);
        clearSiteCache();
      }
      var clear = previous && previous !== next && plugins.CapacitorCookies ? plugins.CapacitorCookies.clearCookies({ url: previous }) : Promise.resolve();
      return clear.catch(function () {}).then(function () {
        goApp();
      });
    },
    showConnect: function () {
      location.replace("/connect.html?switch=1");
    },
    showSettings: function () {
      location.replace("/settings.html");
    },
    /** Local SPA home for offline retry. */
    homeUrl: function () {
      return server() ? "/" : "/connect.html";
    },
    getInfo: function () {
      return Promise.resolve({ version: BUILD.version, updates: "store" });
    },
    setTheme: setTheme,
    haptic: haptic,
    display: display,
    onBackButton: onBackButton,
    exitApp: exitApp,
  });

  // The connect / settings / offline pages follow the system appearance (page.css: color-scheme light dark);
  // the SPA calls setTheme itself (web/src/lib/theme.ts).
  if (/\/(connect|settings|offline)\.html$/.test(location.pathname) && typeof window.matchMedia === "function") {
    var darkScheme = window.matchMedia("(prefers-color-scheme: dark)");
    var followScheme = function () {
      setTheme(darkScheme.matches ? "dark" : "light");
    };
    if (darkScheme.addEventListener) darkScheme.addEventListener("change", followScheme);
    followScheme();
  }

  var onConnectPage = /\/connect\.html$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  if (onConnectPage && !switching && server()) goApp();
})();
