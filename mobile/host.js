// window.agentTeamsHost for the Capacitor shell (clients/connect/README.md). The local pages run at
// capacitor://localhost (iOS) / https://localhost (Android): the one saved server and the client
// settings live in this origin's localStorage, /healthz and the releases list are fetched through the
// native CapacitorHttp plugin (no CORS), and "open" navigates the whole WebView to the server, so the
// site stays same-origin with its API. Changing the server clears the old server's cookies first.
// On start the picker forwards straight to the saved server unless the URL says ?switch=1 (the
// site's 更换服务器) or the offline page asked for it; once a day it first looks for a new version
// (Android builds installed from our download page only: build-info.js says channel "direct").
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var U = window.AgentTeamsUpdates;
  var BUILD = window.AgentTeamsBuild || { version: "0.0.0", channel: "store" };
  var KEY = "agentTeams.server";
  var SETTINGS_KEY = "agentTeams.settings";
  var UPDATE_KEY = "agentTeams.update";
  var STARTUP_CHECK_MS = 4000;
  var cap = window.Capacitor || {};
  var plugins = cap.Plugins || {};

  function read(key, fallback) {
    try {
      return JSON.parse(localStorage.getItem(key) || "null") || fallback;
    } catch (e) {
      return fallback;
    }
  }
  function write(key, value) {
    try {
      localStorage.setItem(key, JSON.stringify(value));
    } catch (e) {
      // The choice still holds for this run.
    }
  }
  var server = function () {
    return S.normalizeState(read(KEY, null)).server;
  };
  var settings = function () {
    var s = read(SETTINGS_KEY, {});
    return { autoUpdate: s.autoUpdate !== false, skipped: typeof s.skipped === "string" ? s.skipped : "", lastCheck: Number(s.lastCheck) || 0 };
  };
  function setSettings(patch) {
    var next = settings();
    Object.keys(patch).forEach(function (k) {
      next[k] = patch[k];
    });
    write(SETTINGS_KEY, next);
  }
  function go(origin) {
    location.replace(origin + "/");
  }

  /** "notify" (Android build from our download page), "store" (app stores, iOS) or "none" (development). */
  function updates() {
    if (BUILD.channel === "dev") return "none";
    return cap.getPlatform && cap.getPlatform() === "android" && BUILD.channel === "direct" ? "notify" : "store";
  }

  function get(url, timeout) {
    if (!plugins.CapacitorHttp) return Promise.reject(new Error("CapacitorHttp unavailable"));
    return plugins.CapacitorHttp.get({ url: url, responseType: "text", connectTimeout: timeout, readTimeout: timeout });
  }

  /** The newest Android release against this build: { state: "latest" | "available", version, url, notes }. */
  function checkForUpdates(timeout) {
    return get(U.RELEASES_API, timeout || 10000).then(function (res) {
      var list = typeof res.data === "string" ? JSON.parse(res.data) : res.data;
      setSettings({ lastCheck: Date.now() });
      return U.result(BUILD.version, U.newestRelease(list, "mobile-v", ".apk"));
    });
  }

  window.agentTeamsHost = Object.freeze({
    getState: function () {
      return Promise.resolve({ server: server() });
    },
    probe: function (origin) {
      var target = S.toOrigin(origin).origin;
      if (!target) return Promise.resolve({ error: "invalid address" });
      return get(target + "/healthz", 10000).then(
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
      write(KEY, { server: next });
      var clear = previous && previous !== next && plugins.CapacitorCookies ? plugins.CapacitorCookies.clearCookies({ url: previous }) : Promise.resolve();
      return clear.catch(function () {}).then(function () {
        go(next);
      });
    },
    showConnect: function () {
      location.replace("/index.html?switch=1");
    },
    showSettings: function () {
      location.replace("/settings.html");
    },
    /** The saved server's home, for the offline page's retry (Capacitor's errorPath passes no URL). */
    homeUrl: function () {
      var s = server();
      return s ? s + "/" : "";
    },
    getInfo: function () {
      return Promise.resolve({ version: BUILD.version, updates: updates() });
    },
    getSettings: function () {
      return Promise.resolve({ autoUpdate: settings().autoUpdate });
    },
    setSettings: function (s) {
      setSettings({ autoUpdate: s && s.autoUpdate !== false });
      return Promise.resolve();
    },
    checkForUpdates: function () {
      return checkForUpdates().catch(function (e) {
        return { state: "error", message: (e && e.message) || String(e) };
      });
    },
    /** The release the update page offers (saved by the startup check). */
    pendingUpdate: function () {
      return Promise.resolve(read(UPDATE_KEY, null));
    },
    skipVersion: function (version) {
      setSettings({ skipped: String(version || "") });
      return Promise.resolve();
    },
    /** Leaves the update page: the saved server, or the picker when there is none. */
    later: function () {
      var s = server();
      if (s) go(s);
      else location.replace("/index.html?switch=1");
      return Promise.resolve();
    },
    openExternal: function (url) {
      if (!/^https:\/\//i.test(String(url))) return Promise.resolve();
      if (plugins.Browser) return plugins.Browser.open({ url: url });
      window.open(url, "_blank");
      return Promise.resolve();
    },
  });

  /** On start: the daily update check (when due and on), then the saved server. */
  function start(current) {
    var s = settings();
    if (updates() !== "notify" || !s.autoUpdate || !U.due(s.lastCheck, Date.now())) return go(current);
    checkForUpdates(STARTUP_CHECK_MS).then(
      function (r) {
        if (r.state !== "available" || r.version === s.skipped) return go(current);
        write(UPDATE_KEY, r);
        location.replace("/update.html");
      },
      function () {
        go(current);
      },
    );
  }

  var onPicker = /\/(index\.html)?$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  var current = server();
  if (onPicker && !switching && current) start(current);
})();
