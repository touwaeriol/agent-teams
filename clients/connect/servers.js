// Server addresses for the desktop and mobile shells. Anyone can run their own Agent Teams, so the
// shells ask which server to open: what the user typed → an origin, whether a /healthz answer comes
// from Agent Teams, and the list of servers used before. Pure. connect.html loads it as a classic
// script (window.AgentTeamsServers); Node (the desktop main process and the tests) requires it.
(function (root, factory) {
  if (typeof module === "object" && module.exports) module.exports = factory();
  else root.AgentTeamsServers = factory();
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var OFFICIAL = "https://agent.prophey.ai";
  var MAX_SERVERS = 8;
  var MAX_LENGTH = 2048;

  function isLoopback(host) {
    return host === "localhost" || host === "[::1]" || /^127\.\d+\.\d+\.\d+$/.test(host);
  }

  /**
   * What the user typed as an origin: `agent.example.com` → `https://agent.example.com`; paths,
   * queries and fragments are dropped (the site lives at the root). `insecure` = plain http to a
   * machine other than this one (passwords travel in clear text, the microphone is unavailable).
   */
  function toOrigin(input) {
    var raw = String(input == null ? "" : input).trim();
    if (!raw) return { error: "empty" };
    if (raw.length > MAX_LENGTH) return { error: "invalid" };
    if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(raw)) raw = "https://" + raw;
    var url;
    try {
      url = new URL(raw);
    } catch (e) {
      return { error: "invalid" };
    }
    if (url.protocol !== "http:" && url.protocol !== "https:") return { error: "scheme" };
    if (url.username || url.password || !url.hostname) return { error: "invalid" };
    return { origin: url.origin, insecure: url.protocol === "http:" && !isLoopback(url.hostname) };
  }

  /** `s` when it is already a bare http(s) origin, else null. */
  function asOrigin(s) {
    if (typeof s !== "string") return null;
    var r = toOrigin(s);
    return r.origin === s ? s : null;
  }

  /** Whether GET <origin>/healthz answered like Agent Teams: 200 and {"ok":true,"version":"…"}. */
  function checkHealth(status, body) {
    if (status !== 200) return { error: "notAgentTeams", status: status };
    var data;
    try {
      data = JSON.parse(body);
    } catch (e) {
      return { error: "notAgentTeams", status: status };
    }
    if (!data || data.ok !== true || typeof data.version !== "string") return { error: "notAgentTeams", status: status };
    return { version: data.version };
  }

  /** A stored state made safe: only bare origins, no duplicates, at most MAX_SERVERS; current is one of them. */
  function normalizeState(raw) {
    var list = raw && Array.isArray(raw.servers) ? raw.servers : [];
    var servers = [];
    for (var i = 0; i < list.length && servers.length < MAX_SERVERS; i++) {
      var o = asOrigin(list[i]);
      if (o && servers.indexOf(o) < 0) servers.push(o);
    }
    var current = raw ? asOrigin(raw.current) : null;
    return { current: current && servers.indexOf(current) >= 0 ? current : null, servers: servers };
  }

  /** `origin` becomes the current server, first in the list. */
  function remember(state, origin) {
    var rest = state.servers.filter(function (s) {
      return s !== origin;
    });
    return { current: origin, servers: [origin].concat(rest).slice(0, MAX_SERVERS) };
  }

  /** `origin` leaves the list (and stops being current). */
  function forget(state, origin) {
    return {
      current: state.current === origin ? null : state.current,
      servers: state.servers.filter(function (s) {
        return s !== origin;
      }),
    };
  }

  return { OFFICIAL: OFFICIAL, MAX_SERVERS: MAX_SERVERS, toOrigin: toOrigin, checkHealth: checkHealth, normalizeState: normalizeState, remember: remember, forget: forget };
});
