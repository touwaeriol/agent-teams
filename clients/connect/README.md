# 客户端共用的本地页面

桌面端（`desktop/`，Electron）和手机端（`mobile/`，Capacitor）共用的几页本地页面。客户端不写死站点：谁都可以自己部署 Agent Teams，所以客户端第一次启动先显示“连接到 Agent Teams”，用户填服务器地址，确认是 Agent Teams 之后整个窗口打开那个站点，在站点自己的登录页登录。客户端同时只保存一个服务器，之后启动直接打开它；要换就在客户端设置、站点“我的”页或离线页点“更换服务器”：新地址校验通过才替换，并退出旧服务器的登录、清掉它在这台设备上的数据，校验不通过什么都不变。

网页由服务器自己提供（远程加载），所以永远和那台服务器的接口版本一致；页面和接口同源，cookie、CSRF、SSE、语音 WebSocket 都和浏览器里一样，web/ 和 server/ 不需要为客户端改动。

| 文件 | 内容 |
| --- | --- |
| `connect.html` + `connect-page.js` | 服务器页：没有服务器时连接；已有时是“更换服务器”（当前地址、退出登录提醒、校验并更换、取消） |
| `settings.html` + `settings-page.js` | 客户端设置：当前服务器（更换服务器）、版本、自动更新开关、检查更新、下载新版本 / 立即重启 |
| `update.html` + `update-page.js` | 手机直装版每天检查到新版本时的提示：立即下载并安装 / 稍后提醒 / 跳过这个版本 |
| `offline.html` + `offline-page.js` | 站点打不开时的提示页：重试、网络恢复自动重试、更换服务器 |
| `servers.js`（+ `servers.d.ts`） | 纯逻辑：输入 → origin（不带协议时补 https://，去掉路径；http 且不是本机时提示不安全）、判断 `/healthz` 的回答是不是 Agent Teams（200 且 `{"ok":true,"version":"…"}`）、保存的服务器只留纯 origin |
| `updates.js` | 纯逻辑：版本比较、从 GitHub Releases 列表里挑某个客户端（tag 前缀，如 `mobile-v`）的最新正式版和安装包、每天最多自动检查一次（手机端用；桌面端用 electron-updater） |
| `strings.js` | 两页的文字，简体中文 / English / 한국어 / 日本語，按系统语言选 |
| `page.css` | 两页的样式，跟随系统深浅色 |

都是不需要构建的普通脚本（CSP 只允许同目录的脚本和样式）。`servers.js`、`strings.js` 同时能被 Node `require`，测试在 `desktop/src/servers.test.ts`。

## 宿主接口 `window.agentTeamsHost`

页面不直接发请求、不自己存数据，由客户端注入：

| 方法 | 作用 |
| --- | --- |
| `getState()` | 返回 `{ server }`（保存的服务器，没有时 null） |
| `probe(origin)` | 从页面外请求 `<origin>/healthz`（不受 CORS 限制），返回 `{ status, body, url }`（`url` = 跟随重定向后的地址）或 `{ error }` |
| `open(origin)` | 保存为唯一的服务器并打开；换了服务器时先清掉旧服务器的 cookie 和缓存 |
| `showConnect()` | 打开服务器页（“更换服务器”） |
| `getInfo()` | `{ version, updates }`，`updates` = `auto`（自己下载安装）/ `notify`（提示并给下载链接）/ `store`（应用商店更新）/ `none`（开发版） |
| `getSettings()` / `setSettings(s)` | 客户端设置，目前只有 `{ autoUpdate }`（默认开） |
| `checkForUpdates()` | `{ state: "latest", version }`、`{ state: "available", version, url?, notes?, downloading?, downloaded? }` 或 `{ state: "error", message }` |
| `installUpdate()`（桌面） | 已下载的新版本立即重启安装 |
| `pendingUpdate()` / `skipVersion(v)` / `later()`（手机） | 更新提示页：要提示的版本、跳过这个版本、继续进服务器 |
| `openExternal(url)` | 用系统浏览器打开（下载新版本） |
| `showSettings()` | 打开客户端设置页 |
| `homeUrl()`（可选） | 当前服务器首页；离线页没有 `?url=` 时用它重试（Capacitor 的 errorPath 不带地址） |

网页（`web/src/lib/clientShell.ts`）在客户端里显示“更换服务器”“服务器与更新”，桌面还有“新版本已下载”横幅（`agentTeamsDesktop.onUpdate` / `installUpdate`）。

宿主保存前要再过一遍 `normalizeState`，只让纯 http(s) origin 进入窗口和权限判断。桌面端的实现在 `desktop/src/preload.ts` + `main.ts`（只对 file:// 本地页面注入，主进程再核对来源）。
