# 员工浏览器（#191）

平台在自己的机器上给员工生成浏览器。员工在节点上用 agent-browser（或任何 CDP 工具）操作，用户在网页上看画面，也可以同时点击和输入。节点不装 Chrome。没有部署浏览器服务的环境，所有行为和以前一样。

本文是各部分共同遵守的约定；类型以代码为准：`server/internal/browsers`（领域类型、库访问、服务接口、画面格式）、`server/internal/orchapi/browsers.go`（接口）、`protocol/schemas`（节点消息和工具）。

## 1. 架构

```
员工会话 ──ws 127.0.0.1──► 守护进程 ──wss /nodes/browser/*──► 控制面 ──browserd.sock──► browserd ──► 浏览器容器
                                                             ▲   ▲                       （--network none）
用户网页 ──wss /api/browsers/…/view──────────────────────────┘   └──loopback.sock── egress ◄──egress.sock── Chrome 的代理
```

| 部分 | 做什么 | 代码 |
| --- | --- | --- |
| 浏览器服务 `atctl browserd` | 起停容器、限额、存登录数据；唯一挂 docker.sock 的进程 | `server/internal/browserd`、`deploy/browser` |
| 上网代理 `atctl browser-egress` | 浏览器唯一的出口：只放行公网；`localhost` 转给控制面 | 同上 |
| 控制面 | 谁能用哪个浏览器、排队、CDP 转发和过滤、`localhost` 转发、画面、协助、设置、清理 | `server/internal/browserhub`（运行中的浏览器）、`server/internal/browsers`、`orchapi/browsers.go`、`orchapi/browser_nodes.go`、`toolsvc/browser.go` |
| 守护进程 | 装 agent-browser、本机转发地址、拨本机端口、搬运上传下载的文件 | `node/src/browser` |
| 网页 | 小窗、卡片、协助、项目设置 | `web/src/components/browser` |

**开关**：控制面读 `AGENT_TEAMS_BROWSER_DIR`（默认 `/run/agent-teams-browser`）。目录里没有 `browserd.sock`，或 `GET /healthz` 不通，就是没有浏览器服务：接口回 503 `browser_unavailable`，`session.open` 不带 `browser`，技能和工具不下发，网页不显示入口。

## 2. 浏览器的种类和状态

| `kind` | 归谁 | 登录 | 数量 |
| --- | --- | --- | --- |
| `project` | 项目里所有任务共用 | 保留（profile `p-<project_id>`） | 每个项目一个 |
| `task` | 一个任务 | 关掉就没了 | 不限，可以各有语言、时区、设备、窗口大小和代理 |
| `session` | 一个普通会话 | 关掉就没了 | 每个会话一个 |
| `incognito` | 一个任务或会话 | 从空的开始，关掉就没了 | 不限 |

`phase`：`starting` → `live`；名额满了（全机的，或这个用户自己的）是 `queued`，有空位再启动；闲置 15 分钟关掉容器变成 `idle`，再用时重新启动（`POST …/open` 或员工的下一条命令）；`failed` 的原因在 `error`。`closed_at` 有值才是真的关闭，之后不再出现。

- **启动**：`browserhub.Ensure` 最多等 5 秒，没好就先回 `starting`，后台继续；启动失败回 `phase=failed` 和原因，不是接口错误。同一个浏览器同时只启动一次。排队先来先得，磁盘不足（`disk_low`）也一样排队，`error` 写原因，恢复后一分钟内自动启动；每个用户同时最多运行 4 个（`BROWSER_MAX_PER_USER`，外部浏览器不算），超出的排队并写原因，不挡别的用户；换代理只能关掉再开一个（`proxy_fixed`）；项目浏览器每次启动时按当时的项目设置决定用容器还是外部地址，正在运行的容器不挪；外部地址改了或删了，控制面立即断开旧的外部浏览器，关掉它里面自己开的标签页，下一条命令连到新地址或换回容器；容器意外退出是 `failed`，下次使用时重新启动。
- **员工这边**：WebSocket 握手立即成功，第一条命令才启动浏览器，最多等 25 秒；等不到就用英文错误回答这条命令（还在启动、名额满或磁盘不足在排队、用户自己的名额满、启动失败），启动在后台继续，重试同一条命令时接上。agent-browser 连上后先发一条探测 `session.status`，只等 2 秒，控制面立即回「没有这个方法」；之后的命令它等 30 秒。握手前就能确定的拒绝（没有浏览器服务、密钥失效、这个会话已经有 8 条 CDP 连接）回 503 / 401 / 429 JSON。
- **用哪个**：普通会话总用自己的 `session` 浏览器；统筹和任务按项目的 `browser_default`。会话用过浏览器以后就固定下来，改项目设置不影响它，只能用 `use_browser` 换。选择存在 Valkey 里（30 天），丢了就按它的标签页认。
- **结束**：任务完成、失败或归档，它的 `task` 和 `incognito` 浏览器就关闭，在项目浏览器里的标签页也关掉；普通会话归档或结束同样处理。重新打开后再用就是新的。员工会话结束时关掉它自己的标签页。后台任务 `browsers`（每分钟）处理闲置、排队，并补做漏掉的清理。
- 旁观者和只有平台工具的会话不给浏览器。

