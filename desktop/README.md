# Agent Teams 桌面端（Mac / Windows）

一个 Electron 桌面客户端。客户端安装包内置打包好的前端界面（`web/dist`，通过本地特权协议 `app://bundle` 加载），不写死后端站点：第一次启动显示“连接到 Agent Teams”，填服务器地址（或点“使用官方服务器” https://agent.prophey.ai），主进程请求 `<地址>/healthz` 确认是 Agent Teams 后，窗口打开本地内置界面并通过 `Authorization: Bearer` 调用那台服务器的接口（令牌由系统 `safeStorage` 加密保存）。同时只保存一个服务器，以后启动直接进入；要换就用“文件 → 更换服务器…”（Mac 在应用菜单的“设置…”里也有）、“设置…”或离线页：新地址校验通过才替换，并清掉旧服务器的令牌和本地缓存。服务器页、客户端设置和离线页是和手机端共用的本地页面，在 [`../clients/connect`](../clients/connect/README.md)。

普通浏览器直接访问服务器站点时仍保持原有的同源 Cookie + CSRF 模式不变；桌面端与手机端则在本地运行同一套 Vue SPA（`web/src/lib/runtimeOrigin.ts`），REST、基于 `fetch` 的 SSE 事件流、语音 WebSocket（`bearer.<token>` 子协议）及短期媒体票据均自动指向所选服务器。外部链接统一交由系统浏览器打开。

不上 Mac App Store，从官网和 GitHub Releases 下载。

## 目录

```
desktop/
  src/
    main.ts          主进程：窗口、当前服务器、导航、权限、深链接、菜单、离线页、自动更新的接线
    preload.ts       沙盒 preload：所有页面只读 window.agentTeamsDesktop = { version, platform }（站点页面另有 copyImage），捕获右键时上报 [data-ctx] 语义标注；本地页面另有 agentTeamsHost
    config.ts        开发时的 AGENT_TEAMS_URL、User-Agent
    servers.ts       加载共用的 clients/connect/servers.js；serverStore.ts 读写 userData/servers.json
    navigation.ts    链接留在 App 里 / GitHub 流程留在窗口 / 交给系统浏览器 / 拒绝
    deeplink.ts      agentteams://<路径> → 站点上的同一路径
    permissions.ts   放行哪些权限
    menu.ts          应用菜单模板、开发者工具快捷键
    copyImage.ts     站点“复制图片”的 host:copy-image 校验（同源、Uint8Array、≤64 MB）和写剪贴板
    contextMenu.ts   右键菜单模板与 [data-ctx] 同源校验（消息/讨论串/交付物业务项 + 编辑、拼写建议、选中文字、链接、图片、开发期检查元素）
    windowState.ts   窗口大小和位置（纯逻辑），windowStore.ts 负责读写文件
    offline.ts       本地页面路径、什么样的加载失败显示离线页、哪些地址算本地页面
    updater.ts       electron-updater
    *.test.ts        vitest 单元测试（纯逻辑模块）
  build/             electron-builder 资源：icon.png、entitlements.mac.plist
  scripts/           make-icon.mjs（生成图标）、copy-static.mjs（把 ../clients/connect 复制进 dist/connect/）
  electron-builder.config.cjs   打包、签名、公证、发布配置
```

## 本地开发

需要 Node 22 以上。

```bash
cd desktop
npm ci
npm run typecheck      # tsc
npm test               # vitest
npm run build          # tsc → dist/，并复制 static/
npm start              # build 后用 electron 打开（第一次是服务器选择页）
```

连本地前端调试：先在 web/ 里 `npm run dev`（或 `npm run dev:mock`），然后

```bash
AGENT_TEAMS_URL=http://127.0.0.1:5173 npm start
```

`AGENT_TEAMS_URL`（只在开发模式生效，打包后忽略）只接受 http/https 地址，这次运行直接打开它，不改保存的服务器；写错了就按保存的服务器或选择页来。开发模式（没打包）下“显示”菜单里有“开发者工具”；打包后的版本也能用快捷键打开：Mac 上 `Cmd+Alt+I`，Windows 上 `Ctrl+Shift+I`。

## 行为说明

