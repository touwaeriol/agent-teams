// The page around the demo: 原型 / 说明, device, theme and the states to jump to. The app runs in an iframe filled with
// srcdoc (the server's frame-ancestors refuses app.html as a src from here); they talk by postMessage. A state starts
// the app afresh, so it always looks the same.
(function () {
  "use strict";
  var HOME = "/projects/shop/overview";
  var SCENES = [
    ["menu-running", "右键 · 进行中", 1440],
    ["menu-review", "右键 · 等你验收", 1440],
    ["menu-done", "右键 · 已完成", 1440],
    ["picked", "已选多个", 1440],
    ["confirm", "有没做完的，先确认", 1440],
    ["skipped", "归档完，有跳过的", 1440],
    ["tidy", "一键归档已完成", 1440],
    ["hold", "手机 · 长按多选", 390],
    ["swipe", "手机 · 左滑", 390],
  ];
  var CLOSE = "</" + "script>";
  var HEIGHT = { 390: 844 };
  var $ = function (id) { return document.getElementById(id); };
  var all = function (sel) { return Array.prototype.slice.call(document.querySelectorAll(sel)); };
  var root = document.documentElement, frame = $("frame"), stage = $("stage");
  var phone = window.matchMedia("(max-width: 699px)");
  var hash = new URLSearchParams(location.hash.slice(1));
  var state = { tab: hash.get("tab") || "app", width: Number(hash.get("width")) || 1440, dark: hash.get("dark") === "1", path: hash.get("path") || HOME, scene: hash.get("scene") || "" };

  /** Which kind of device the app was started as (it reads that once, at its start). */
  function device() { return phone.matches ? 0 : state.width; }

  function load() {
    var options = { path: state.path, dark: state.dark, scene: state.scene };
    if (device()) options.width = device();
    var json = JSON.stringify(options).replace(/</g, "\\u003c");
    var base = location.href.split("#")[0].split("?")[0].replace(/[^/]*$/, "");
    frame.srcdoc =
      '<!doctype html><html lang="zh-CN"' + (state.dark ? ' class="dark"' : "") + '><head><meta charset="UTF-8"><base href="' + base + '">' +
      '<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover"><title>Agent Teams</title>' +
      "<script>window.__DESIGN__=" + json + CLOSE +
      '<link rel="stylesheet" href="app.css"></head><body><div id="app"></div><script src="app.js">' + CLOSE + '</body></html>';
  }
  function send(message) {
    message.type = "design:set";
    if (frame.contentWindow) frame.contentWindow.postMessage(message, "*");
  }

  function fit() {
    var w = $("app").clientWidth, h = $("app").clientHeight;
    if (!w || !h) return;
    var full = phone.matches, tall = HEIGHT[state.width], pad = full || !tall ? 0 : 16;
    // A window between a small laptop and 1440 shows the page at its own width instead of a shrunk one.
    var width = full ? w : tall ? state.width : Math.max(1100, Math.min(w, state.width));
    var scale = full ? 1 : Math.min(1, (w - pad * 2) / width, tall ? (h - pad * 2) / tall : 1);
    var height = full ? h : tall || h / scale;
    frame.style.width = width + "px";
    frame.style.height = height + "px";
    frame.style.transform = scale === 1 ? "none" : "scale(" + scale + ")";
    stage.className = tall && !full ? "device" : "";
    stage.style.width = width * scale + "px";
    stage.style.height = height * scale + "px";
    stage.style.left = Math.max(0, (w - width * scale) / 2) + "px";
    stage.style.top = Math.max(0, (h - height * scale) / 2) + "px";
  }

  function paint() {
    root.classList.toggle("dark", state.dark);
    all("[data-tab]").forEach(function (b) { b.setAttribute("aria-selected", String(b.dataset.tab === state.tab)); });
    all("[data-pane]").forEach(function (p) { p.hidden = p.dataset.pane !== state.tab; });
    all("[data-width]").forEach(function (b) { b.setAttribute("aria-pressed", String(Number(b.dataset.width) === state.width)); });
    all("[data-dark]").forEach(function (b) { b.setAttribute("aria-pressed", String(Boolean(b.dataset.dark) === state.dark)); });
    all("[data-scene]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.scene === state.scene)); });
    $("scenes").hidden = state.tab !== "app" && !phone.matches;
    $("widths").hidden = $("reset").hidden = state.tab !== "app" && !phone.matches;
    fit();
  }
  function menu(open) {
    $("bar").classList.toggle("open", open);
    $("scenes").classList.toggle("open", open);
    $("fab").setAttribute("aria-expanded", String(open));
  }
  /** Starts the app again, in this state. */
  function start(scene, width) {
    state.scene = scene;
    state.path = HOME;
    state.tab = "app";
    if (width) state.width = width;
    menu(false);
    paint();
    load();
  }

  SCENES.forEach(function (s) {
    var b = document.createElement("button");
    b.textContent = s[1];
    b.dataset.scene = s[0];
    b.addEventListener("click", function () { start(s[0], s[2]); });
    $("scenes").appendChild(b);
  });
  $("reset").addEventListener("click", function () { start(""); });
  all("[data-tab]").forEach(function (b) { b.addEventListener("click", function () { state.tab = b.dataset.tab; menu(false); paint(); }); });
  all("[data-width]").forEach(function (b) { b.addEventListener("click", function () { if (Number(b.dataset.width) !== state.width) start("", Number(b.dataset.width)); }); });
  all("[data-dark]").forEach(function (b) { b.addEventListener("click", function () { state.dark = Boolean(b.dataset.dark); send({ dark: state.dark }); paint(); }); });
  $("fab").addEventListener("click", function () { menu(!$("bar").classList.contains("open")); });
  window.addEventListener("message", function (e) {
    if (e.source === frame.contentWindow && e.data && e.data.type === "design:path") state.path = e.data.path;
  });
  window.addEventListener("resize", fit);
  phone.addEventListener("change", function () { paint(); load(); });

  $("doc").firstElementChild.innerHTML = window.DOC_HTML || "";
  paint();
  load();
})();