**cid** 是会话 id：任务的就是任务 id，普通会话是它自己的 id。项目浏览器不属于任何会话，所以它的每个标签页各自记着 `conversation_id`。

## 3. 数据（迁移 01050）

- `at_browsers`：每个浏览器一行。`setup` 是用户选的项（`BrowserSetup`）。代理地址带密码时，整条地址用 credvault 加密存 `proxy_sealed`，`setup.proxy` 只留去掉密码的写法。代理地址只交给上网代理使用，Chrome 和容器参数里都看不到；用户写的协议不改写。
- `at_browser_tabs`：标签页归谁（`target_id` → 会话）。`session_id` 为空是用户自己开的。要落库，控制面重启后还认得；容器停了 `target_id` 就失效，用 `browsers.DropTabs` 清掉。
- `at_browser_sites`：项目浏览器登录过的主机名和时间，不存 cookie。用户答完登录类协助时记下标签页当时的主机名（`browserhub.SignedIn`），所以只是「在这里登录过」的提示：员工自己登录的不会出现，网站自己让登录过期也不会消失。
- `at_projects.browser_default`（`project` / `task`）、`browser_external_sealed`、`browser_external_at`：默认用哪种，以及项目自己的浏览器地址（加密，接口只回存没存、什么时候存的）。
- 协助请求不建表：`at_questions.detail.browser` = `HelpRequest`（`browser_id`、`target_id`、`what`）。
- 迁移给每个 member 岗位的 `skills` 加上 `browser`（满 16 个的跳过）。
- 加密的地址随 `atctl admin reseal` 换主密钥。

- `at_browser_left_profiles`：删掉的项目里还没从浏览器服务删除的登录数据。`store.DeleteProject`、`DeleteUser` 在同一个事务里记下，删成功后去掉，所以浏览器服务当时不通、控制面重启都不会漏，删除失败也不会提前清登录。

库里的行随用户、项目、任务级联删除，容器和 profile 不会：清理任务停掉 `Service.List` 里库中没有的容器，以及行已是 `idle` / `failed` 却还在的容器，并按上表补删 profile。

## 4. 浏览器服务接口

HTTP，走共享卷里的 unix socket `browserd.sock`。Go 侧是 `browsers.Service`，每个动作一个方法；测试用 `browserstest.Fake`。

| 请求 | 说明 |
| --- | --- |
| `GET /healthz` | 200 = 可用 |
| `GET /browsers` | `Instance` 数组：`id`、`phase`、`started_at`、`mem`（字节） |
| `PUT /browsers/{id}` | 请求体 `Spec`：`profile`（空 = 放内存，关掉就没了）、`lang`、`tz`、`width`、`height`、`mobile`、`proxy`。已在运行就什么都不做（代理不能中途换，见下）；满了 409 `full` |
| `DELETE /browsers/{id}`、`DELETE /profiles/{profile}` | 没有也算成功 |
| `GET /browsers/{id}/cdp` | WebSocket，原样接到 Chrome 的浏览器级端点，单条消息上限 64 MiB（`MaxMessage`） |
| `POST /browsers/{id}/files?name=` | 请求体是文件内容，回 `path`（容器内路径） |
| `GET`、`DELETE /browsers/{id}/files/{guid}` | 页面下载的文件，`guid` 是 CDP 的下载 guid；超过 200 MB 回 413 `too_large` |

