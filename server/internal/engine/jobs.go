package engine

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/blobgc"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/timers"
)

// Every scheduled task is a built-in River job registered here (or in cmd/atctl: maintenance);
// what runs outside is per-replica plumbing (the gateways, the SSH gateway, authorization reloads,
// hint listeners).
const (
	fsSweepEvery     = time.Minute      // provisioning, removals, deliverable moves
	orphanSweepEvery = time.Hour        // an ownerless volume goes at the second sweep that finds it
	fsQuotaEvery     = 15 * time.Minute // shared folders over their capacity become read-only (stores without quotas)
)

// registerJobs adds the engine's background jobs to e.Jobs (Start, before the registry starts).
func (e *Engine) registerJobs(ctx context.Context) {
	add := e.Jobs.Add
	add(jobs.Job{Name: "merge-queue", Title: msg.K("合并队列"), Every: e.Delivery.PollInterval,
		Description: msg.K("跟进任务的 PR（合并、冲突）和组长的收尾提醒；有合并提示时立即运行"),
		Wake:        e.Delivery.Hints(ctx),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { e.Delivery.Tick(ctx); return "", nil }})
	add(jobs.Job{Name: "timers", Title: msg.K("定时与恢复"), Every: e.Timers.Interval,
		Description: msg.K("额度重置后恢复等待的任务与排队的子代理、任务提醒、超时的会话迁移"),
		Run: func(ctx context.Context, _ jobs.Trigger) (string, error) {
			e.Timers.Tick(ctx)
			e.Runs.KickUser(ctx, "")
			return "", nil
		}})
	add(jobs.Job{Name: "schedules", Title: msg.K("用户定时任务对账"), Every: timers.ReconcileEvery,
		Description: msg.K("给缺了下一次运行的用户定时任务补上，删除结束很久的定时任务（定时任务到点由 River 逐个触发）"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return "", e.Timers.Reconcile(ctx) }})
	add(jobs.Job{Name: "approvals", Title: msg.K("审批超时"), Every: 15 * time.Second,
		Description: msg.K("按超时处理等太久的审批和组长审核"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { e.Approvals.Sweep(ctx); return "", nil }})
	add(jobs.Job{Name: "blobs", Title: msg.K("附件存储清理"), Every: time.Minute,
		Description: msg.K("删除待删的对象、补算哈希、中止过期的分片上传"),
		Run: func(ctx context.Context, _ jobs.Trigger) (string, error) {
			st, err := (&blobgc.Worker{DB: e.Core.Pool, Blobs: e.Core.Blobs, Log: e.log}).RunOnce(ctx)
			return st.String(), err
		}})
	add(jobs.Job{Name: "server-git-tokens", Title: msg.K("服务器 Git 令牌清理"), Every: time.Minute,
		Description: msg.K("员工装到服务器上的临时仓库令牌到期或会话结束后，在 GitHub 上撤销并删掉服务器上的令牌文件"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.ServerGit.Sweep(ctx) }})
	add(jobs.Job{Name: "git-relink", Title: msg.K("仓库重新关联"), Every: 5 * time.Minute,
		Description: msg.K("断开 GitHub 连接后再重新授权时，把失去连接的项目仓库接回能访问它们的连接"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.GH.RelinkAll(ctx) }})
	add(jobs.Job{Name: "retired-tasks", Title: msg.K("旧任务下线通知"), Every: time.Hour,
		Description: msg.K("旧任务机制下线时（迁移 00830）取消了未完成的旧任务：关掉旧的常驻成员会话，给每个受影响任务的组长发一条通知，每个任务只发一次"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.retireTasks(ctx) }})
	add(jobs.Job{Name: "ssh-key-migration", Title: msg.K("服务器私钥迁入密钥列表"), Every: 6 * time.Hour,
		Description: msg.K("把旧服务器保存在自己行里的私钥搬进用户的 SSH 密钥列表（同一把私钥只存一份），解不开的跳过并写进摘要；迁完后再运行什么也不做"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.migrateServerKeys(ctx) }})
	add(jobs.Job{Name: "notifications", Title: msg.K("通知与每日摘要"), Every: e.Notify.SweepEvery,
		Description: msg.K("推送里程碑完成与观察员提醒、免打扰结束后合并补发、按用户时区发送每日摘要"),
		Wake:        e.Notify.Hints(ctx),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.Notify.Sweep(ctx) }})
	add(jobs.Job{Name: "browsers", Title: msg.K("员工浏览器"), Every: time.Minute,
		Description: msg.K("关掉闲置 15 分钟的浏览器、启动排队的、停掉没有记录的容器、收尾已结束任务的浏览器和标签页；也是浏览器服务判断平台还在的心跳"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.Browsers.Sweep(ctx) }})
	for _, j := range e.Observer.Jobs() {
		add(j)
	}
	if !e.FS.Enabled() {
		return
	}
	add(jobs.Job{Name: "shared-folders", Title: msg.K("共享文件夹巡检"), Every: fsSweepEvery,
		Description: msg.K("给还没有共享文件夹的用户开通、重试没删掉的目录、把数据库里的交付物版本搬进卷"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.sweepSharedFolders(ctx) }})
	if e.memory != nil {
		add(jobs.Job{Name: "memory-files", Title: msg.K("记忆文件同步"), Every: memorySweepEvery,
			Description: msg.K("把平台写的记忆写进文件夹、读回节点上的改动；每小时（或手动运行时）全量同步一次"),
			Run:         e.memorySweep()})
	}
	add(jobs.Job{Name: "orphan-volumes", Title: msg.K("无主共享文件夹清理"), Every: orphanSweepEvery,
		Description: msg.K("删除用户已删除但没删掉的共享文件夹和对象存储密钥（连续两次检查都没有用户才删）"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.sweepOrphanFolders(ctx) }})
	if !e.FS.SoftQuota() {
		return // the store enforces the capacity itself (RustFS bucket quotas)
	}
	add(jobs.Job{Name: "shared-folder-quota", Title: msg.K("共享文件夹容量"), Every: fsQuotaEvery,
		Description: msg.K("统计每个共享文件夹的用量：超出容量的换成不能写的密钥（还能读和删），降回容量以内再恢复"),
		Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.enforceFolderQuotas(ctx) }})
}
