// Client settings: the one server (and 更换服务器), the shell's version, the
// automatic-update switch and a manual check. What the shell can do about updates comes from
// host.getInfo().updates: "auto" (downloads and installs itself), "notify" (says there is a new
// version and links to it), "store" (the app store updates it) or "none" (development build).
// ?check=1 checks right away (the desktop menu's 检查更新…, the mobile daily check).
(function () {
  "use strict";
  var T = window.AgentTeamsStrings;
  var host = window.agentTeamsHost;
  var $ = function (id) {
    return document.getElementById(id);
  };
  var server = null;
  var downloadUrl = "";

  T.apply(document);

  function say(kind, text) {
    $("msg").className = "msg" + (kind ? " " + kind : "");
    $("msg").textContent = text || "";
  }

  var RESULTS = {
    latest: function () {
      say("", T.t("upToDate"));
    },
    available: function (r) {
      var key = r.downloaded ? "updateReady" : r.downloading ? "updateDownloading" : "updateAvailable";
      say("warn", T.t(key, { version: r.version }));
      downloadUrl = r.downloading || r.downloaded ? "" : r.url || "";
      $("download").hidden = !downloadUrl;
      $("restart").hidden = !r.downloaded;
    },
    error: function (r) {
      say("error", T.t("updateFailed", { detail: r.message || "" }));
    },
  };

  async function check() {
    $("check").disabled = true;
    $("download").hidden = true;
    say("", T.t("checking"));
    try {
      var r = await host.checkForUpdates();
      (RESULTS[r.state] || RESULTS.error)(r);
    } catch (e) {
      RESULTS.error({ message: (e && e.message) || String(e) });
    } finally {
      $("check").disabled = false;
    }
  }

  var HINTS = { auto: "autoUpdateHintAuto", notify: "autoUpdateHintNotify", store: "storeUpdates", none: "noUpdates" };

  async function init() {
    var info = await host.getInfo();
    server = window.AgentTeamsServers.normalizeState(await host.getState()).server;
    $("server").textContent = server || T.t("notConnected");
    $("version").textContent = T.t("version", { version: info.version });
    $("hint").textContent = T.t(HINTS[info.updates] || "noUpdates");
    var checks = info.updates === "auto" || info.updates === "notify";
    $("check").hidden = !checks;
    $("autoRow").hidden = !checks;
    if (!checks) return;
    $("auto").checked = (await host.getSettings()).autoUpdate !== false;
    if (new URLSearchParams(location.search).has("check")) check();
  }

  $("back").addEventListener("click", function () {
    if (server) host.open(server);
    else host.showConnect();
  });
  $("change").addEventListener("click", function () {
    host.showConnect();
  });
  $("check").addEventListener("click", check);
  $("download").addEventListener("click", function () {
    if (downloadUrl) host.openExternal(downloadUrl);
  });
  $("restart").addEventListener("click", function () {
    host.installUpdate();
  });
  $("auto").addEventListener("change", function () {
    host.setSettings({ autoUpdate: $("auto").checked });
  });

  init();
})();