| 方面 | 做法 |
| --- | --- |
| 窗口 | 记住大小、位置和是否最大化（保存在 userData/window-state.json；显示器拔掉后位置作废，只保留大小）。只允许一个实例，再次启动会聚焦已有窗口。Mac 关窗口只是隐藏（页面继续运行，提醒和通知照常），点 Dock 图标重新显示；Windows 关掉所有窗口就退出。 |
| 安全 | contextIsolation、sandbox 打开，nodeIntegration 关闭，禁用 `<webview>`。网页拿不到任何 Node 能力，只能读 `window.agentTeamsDesktop.version` / `.platform`，以及把 PNG 字节交给 `.copyImage()` 写进剪贴板（主进程再校验发送方同源、大小，并用 `nativeImage` 解码，解不出图片就不写）。拼写检查在本地比对，输入内容不外发：Mac 用系统拼写检查；Windows / Linux 用 `en-US` Hunspell 词典，词典文件不随应用打包，首次使用时由 Electron 从 Google 的 CDN 下载，连不上时只是不标红、没有拼写建议，其他功能不受影响。 |
| 链接 | 同源（与加载的站点同协议、同域名、同端口）的跳转留在 App 里；`window.open` 打开同源地址（比如讨论串菜单里的“在新窗口中打开”）会在 App 里开新窗口。其他 http/https 链接和 mailto: 交给系统浏览器 / 邮件程序打开；其他协议（file:、javascript: 等）直接拒绝。 |
| 跳到 GitHub 的流程 | 设置里的“连接 GitHub”、安装 GitHub App、创建 App：这些表单在 github.com 和站点之间来回提交，所以在 App 窗口里走完（`navigation.ts` 的 `FLOW_ORIGINS`），结束时 GitHub 跳回站点。GitHub 页面里点开的其他链接仍交给系统浏览器。 |
| 权限 | 只对当前服务器放行：麦克风（只要音频，摄像头拒绝）、通知、剪贴板写入。其他权限（定位、摄像头、剪贴板读取、MIDI、USB 等）和其他来源（比如交付物 iframe）一律拒绝。 |
| 深链接 | 注册 `agentteams://` 协议。`agentteams://projects/<pid>/threads/12` 打开当前服务器上的 `/projects/<pid>/threads/12`，其他路径同理（`/sessions/new`、`/projects/<pid>/deliverables` 等，见 web/src/router.ts）。只接受站点上的路径：带协议的（`agentteams://https://…`）、带反斜杠或控制字符的、超过 2048 字符的都会被忽略。Mac 走 open-url 事件，Windows 走第二个实例的命令行参数。 |
| 菜单 | Mac：应用菜单、文件、编辑（没有它 Cmd+C/V 不能用）、显示（重新加载、缩放、全屏）、窗口、帮助。Windows：同样的菜单，菜单栏一直显示。客户端自己的配置都在菜单里（文件 → 更换服务器… / 设置…，帮助 → 检查更新…；Mac 在应用菜单），网页里不加客户端的入口。 |
| 右键菜单 | 所有窗口与本地页面共用 `contextMenu.ts`。同源页面的消息、讨论串、交付物通过 `data-ctx` 标注由 `preload.ts` 在捕获阶段上报，主进程校验发送方与目标地址同源后置顶显示业务项（用完即清）：消息提供“复制消息”（仅含 `[data-ctx-body]` 正文时）和“复制消息链接”（仅统筹对话等可定位消息带链接）；讨论串提供“在新窗口中打开”（打开 `/full` 独立页）、“复制讨论串链接”、“在浏览器中打开”；交付物提供“在新窗口中打开”、“复制链接”、“在浏览器中打开”（与业务地址相同的底层链接项自动去重，不同地址如外链交付物则以“复制链接地址 / 在浏览器中打开链接地址”区分）。通用项紧随其后：输入框提供拼写建议、“添加到词典”及撤销/重做、剪切/复制/粘贴/（Mac 粘贴并匹配样式）/全选（按 `editFlags` 置灰）；只读区有选中文字时提供复制和全选；`http`/`https`/`mailto` 链接提供“复制链接”和“在浏览器中打开”（`file:`、`javascript:` 等非安全协议不出链接菜单项）；图片提供“复制图片”、“图片另存为…”（`http`/`https`/`data`/`blob`，排除 `blob:file:`）和“复制图片地址”（仅 `http`/`https`）；子 frame（如交付物预览的跨源 iframe）里不出“复制图片”，因为 `copyImageAt` 只能命中主 frame，另存为和复制地址照常；开发模式末尾带“检查元素”，打包版不显示；空菜单不弹。开启拼写检查（Windows / Linux 设为 `en-US`，中文等 CJK 自动跳过）。 |
| 服务器 | 服务器页填的地址先过 `servers.js`（补 https://、去掉路径），再由主进程请求 `/healthz`（不受页面 CORS 限制，跟随 http→https 重定向并记下最终的 origin），确认是 Agent Teams 才保存并打开；换服务器时先 `clearStorageData({ origin: 旧服务器 })` + 清缓存。http 且不是本机的地址会提示：密码明文传输、语音输入不可用。导航、权限、深链接都只认**当前**服务器；没选服务器时深链接打开服务器页。 |
| 离线 | 主页面加载失败（断网、DNS、证书……）时显示本地提示页（四种语言），带“重试”和“更换服务器”；网络恢复（online 事件）时自动重新加载原来的地址。 |
| 下载 | 用 Electron 默认行为：附件、共享文件的下载会弹出系统保存对话框。附件的下载按钮是普通链接，会被 302 重定向到对象存储（rustfs.prophey.ai）的预签名地址，所以壳**不拦截跨域重定向**（will-redirect），否则下载会被打断。 |
| User-Agent | 原来的 UA 后面追加 `AgentTeamsDesktop/<版本号>`，网页以后可以据此识别桌面端。 |
| 更新 | `updater.ts`：打包版启动时和每 6 小时检查 GitHub Releases（仓库的 Latest Release，`v<版本>`）。“自动更新”（客户端设置，存在 userData/settings.json，默认开）开着时后台下载、退出时安装；关着时只发系统通知，点它才下载。客户端设置页跟着下载走（主进程经 `host:update-status` 推送，纯逻辑在 `updateState.ts`）：下载中显示进度条、百分比、已下载/总大小和速度；下好后显示“立即重启更新”（`quitAndInstall`，Windows 静默安装后自动重启），不点也会在退出时安装；下载失败显示原因和“重试”。下好后菜单里的“检查更新…”变成“重启以更新到 x.y.z”。没签名的 Mac 包不能自己安装，不下载，只给“前往下载页”。菜单“检查更新…”打开客户端设置并立即检查。 |
| 通知 | Windows 上设了 AppUserModelId（`ai.prophey.agentteams`），否则系统通知弹不出来。 |