错误回 JSON：`code`、`detail`。浏览器不在运行是 404 `not_running`，文件不存在是 404 `not_found`。其他错误码：`invalid` 400；`profile_busy`（另一个浏览器正用这个 profile）、`closed`（启动途中被关）、`proxy_fixed`（想给运行中的浏览器加代理或换代理）409；`too_large` 413；`not_ready`、`start_failed` 502；`profile_full`（登录数据超过磁盘上限）、`disk_low`（整机磁盘不足，恢复后自动放开）507。

`PUT`（`Start`）等 Chrome 能用才返回，最长约 60 秒。

代理地址（含密码）browserd 只放在内存里，所以它重启后，带上级代理的浏览器会断网，`phase` 显示 `failed`，CDP 和文件接口回 `not_running`。带着 `proxy` 再 `PUT` 一次就恢复，容器不重建。除此之外运行中的浏览器不能加代理或换代理，否则重启后会变成直连；不要先 `DELETE`，否则不保留登录的浏览器会丢掉里面的内容。

**隔离**
- 容器 `--network none`，到不了宿主机、同机服务和其他容器；只挂自己的 `browsers/<id>/` 子目录，看不到 `browserd.sock` 和 `loopback.sock`。
- Chrome 的全部流量（包括 `localhost`）走 egress。egress 解析域名后逐个检查 IP，再连检查过的那个 IP（防 DNS 重绑定）；只放行公网单播，不通 25、465、587 端口，另外拒绝本机的公网 IPv4、IPv6 /64 和所有 Docker 网段（定时从 docker 读，读不到就全部拒绝）。用户填的代理地址也要过这套检查。
- `*.localhost` 和环回地址由 egress 转到控制面监听的 `loopback.sock`，带 `X-AT-Browser: <id>`；id 由 socket 所在目录得出，不信容器自报。
- 共享卷固定名 `agent-teams-browser-sock`，`browserd.sock` 属主是控制面（uid 65532），权限 0600。不用组权限，因为 egress 要靠同一个组（65532）连 `loopback.sock`，给了组权限它就也能打开 `browserd.sock`。

**限额**（环境变量可改）：每个 2 GB、1 核、512 进程，总共 8 个。每个浏览器的登录数据加上传下载最多 5 GB（`BROWSER_DISK_MB`）、20 万个文件（`BROWSER_MAX_FILES`），约每 10 秒量一次，超了就关掉。卷所在磁盘剩余低于 20 GB 或 5% inode 时（每 3 秒查一次）不再打开新的，并关掉写得最快或占用最大的浏览器。闲置由控制面判断后调 DELETE；控制面 30 分钟没有心跳时 browserd 自己关掉全部。browserd 重启后按容器 label `agent-teams.browser=<id>` 认回在用的浏览器。

## 5. 节点

特性名 `browser`，消息见 protocol.md §8.2。节点收到 `session.open` 的 `browser` 才做下面的事。

| 请求 | 身份 | 说明 |
| --- | --- | --- |
| `POST /nodes/browser/keys` | 节点令牌 + `X-AT-Session` + `X-AT-Open-Gen` | 回 `key`、`expires_at`。10 分钟有效，到期前 3 分钟换新的 |
| `GET /nodes/browser/cdp` | 会话密钥 | WebSocket，CDP 文本消息，已经按会话过滤 |
| `GET /nodes/browser/streams/{id}` | 会话密钥 | WebSocket，二进制帧是 TCP 字节流，对应一条 `browser.dial` |
| `POST /nodes/browser/files?name=` | 会话密钥 | 请求体是文件内容，回 `path`，填进 `DOM.setFileInputFiles` |
| `GET /nodes/browser/files/{guid}` | 会话密钥 | 页面下载的文件 |

