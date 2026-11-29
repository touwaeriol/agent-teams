// Goes back to the page that failed (?url=, http(s) only; else the shell's saved server, for shells
// that pass no URL) on retry or when the network comes back; 切换服务器 asks the shell for the picker.
(function () {
  "use strict";
  window.AgentTeamsStrings.apply(document);
  var params = new URLSearchParams(location.search);
  var host = window.agentTeamsHost;
  var target = params.get("url") || (host && host.homeUrl ? host.homeUrl() : "");
  var ok = /^https?:\/\//i.test(target);
  document.getElementById("detail").textContent = [params.get("error"), ok ? target : ""].filter(Boolean).join(" · ");
  function retry() {
    if (ok) location.replace(target);
  }
  document.getElementById("retry").addEventListener("click", retry);
  document.getElementById("switch").addEventListener("click", function () {
    host.showConnect();
  });
  window.addEventListener("online", retry);
})();
