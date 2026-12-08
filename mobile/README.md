# Agent Teams 手机端（iOS / 安卓）

一个 Capacitor 客户端，和桌面端（`../desktop`）一样将前端界面（`web/dist`）打包进安装包本地加载（iOS `capacitor://localhost`、安卓 `https://localhost`），不写死后端站点：第一次打开显示“连接到 Agent Teams”（`connect.html`），填服务器地址（或“使用官方服务器”），原生 `CapacitorHttp` 校验 `<地址>/healthz` 通过后打开本地内置 SPA，通过 `Authorization: Bearer` 调用所选服务器的远程接口。同时只保存一个服务器，以后打开 App 直接进入；“我的”页和登录页的“更换服务器”打开更换页（只在 App 里显示，`web/src/lib/clientShell.ts`），新地址校验通过才替换，并清掉旧服务器的令牌和本地缓存。

WebView 全程只加载包内本地页面，不开启 `allowNavigation: ["*"]`，远程页面无法接触 Capacitor 原生桥，外部链接自动交由系统浏览器打开。

## 目录

```
mobile/
  capacitor.config.json   appId ai.prophey.agentteams；UA 追加 AgentTeamsApp/<版本>；errorPath offline.html
  host.js                 window.agentTeamsHost 的手机实现（见 ../clients/connect/README.md）
  scripts/build-www.mjs   ../../web/dist + ../clients/connect + host.js → www/（SPA 为 index.html，连接页为 connect.html），npm test 测它
  android/  ios/          Capacitor 生成的原生工程（已加麦克风、相机、相册权限说明，允许 http 服务器）
```

## 怎么做的

| 方面 | 做法 |
| --- | --- |
| 服务器页 | 本地页面在 `capacitor://localhost`（iOS）/ `https://localhost`（安卓）。保存的服务器和客户端设置存在这个来源的 localStorage；`/healthz` 用 Capacitor 自带的原生 CapacitorHttp 请求（不受 CORS 限制，没有全局打开它的 fetch 替换，站点自己的请求不受影响）。 |
| 打开站点 | `location.replace(<服务器>/)`。启动时如果有保存的服务器且地址里没有 `?switch=1`，直接跳过去。 |
| 更换服务器 | 站点里的“更换服务器”跳到 `<Capacitor 来源>/index.html?switch=1`，“更新与版本”跳到 `settings.html`（只显示版本号）；离线页同理。 |
| 更新 | iOS 通过 TestFlight / App Store 发布；安卓不上商店，签名的 APK 和 `latest-android.json` 发在 GitHub Releases（`v<版本>`，和桌面端同一个 Release）。客户端设置只显示版本号（build-info.js）。 |
| 离线 | 站点加载失败时 Capacitor 显示 `offline.html`（errorPath），重试回到保存的服务器，网络恢复自动重试。 |
| 语音 | 安卓 RECORD_AUDIO（Capacitor 在 WebView 请求麦克风时弹系统授权），iOS NSMicrophoneUsageDescription。 |
| 上传 | `<input type=file>` 由 Capacitor 接管，可选相册、拍照、文件。 |
| http 服务器 | 安卓 usesCleartextTraffic；iOS 只放开 WebView 里的 http 和局域网地址（NSAllowsArbitraryLoadsInWebContent + NSAllowsLocalNetworking）。 |
| 返回键 | 安卓的返回键和返回手势交给网页（`@capacitor/app` 的 backButton，host.js 的 `agentTeamsHost.onBackButton` / `exitApp`，网页在 `web/src/lib/edgeBack.ts`）：先关面板或菜单，再收键盘，再退一页，再回到「项目」，最后「再按一次退出」。AndroidManifest 打开了 `android:enableOnBackInvokedCallback`（预测性返回）。iOS App 里从左边缘滑动返回由网页自己画。 |
| 状态栏 | 网页切换亮暗主题时调 `agentTeamsHost.setTheme`（`web/src/lib/theme.ts`），壳用 Capacitor 8 自带的 SystemBars 切状态栏文字颜色。 |
| 键盘 | `@capacitor/keyboard`，iOS `resize: "none"`：WebView 不随键盘缩放也不上推（安卓仍由 SystemBars 把 WebView 挤到键盘上方）；键盘由 `agentTeamsHost.display().keyboard`（`{ height, overlays }`：iOS 盖在 WebView 上，安卓把 WebView 挤小）交给网页（`web/src/lib/visualViewport.ts` 优先用它，也修好了安卓 WebView 整体变矮时判断不出键盘的问题）。 |
| 触感 | `@capacitor/haptics`，网页调 `web/src/lib/haptics.ts` 的 `haptic("light" \| "medium" \| "heavy" \| "selection" \| "success" \| "warning" \| "error")`，不在 App 里时什么都不做。 |
| 字号 | 安卓：本地插件 `AgentTeamsDisplay`（`android/.../DisplayPlugin.java`）读系统 `fontScale`，host.js 写进 CSS 变量 `--fs`，并把 WebView 的 textZoom 固定为 100，避免重复放大；iOS 由网页的 `font: -apple-system-body` 跟随动态字号。 |
| 折叠屏 | 安卓：同一个插件用 Jetpack WindowManager 读铰链位置和姿态，host.js 换算成两段视口（`display().segments` / `posture`），`web/src/lib/layout.ts` 优先用它，写到 `<html data-pane data-fold data-posture>`。 |
| 推送通知 | iOS APNs：`@capacitor/push-notifications` + `App.entitlements`（`aps-environment`）+ `UIBackgroundModes: remote-notification`。`AppDelegate.swift` 转发 APNs 注册回调并处理静默撤回推送（`op = "dismiss"` 按 `tag` 撤回已送达通知并更新角标，兼容 iOS 15+），本地插件 `AgentTeamsPushPlugin.swift` 提供角标设置与 `sandbox`/`production` 环境识别；`host.js` 暴露 `pushStatus`、`requestPushPermission`、`onPushToken`、`onNotificationOpen`（含冷启动点击缓冲与站内路径校验）、`syncNotifications`，并在退出登录或切换服务器时清空角标与已送达通知。 |