- 会话密钥放在 `Authorization: Bearer`，只在守护进程内存里。每次连接都再查会话还有效；会话结束，密钥作废，连接断开。单个文件上限 200 MB（`MaxFile`）。
- 员工的环境变量由守护进程注入（agy 每条命令是独立子 shell，不能靠 source）：`AGENT_BROWSER_CDP=ws://127.0.0.1:<端口>/<本机随机串>/devtools/browser/<会话>`、`AGENT_BROWSER_SESSION`、`AGENT_BROWSER_NO_VERSION_CHECK=1`。不设 `AGENT_BROWSER_PIN_TAB`：控制面已经只给会话看自己的标签页，设了反而多开一个空白页，标签页没了也不会自己恢复。`NO_PROXY` 必须包含 `127.0.0.1` 和 `localhost`，有的节点给员工配了代理。
- 另外注入 `AGENT_BROWSER_SOCKET_DIR=/tmp/at-browser-<uid>-<哈希>/s-<随机>`：Codex 的 workspace-write 沙箱里 `~/.agent-browser` 不可写，路径也要短（unix socket 约 100 字节）。会话结束时先 `agent-browser close --all` 收掉常驻进程，再删目录。
- `agent-browser` 命令在 `<platform>/browser-bin`，只有带浏览器的会话把它放进 PATH；第一次使用时由守护进程下载固定版本并校验哈希（`node/src/browser/install.ts`）。Codex 用 `bash -lc` 也找得到：PATH 写在 `shell_environment_policy.set` 里，和 gh、ssh 一样。
- 平台拒绝连接时，原因作为第一条 CDP 命令的错误返回，agent-browser 只显示这一种。控制面的 `code` 有固定的英文说明，其余显示 `detail` 或响应正文，请写成英文。
- 下载的文件放在会话工作目录的 `.browser-downloads/`（自带 `.gitignore`），`wait --download` 会打印路径。客户端自己设的下载目录不采用，免得守护进程替它写到沙箱外面；目录被中途换成链接也不会写出去。每个会话同时取 2 个，累计上限 2 GB（休眠后继续累计）。没存下来的下载报成取消，原因写进页面控制台，用 `agent-browser console` 看。
- 文件传输允许 5 分钟没有字节往来（上传传完后，控制面还要放进浏览器）；密钥和建立连接是 60 秒，控制面都是马上答复。
- 开了 Bash 沙箱的 Claude 会话不给浏览器（沙箱里连不到本机地址），和远程服务器一样。会话休眠时断开连接、丢弃密钥，本机地址和 agent-browser 的状态保留，醒来接着用原来的标签页。
- 控制面拒绝时回 JSON：`code` 和给员工看的英文 `detail`。只有密钥失效是 401，节点换一把再试；密钥到期不影响已经连上的，会话结束或 `open_gen` 变了才断开。单个文件边收边限 200 MB，不要求 `Content-Length`。
- 下载的文件在节点完整取走 5 分钟后才删，这之内可以重取；中途断开时连接直接中断，节点不会把半个文件当成完整的。
- `localhost`：员工的页面在浏览器里是 `http://<host_label>.localhost:<端口>`，`host_label` 按节点固定，所以换了会话本地登录还在。

### 工具

两个工具都带 `requires: "browser"`，只有会话有浏览器时才下发（`protocol.PlatformTools` 的 `browser` 标记）。
- `request_browser_help`：阻塞，和 `ask_user` 同一套卡片、推送和回答；结果的 `outcome` 是 `done` 或 `skipped`。还没有标签页也能请求，这时 `target_id` 是空串。员工的会话或任务结束，卡片跟着取消。
- `use_browser`：切换这个会话后面的命令用哪个浏览器。切换时断开旧的 CDP 连接，agent-browser 自己会重连。普通会话里 `task` 指会话自己的浏览器。

## 6. 网页接口

登录身份，都按用户过滤；类型见 `web/src/api/schema.d.ts`。没有浏览器服务时全部回 503 `browser_unavailable`。

| 请求 | 说明 |
| --- | --- |
| `GET /api/conversations/{cid}/browsers` | `ConversationBrowsers`：默认用哪种，和能用的浏览器；`tabs` 只有本会话的 |
| `POST /api/conversations/{cid}/browsers` | 新建独立（`task`）或无痕（`incognito`）浏览器 |
| `POST /api/browsers/{id}/open` | 重新启动闲置或打不开的 |
| `DELETE /api/browsers/{id}` | 关闭浏览器和它的标签页 |
| `POST /api/browsers/{id}/tabs` | 开标签页。请求体要带 `conversation_id`：项目浏览器很多任务共用 |
| `DELETE /api/browsers/{id}/tabs/{tab}` | 关标签页 |
| `GET /api/browsers/{id}/tabs/{tab}/view` | 画面，§7 |
| `GET`、`PUT /api/projects/{pid}/browser` | 项目设置 |
| `POST /api/projects/{pid}/browser/test` | 试连外部浏览器地址；连不上也是 200，看 `ok` |
| `DELETE /api/projects/{pid}/browser/sites`、`…/sites/{site}` | 退出全部或一个网站的登录 |

