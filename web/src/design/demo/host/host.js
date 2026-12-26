// The page around the demo: tabs, device width, theme and the list of pages. The app runs in an iframe filled with
// srcdoc (the server's frame-ancestors refuses app.html as a src from here); they talk by postMessage.
(function () {
  "use strict";
  var PAGES = [
    ["项目首页", "/projects/p1/overview"],
    ["确认里程碑", "/projects/p2/overview"],
    ["老项目首页", "/projects/p3/overview"],
    ["统筹", "/projects/p1"],
    ["任务", "/projects/p1/threads/12"],
    ["收件箱", "/inbox"],
    ["观察员", "/projects/p1/observer"],
    ["项目设置", "/projects/p1/settings/general"],
    ["流程编辑器", "/settings/workflows"],
    ["新建项目", "/projects/new"],
    ["项目列表", "/projects"],
    ["通知设置", "/settings/notifications"],
  ];
  var CLOSE = "</" + "script>";
  var HEIGHT = { 834: 1112, 390: 844 };
  var $ = function (id) { return document.getElementById(id); };
  var all = function (sel) { return Array.prototype.slice.call(document.querySelectorAll(sel)); };
  var root = document.documentElement, frame = $("frame"), stage = $("stage"), jump = $("jump");
  var phone = window.matchMedia("(max-width: 699px)");
  var hash = new URLSearchParams(location.hash.slice(1));
  var state = { tab: hash.get("tab") || "app", width: Number(hash.get("width")) || 1440, dark: hash.get("dark") === "1", path: hash.get("path") || PAGES[0][1] };

  /** Which kind of device the app was started as (it reads that once, at its start). */
  function device() { return phone.matches ? 0 : state.width; }

  function load() {
    var options = { path: state.path, dark: state.dark };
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
    var width = full ? w : state.width;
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
    $("tools").hidden = state.tab !== "app" && !phone.matches;
    var at = state.path.split("?")[0].replace(/\/settings$/, "/settings/general").replace(/(\/projects\/p1\/threads)\/.+$/, "$1/12");
    var known = PAGES.some(function (p) { return p[1] === at; });
    jump.options[0].hidden = known;
    jump.value = known ? at : "";
    fit();
  }
  function menu(open) {
    $("bar").classList.toggle("open", open);
    $("fab").setAttribute("aria-expanded", String(open));
  }

  PAGES.unshift(["其他页面", ""]);
  PAGES.forEach(function (p) { el("option", p[0], jump).value = p[1]; });
  jump.addEventListener("change", function () {
    if (!jump.value) return;
    state.tab = "app";
    state.path = jump.value;
    send({ path: state.path });
    menu(false);
    paint();
  });
  all("[data-tab]").forEach(function (b) { b.addEventListener("click", function () { state.tab = b.dataset.tab; menu(false); paint(); }); });
  all("[data-width]").forEach(function (b) {
    b.addEventListener("click", function () {
      if (Number(b.dataset.width) === state.width) return;
      state.width = Number(b.dataset.width);
      paint();
      load();
    });
  });
  all("[data-dark]").forEach(function (b) { b.addEventListener("click", function () { state.dark = Boolean(b.dataset.dark); send({ dark: state.dark }); paint(); }); });
  $("fab").addEventListener("click", function () { menu(!$("bar").classList.contains("open")); });
  window.addEventListener("message", function (e) {
    if (e.source !== frame.contentWindow || !e.data || e.data.type !== "design:path") return;
    state.path = e.data.path;
    paint();
  });
  window.addEventListener("resize", fit);
  phone.addEventListener("change", function () { paint(); load(); });

  function el(tag, text, parent) {
    var n = document.createElement(tag);
    if (text) n.textContent = text;
    parent.appendChild(n);
    return n;
  }
  /** One comparison full size, with 现在 / 改后 in place, so the eye stays where it is. */
  function zoom(c, after) {
    var box = el("div", "", document.body);
    box.id = "zoom";
    box.setAttribute("role", "dialog");
    box.setAttribute("aria-label", c.title);
    var top = el("div", "", box), pic = el("div", "", box);
    top.className = "top";
    pic.className = "pic";
    el("span", c.title, top);
    var seg = el("div", "", top), img = el("img", "", pic);
    seg.className = "seg";
    if (c.phone) img.className = "phone";
    var both = [["现在", c.before], ["改后", c.after]].map(function (x) {
      var b = el("button", x[0], seg);
      b.addEventListener("click", function () { show(b, x); });
      return [b, x];
    });
    function show(b, x) {
      img.src = x[1];
      img.alt = c.title + "：" + x[0];
      both.forEach(function (y) { y[0].setAttribute("aria-pressed", String(y[0] === b)); });
    }
    var close = el("button", "×", top);
    close.className = "close";
    close.setAttribute("aria-label", "关闭");
    function end() { box.remove(); document.removeEventListener("keydown", onKey); }
    function onKey(e) { if (e.key === "Escape") end(); }
    close.addEventListener("click", end);
    pic.addEventListener("click", function (e) { if (e.target === pic) end(); });
    document.addEventListener("keydown", onKey);
    show(both[after ? 1 : 0][0], both[after ? 1 : 0][1]);
    close.focus();
  }
  function compare() {
    var box = $("compare"), list = window.COMPARE || [];
    if (!list.length) return void (el("p", "对比还没有放上来", box).className = "empty");
    var wrap = el("div", "", box);
    wrap.className = "wrap";
    list.forEach(function (c) {
      var pair = el("div", "", wrap);
      pair.className = c.phone ? "pair phone" : "pair";
      el("h2", c.title, pair);
      if (c.note) el("p", c.note, pair);
      var two = el("div", "", pair);
      two.className = "two";
      [["现在", c.before], ["改后", c.after]].forEach(function (x) {
        if (!x[1]) return;
        var f = el("figure", "", two);
        el("figcaption", x[0], f);
        var img = el("img", "", f);
        img.loading = "lazy";
        img.alt = c.title + "：" + x[0];
        img.src = x[1];
        img.tabIndex = 0;
        img.setAttribute("role", "button");
        img.addEventListener("click", function () { zoom(c, x[1] === c.after); });
        img.addEventListener("keydown", function (e) { if (e.key === "Enter") zoom(c, x[1] === c.after); });
      });
    });
  }
  function doc() {
    var box = $("doc").firstElementChild;
    if (window.DOC_HTML) box.innerHTML = window.DOC_HTML;
    else el("p", "设计说明还没有放上来", box).className = "empty";
  }

  compare();
  doc();
  paint();
  load();
})();
