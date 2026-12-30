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
cp env.example .env     # 填 BROWSER_DENY（本机全部公网地址）和 BROWSER_IMAGE；仓库根的 .env 里也写同样的 BROWSER_DENY，控制面要用
./verify.sh agent-teams-browser:<sha>   # 用独立的名字验收，跑完自己清理
docker compose up -d
docker compose ps       # 两个容器都是 healthy
```

`BROWSER_DENY` 漏填地址，浏览器就能绕回本机对外的端口。用 `ip -o addr show scope global` 核对；
IPv6 只写一个地址即可，会按整个 /64 拒绝。Docker 网段不用填，browserd 自己读，新建网络随事件更新。

## 升级和回滚

改 `.env` 里的 `BROWSER_IMAGE`，然后 `docker compose up -d`。正在用的浏览器不会断：browserd 按 label
认回它们，它们继续用旧镜像直到关闭。上网代理重启的几秒里网页打不开。带上级代理的浏览器在 browserd
重启后不能用，直到控制面重新 `PUT` 一次——代理密码只在内存里，不落盘。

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
| `BROWSER_DISK_MB` / `BROWSER_MAX_FILES` | 5120 / 200000 | 每个浏览器的登录数据加上传下载，大小和文件数；约每 10 秒量一次，超了就关 |
| `BROWSER_MIN_FREE_GB` / `BROWSER_MIN_FREE_INODES_PERCENT` | 20 / 5 | 数据卷和 socket 卷所在磁盘的保底，每 3 秒查一次 |
| `BROWSER_DISK_DEVICE` / `BROWSER_DISK_WRITE_MBPS` | 空 / 50 | 每个浏览器的写盘速度；不填设备就不限 |
| `BROWSER_HEARTBEAT_MINUTES` | 30 | 控制面这么久没有任何请求，就关掉全部 |

### 磁盘

剩余空间或 inode 低于保底线时：不再打开新的（507 `disk_low`），并立刻关掉写得最快的浏览器；都没在猛写就关占用最大的。
空间还不够就接着关下一个，恢复后自动放开。**不管磁盘是被谁写满的都会这样**，所以部署前先确认剩余空间明显高于保底线。

限写入速度要填整块盘，不能填分区：

```bash
dir=$(docker info -f '{{.DockerRootDir}}')
findmnt -no SOURCE -T "$dir"                      # 例如 /dev/md3 或 /dev/sda2
lsblk -no PKNAME "$(findmnt -no SOURCE -T "$dir")"  # 分区所在的整块盘，例如 sda；为空或 RAID、LVM 时直接用上一行
stat -fc %T /sys/fs/cgroup                        # 要是 cgroup2fs，否则普通写入限不住
```

填错设备时浏览器打不开，日志里有 Docker 的报错。

**残余风险**：Docker 卷没有硬配额，这里也没有用 loop 文件系统或 XFS quota。被攻破的浏览器在被发现之前仍能写一阵：没设写入限速时，
快盘上几秒能写掉几 GB，保底线就是留给这段时间的。删掉但仍打开的文件不计入单个浏览器的占用，只能靠保底线和 Docker 的写入统计发现，
关掉后空间立即释放。写盘也会占用同机服务的磁盘带宽，设了 `BROWSER_DISK_DEVICE` 才有上限。

## 接口

请求、类型和错误见 `docs/v2/browser.md` §4（Go 侧是 `browsers.Service`）。这里只写实现上的补充：

- `PUT` 等 Chrome 能用才返回，最长约 60 秒，回一个 `Instance`。`DELETE` 等清理干净才返回；删 profile 时先关掉正用着它的浏览器。
- §4 之外的错误码：`invalid` 400，`profile_busy`（另一个浏览器正用这个 profile）、`closed`（启动途中被关）、`proxy_fixed`（想换运行中浏览器的代理）409，`too_large` 413，`not_ready`、`start_failed` 502，`profile_full`、`disk_low`（整机磁盘不足）507。
- 崩溃的浏览器显示 `failed`，不占名额，5 分钟后清理；再 `PUT` 同一个 id 会重新生成。正在关闭的不列出。
- browserd 重启后，带上级代理的浏览器显示 `failed`、按 `not_running` 处理；带着 `proxy` 再 `PUT` 一次就原样恢复，容器不重建。
- 代理只能在打开时定。运行中加代理或换代理回 `proxy_fixed`，要先关掉再开。
- 下载单个上限 200 MB，超了回 413。大于 1 MiB 的 CDP 消息，每个浏览器同时只转一条，全部合计 4 条，单条最多 30 秒。
- 25、465、587 端口不通。
- 下载：`Browser.setDownloadBehavior` 用 `allowAndName`，`downloadPath` 用 Go 常量 `shim.DownloadDir`（`/s/files/down`）。
- `mobile` 只管 User-Agent 和触摸；视口缩放要控制面自己用 `Emulation.setDeviceMetricsOverride`。
- 上级代理支持 `http`、`https`、`socks5`（域名在本机解析）、`socks5h`（域名由代理解析）。

### loopback.sock

`localhost`、`*.localhost` 和环回地址的请求，上网代理按 HTTP 代理协议发到控制面监听的
`/run/agent-teams-browser/loopback.sock`：普通请求是绝对网址，WebSocket 是 `CONNECT`（回 200 后直接传）。
`X-AT-Browser` 是可信的浏览器 id，客户端自带的已删掉；但 `CONNECT` 隧道**里面**的请求头不可信，id 只取
CONNECT 那一条的。控制面监听后要把它设成 0660：目录是 setgid 的，上网代理靠组 65532 连接。目录由 browserd 启动时
设好权限，在那之前控制面建不了 socket，要重试。
