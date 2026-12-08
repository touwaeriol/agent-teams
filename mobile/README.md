# Agent Teams 手机端（iOS / 安卓）

一个 Capacitor 客户端，和桌面端（`../desktop`）一样将前端界面（`web/dist`）打包进安装包本地加载（iOS `capacitor://localhost`、安卓 `https://localhost`），不写死后端站点：第一次打开显示“连接到 Agent Teams”（`connect.html`），填服务器地址（海外版还可以“使用官方服务器”，中国版只能填自建服务器，见「两个版本」），原生 `CapacitorHttp` 校验 `<地址>/healthz` 通过后打开本地内置 SPA，通过 `Authorization: Bearer` 调用所选服务器的远程接口。同时只保存一个服务器，以后打开 App 直接进入；“我的”页和登录页的“更换服务器”打开更换页（只在 App 里显示，`web/src/lib/clientShell.ts`），新地址校验通过才替换，并清掉旧服务器的令牌和本地缓存。

WebView 全程只加载包内本地页面，不开启 `allowNavigation: ["*"]`，远程页面无法接触 Capacitor 原生桥，外部链接自动交由系统浏览器打开。

## 目录

```
mobile/
  capacitor.config.json   appId ai.prophey.agentteams；UA 追加 AgentTeamsApp/<版本>；errorPath offline.html
  editions.json           iOS 两个版本（global / cn）的 Bundle ID、显示名、描述文件名，见「两个版本」
  scripts/edition.mjs     读 AGENT_TEAMS_EDITION（默认 global）对应的 editions.json 一行
  scripts/apply-edition.mjs  把检出的 iOS 工程改成某个版本（Bundle ID、显示名），global 不改
  host.js                 window.agentTeamsHost 的手机实现（见 ../clients/connect/README.md）
  scripts/build-www.mjs   ../../web/dist + ../clients/connect + host.js → www/（SPA 为 index.html，连接页为 connect.html），npm test 测它
  android/  ios/          Capacitor 生成的原生工程（已加麦克风、相机、相册权限说明，允许 http 服务器）
```

## 怎么做的

| 方面 | 做法 |
| --- | --- |
| 服务器页 | 本地页面在 `capacitor://localhost`（iOS）/ `https://localhost`（安卓）。保存的服务器和客户端设置存在这个来源的 localStorage；`/healthz` 用 Capacitor 自带的原生 CapacitorHttp 请求（不受 CORS 限制，没有全局打开它的 fetch 替换，站点自己的请求不受影响）。 |
| 打开站点 | `location.replace(<服务器>/)`。启动时如果有保存的服务器且地址里没有 `?switch=1`，直接跳过去。 |
| 更换服务器 | 站点里的“更换服务器”跳到 `<Capacitor 来源>/index.html?switch=1`，“更新与版本”跳到 `settings.html`（版本号、内置网页版本号，安卓还有检查更新）；离线页同理。 |
| 更新 | iOS 通过 TestFlight / App Store 发布，客户端设置只显示版本号（build-info.js）；安卓不上商店，签名的 APK 和 `latest-android.json` 发在 GitHub Releases（`v<版本>`，和桌面端同一个 Release），App 内自己更新，见「安卓自动更新」。 |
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

## 两个版本（edition）

同一份代码按 `AGENT_TEAMS_EDITION`（`global` | `cn`，默认 `global`）出两个 iOS App，定义只在 `editions.json`：

| | global（海外版） | cn（中国大陆版） |
| --- | --- | --- |
| 名称（所有语言的 CFBundleDisplayName） | Agent Teams | Agent Teams - 智能体团队 |
| Bundle ID | `ai.prophey.agentteams` | `ai.prophey.agentteams.cn` |
| 描述文件（App Store Connect 里的名字） | `Agent Teams App Store` | `AgentTeams CN App Store` |
| 连接页 | “使用官方服务器”按钮，说明提到官方服务器 | 没有官方服务器按钮，说明只说自建服务器 |
| 隐私政策链接（连接页、设置页；网页没连服务器时的兜底） | `https://agent.prophey.ai/privacy.html`（系统浏览器） | 包里自带的 `privacy-cn.html`（中国版专用中文隐私政策），在 App 里打开，顶部有返回 |
| 隐私政策页（`editions.json` 的 `privacyPage`，经 `build-info.js` 传给本地页面和网页） | `privacy.html` | `privacy-cn.html`；App Store Connect 里的隐私政策网址填 `https://agent.prophey.ai/privacy-cn.html` |

