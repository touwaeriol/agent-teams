// Texts of the shells' local pages (connect.html, offline.html) in the four languages the site
// speaks, picked from the system language. Classic script: window.AgentTeamsStrings.t(key, vars).
(function (root) {
  "use strict";
  var TEXTS = {
    "zh-CN": {
      connectTitle: "连接到 Agent Teams",
      connectLead: "输入你的 Agent Teams 服务器地址。可以是官方服务器，也可以是自己部署的。",
      addressLabel: "服务器地址",
      connect: "连接",
      connecting: "正在连接…",
      official: "使用官方服务器",
      recent: "最近使用",
      current: "当前",
      remove: "移除",
      back: "返回",
      errEmpty: "请输入服务器地址。",
      errInvalid: "地址格式不对，例如 agent.example.com 或 https://agent.example.com。",
      errScheme: "只支持 http:// 或 https:// 开头的地址。",
      errUnreachable: "连不上这个地址：{detail}",
      errNotAgentTeams: "这个地址不是 Agent Teams 服务器（HTTP {status}）。",
      warnInsecure: "这是 http 地址：密码会以明文传输，语音输入也无法使用。建议给服务器配置 HTTPS。",
      offlineTitle: "无法连接到 Agent Teams",
      offlineLead: "请检查网络连接。网络恢复后会自动重新加载，也可以点下面的按钮重试。",
      retry: "重试",
      switchServer: "切换服务器",
    },
    en: {
      connectTitle: "Connect to Agent Teams",
      connectLead: "Enter the address of your Agent Teams server: the official one or one you run yourself.",
      addressLabel: "Server address",
      connect: "Connect",
      connecting: "Connecting…",
      official: "Use the official server",
      recent: "Recent",
      current: "Current",
      remove: "Remove",
      back: "Back",
      errEmpty: "Enter a server address.",
      errInvalid: "That address doesn't look right. Try agent.example.com or https://agent.example.com.",
      errScheme: "Only addresses starting with http:// or https:// are supported.",
      errUnreachable: "Couldn't reach this address: {detail}",
      errNotAgentTeams: "This address isn't an Agent Teams server (HTTP {status}).",
      warnInsecure: "This is an http address: passwords travel unencrypted and voice input won't work. Set up HTTPS on the server if you can.",
      offlineTitle: "Can't connect to Agent Teams",
      offlineLead: "Check your network connection. The page reloads by itself when the network is back, or retry below.",
      retry: "Retry",
      switchServer: "Switch server",
    },
    ko: {
      connectTitle: "Agent Teams에 연결",
      connectLead: "Agent Teams 서버 주소를 입력하세요. 공식 서버나 직접 운영하는 서버 모두 가능합니다.",
      addressLabel: "서버 주소",
      connect: "연결",
      connecting: "연결 중…",
      official: "공식 서버 사용",
      recent: "최근 사용",
      current: "현재",
      remove: "삭제",
      back: "뒤로",
      errEmpty: "서버 주소를 입력하세요.",
      errInvalid: "주소 형식이 올바르지 않습니다. 예: agent.example.com 또는 https://agent.example.com",
      errScheme: "http:// 또는 https://로 시작하는 주소만 지원합니다.",
      errUnreachable: "이 주소에 연결할 수 없습니다: {detail}",
      errNotAgentTeams: "이 주소는 Agent Teams 서버가 아닙니다 (HTTP {status}).",
      warnInsecure: "http 주소입니다. 비밀번호가 암호화되지 않고 음성 입력을 사용할 수 없습니다. 서버에 HTTPS를 설정하는 것을 권장합니다.",
      offlineTitle: "Agent Teams에 연결할 수 없습니다",
      offlineLead: "네트워크 연결을 확인하세요. 네트워크가 복구되면 자동으로 다시 불러오며, 아래 버튼으로 다시 시도할 수도 있습니다.",
      retry: "다시 시도",
      switchServer: "서버 전환",
    },
    ja: {
      connectTitle: "Agent Teams に接続",
      connectLead: "Agent Teams サーバーのアドレスを入力してください。公式サーバーでも、自分で運用しているサーバーでも構いません。",
      addressLabel: "サーバーアドレス",
      connect: "接続",
      connecting: "接続中…",
      official: "公式サーバーを使う",
      recent: "最近使ったサーバー",
      current: "現在",
      remove: "削除",
      back: "戻る",
      errEmpty: "サーバーアドレスを入力してください。",
      errInvalid: "アドレスの形式が正しくありません。例：agent.example.com または https://agent.example.com",
      errScheme: "http:// または https:// で始まるアドレスのみ対応しています。",
      errUnreachable: "このアドレスに接続できません：{detail}",
      errNotAgentTeams: "このアドレスは Agent Teams サーバーではありません（HTTP {status}）。",
      warnInsecure: "http のアドレスです。パスワードが暗号化されずに送信され、音声入力も使えません。サーバーに HTTPS を設定することをおすすめします。",
      offlineTitle: "Agent Teams に接続できません",
      offlineLead: "ネットワーク接続を確認してください。ネットワークが戻ると自動で再読み込みします。下のボタンで再試行することもできます。",
      retry: "再試行",
      switchServer: "サーバーを切り替え",
    },
  };

  /** The language for a BCP 47 tag: zh* → zh-CN, ko*, ja*, everything else English. */
  function pick(tag) {
    var t = String(tag || "").toLowerCase();
    if (t.indexOf("zh") === 0) return "zh-CN";
    if (t.indexOf("ko") === 0) return "ko";
    if (t.indexOf("ja") === 0) return "ja";
    return "en";
  }

  var lang = pick(root.navigator && root.navigator.language);
  function t(key, vars) {
    var s = TEXTS[lang][key] || TEXTS.en[key] || key;
    return s.replace(/\{(\w+)\}/g, function (_, k) {
      return vars && vars[k] != null ? String(vars[k]) : "";
    });
  }
  /** Fills every [data-t] element's text and sets <html lang>. */
  function apply(doc) {
    doc.documentElement.lang = lang;
    doc.querySelectorAll("[data-t]").forEach(function (el) {
      el.textContent = t(el.getAttribute("data-t"));
    });
  }
  var api = { TEXTS: TEXTS, pick: pick, t: t, apply: apply, lang: lang };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.AgentTeamsStrings = api;
})(typeof self !== "undefined" ? self : this);