## 图标

`build/icon.png`（1024×1024）由 `web/public/favicon.svg` 生成：`npm run icon`（scripts/make-icon.mjs，用 @resvg/resvg-js 渲染，四周留约 10% 边距，背景透明）。electron-builder 打包时从它生成 Mac 的 .icns 和 Windows 的 .ico。favicon 改了就重跑一次并提交 PNG。

## 打包

```bash
npm run dist          # 当前系统的安装包（Mac：dmg + zip，x64 和 arm64；Windows：NSIS 安装包 x64）
npm run dist:dir      # 只出解包后的目录，不做安装包，检查配置用
```

Windows 安装包是 NSIS 向导式（中文界面）：安装时可以改安装目录、选择是否创建桌面快捷方式（默认勾选，`build/installer.nsh`），默认装在当前用户下不需要管理员权限；之后的自动更新装回同一个目录，快捷方式保持用户原样。

产物在 `desktop/release/`。

- Mac 的 dmg 只能在 macOS 上打。
- Windows 的 NSIS 安装包在 Linux 上需要 wine；`npx electron-builder --config electron-builder.config.cjs --win dir` 不需要 wine，可以用来检查配置。
- 要 Windows on ARM 的包：在 electron-builder.config.cjs 的 `win.target` 里加上 `"arm64"`（安装包会同时带两种架构，体积翻倍）。
- `linux` 段只是为了能在 Linux 上 `--linux dir` 检查配置，不发布。

## 签名和公证

签名配置已经写在 `electron-builder.config.cjs` 里，**由环境变量开关**：有证书就签名，没有就出未签名的包，不会报错。

### Mac（Developer ID + 公证）

| 环境变量 | 内容 |
| --- | --- |
| `CSC_LINK` | “Developer ID Application” 证书导出的 .p12（文件路径、https 地址或 base64） |
| `CSC_KEY_PASSWORD` | .p12 的密码 |
| `APPLE_API_KEY`、`APPLE_API_KEY_ID`、`APPLE_API_ISSUER` | 公证用的 App Store Connect API 密钥：.p8 文件路径、Key ID、Issuer ID（CI 里来自 Secrets `ASC_API_KEY_P8`、`ASC_API_KEY_ID`、`ASC_API_ISSUER_ID`，和手机端 TestFlight 共用） |
| `APPLE_ID`、`APPLE_APP_SPECIFIC_PASSWORD`、`APPLE_TEAM_ID` | 另一种公证方式：Apple ID、appleid.apple.com 生成的 App 专用密码、10 位团队 ID |

- 有 `CSC_LINK` 时：用 Developer ID 签名，打开 hardened runtime，entitlements 用 `build/entitlements.mac.plist`（JIT、`com.apple.security.device.audio-input` 麦克风）。Info.plist 里有 `NSMicrophoneUsageDescription`。
- API 密钥三项（或 Apple ID 三项）齐全时：签名后自动提交公证（notarytool）并装订。只设了其中一部分会报错。没有 Mac 时怎么申请证书、生成 .p12，见 `mobile/README.md` 的“签名与 TestFlight”。
- 没有 `CSC_LINK` 时：做 ad-hoc 签名（arm64 的 Mac 没有签名的程序根本启动不了），不开 hardened runtime，不公证。

### Windows

二选一：

