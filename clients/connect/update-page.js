// "A new version is out" (Android builds installed from our download page): download it in the
// system browser, be reminded on the next daily check, or skip this version. Each choice then goes
// on to the saved server. The shell saved the release before opening this page (host.pendingUpdate).
(function () {
  "use strict";
  var T = window.AgentTeamsStrings;
  var host = window.agentTeamsHost;
  var $ = function (id) {
    return document.getElementById(id);
  };
  var update = null;

  T.apply(document);

  Promise.all([host.pendingUpdate(), host.getInfo()]).then(function (r) {
    update = r[0];
    if (!update) return host.later();
    $("title").textContent = T.t("updateAvailable", { version: update.version });
    $("current").textContent = T.t("version", { version: r[1].version });
    $("notes").textContent = update.notes || "";
    $("notes").hidden = !update.notes;
  });

  $("download").addEventListener("click", function () {
    if (update && update.url) host.openExternal(update.url);
  });
  $("later").addEventListener("click", function () {
    host.later();
  });
  $("skip").addEventListener("click", function () {
    if (update) host.skipVersion(update.version).then(host.later);
  });
})();
