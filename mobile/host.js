// window.agentTeamsHost for the Capacitor shell (clients/connect/README.md). The local pages run at
// capacitor://localhost (iOS) / https://localhost (Android): the one saved server lives in this
// origin's localStorage, /healthz is fetched through the native CapacitorHttp plugin (no CORS), and
// "open" navigates the whole WebView to the server, so the site stays same-origin with its API.
// Changing the server clears the old server's cookies first. New app versions come from the app
// stores, so the settings page only shows the version (build-info.js).
// On start the picker forwards straight to the saved server unless the URL says ?switch=1 (the
// site's 更换服务器) or the offline page asked for it.
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var BUILD = window.AgentTeamsBuild || { version: "0.0.0" };
  var KEY = "agentTeams.server";
  var plugins = (window.Capacitor || {}).Plugins || {};

  var server = function () {
    try {
      return S.normalizeState(JSON.parse(localStorage.getItem(KEY) || "null")).server;
    } catch (e) {
      return null;
    }
  };
  function save(origin) {
    try {
      localStorage.setItem(KEY, JSON.stringify({ server: origin }));
    } catch (e) {
      // The choice still holds for this run.
    }
  }
  function go(origin) {
    location.replace(origin + "/");
  }

  window.agentTeamsHost = Object.freeze({
    getState: function () {
      return Promise.resolve({ server: server() });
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
      save(next);
      var clear = previous && previous !== next && plugins.CapacitorCookies ? plugins.CapacitorCookies.clearCookies({ url: previous }) : Promise.resolve();
      return clear.catch(function () {}).then(function () {
        go(next);
      });
    },
    showConnect: function () {
      location.replace("/index.html?switch=1");
    },
    /** The saved server's home, for the offline page's retry (Capacitor's errorPath passes no URL). */
    homeUrl: function () {
      var s = server();
      return s ? s + "/" : "";
    },
    getInfo: function () {
      return Promise.resolve({ version: BUILD.version, updates: "store" });
    },
  });

  var onPicker = /\/(index\.html)?$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  var current = server();
  if (onPicker && !switching && current) go(current);
})();