- 员工在一个会话里第一次有了自己的标签页，会话里多一条 `kind="browser"` 的消息：`role=system`，`author` 是员工名，`meta.browser = {browser_id, target_id}`。每个员工每个会话只写一次，换标签页、换浏览器或重开会话都不再写；用户自己开的标签页不写。它只是网页上的小卡片：不通知、不计未读、不投递，也不进给模型的历史。标签页可能已经关了，网页要能处理。
- 错误码：`browser_unavailable`（503）、`browser_full`（409）、`browser_not_running`（409）。
- 项目浏览器在第一次列出时就建好那一行（`idle`，不启动容器），用户可以先于员工打开它。普通会话没有项目浏览器。
- 标签页地址里的 `<host_label>.localhost` 显示成 `localhost`。
- 协助的回答走现有问题接口，`answer` 只收 `done` 和 `skipped`，也按这两个值存，文字由网页翻译。组长按用户在对话里的回复关卡片时：有文字算 `done`，原文一起带给员工；没有文字算 `skipped`。`GET /api/me/waiting` 的协助项带 `browser`（`HelpRequest`）。浏览器、标签页、协助或设置变了，项目事件流发 `browser`，网页重新拉。

## 7. 画面 WebSocket

`GET /api/browsers/{id}/tabs/{tab}/view`。子协议 `agent-teams-browser`；浏览器里另外带一个 `csrf.<agent_teams_csrf cookie>`，桌面和手机客户端没有 cookie，改带 `bearer.<会话令牌>`，和 `/api/voice/stream` 相同（`httpapi/socket.go`）。登录是否还有效每 30 秒查一次，退出登录或改密码后画面断开（关闭码 1008）。

### 下行：画面（二进制）

24 字节定长头，大端，后面全部是 JPEG：

| 偏移 | 长度 | 类型 | 内容 |
| --- | --- | --- | --- |
| 0 | 1 | uint8 | 版本，1 |
| 1 | 1 | uint8 | 格式，1 = JPEG |
| 2 | 2 | uint16 | 保留，0 |
| 4 | 2 | uint16 | 画面宽 `width`，像素 |
| 6 | 2 | uint16 | 画面高 `height`，像素 |
| 8 | 4 | float32 | 页面可视宽 `device_width`，CSS 像素 |
| 12 | 4 | float32 | 页面可视高 `device_height`，CSS 像素 |
| 16 | 4 | float32 | 页面在画面里的纵向偏移 `offset_top`，CSS 像素 |
| 20 | 4 | float32 | 页面缩放 `page_scale`，仅供参考 |

版本不认识就丢掉这一帧。网页用 `DataView` 读，`getFloat32(8)` 默认就是大端。

坐标由网页换算，用**正在显示的那一帧**的头。画面上的点（px, py）对应：

```
x = px * device_width / width
y = py * device_width / width - offset_top
```

画面缩放显示时，先把显示坐标换成画面像素。可视高度不是窗口高度，不能写死。静止的页面不会一直发帧。帧由控制面就近向 Chrome 确认，用户端跟不上就丢帧，不积压。

### 下行：状态（JSON 文本）

| `type` | 字段 | 说明 |
| --- | --- | --- |
| `state` | `url`、`title`、`loading`、`can_back`、`can_forward` | 连上先发一条，之后变了就发，每次都是全部字段；没带的是空或 false |
| `error` | `code`、`message`、`text` | 连接还在。`message` 是中文；`text` 是同一句的 `key` 和 `params`，网页用它翻译。`bad_url`：地址不允许；`bad_input`：看不懂的消息；`dialog`：网页弹了提示框 |
| `closed` | `code` | 关闭前的最后一条：`tab_closed`、`browser_closed` |