还没做（第 2 期）：安卓推送通知、安卓附件下载、深链接、安卓 App 内更新。网页和原生之间只通过 `window.agentTeamsHost`（host.js）和 `agentteams:display` 事件交流，web 构建不引入 `@capacitor/core`（类型见 `web/src/lib/host.ts`）。

## 本地开发

需要 Node 22+；安卓要 Android Studio（JDK 21、Android SDK），iOS 要 Xcode 16+（用 Swift Package Manager，不需要 CocoaPods）。

```bash
cd mobile
npm ci
npm test              # build-www 和 host.js 的测试
npm run sync          # 生成 www/ 并同步到 android/ ios/
npm run android       # 打开 Android Studio
npm run ios           # 打开 Xcode
```

选择页本身的逻辑和文字在 `../clients/connect`，测试在 `desktop/src/servers.test.ts`。

## CI、签名与发布

`.github/workflows/mobile.yml`：每次改动 mobile/ 或 clients/ 推到 main 都构建安卓 debug APK 和 iOS 模拟器版。发版时（由 `.github/workflows/release.yml` 调用）或在 Actions 页手动 Run workflow 时，在 GitHub 的 macOS 机器上打 Release 包、用 Apple Distribution 签名并上传 TestFlight；同时在 Linux 机器上打安卓 release APK（`agent-teams-android-<版本>.apk`），用固定的发布密钥签名，和 `latest-android.json`（`version`、`versionCode`、`file`、APK 的 `sha256` 和 `size`，供 App 内更新读取）一起作为工作流产物上传。iOS 的 build 号是工作流的运行序号；安卓的 versionName 是 `VERSION`，versionCode 只由它算出：major×1000000 + minor×1000 + patch（2.1.0 → 2001000），所以版本号必须是 `x.y.z`、minor 和 patch 小于 1000，新版本总能覆盖旧版本。不需要本地 Mac。

发版：桌面端、iOS 和安卓共用仓库根 `VERSION` 里的版本号，一个标签 `v<版本>` 同时发三端：

```bash
node scripts/version.mjs set 2.1.0   # 写 VERSION，同步 web/desktop/mobile/node/protocol 的 package.json、lock、App UA、DAEMON_VERSION
git commit -am "release: 2.1.0"
git tag v2.1.0 && git push && git push origin v2.1.0
```

