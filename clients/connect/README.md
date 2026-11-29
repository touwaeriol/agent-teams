# 客户端共用的本地页面

桌面端（`desktop/`，Electron）和手机端（`mobile/`，Capacitor）共用的几页本地页面。客户端不写死站点：谁都可以自己部署 Agent Teams，所以客户端第一次启动先显示“连接到 Agent Teams”，用户填服务器地址，确认是 Agent Teams 之后整个窗口打开那个站点，在站点自己的登录页登录。之后启动直接打开上次的服务器。

网页由服务器自己提供（远程加载），所以永远和那台服务器的接口版本一致；页面和接口同源，cookie、CSRF、SSE、语音 WebSocket 都和浏览器里一样，web/ 和 server/ 不需要为客户端改动。

| 文件 | 内容 |
| --- | --- |
| `connect.html` + `connect-page.js` | 服务器选择页：输入地址、“使用官方服务器”、最近使用的服务器（当前、移除）、返回 |
| `offline.html` + `offline-page.js` | 站点打不开时的提示页：重试、网络恢复自动重试、切换服务器 |
| `servers.js`（+ `servers.d.ts`） | 纯逻辑：输入 → origin（不带协议时补 https://，去掉路径；http 且不是本机时提示不安全）、判断 `/healthz` 的回答是不是 Agent Teams（200 且 `{"ok":true,"version":"…"}`）、最近使用列表（最多 8 个，去重，当前的排第一） |
| `strings.js` | 两页的文字，简体中文 / English / 한국어 / 日本語，按系统语言选 |
| `page.css` | 两页的样式，跟随系统深浅色 |

都是不需要构建的普通脚本（CSP 只允许同目录的脚本和样式）。`servers.js`、`strings.js` 同时能被 Node `require`，测试在 `desktop/src/servers.test.ts`。

## 宿主接口 `window.agentTeamsHost`

页面不直接发请求、不自己存数据，由客户端注入：

| 方法 | 作用 |
| --- | --- |
| `getState()` | 返回 `{ current, servers }`（当前服务器、最近使用列表） |
| `probe(origin)` | 从页面外请求 `<origin>/healthz`（不受 CORS 限制），返回 `{ status, body, url }`（`url` = 跟随重定向后的地址）或 `{ error }` |
| `open(state)` | 保存 `state` 并打开 `state.current` |
| `save(state)` | 只保存（移除某个服务器） |
| `showConnect()` | 打开服务器选择页（离线页的“切换服务器”） |
| `homeUrl()`（可选） | 当前服务器首页；离线页没有 `?url=` 时用它重试（Capacitor 的 errorPath 不带地址） |

宿主保存前要再过一遍 `normalizeState`，只让纯 http(s) origin 进入窗口和权限判断。桌面端的实现在 `desktop/src/preload.ts` + `main.ts`（只对 file:// 本地页面注入，主进程再核对来源）。
