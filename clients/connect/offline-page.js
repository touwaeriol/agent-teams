// Goes back to the page that failed (?url=, http(s) only) on retry or when the network comes back;
// 切换服务器 asks the shell for the server picker.
(function () {
  "use strict";
  window.AgentTeamsStrings.apply(document);
  var params = new URLSearchParams(location.search);
  var target = params.get("url") || "";
  var ok = /^https?:\/\//i.test(target);
  document.getElementById("detail").textContent = [params.get("error"), ok ? target : ""].filter(Boolean).join(" · ");
  function retry() {
    if (ok) location.replace(target);
  }
  document.getElementById("retry").addEventListener("click", retry);
  document.getElementById("switch").addEventListener("click", function () {
    window.agentTeamsHost.showConnect();
  });
  window.addEventListener("online", retry);
})();