连上以后才发现标签页或浏览器不在，也用 `closed` 说明。用户自己开的标签页弹出提示框时，控制面替他关掉（alert 确认，confirm 和 prompt 取消）；员工的标签页留给员工处理。

### 上行（JSON 文本）

坐标都是换算后的页面坐标。数值没带就是 0。单条上限 1 MiB。

| `type` | 字段 |
| --- | --- |
| `mouse` | `action`（`move`、`down`、`up`）、`x`、`y`、`button`（`left`、`middle`、`right`，没按着就不带）、`clicks`（`MouseEvent.detail`）、`modifiers` |
| `wheel` | `x`、`y`、`dx`、`dy`（CSS 像素，方向同 `WheelEvent`）、`modifiers` |
| `key` | `action`（`down`、`up`）、`key`、`code`、`key_code`（`KeyboardEvent` 的同名字段）、`modifiers` |
| `text` | `text`：输入法上屏或粘贴的文字，输入到当前焦点 |
| `navigate` | `url` |
| `back`、`forward`、`reload` | 无 |
| `size` | `width`、`height`：画面显示的大小，设备像素（CSS 像素 × `devicePixelRatio`）。只影响画面清晰度，不改页面窗口 |

`modifiers` 是位的和：Alt 1、Ctrl 2、Meta 4、Shift 8。能产生文字的按键只发 `key`，不要再发一次 `text`；输入法组字期间的按键不发。浏览器跑在 Linux 上，Mac 的 ⌘ 由控制面换成 Ctrl。地址栏输入的 `localhost` 打开的是当前标签页所在节点的。

## 8. CDP 转发规则

控制面对每个会话只放出它自己的标签页：
1. 归属：`createTarget` 的结果，以及由自己的页打开的弹窗。`createTarget` 的事件会先于响应到达，有创建在途时先扣住未知目标的事件。
2. 列表和事件（`Target.getTargets`、`targetCreated`、`attachedToTarget`……）去掉别人的；自动附着到别人的目标时，先 `runIfWaitingForDebugger` 再 detach，否则会卡住对方的页面。
3. 点名别人的 `targetId`，回「No target with given id found」。命令按准确的字段名解析，再重新编码转发，从不转发原文：Go 解析 JSON 不分大小写，`TARGETID` 会骗过检查。页面会话里的附着和目标事件也查归属。`id` 必须是正整数，还在等回答的 id 不能再用。员工不收数据时，别人的标签页不受影响；积压超过 64 MiB，或一条消息 30 秒写不出去，就断开这条连接。
4. 命令都用允许清单（`browserhub/rules.go`）：浏览器级命令逐条列出；页面会话上另外放行下表这些域，其余拒绝。附着必须 `flatten: true`。`Browser.close` 假装成功；页面会话上的 `setDiscoverTargets`、项目浏览器里改窗口大小也假装成功（窗口是几个任务共用的，页面大小用 `Emulation`）。
5. `Page.navigate` 和 `createTarget` 只接受 `http`、`https`、`data`、`blob` 和 `about:blank`。
6. 上传：节点拦下 `DOM.setFileInputFiles`，把文件传上来换成容器路径；转发层只接受自己发出的路径。
7. 下载：只有平台自己的连接设 `setDownloadBehavior` 并收下载事件，再转给标签页的主人；员工设的假装成功，所以员工断开不会重置它。节点取回文件后才放行完成事件，并补上 `filePath`。
8. `localhost`：地址改成 `<host_label>.localhost`；代理把请求的 Host、Origin、Referer 改回 `localhost`，响应的 Location 和 CORS 头改成带名字的，去掉 `Domain=localhost`。裸 `localhost` 只按 Origin / Referer 判断归属，判断不出就回 502，不猜。
9. 公网页面打节点 `localhost` 一律拒绝（fetch、WebSocket、图片、iframe、表单，看 `Sec-Fetch-*`、Origin、Referer），只放行顶层页面的 GET / HEAD：点链接和 `?code=` 的登录回调。
10. 平台自己的连接给每个标签页开焦点模拟，后台标签页才会一直出画面；画面或员工的连接断开都不影响它（`TestChromeViews` 用真 Chromium 验证）。员工命令在途时，用户的键盘输入短暂排队，减少串字。

