# Agent Teams 手机端（iOS / 安卓）

一个 Capacitor 壳，和桌面端（`../desktop`）一样不写死站点：第一次打开显示“连接到 Agent Teams”，填服务器地址（或“使用官方服务器”），确认是 Agent Teams 后整个 WebView 打开那个站点，在站点自己的登录页登录。同时只保存一个服务器，以后打开 App 直接进它；站点“我的”页和登录页的“更换服务器”、离线页的“更换服务器”打开更换页（只在 App 里显示，`web/src/lib/clientShell.ts`），新地址校验通过才替换，并清掉旧服务器的 cookie。

网页由服务器自己提供（远程加载），页面和接口同源，cookie、CSRF、SSE、语音 WebSocket 都和手机浏览器里一样，web/ 和 server/ 不需要为手机端改接口。

## 目录

```
mobile/
  capacitor.config.json   appId ai.prophey.agentteams；UA 追加 AgentTeamsApp/<版本>；allowNavigation ["*"]（任意服务器留在 WebView 里）；errorPath offline.html
  host.js                 window.agentTeamsHost 的手机实现（见 ../clients/connect/README.md）
  scripts/build-www.mjs   ../clients/connect + host.js → www/（服务器页变成 index.html，build-info.js 记版本和更新渠道 MOBILE_CHANNEL），npm test 测它
  android/  ios/          Capacitor 生成的原生工程（已加麦克风、相机、相册权限说明，允许 http 服务器）
  ci/mobile-build.yml     GitHub Actions：安卓 debug APK + iOS 模拟器构建，需要手动复制进 .github/workflows
```

## 怎么做的

| 方面 | 做法 |
| --- | --- |
| 服务器页 | 本地页面在 `capacitor://localhost`（iOS）/ `https://localhost`（安卓）。保存的服务器和客户端设置存在这个来源的 localStorage；`/healthz` 用 Capacitor 自带的原生 CapacitorHttp 请求（不受 CORS 限制，没有全局打开它的 fetch 替换，站点自己的请求不受影响）。 |
| 打开站点 | `location.replace(<服务器>/)`。启动时如果有保存的服务器且地址里没有 `?switch=1`，直接跳过去。 |
| 更换服务器 | 站点里的“更换服务器”跳到 `<Capacitor 来源>/index.html?switch=1`，“更新与版本”跳到 `settings.html`；离线页同理。 |
| 更新 | `MOBILE_CHANNEL=direct`（默认，官网下载的安卓包）：启动时每天最多查一次 GitHub Releases 的 `mobile-v*`（带 .apk），有新版本先显示 `update.html`（立即下载并安装 / 稍后提醒 / 跳过这个版本），下载用系统浏览器（@capacitor/browser）。`store`（应用商店、iOS 一律）只显示版本号，交给商店更新；`dev` 不检查。 |
| 离线 | 站点加载失败时 Capacitor 显示 `offline.html`（errorPath），重试回到保存的服务器，网络恢复自动重试。 |
| 语音 | 安卓 RECORD_AUDIO（Capacitor 在 WebView 请求麦克风时弹系统授权），iOS NSMicrophoneUsageDescription。 |
| 上传 | `<input type=file>` 由 Capacitor 接管，可选相册、拍照、文件。 |
| http 服务器 | 安卓 usesCleartextTraffic；iOS 只放开 WebView 里的 http 和局域网地址（NSAllowsArbitraryLoadsInWebContent + NSAllowsLocalNetworking）。 |
| 返回键 | 安卓默认行为：能后退就后退，否则退出。 |

还没做（第 2 期）：推送通知（自部署服务器需要我们的推送中转）、安卓附件下载、深链接、图标和启动图、签名与上架。站点页面里同样能拿到 Capacitor 桥（`allowNavigation` 的副作用），只用了 CapacitorHttp、CapacitorCookies 和 Browser。

## 本地开发

需要 Node 22+；安卓要 Android Studio（JDK 21、Android SDK），iOS 要 Xcode 16+（用 Swift Package Manager，不需要 CocoaPods）。

```bash
cd mobile
npm ci
npm test              # build-www 的测试
npm run sync          # 生成 www/ 并同步到 android/ ios/
npm run android       # 打开 Android Studio
npm run ios           # 打开 Xcode
```

选择页本身的逻辑和文字在 `../clients/connect`，测试在 `desktop/src/servers.test.ts`。
