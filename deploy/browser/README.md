# 浏览器服务

给员工用的云端 Chrome，和控制面跑在同一台机器上，单独一个 compose 项目。

| 容器 | 做什么 | 权限 |
|---|---|---|
| `browserd` | 生成、关闭、恢复、清理浏览器；中转 CDP 和文件 | 唯一挂 docker.sock；没有网络 |
| `browser-egress` | 所有浏览器唯一的出口 | 有网络；没有 docker.sock，也打不开 browserd.sock |
| `agent-teams-browser-br_…` | 一个浏览器一个，由 browserd 创建 | 没有网卡，只读根目录，没有任何 capability，只看得到自己的目录 |

不对外开端口，不加入 `agent-teams_default`。控制面只通过共享卷 `agent-teams-browser-sock` 里的
unix socket 使用它；目录里没有 `browserd.sock` 就等于没有浏览器服务。

需要 Docker 26 以上（volume-subpath）。

## 部署

先更新控制面（它的 compose 会建好共享卷），再在本目录：

```bash
docker build -f deploy/browser/Dockerfile -t agent-teams-browser:<sha> .   # 在仓库根目录
cp env.example .env     # 填 BROWSER_DENY（本机全部公网地址）和 BROWSER_IMAGE
./verify.sh agent-teams-browser:<sha>   # 用独立的名字验收，跑完自己清理
docker compose up -d
docker compose ps       # 两个容器都是 healthy
```

`BROWSER_DENY` 漏填地址，浏览器就能绕回本机对外的端口。用 `ip -o addr show scope global` 核对；
IPv6 只写一个地址即可，会按整个 /64 拒绝。Docker 网段不用填，browserd 自己读，新建网络随事件更新。

## 升级和回滚

改 `.env` 里的 `BROWSER_IMAGE`，然后 `docker compose up -d`。正在用的浏览器不会断：browserd 按 label
认回它们，它们继续用旧镜像直到关闭。上网代理重启的几秒里网页打不开。带上级代理的浏览器在 browserd
重启后不能上网（`needs_proxy`），直到控制面重新 `PUT` 一次——代理密码只在内存里，不落盘。

回滚就是换回旧镜像标签再 `up -d`；没有数据格式变化。

停掉服务：`docker compose down`（保留登录数据），再删还开着的浏览器：

```bash
docker ps -aq --filter label=agent-teams.browser.service=agent-teams-browser | xargs -r docker rm -f
```

`docker volume rm agent-teams-browser-data` 会删掉所有项目保存的登录，不可恢复。

## 限额

都在 `.env`，改完 `docker compose up -d`；新的单个限额只对之后打开的浏览器生效。

| 变量 | 默认 | 说明 |
|---|---|---|
| `BROWSER_MAX` | 8 | 同时开几个。内存最多用 `BROWSER_MAX × BROWSER_MEMORY_MB`，默认 16 GB |
| `BROWSER_MEMORY_MB` / `BROWSER_CPUS` / `BROWSER_PIDS` | 2048 / 1 / 512 | 每个浏览器 |
| `BROWSER_DISK_MB` | 5120 | 每个浏览器的登录数据加上传下载；每分钟量一次，超了就关 |
| `BROWSER_HEARTBEAT_MINUTES` | 30 | 控制面这么久没有任何请求，就关掉全部 |

## 接口

HTTP，unix socket `/run/agent-teams-browser/browserd.sock`。出错时返回 `{"error": 代码, "message": …}`。

| 请求 | 说明 |
|---|---|
| `GET /healthz` | `{"ok":true,"max":8}`，也算心跳 |
| `GET /browsers` | `{"browsers":[{id, phase, started_at, mem, disk, needs_proxy?, download_dir}]}`；phase：starting、live、failed、closing |
| `PUT /browsers/{id}` | body：`profile, lang, tz, width, height, mobile, proxy`，都可省。Chrome 能用了才返回，内容同上面的一项。已经开着就原样返回，只有 `proxy` 会更新 |
| `DELETE /browsers/{id}` | 清理干净才返回 204；不存在也是 204 |
| `DELETE /profiles/{profile}` | 删登录数据；正被用着返回 409 `profile_busy` |
| `GET /browsers/{id}/cdp` | WebSocket，Chrome 的浏览器级端点，单条消息上限 64 MiB |
| `POST /browsers/{id}/files?name=报告.pdf` | body 是文件内容，上限 512 MiB；返回 `{"path": 容器内路径}`，直接给 `DOM.setFileInputFiles` |
| `GET\|DELETE /browsers/{id}/files/{guid}` | 下载的文件。先用 `Browser.setDownloadBehavior`：`allowAndName`，`downloadPath` = `download_dir` |

- id 形如 `br_…`，profile 形如 `p-…`。
- 错误代码：`invalid` 400，`not_found` 404，`full` / `profile_busy` / `closed` 409，`too_large` 413，`not_ready` / `start_failed` 502，`profile_full` 507。
- 崩溃的浏览器显示 `failed`，不占名额，5 分钟后清理；再 `PUT` 同一个 id 会重新生成。
- `mobile` 只管 User-Agent 和触摸；视口缩放要控制面自己用 `Emulation.setDeviceMetricsOverride`。
- 上级代理支持 `http`、`https`、`socks5`（域名在本机解析）、`socks5h`（域名由代理解析）。

### loopback.sock

`localhost`、`*.localhost` 和环回地址的请求，上网代理按 HTTP 代理协议发到控制面监听的
`/run/agent-teams-browser/loopback.sock`：普通请求是绝对网址，WebSocket 是 `CONNECT`（回 200 后直接传）。
`X-AT-Browser` 是可信的浏览器 id，客户端自带的已删掉；但 `CONNECT` 隧道**里面**的请求头不可信，id 只取
CONNECT 那一条的。控制面监听后要把它设成 0660：目录是 setgid 的，上网代理靠组 65532 连接。目录由 browserd 启动时
设好权限，在那之前控制面建不了 socket，要重试。
