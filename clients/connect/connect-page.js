// The server page. With no saved server it connects to the first one; with one saved it changes it:
// the new address must check out first, then the shell replaces the old server (signing out of it and
// clearing its data on this device); a failed check changes nothing. The shell provides
// window.agentTeamsHost (README.md in this folder): getState, probe (GET <origin>/healthz from
// outside the page, so CORS does not apply), open.
(function () {
  "use strict";
  var S = window.AgentTeamsServers;
  var T = window.AgentTeamsStrings;
  var host = window.agentTeamsHost;
  var $ = function (id) {
    return document.getElementById(id);
  };
  var current = null;
  var busy = false;
  var E = S.edition(window.AgentTeamsBuild);

  $("lead").setAttribute("data-t", E.lead);
  $("official").hidden = !E.official;
  Object.assign($("privacy"), E.privacy);
  T.apply(document);

  function say(kind, text) {
    $("msg").className = "msg" + (kind ? " " + kind : "");
    $("msg").textContent = text || "";
  }

  var ORIGIN_ERRORS = { empty: "errEmpty", invalid: "errInvalid", scheme: "errScheme" };
  var submitText = function () {
    return T.t(current ? "changeSubmit" : "connect");
  };

  function setBusy(on) {
    busy = on;
    $("submit").disabled = on;
    $("submit").textContent = on ? T.t("connecting") : submitText();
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
      if (origin === current) return say("warn", T.t("sameServer"));
      await host.open(origin);
    } catch (e) {
      say("error", T.t("errUnreachable", { detail: (e && e.message) || String(e) }));
    } finally {
      setBusy(false);
    }
  }

  /** Change mode: the current server, the sign-out warning and a way back. */
  function showChange() {
    $("title").textContent = T.t("changeTitle");
    $("lead").textContent = T.t("changeLead");
    $("addressLabel").textContent = T.t("newAddressLabel");
    $("currentServer").textContent = current;
    $("submit").textContent = submitText();
    ["currentBox", "changeNote", "cancel", "keepNote"].forEach(function (id) {
      $(id).hidden = false;
    });
  }

  $("form").addEventListener("submit", function (e) {
    e.preventDefault();
    connect($("address").value);
  });
  $("official").addEventListener("click", function () {
    $("address").value = E.official;
    connect(E.official);
  });
  $("cancel").addEventListener("click", function () {
    if (current) host.open(current);
  });

  host.getState().then(function (s) {
    current = S.normalizeState(s).server;
    if (current) showChange();
    $("address").focus();
  });
})();
