// window.agentTeamsHost for the Capacitor shell (clients/connect/README.md). The local pages run at
// capacitor://localhost (iOS) / https://localhost (Android): the chosen servers are kept in this
// origin's localStorage, /healthz is fetched through the native CapacitorHttp plugin (no CORS), and
// "open" navigates the whole WebView to the server, so the site stays same-origin with its API.
// On start the picker forwards straight to the saved server unless the URL says ?switch=1 (the
// site's 切换服务器 button) or the offline page asked for it.
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var KEY = "agentTeams.servers";

  function load() {
    try {
      return S.normalizeState(JSON.parse(localStorage.getItem(KEY) || "null"));
    } catch (e) {
      return { current: null, servers: [] };
    }
  }
  function save(state) {
    var clean = S.normalizeState(state);
    try {
      localStorage.setItem(KEY, JSON.stringify(clean));
    } catch (e) {
      // The choice still holds for this run.
    }
    return clean;
  }
  function go(origin) {
    location.replace(origin + "/");
  }

  window.agentTeamsHost = Object.freeze({
    getState: function () {
      return Promise.resolve(load());
    },
    probe: function (origin) {
      var target = S.toOrigin(origin).origin;
      if (!target) return Promise.resolve({ error: "invalid address" });
      var http = window.Capacitor && window.Capacitor.Plugins && window.Capacitor.Plugins.CapacitorHttp;
      if (!http) return Promise.resolve({ error: "CapacitorHttp unavailable" });
      return http.get({ url: target + "/healthz", responseType: "text", connectTimeout: 10000, readTimeout: 10000 }).then(
        function (res) {
          var body = typeof res.data === "string" ? res.data : JSON.stringify(res.data);
          return { status: res.status, body: String(body).slice(0, 4096), url: res.url || target + "/healthz" };
        },
        function (err) {
          return { error: (err && err.message) || String(err) };
        },
      );
    },
    open: function (state) {
      var clean = save(state);
      if (clean.current) go(clean.current);
      return Promise.resolve();
    },
    save: function (state) {
      save(state);
      return Promise.resolve();
    },
    showConnect: function () {
      location.replace("/index.html?switch=1");
    },
    /** The saved server's home, for the offline page's retry (Capacitor's errorPath passes no URL). */
    homeUrl: function () {
      var current = load().current;
      return current ? current + "/" : "";
    },
  });

  var onPicker = !/offline\.html$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  var current = load().current;
  if (onPicker && !switching && current) go(current);
})();
