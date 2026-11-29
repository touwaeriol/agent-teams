// The server picker. The shell provides window.agentTeamsHost (README.md in this folder):
// getState, probe (GET <origin>/healthz from outside the page, so CORS does not apply), open, save.
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var T = window.AgentTeamsStrings;
  var host = window.agentTeamsHost;
  var $ = function (id) {
    return document.getElementById(id);
  };
  var state = { current: null, servers: [] };
  var busy = false;

  T.apply(document);

  function say(kind, text) {
    $("msg").className = "msg" + (kind ? " " + kind : "");
    $("msg").textContent = text || "";
  }

  var ORIGIN_ERRORS = { empty: "errEmpty", invalid: "errInvalid", scheme: "errScheme" };

  function setBusy(on) {
    busy = on;
    $("submit").disabled = on;
    $("submit").textContent = T.t(on ? "connecting" : "connect");
  }

  /** Checks that `input` is an Agent Teams server and opens it; the error stays on the page otherwise. */
  async function connect(input) {
    if (busy) return;
    var parsed = S.toOrigin(input);
    if (parsed.error) return say("error", T.t(ORIGIN_ERRORS[parsed.error]));
    setBusy(true);
    say(parsed.insecure ? "warn" : "", parsed.insecure ? T.t("warnInsecure") : "");
    try {
      var res = await host.probe(parsed.origin);
      if (res.error) return say("error", T.t("errUnreachable", { detail: res.error }));
      var health = S.checkHealth(res.status, res.body);
      if (health.error) return say("error", T.t("errNotAgentTeams", { status: health.status }));
      // http → https redirects: keep the origin the server answered from.
      var origin = S.toOrigin(res.url).origin || parsed.origin;
      await host.open(S.remember(state, origin));
    } catch (e) {
      say("error", T.t("errUnreachable", { detail: (e && e.message) || String(e) }));
    } finally {
      setBusy(false);
    }
  }

  function item(origin) {
    var li = document.createElement("li");
    var open = document.createElement("button");
    open.type = "button";
    open.className = "open";
    open.textContent = origin.replace(/^https:\/\//, "");
    open.title = origin;
    open.addEventListener("click", function () {
      $("address").value = origin;
      connect(origin);
    });
    li.appendChild(open);
    if (origin === state.current) {
      var tag = document.createElement("span");
      tag.className = "tag";
      tag.textContent = T.t("current");
      li.appendChild(tag);
    }
    var remove = document.createElement("button");
    remove.type = "button";
    remove.className = "remove";
    remove.textContent = "×";
    remove.title = remove.ariaLabel = T.t("remove");
    remove.addEventListener("click", function () {
      state = S.forget(state, origin);
      host.save(state);
      render();
    });
    li.appendChild(remove);
    return li;
  }

  function render() {
    var list = $("list");
    list.textContent = "";
    state.servers.forEach(function (o) {
      list.appendChild(item(o));
    });
    $("recent").hidden = state.servers.length === 0;
    $("backRow").hidden = !state.current;
  }

  $("form").addEventListener("submit", function (e) {
    e.preventDefault();
    connect($("address").value);
  });
  $("official").addEventListener("click", function () {
    $("address").value = S.OFFICIAL;
    connect(S.OFFICIAL);
  });
  $("back").addEventListener("click", function () {
    if (state.current) host.open(state);
  });

  host.getState().then(function (s) {
    state = S.normalizeState(s);
    render();
    $("address").focus();
  });
})();