同一团队、同一张 Apple Distribution 证书，能力相同（含推送，`App.entitlements` 不分版本）。中国版不内置、不推荐、不链接我们运营的 agent.prophey.ai，只能连用户自建的服务器；连上服务器后，网页里的隐私政策指向那台服务器自己的 `/privacy.html`（两版相同）。安卓只有 global。

- **网页和连接页**：`web/dist` 只构建一份。`scripts/build-www.mjs` 把版本写进 `www/build-info.js`（`window.AgentTeamsBuild = { version, edition }`），连接页和设置页用 `clients/connect/servers.js` 的 `edition(build)` 取该版本的设置（官方服务器、说明文案、隐私链接），网页用 `web/src/lib/edition.ts`。桌面端和网站没有 build-info，按 global。
- **原生工程**：仓库里只有一套（global）。构建中国版前 `node scripts/apply-edition.mjs cn` 改写检出副本的 `project.pbxproj`（PRODUCT_BUNDLE_IDENTIFIER）、`Info.plist` 和各 `*.lproj/InfoPlist.strings`（CFBundleDisplayName）；`fetch-ios-profile.mjs` 按版本取描述文件。
- **主屏名称**：iOS 主屏图标下的名字太长时会被系统截断（显示成“Agent Te…”这样），中国版的完整名称“Agent Teams - 智能体团队”在主屏上看不全。以后要改短，只改 `editions.json` 里 cn 的 `displayName`，`apply-edition.mjs` 会把它写进 Info.plist 和各语言的 InfoPlist.strings；App Store 上的商店名称在 App Store Connect 里单独设置，不受影响。

本地构建中国版（改完原生工程别提交，用 `git checkout ios` 还原）：

```bash
cd mobile
AGENT_TEAMS_EDITION=cn npm run sync -- ios   # www/build-info.js 写 edition "cn"
node scripts/apply-edition.mjs cn            # Bundle ID、显示名
npm run ios
git checkout ios                             # 还原成 global
```

## 安卓自动更新

安卓包只在 GitHub Release 上发签名 APK（和桌面安装包同一个 `v<版本>` Release）。Release 里有 `agent-teams-android-<版本>.apk` 和清单 `latest-android.json`（`{ version, versionCode, file, sha256, size }`，`versionCode = 主*1000000 + 次*1000 + 修订`）。App 直接从 GitHub 取，不经控制面。

- **检查**：本地插件 `AgentTeamsUpdate`（`android/.../UpdatePlugin.java`）读 `releases/latest/download/latest-android.json`，拿清单的 `versionCode` 和本机 `PackageInfo` 的比较。host.js 在 SPA 里启动时和之后每 6 小时检查一次（“更新与版本”里的“自动更新”开着时），有新版本就通过 `agentTeamsHost.onUpdateAvailable` 让网页弹提示（`NotificationRuntime.vue`），点“更新”打开 `settings.html?check=1`。
- **下载**：设置页“检查更新”发现新版本就开始下载 `releases/download/v<版本>/<file>` 到 App 缓存目录 `updates/`，进度通过 `onUpdateStatus` 显示。先写成 `.part`，校验通过才改名；同目录的 `release.json` 记着这次的清单，App 被系统杀掉后再打开，“更新与版本”或“立即安装”会重新校验缓存里的 APK，通过就不用重下。启动时清掉下载到一半的文件，以及不比已安装版本新的缓存。检查和下载各用一个线程，下载中也能检查更新；清单最多读 64 KB。
- **校验**：大小和 sha256 与清单一致；`getPackageArchiveInfo`（安卓 9 起 `GET_SIGNING_CERTIFICATES | GET_SIGNATURES`，`signingInfo` 为空时退回 `signatures`；更早的只用 `GET_SIGNATURES`）读出的包名、`versionCode` 与清单一致，签名证书与当前已安装的 App 相同。任何一项不过就删掉文件并显示失败。
- **安装**：“立即安装”通过 FileProvider（`res/xml/file_paths.xml` 的 `cache-path updates/`）把 APK 交给系统安装器覆盖安装。没有“安装未知应用”授权（`canRequestPackageInstalls`）时先跳到系统设置页，授权回来后继续安装；不授权就留着下载好的文件，设置页提示“需要允许安装未知应用才能更新”，下次再点。
- **权限**：`REQUEST_INSTALL_PACKAGES`（AndroidManifest）。iOS 没有这个插件，`getInfo().updates` 仍是 `store`，行为不变。

