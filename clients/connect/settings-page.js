// Client settings: the one server (and 更换服务器), the shell's version, the
// automatic-update switch and a manual check. What the shell can do about updates comes from
// host.getInfo().updates: "auto" (downloads and installs itself), "notify" (says there is a new
// version and links to it), "android" (the Android app: downloads the APK, then the system installer), "store"
// (the app store updates it) or "none" (development build).
// ?check=1 checks right away (the site's 检查更新 in the mobile app; the desktop menu's 检查更新… answers in a dialog). With "auto" the desktop pushes the
// background download (host.onUpdateStatus): progress, then 立即重启更新, or the error and 重试; "android"
// does the same after 检查更新, ending in 立即安装.
(function () {
  "use strict";
  var T = window.AgentTeamsStrings;
  var host = window.agentTeamsHost;
  var $ = function (id) {
    return document.getElementById(id);
  };
  var server = null;
  var downloadUrl = "";
  // What a downloaded update says and its button: the desktop restarts, Android opens the system installer.
  var READY = { restart: "restartNow", ready: "updateReady" };
  var READY_BY_MODE = { android: { restart: "installNow", ready: "updateReadyInstall" } };
  var ready = READY;

  Object.assign($("privacy"), window.AgentTeamsServers.edition(window.AgentTeamsBuild).privacy);
  T.apply(document);

  function say(kind, text) {
    $("msg").className = "msg" + (kind ? " " + kind : "");
    $("msg").textContent = text || "";
  }

  /** Shows the progress bar, 立即重启更新 or 重试 for one download status (the others hidden). */
  function show(parts) {
    $("progress").hidden = !parts.progress;
    $("restart").hidden = !parts.restart;
    $("retry").hidden = !parts.retry;
  }

  var status = { state: "idle" };
  var STATUS = {
    idle: function () {
      show({});
    },
    downloading: function (s) {
      var p = s.progress;
      say("warn", T.t("updateDownloading", { version: s.version }));
      $("bar").value = p ? p.percent : 0;
      $("progressText").textContent = p ? [T.t("downloadProgress", p)].concat(p.speed ? [p.speed] : []).join(" · ") : "";
      show({ progress: true });
    },
    downloaded: function (s) {
      say("warn", T.t(s.needsPermission ? "installPermissionNeeded" : ready.ready, { version: s.version }));
      show({ restart: true });
    },
    failed: function (s) {
      say("error", T.t("downloadFailed", { version: s.version, detail: s.message || "" }));
      show({ retry: true });
    },
  };
  function render(s) {
    status = s && STATUS[s.state] ? s : { state: "idle" };
    STATUS[status.state](status);
  }

  var RESULTS = {
    latest: function () {
      say("", T.t("upToDate"));
    },
    available: function (r) {
      // A build that installs follows the download itself (render); else link to the release page.
      if (r.downloading || r.downloaded) return render(status);
      say("warn", T.t("updateAvailable", { version: r.version }));
      downloadUrl = r.url || "";
      $("download").hidden = !downloadUrl;
    },
    error: function (r) {
      say("error", T.t("updateFailed", { detail: r.message || "" }));
    },
  };

  async function check() {
    $("check").disabled = true;
    $("download").hidden = true;
    show({});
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

  var HINTS = { auto: "autoUpdateHintAuto", notify: "autoUpdateHintNotify", android: "autoUpdateHintAndroid", store: "storeUpdates", none: "noUpdates" };
  var CHECKS = { auto: true, notify: true, android: true };

  async function init() {
    var info = await host.getInfo();
    server = window.AgentTeamsServers.normalizeState(await host.getState()).server;
    $("server").textContent = server || T.t("notConnected");
    $("version").textContent = [T.t("version", { version: info.version })].concat(info.webVersion ? [T.t("webVersion", { version: info.webVersion })] : []).join(" · ");
    $("hint").textContent = T.t(HINTS[info.updates] || "noUpdates");
    ready = READY_BY_MODE[info.updates] || READY;
    $("restart").textContent = T.t(ready.restart);
    var checks = !!CHECKS[info.updates];
    $("check").hidden = !checks;
    $("autoRow").hidden = !checks;
    if (!checks) return;
    if (host.onUpdateStatus) host.onUpdateStatus(render);
    if (info.status && info.status.state !== "idle") render(info.status);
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
  $("retry").addEventListener("click", check);
  $("auto").addEventListener("change", function () {
    host.setSettings({ autoUpdate: $("auto").checked });
  });

  init();
})();
