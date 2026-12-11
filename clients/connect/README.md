# 客户端共用的本地页面

桌面端（`desktop/`，Electron）和手机端（`mobile/`，Capacitor）共用的几页本地辅助页面。客户端内置打包好的 Vue 前端（`web/dist`），同时不写死后端站点：第一次启动先显示“连接到 Agent Teams”（`connect.html`），用户填服务器地址，原生层校验 `<origin>/healthz` 确认是 Agent Teams 后进入包内的本地主界面，通过 `Authorization: Bearer` 调用那台服务器的接口。客户端同时只保存一个服务器，之后启动直接进入；要换就用桌面菜单、手机“我的”页或离线页的“更换服务器”：新地址校验通过才替换，并清空旧服务器的本地令牌与缓存，校验不通过什么都不变。

| 文件 | 内容 |
| --- | --- |
| `connect.html` + `connect-page.js` | 服务器页：没有服务器时连接；已有时是“更换服务器”（当前地址、退出登录提醒、校验并更换、取消） |
| `settings.html` + `settings-page.js` | 客户端设置：当前服务器（更换服务器）、版本、自动更新开关、检查更新、下载进度、立即重启更新 / 重试 / 前往下载页 |
| `offline.html` + `offline-page.js` | 站点打不开时的提示页：重试、网络恢复自动重试、更换服务器 |
| `servers.js`（+ `servers.d.ts`） | 纯逻辑：输入 → origin（不带协议时补 https://，去掉路径；http 且不是本机时提示不安全）、判断 `/healthz` 的回答是不是 Agent Teams（200 且 `{"ok":true,"version":"…"}`）、保存的服务器只留纯 origin；`edition(window.AgentTeamsBuild)` 给出该 App 版本的官方服务器（中国版为 null，不显示“使用官方服务器”）、连接页说明文案和隐私政策链接（`mobile/README.md`「两个版本」） |
| `strings.js` | 两页的文字，简体中文 / English / 한국어 / 日本語，按系统语言选 |
| `page.css` | 两页的样式，跟随系统深浅色 |

都是不需要构建的普通脚本（CSP 只允许同目录的脚本和样式）。`servers.js`、`strings.js` 同时能被 Node `require`，测试在 `desktop/src/servers.test.ts`。

## 宿主接口 `window.agentTeamsHost`

页面不直接发请求、不自己存数据，由客户端注入：

| 方法 | 作用 |
| --- | --- |
| `getState()` | 返回 `{ server }`（保存的服务器，没有时 null） |
| `probe(origin)` | 从页面外请求 `<origin>/healthz`（不受 CORS 限制），返回 `{ status, body, url }`（`url` = 跟随重定向后的地址）或 `{ error }` |
| `open(origin)` | 保存为唯一的服务器并打开：同一服务器回到离开站点时的页面；换了服务器时先清掉旧服务器的 cookie、缓存和记下的页面，打开新服务器首页 |
| `showConnect()` | 打开服务器页（“更换服务器”） |
| `getInfo()` | `{ version, webVersion?, updates, status? }`，`webVersion` 是手机包内置网页的版本（SPA 启动时用 `setWebVersion` 报给宿主），`status` 是后台下载的当前状态（同 `onUpdateStatus`），`updates` = `auto`（桌面：自己下载安装）/ `notify`（没签名的 Mac 包：提示并给下载链接）/ `android`（安卓：检查更新后下载 APK，校验后“立即安装”交给系统安装器，见 `mobile/README.md`）/ `store`（iOS：App Store / TestFlight 更新，只显示版本号）/ `none`（开发版） |
| `getSettings()` / `setSettings(s)` | 客户端设置，目前只有 `{ autoUpdate }`（默认开） |
| `checkForUpdates()` | `{ state: "latest", version }`、`{ state: "available", version, url?, downloading?, downloaded? }` 或 `{ state: "error", message }` |
| `installUpdate()`（桌面、安卓） | 桌面：已下载的新版本立即重启安装；安卓：打开系统安装器（没有“安装未知应用”授权时先去系统设置；仍不授权就推 `{ state: "downloaded", needsPermission: true }`，设置页提示去授权） |
| `onUpdateStatus(fn)`（桌面、安卓，可选） | 后台下载的状态推送：`{ state: "idle" }`、`{ state: "downloading", version, progress?: { percent, done, total, speed? } }`、`{ state: "downloaded", version }`、`{ state: "failed", version, message }`（`desktop/src/updateState.ts`） |
| `openExternal(url)` | 用系统浏览器打开（下载新版本） |
| `showSettings(opts?)` | 打开客户端设置页；`{ check: true }` 打开后立刻检查更新 |
| `onUpdateAvailable(fn)`（安卓，可选） | 给 SPA 用：启动时和每 6 小时后台检查一次（自动更新开着时），发现新版本推 `{ version }`，网页提示“更新” |
| `homeUrl()`（可选） | 当前服务器首页；离线页没有 `?url=` 时用它重试（Capacitor 的 errorPath 不带地址） |
| `setTheme(t)` / `haptic(kind)` / `display()`（手机，可选） | 给 SPA 用的原生能力：状态栏随亮暗主题（连接、设置、离线页由 host.js 按系统外观自己设）、触感、键盘高度和折叠屏分段（`display()` 变化时发 `agentteams:display` 事件）；类型和用法见 `web/src/lib/host.ts`，实现见 `mobile/host.js` |

桌面端的这些页面从软件菜单打开（更换服务器… / 设置… / 检查更新…），网页里不加东西；手机没有菜单，网页只在 App 里显示“我的”页的客户端一栏和登录页的服务器标签（`web/src/lib/clientShell.ts`）。

宿主保存前要再过一遍 `normalizeState`，只让纯 http(s) origin 进入窗口和权限判断。桌面端的实现在 `desktop/src/preload.ts` + `main.ts`（只对 file:// 本地页面注入，主进程再核对来源）。