推到 main 时如果 `VERSION` 的版本还没有 Release，也会自动发。release.yml 打完包后建一个 GitHub Release「Agent Teams <版本>」（标为 Latest），里面有桌面安装包、`agent-teams-android-<版本>.apk` 和 `latest-android.json`；iOS 上传 TestFlight。安卓用户从仓库的 GitHub Releases 下载 APK 安装。

需要的 Secrets（macOS 公证也用前四个）：

| Secret | 内容 |
| --- | --- |
| `APPLE_TEAM_ID` | 10 位团队 ID |
| `ASC_API_KEY_ID`、`ASC_API_ISSUER_ID` | App Store Connect API 密钥（团队密钥，App Manager 或以上，用于拉取描述文件与上传 TestFlight）的 Key ID、Issuer ID |
| `ASC_API_KEY_P8` | `AuthKey_<id>.p8` 的全文 |
| `IOS_DIST_P12`、`IOS_DIST_P12_PASSWORD` | Apple Distribution 证书 + 私钥的 .p12（base64）和密码 |
| `ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD` | 安卓发布密钥：PKCS12 keystore（base64）和密码（store 密码也是 key 密码），别名固定 `agentteams`（写在 mobile.yml 里） |

没有 Mac 时用 openssl（Git Bash 或 Linux）做证书：私钥和 CSR → 后台上传 CSR 下载 .cer → 合成 .p12。Developer ID Application（桌面版，Secrets `MAC_CSC_LINK`）可以用同一个 CSR：

```bash
openssl genrsa -out signing.key 2048
openssl req -new -key signing.key -out signing.csr -subj "/emailAddress=<邮箱>/CN=<名字>/C=CN"
# 后台申请证书后：
openssl x509 -inform der -in distribution.cer -out distribution.pem
openssl pkcs12 -export -inkey signing.key -in distribution.pem -out ios-dist.p12 \
  -keypbe PBE-SHA1-3DES -certpbe PBE-SHA1-3DES -macalg sha1 -passout pass:<密码>   # 新版默认算法 macOS 钥匙串导入不了
base64 -w0 ios-dist.p12   # → IOS_DIST_P12
```

推送通知：Apple Developer 里这个 App ID（`ai.prophey.agentteams`）已开启 `Push Notifications`；CI 构建时通过 App Store Connect API 按名称 `"Agent Teams App Store"` 自动下载当前有效的 `IOS_APP_STORE` 描述文件，后续若变更 App ID 能力只需在后台重建同名描述文件，无需手动更新 Secret。服务端的 APNs `.p8` 密钥（Team ID、Key ID、Bundle ID）在网页「管理后台 → 平台设置」里配置。

App Store Connect 里要先建好这个 Bundle ID 的 App 记录，否则上传报找不到 App。Info.plist 写了 `ITSAppUsesNonExemptEncryption = false`（只用系统 HTTPS），TestFlight 不再每个 build 问出口合规。

### 安卓发布密钥

只生成一次。在自己电脑上执行（要有 docker、node 和登录过的 `gh`），密钥和密码不经过任何别的机器：

```bash
pw=$(node -e 'console.log(require("crypto").randomBytes(24).toString("base64url"))')
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e PW="$pw" -v "$PWD:/out" eclipse-temurin:21-jdk \
  keytool -genkeypair -storetype PKCS12 -keystore /out/agent-teams-release.p12 -alias agentteams \
    -keyalg RSA -keysize 4096 -validity 10000 -storepass:env PW -dname "CN=Agent Teams"
openssl base64 -A -in agent-teams-release.p12 -out agent-teams-release.p12.b64
gh secret set ANDROID_KEYSTORE_BASE64 -R touwaeriol/agent-teams < agent-teams-release.p12.b64
printf '%s' "$pw" | gh secret set ANDROID_KEYSTORE_PASSWORD -R touwaeriol/agent-teams
echo "密码：$pw"   # 和 agent-teams-release.p12 一起离线备份，然后删掉 .b64
```

`agent-teams-release.p12` 和密码一定要离线备份（比如密码管理器加一份离线存储）：安卓只认同一个签名密钥的升级，密钥丢了或换了，已经装了 App 的用户就没法覆盖升级，只能卸载重装。每次构建的签名证书 SHA-256 写在 Actions 运行页的摘要里，可以用来核对。

