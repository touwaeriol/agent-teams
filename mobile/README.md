# Agent Teams 手机端（iOS / 安卓）

一个 Capacitor 壳，和桌面端（`../desktop`）一样不写死站点：第一次打开显示“连接到 Agent Teams”，填服务器地址（或“使用官方服务器”），确认是 Agent Teams 后整个 WebView 打开那个站点，在站点自己的登录页登录。以后打开 App 直接进上次的服务器；站点侧栏底部和登录页的“切换服务器”回到选择页（只在 App 里显示，`web/src/lib/clientShell.ts`）。

网页由服务器自己提供（远程加载），页面和接口同源，cookie、CSRF、SSE、语音 WebSocket 都和手机浏览器里一样，web/ 和 server/ 不需要为手机端改接口。

## 目录

```
mobile/
  capacitor.config.json   appId ai.prophey.agentteams；UA 追加 AgentTeamsApp/<版本>；allowNavigation ["*"]（任意服务器留在 WebView 里）；errorPath offline.html
  host.js                 window.agentTeamsHost 的手机实现（见 ../clients/connect/README.md）
  scripts/build-www.mjs   ../clients/connect + host.js → www/（选择页变成 index.html），npm test 测它
  android/  ios/          Capacitor 生成的原生工程（已加麦克风、相机、相册权限说明，允许 http 服务器）
  ci/mobile-build.yml     GitHub Actions：安卓 debug APK + iOS 模拟器构建，需要手动复制进 .github/workflows
```

## 怎么做的

| 方面 | 做法 |
| --- | --- |
| 选择页 | 本地页面在 `capacitor://localhost`（iOS）/ `https://localhost`（安卓）。服务器列表存在这个来源的 localStorage；`/healthz` 用 Capacitor 自带的原生 CapacitorHttp 请求（不受 CORS 限制，没有全局打开它的 fetch 替换，站点自己的请求不受影响）。 |
| 打开站点 | `location.replace(<服务器>/)`。启动时如果有保存的服务器且地址里没有 `?switch=1`，选择页直接跳过去。 |
| 回到选择页 | 站点里的“切换服务器”跳到 `<Capacitor 来源>/index.html?switch=1`；离线页的“切换服务器”同理。 |
| 离线 | 站点加载失败时 Capacitor 显示 `offline.html`（errorPath），重试回到保存的服务器，网络恢复自动重试。 |
| 语音 | 安卓 RECORD_AUDIO（Capacitor 在 WebView 请求麦克风时弹系统授权），iOS NSMicrophoneUsageDescription。 |
| 上传 | `<input type=file>` 由 Capacitor 接管，可选相册、拍照、文件。 |
| http 服务器 | 安卓 usesCleartextTraffic；iOS 只放开 WebView 里的 http 和局域网地址（NSAllowsArbitraryLoadsInWebContent + NSAllowsLocalNetworking）。 |
| 返回键 | 安卓默认行为：能后退就后退，否则退出。 |

还没做（第 2 期）：推送通知（自部署服务器需要我们的推送中转）、安卓附件下载、深链接、图标和启动图、签名与上架。站点页面里同样能拿到 Capacitor 桥（`allowNavigation` 的副作用），只用了 CapacitorHttp，没有装其他原生插件。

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
