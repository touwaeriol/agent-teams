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
  });

  var onConnectPage = /\/connect\.html$/.test(location.pathname);
  var switching = new URLSearchParams(location.search).has("switch");
  if (onConnectPage && !switching && server()) goApp();
})();
