// Screenshot probe for .github/workflows/ios-screens.yml (CI only, never shipped): drives the app through
// connect page → focus → SPA login → focus → blur and paints the viewport numbers on screen.
(function () {
  "use strict";
  var box = document.createElement("pre");
  var safe = document.createElement("div");
  box.style.cssText = "position:fixed;left:8px;bottom:40%;z-index:99999;margin:0;padding:6px;font:11px/1.3 monospace;background:rgba(255,255,0,.85);color:#000;pointer-events:none;white-space:pre";
  safe.style.cssText = "position:fixed;top:0;left:0;width:1px;height:env(safe-area-inset-top);visibility:hidden";
  var phase = "load";
  function paint() {
    var vv = window.visualViewport || {};
    var root = document.documentElement;
    var app = document.getElementById("app");
    var meta = document.querySelector('meta[name="viewport"]');
    box.textContent = [
      "phase " + phase + "  " + location.pathname,
      "scale " + (vv.scale || 0).toFixed(3) + "  offsetTop " + Math.round(vv.offsetTop || 0) + "  offsetLeft " + Math.round(vv.offsetLeft || 0),
      "vv.height " + Math.round(vv.height || 0) + "  innerHeight " + innerHeight + "  scrollY " + Math.round(scrollY),
      "safe-top(env) " + safe.getBoundingClientRect().height + "px  --vv-height " + (root.style.getPropertyValue("--vv-height") || "-"),
      "app " + (app ? Math.round(app.getBoundingClientRect().top) + "+" + Math.round(app.getBoundingClientRect().height) : "-") + "  data-keyboard " + (root.dataset.keyboard === undefined ? "-" : "'" + root.dataset.keyboard + "'"),
      "viewport " + (meta ? meta.content : "-"),
    ].join("\n");
  }
  function step(name, ms, fn) {
    setTimeout(function () { phase = name; if (fn) fn(); }, ms);
  }
  function field() {
    return document.querySelector("#address, input:not([type=checkbox]):not([type=hidden]), textarea");
  }
  window.addEventListener("load", function () {
    document.body.appendChild(box);
    document.body.appendChild(safe);
    if (window.visualViewport) window.visualViewport.addEventListener("resize", paint);
    setInterval(paint, 250);
    if (/connect\.html$/.test(location.pathname)) {
      step("connect-focus", 8000, function () { field().focus(); });
      step("connect-to-spa", 20000, function () {
        localStorage.setItem("agentTeams.server", JSON.stringify({ server: "https://agent.prophey.ai" }));
        location.replace("/login");
      });
      return;
    }
    step("spa-idle", 2000);
    step("spa-focus", 10000, function () { var f = field(); if (f) f.focus(); });
    step("spa-blur", 22000, function () { if (document.activeElement) document.activeElement.blur(); });
    step("done", 32000);
  });
})();
