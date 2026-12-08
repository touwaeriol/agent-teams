// The server address for the desktop and mobile shells. Anyone can run their own Agent Teams, so the
// shells ask which server to open and keep exactly one: what the user typed → an origin, and whether
// a /healthz answer comes from Agent Teams. Pure. connect.html loads it as a classic
// script (window.AgentTeamsServers); Node (the desktop main process and the tests) requires it.
(function (root, factory) {
  if (typeof module === "object" && module.exports) module.exports = factory();
  else root.AgentTeamsServers = factory();
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var OFFICIAL = "https://agent.prophey.ai";
  var MAX_LENGTH = 2048;

  // What the local pages offer in each app edition (window.AgentTeamsBuild, mobile/editions.json):
  // the China edition connects to self-hosted servers only, so it never names our hosted server and
  // opens its privacy policy page (build.privacyPage) bundled in the app. Shells without an edition
  // (desktop) are global.
  var EDITIONS = {
    global: function (page) {
      return { official: OFFICIAL, lead: "connectLead", privacy: { href: OFFICIAL + "/" + page, target: "_blank" } };
    },
    cn: function (page) {
      return { official: null, lead: "connectLeadSelfHosted", privacy: { href: page, target: "_self" } };
    },
  };

  /** The local pages' settings for this build (window.AgentTeamsBuild), global when it names no known edition. */
  function edition(build) {
    var make = EDITIONS[build && build.edition] || EDITIONS.global;
    return make((build && build.privacyPage) || "privacy.html");
  }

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

  /** A stored state made safe: the one saved server, as a bare origin, or null. */
  function normalizeState(raw) {
    return { server: raw ? asOrigin(raw.server) : null };
  }

  return { OFFICIAL: OFFICIAL, edition: edition, toOrigin: toOrigin, checkHealth: checkHealth, normalizeState: normalizeState };
});