还没做（第 2 期）：安卓推送通知、安卓附件下载、深链接。网页和原生之间只通过 `window.agentTeamsHost`（host.js）和 `agentteams:display` 事件交流，web 构建不引入 `@capacitor/core`（类型见 `web/src/lib/host.ts`）。

## 本地开发

需要 Node 22+；安卓要 Android Studio（JDK 21、Android SDK），iOS 要 Xcode 16+（用 Swift Package Manager，不需要 CocoaPods）。

```bash
cd mobile
npm ci
npm test              # build-www、apply-edition 和 host.js 的测试
npm run sync          # 生成 www/ 并同步到 android/ ios/
npm run android       # 打开 Android Studio
npm run ios           # 打开 Xcode
```

选择页本身的逻辑和文字在 `../clients/connect`，测试在 `desktop/src/servers.test.ts`。

## CI、签名与发布

`.github/workflows/mobile.yml`：每次改动 mobile/ 或 clients/ 推到 main 都构建安卓 debug APK 和 iOS 模拟器版。发版时（由 `.github/workflows/release.yml` 调用）或在 Actions 页手动 Run workflow 时，在 GitHub 的 macOS 机器上打 Release 包、用 Apple Distribution 签名并上传 TestFlight；同时在 Linux 机器上打安卓 release APK（`agent-teams-android-<版本>.apk`），用固定的发布密钥签名，和 `latest-android.json`（`version`、`versionCode`、`file`、APK 的 `sha256` 和 `size`，供 App 内更新读取）一起作为工作流产物上传。iOS 的 build 号是工作流的运行序号；安卓的 versionName 是 `VERSION`，versionCode 只由它算出：major×1000000 + minor×1000 + patch（2.1.0 → 2001000），所以版本号必须是 `x.y.z`、minor 和 patch 小于 1000，新版本总能覆盖旧版本。不需要本地 Mac。

iOS 的 TestFlight job 按版本跑矩阵（`fail-fast: false`，一个版本失败不影响另一个）：每个版本设 `AGENT_TEAMS_EDITION`，先 `apply-edition.mjs`，再按 `editions.json` 取描述文件、写 ExportOptions（`provisioningProfiles` 的键是该版本的 Bundle ID），分别上传到各自 App 的 TestFlight，同一次运行的各版本 build 号相同（这次运行的序号）。要跑哪些版本由输入 `ios_editions`（JSON 数组，默认 `["global"]`）决定。

发版：桌面端、iOS 海外版和安卓共用仓库根 `VERSION` 里的版本号，一个标签 `v<版本>` 同时发。**中国版暂不随版本发布**，需要时手动补传（见下文「只补传中国版」）：

```bash
node scripts/version.mjs set 2.1.0   # 写 VERSION，同步 web/desktop/mobile/node/protocol 的 package.json、lock、App UA、DAEMON_VERSION
git commit -am "release: 2.1.0"
git tag v2.1.0 && git push && git push origin v2.1.0
```

推到 main 时如果 `VERSION` 的版本还没有 Release，也会自动发。release.yml 打完包后建一个 GitHub Release「Agent Teams <版本>」（标为 Latest），里面有桌面安装包、`agent-teams-android-<版本>.apk` 和 `latest-android.json`；iOS 只把海外版上传 TestFlight。安卓用户从仓库的 GitHub Releases 下载 APK 安装。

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

只补传中国版（中国版暂不随 `v<版本>` 发布，要发时就这样手动传）：Actions 页对 Mobile 工作流点 Run workflow，`ios_editions` 填 `["cn"]`（两个都要就填 `["global","cn"]`）。这样只上传 TestFlight，不建 GitHub Release（安卓 APK 也会重新打一份，但只作为工作流产物）；build 号是这次运行的序号，比之前的大。

推送通知：Apple Developer 里两个 App ID（`ai.prophey.agentteams`、`ai.prophey.agentteams.cn`）都要开启 `Push Notifications`；CI 构建时通过 App Store Connect API 按 `editions.json` 里的名称（`"Agent Teams App Store"` / `"AgentTeams CN App Store"`）自动下载当前有效的 `IOS_APP_STORE` 描述文件，后续若变更 App ID 能力只需在后台重建同名描述文件，无需手动更新 Secret。服务端的 APNs `.p8` 密钥（Team ID、Key ID、Bundle ID）在网页「管理后台 → 平台设置」里配置。

App Store Connect 里要先建好两个 Bundle ID 各自的 App 记录，否则上传报找不到 App。Info.plist 写了 `ITSAppUsesNonExemptEncryption = false`（只用系统 HTTPS），TestFlight 不再每个 build 问出口合规。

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

