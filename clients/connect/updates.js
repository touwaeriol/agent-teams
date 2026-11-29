// Update checks for the shells that look up releases themselves (the mobile shell; the desktop
// shell uses electron-updater): compare versions and pick the newest release of one client from
// the GitHub releases API. Pure; classic script (window.AgentTeamsUpdates) and Node require.
(function (root, factory) {
  if (typeof module === "object" && module.exports) module.exports = factory();
  else root.AgentTeamsUpdates = factory();
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var RELEASES_API = "https://api.github.com/repos/touwaeriol/agent-teams/releases?per_page=50";
  var DAY = 24 * 60 * 60 * 1000;

  /** "1.2.3" → [1, 2, 3]; null for anything else (a leading "v" is fine). */
  function parse(v) {
    var m = /^v?(\d+)\.(\d+)\.(\d+)$/.exec(String(v || "").trim());
    return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null;
  }

  /** > 0 when a is newer than b, 0 when equal, < 0 when older; unparsable versions count as oldest. */
  function compare(a, b) {
    var x = parse(a);
    var y = parse(b);
    if (!x || !y) return (x ? 1 : 0) - (y ? 1 : 0);
    for (var i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] - y[i];
    return 0;
  }

  /**
   * The newest published release tagged <prefix><version> (e.g. mobile-v0.2.0) in a GitHub releases
   * list: { version, page, asset, notes } where asset is the download URL of the first file ending in
   * assetSuffix (e.g. ".apk"), or "" when there is none. Null when nothing matches.
   */
  function newestRelease(releases, prefix, assetSuffix) {
    var best = null;
    (Array.isArray(releases) ? releases : []).forEach(function (r) {
      if (!r || r.draft || r.prerelease || typeof r.tag_name !== "string" || r.tag_name.indexOf(prefix) !== 0) return;
      var version = r.tag_name.slice(prefix.length);
      if (!parse(version) || (best && compare(version, best.version) <= 0)) return;
      var asset = (r.assets || []).filter(function (a) {
        return a && typeof a.name === "string" && assetSuffix && a.name.slice(-assetSuffix.length) === assetSuffix;
      })[0];
      best = { version: version, page: String(r.html_url || ""), asset: asset ? String(asset.browser_download_url || "") : "", notes: String(r.body || "").slice(0, 2000) };
    });
    return best;
  }

  /** The check result: latest, or available with the link to open and the release notes. */
  function result(current, release) {
    if (!release || compare(release.version, current) <= 0) return { state: "latest", version: current };
    return { state: "available", version: release.version, url: release.asset || release.page, notes: release.notes || "" };
  }

  /** Whether an automatic check is due (at most once a day). */
  function due(lastCheck, now) {
    return !(lastCheck > 0) || now - lastCheck >= DAY;
  }

  return { RELEASES_API: RELEASES_API, parse: parse, compare: compare, newestRelease: newestRelease, result: result, due: due };
});