页面会话放行的域（`pageDomains`），依据是真 agent-browser 0.45.1 的全部常用命令（约 100 条，`TestAgentBrowserCommands`）和 Playwright 1.66 `connectOverCDP`（`TestPlaywright`）各跑一遍的记录：

| 域 | 谁在用 |
|---|---|
| `Runtime`、`Page`、`DOM`、`Input`、`Emulation`、`Network`、`Fetch`、`IO` | 两者 |
| `Accessibility`、`DOMSnapshot`、`WebMCP` | agent-browser（snapshot、标注截图、webmcp） |
| `CSS`、`Debugger`、`Profiler`、`Log` | Playwright（覆盖率、控制台） |
| `Performance` | 只读页面自己的指标，Puppeteer 的 `page.metrics()` |

逐条放行：`HeapProfiler.collectGarbage`（Playwright `requestGC`；堆快照会带上同进程的别的页面，不放）、`Target.setAutoAttach`、`Storage` 的三条 cookie 命令。不放的域会碰到别的标签页：`Tracing` 录全浏览器，`ServiceWorker` 列出所有站点，`Storage`、`CacheStorage` 可以点名任意来源。升级 agent-browser 时重跑这两个用例：`bash .project-files/reports/thread191/e2e/run.sh <仓库>`，有命令被拒会失败并写出方法名。

**localhost 只能到这些节点**：属于同一用户，并且现在有会话在用这个浏览器。每个请求都查，不能靠猜 `host_label` 拨到别的机器。用户自己开的标签页里写 `localhost`，只有这个任务的员工都在同一个节点上才认得出来。

**外部浏览器**：地址由控制面去连，只允许公网地址，解析后连检查过的那个 IP；`http` 地址先取 `/json/version`，返回的地址再查一遍，不跟随跳转。员工的 `localhost`、上传和下载在外部浏览器里不可用，错误会提示换任务浏览器。「退出全部登录」对它只清列表。控制面也读 `BROWSER_DENY`（和 egress 同一个变量，规则共用 `internal/publicip`）；它为空就分不清本机的公网地址，所以拒绝所有外部地址，并在日志里告警。

**日志**：密钥、代理和外部浏览器地址、网址里的 query、键入的内容、cookie 都不进日志。

## 9. 已知限制

- 本地 HTTPS 服务打不开。`agent-browser download` 不能用，改用 `click` + `wait --download`。
- agent-browser 的 `trace`、`profiler`、`window new` 和 Playwright 的 `newCDPSession`、`browser.newContext()` 不能用：它们要整个浏览器的权限。要干净的环境用 `use_browser incognito`。
- 登录回调用 `response_mode=form_post`（公网页面跨站 POST 到 `localhost`）会被拒 403，改用 `?code=` 回调。公网页面也不能用 iframe 嵌本机页面。
- 两人同时在同一标签页打字可能串字。
- 控制面只能有一个副本：连接和 `loopback.sock` 都在它的内存和本机。控制面重启后，浏览器自动接回，员工的连接重连即可。
- Puppeteer 的 `tab` 类型目标不支持，用 `page`。
- 页面代码写死判断 `location.hostname === "localhost"` 会不成立；Chrome 禁用的端口（如 22）打不开；QUIC 和 WebRTC 不可用。
- 登录全项目共用：一个员工清 cookie，所有人的登录都没了。
- 浏览器服务重启、机器重启时浏览器会断开；任务级的要重新打开。
- 第一版不做：给外部程序的用户密钥、显卡和画布指纹伪装、自动识别验证码。

## 10. 升级和回滚

01050 只加表和列。只换镜像回滚到 2.2.6 时，旧版不认识岗位里的 `browser` 技能，保存岗位会报「没有这个技能」；要么先做 goose down 到 1040，要么执行 `UPDATE at_roles SET skills = array_remove(skills, 'browser')`。

做 goose down 会丢掉 `at_browser_left_profiles`（已删项目里还没删掉的登录数据的名单）。先在浏览器服务正常时等后台任务 `browsers` 跑一轮，确认这张表是空的再 down。回滚期间旧版删掉的项目不会记进名单：重新升级后，把浏览器服务的 profile（`p-<项目 id>`）和 `at_projects` 对一遍，多出来的手工删掉。