- **.pfx 证书**（OV/EV）：`WIN_CSC_LINK`（.pfx 路径或 base64）、`WIN_CSC_KEY_PASSWORD`。
- **Azure Artifact Signing**（原 Trusted Signing）：`AZURE_SIGN_ENDPOINT`、`AZURE_SIGN_ACCOUNT`、`AZURE_SIGN_PROFILE` 三个都有时启用，另外需要服务主体的 `AZURE_TENANT_ID`、`AZURE_CLIENT_ID`、`AZURE_CLIENT_SECRET`。

都没有时出未签名的安装包（日志里是 “no code signing certificate configured, signing is skipped”）。

## 没签名时用户会看到什么、怎么绕过

**Mac**（未签名、未公证，只有 ad-hoc 签名）

- 双击打开会提示“无法验证开发者”或“‘Agent Teams’已损坏，无法打开”。
- 绕过办法（任选一种）：
  - 在“应用程序”里右键（或按住 Control 点）Agent Teams →“打开”→ 再点“打开”。macOS 15 以后这一招不再有效，要去“系统设置 → 隐私与安全性”，在下方找到被拦下的 Agent Teams，点“仍要打开”，输入密码。
  - 终端执行 `xattr -dr com.apple.quarantine "/Applications/Agent Teams.app"`。
- **没签名的 Mac 版不能自动更新**（Squirrel.Mac 要求签名）：它不在后台下载，“检查更新…”发现新版本时提示并打开发布页，手动下载新版覆盖。

**Windows**（未签名）

- SmartScreen 弹出“Windows 已保护你的电脑”。点“更多信息”→“仍要运行”即可安装。
- 浏览器（Edge、Chrome）下载时可能提示“不常下载”，选“保留”。
- 未签名的 Windows 版可以自动更新（electron-updater 只在已签名时校验发布者一致）。

签名之后：Mac 公证过的包直接打开；Windows 用 OV 证书或 Artifact Signing 签名后 SmartScreen 仍可能提示一段时间，下载量积累出信誉后消失。

## 发布

桌面端、iOS 和安卓共用一个版本号（仓库根的 `VERSION`），一个标签 `v<版本>` 对应一个 GitHub Release，走 GitHub Actions：

- 改了 desktop/ 的每次 push 到 main（`.github/workflows/desktop-release.yml`）：Linux 上跑 typecheck 和测试，再在 Mac 和 `windows-latest` 上打包，产物作为 workflow artifacts 上传（Actions → 那次运行 → Artifacts）。不发 Release。
- 发版由 `.github/workflows/release.yml` 负责：推送 `v<版本>` 标签，或者推到 main 时 `VERSION` 的版本还没有 Release（标签 `v<版本>` 打在那个提交上，所以 PR 里改了版本号，合并就会发布）。它调用 desktop-release.yml 和 mobile.yml 打包，最后建一个 Release「Agent Teams <版本>」并标为 Latest，上传桌面的 dmg、zip、exe、blockmap、`latest.yml` / `latest-mac.yml`，以及安卓的 `agent-teams-android-<版本>.apk` 和 `latest-android.json`；iOS 同时上传 TestFlight。Actions 页手动 Run workflow 可以重新上传已有 Release 的文件。

发一个新版本：

```bash
node scripts/version.mjs set 2.1.0   # 写 VERSION，同步 web/desktop/mobile/node/protocol 的 package.json、lock、App UA、DAEMON_VERSION
git commit -am "release: 2.1.0"
git tag v2.1.0 && git push && git push origin v2.1.0
```

标签必须和 `VERSION` 一致（workflow 会检查）。产物文件名不带空格（`agent-teams-<版本>-mac-<arch>.dmg/zip`、`agent-teams-setup-<版本>-x64.exe`）：GitHub 上传时会把空格换成点，`latest*.yml` 里的文件名就对不上了，electron-updater 会下载到 404，所以不要改回 `${productName}`。签名用的 secrets 列在 workflow 文件头部的注释里，都是可选的。

## 自动更新

- 用 electron-updater，更新源是 GitHub Releases（touwaeriol/agent-teams），配置在 electron-builder.config.cjs 的 `publish`，打包时写进 App 里的 app-update.yml。
- 只在打包后的正式版本里检查：启动时检查一次，有新版就在后台下载，退出 App 时安装，并弹系统通知。菜单里也有“检查更新…”。开发模式（`npm start`）不检查；环境变量 `AGENT_TEAMS_NO_UPDATE=1` 也可以关掉。
- electron-updater 取的是仓库的 **Latest release**（不按标签前缀过滤），所以只有 release.yml 发的 `v<版本>` Release 可以标成 Latest，它里面必须有 `latest*.yml`；以后别的东西要发 Release，要标成 pre-release 或 `--latest=false`。老的 `desktop-v*` 客户端（如 0.2.7）也是这样升级到 `v<版本>` 的。
- 没签名的 Mac 版不能自动更新，见上文。检查失败只写日志，不影响使用。
