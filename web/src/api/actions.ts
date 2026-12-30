// Every write the web app makes, as plain async functions over the client.
// Pages wrap them with `useAction` (mutations.ts) for toasts and cache refresh.
import { client, unwrap } from "./client";
import { DEFAULT_DELIVERY } from "@/lib/delivery";
import { fieldUnknown } from "@/lib/oldServer";
import { attachmentsField } from "@/lib/images";
import type { SwitchBody } from "@/lib/modelSwitch";
import type { components } from "./schema";
import type { AdminSettings, AskChoice, BatchAction, FlowDraft, GitCredentialView, GitRepoView, GitTestResult, Milestone, MilestoneInput, MilestoneList, NodeRecheck, ProjectServersView, RoleDefaults, RolesBody, RoleView, ServerView, SshKeyCreated, SshKeyView, UsageRefresh } from "./views";

type S = components["schemas"];

/** Idempotency-Key for create-style POSTs (api.md §0): one per user action. */
export function idempotencyKey(): string {
  const c = globalThis.crypto;
  return c?.randomUUID ? c.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

const idem = (key = idempotencyKey()) => ({ headers: { "Idempotency-Key": key } });

export const auth = {
  login: (body: S["Credentials"]) => unwrap(client.POST("/auth/login", { body })),
  register: (body: S["Credentials"]) => unwrap(client.POST("/auth/register", { body })),
  logout: () => unwrap(client.POST("/auth/logout")),
  changePassword: (body: S["PasswordInputBody"]) => unwrap(client.POST("/api/me/password", { body })),
  /** Asks an admin to delete the account and everything in it (App Store 5.1.1(v)); returns the account. */
  requestDeletion: (password: string) => unwrap(client.POST("/api/me/deletion-request", { body: { password } })),
  withdrawDeletion: () => unwrap(client.DELETE("/api/me/deletion-request")),
  revokeSession: (id: string) => unwrap(client.DELETE("/api/me/sessions/{id}", { params: { path: { id } } })),
  /** The account's interface language ("" = follow the browser). */
  setLocale: (locale: string) => unwrap(client.PUT("/api/me/locale", { body: { locale } })),
};

export const projects = {
  create: (body: S["ProjectInput"]) => unwrap(client.POST("/api/projects", { body, ...idem() })),
  update: (pid: string, body: S["ProjectUpdate"]) => unwrap(client.PATCH("/api/projects/{pid}", { params: { path: { pid } }, body })),
  remove: (pid: string) => unwrap(client.DELETE("/api/projects/{pid}", { params: { path: { pid } } })),
  /** The new order of a group of the user's projects (dragged in the sidebar); they swap their places only. */
  reorder: (ids: string[]) => unwrap(client.PUT("/api/projects/order", { body: { ids } })),
  /** I saw the project's changes up to `at`: an entry's created_at as it came (a JS Date would drop its microseconds). */
  seen: (pid: string, at: string) => unwrap(client.POST("/api/projects/{pid}/seen", { params: { path: { pid } }, body: { at } })),
  /** Create or replace a memory file (MEMORY.md or a topic file; topic files need a description). */
  putMemory: (pid: string, name: string, body: S["MemoryBody"]) =>
    unwrap(client.PUT("/api/projects/{pid}/memory/{name}", { params: { path: { pid, name } }, body })),
  removeMemory: (pid: string, name: string) => unwrap(client.DELETE("/api/projects/{pid}/memory/{name}", { params: { path: { pid, name } } })),
  requestDeliverable: (pid: string, kind: string, brief: string) =>
    unwrap(client.POST("/api/projects/{pid}/deliverables/request", { params: { path: { pid } }, body: { kind, brief }, ...idem() })),
  addDeliverable: (pid: string, body: { kind: string; title: string; url: string; thread_no?: number }) =>
    unwrap(client.POST("/api/projects/{pid}/deliverables", { params: { path: { pid } }, body, ...idem() })),
  upload: (pid: string, body: S["UploadBody"]) => unwrap(client.POST("/api/projects/{pid}/library", { params: { path: { pid } }, body })),
  /** An image for a message: name + base64 data (PNG, JPEG, GIF or WebP, at most 5 MB). */
  attach: (pid: string, body: S["AttachmentBody"]) => unwrap(client.POST("/api/projects/{pid}/attachments", { params: { path: { pid } }, body })),
  openThread: (pid: string, body: { title: string; brief: string }) =>
    unwrap(client.POST("/api/projects/{pid}/threads", { params: { path: { pid } }, body, ...idem() })),
};

export const milestones = {
  /** The whole list in its new order, made from the list named `rev` (409 `stale` when it changed meanwhile); saving confirms a draft. */
  save: async (pid: string, rev: string, items: MilestoneInput[]) => (await unwrap(client.PUT("/api/projects/{pid}/milestones", { params: { path: { pid } }, body: { rev, items } }))) as MilestoneList,
  setStatus: async (pid: string, mid: string, status: Milestone["status"]) =>
    (await unwrap(client.PATCH("/api/projects/{pid}/milestones/{mid}", { params: { path: { pid, mid } }, body: { status } }))) as MilestoneList,
};

export const observer = {
  /** handed: posted to the coordinator as my message; ignored: not raised again; open: undo ignored. */
  move: (pid: string, fid: string, status: "handed" | "ignored" | "open") => unwrap(client.PATCH("/api/projects/{pid}/observer/findings/{fid}", { params: { path: { pid, fid } }, body: { status } })),
};

export const sessions = {
  create: (body: S["SessionInput"]) => unwrap(client.POST("/api/sessions", { body, ...idem() })),
  setControls: (pid: string, body: S["SetControlsInputBody"]) =>
    unwrap(client.PUT("/api/projects/{pid}/session-controls", { params: { path: { pid } }, body })),
  setRepos: (pid: string, repos: S["SessionRepoRef"][]) => unwrap(client.PUT("/api/sessions/{pid}/repos", { params: { path: { pid } }, body: { repos } })),
};

export const deliverables = {
  rename: (id: string, title: string) => unwrap(client.PATCH("/api/deliverables/{id}", { params: { path: { id } }, body: { title } })),
  remove: (id: string) => unwrap(client.DELETE("/api/deliverables/{id}", { params: { path: { id } } })),
  /** attachments: NewCommentInputBody.attachments (ids uploaded to the project; agreed with the server, q10). */
  comment: (id: string, text: string, version?: number, attachments: string[] = []) =>
    unwrap(client.POST("/api/deliverables/{id}/comments", { params: { path: { id } }, body: { text, version, ...attachmentsField(attachments) } })),
};

export const projectFiles = {
  remove: (pid: string, path: string) => unwrap(client.DELETE("/api/projects/{pid}/files", { params: { path: { pid }, query: { path } } })),
  mkdir: (pid: string, path: string) => unwrap(client.POST("/api/projects/{pid}/files/folders", { params: { path: { pid } }, body: { path } })),
};

export const schedules = {
  create: (pid: string, body: S["NewScheduleBody"]) => unwrap(client.POST("/api/projects/{pid}/schedules", { params: { path: { pid } }, body })),
  update: (id: string, body: S["ScheduleBody"]) => unwrap(client.PATCH("/api/schedules/{id}", { params: { path: { id } }, body })),
  remove: (id: string) => unwrap(client.DELETE("/api/schedules/{id}", { params: { path: { id } } })),
  run: (id: string) => unwrap(client.POST("/api/schedules/{id}/run", { params: { path: { id } } })),
};

export const conversations = {
  /** The lead's / coordinator's model (#143): a role agent and model, or reset. */
  setModel: (cid: string, body: SwitchBody) =>
    unwrap(client.PUT("/api/conversations/{cid}/model", { params: { path: { cid } }, body })),
  /** key: the Idempotency-Key; a retry of a failed send passes the first attempt's key. */
  send: (cid: string, content: string, interrupt = false, attachments: string[] = [], refs: S["MessageRef"][] = [], key?: string) =>
    unwrap(
      client.POST("/api/conversations/{cid}/messages", {
        params: { path: { cid } },
        body: { content, interrupt, ...(attachments.length ? { attachments } : {}), ...(refs.length ? { refs } : {}) },
        ...idem(key),
      }),
    ),
  /** Forward the user's own messages of this project chat to a thread (thread_no) or into a new one (new_thread). */
  forward: (cid: string, body: S["ForwardInputBody"]) =>
    unwrap(client.POST("/api/conversations/{cid}/forward", { params: { path: { cid } }, body, ...idem() })),
  interrupt: (cid: string) => unwrap(client.POST("/api/conversations/{cid}/interrupt", { params: { path: { cid } } })),
  /** 202 {refresh_id}: the result comes as the project event context with the same refresh_id. */
  refreshContext: (cid: string) => unwrap(client.POST("/api/conversations/{cid}/context/refresh", { params: { path: { cid } } })),
  answer: (cid: string, qid: string, answer: string, reason?: string, answers?: AskChoice[]) =>
    unwrap(client.POST("/api/conversations/{cid}/questions/{qid}/answer", { params: { path: { cid, qid } }, body: { answer, reason, ...(answers ? { answers } : {}) }, ...idem() })),
};

/** The employees' browsers (docs/v2/browser.md §6). A request for help in one is answered as the question it is (conversations.answer). */
export const browsers = {
  create: (cid: string, body: S["CreateBrowserInputBody"]) => unwrap(client.POST("/api/conversations/{cid}/browsers", { params: { path: { cid } }, body })),
  open: (id: string) => unwrap(client.POST("/api/browsers/{id}/open", { params: { path: { id } } })),
  close: (id: string) => unwrap(client.DELETE("/api/browsers/{id}", { params: { path: { id } } })),
  /** The page the tab is for goes along: the project's browser is shared by many. */
  addTab: (id: string, cid: string) => unwrap(client.POST("/api/browsers/{id}/tabs", { params: { path: { id } }, body: { conversation_id: cid } })),
  closeTab: (id: string, tab: string) => unwrap(client.DELETE("/api/browsers/{id}/tabs/{tab}", { params: { path: { id, tab } } })),
  saveSettings: (pid: string, body: S["SaveProjectBrowserInputBody"]) => unwrap(client.PUT("/api/projects/{pid}/browser", { params: { path: { pid } }, body })),
  test: (pid: string, external_url: string) => unwrap(client.POST("/api/projects/{pid}/browser/test", { params: { path: { pid } }, body: { external_url } })),
  forgetSite: (pid: string, site: string) => unwrap(client.DELETE("/api/projects/{pid}/browser/sites/{site}", { params: { path: { pid, site } } })),
  forgetSites: (pid: string) => unwrap(client.DELETE("/api/projects/{pid}/browser/sites", { params: { path: { pid } } })),
};

export const threads = {
  update: (
    tid: string,
    body: {
      title?: string;
      status?: "paused" | "running" | "archived";
      auto_approve?: boolean;
      pinned?: boolean;
      goal?: string;
      milestone_id?: string;
    },
  ) => unwrap(client.PATCH("/api/threads/{tid}", { params: { path: { tid } }, body })),
  remind: (tid: string, at: Date) => unwrap(client.PUT("/api/threads/{tid}/reminder", { params: { path: { tid } }, body: { at: at.toISOString() } })),
  clearReminder: (tid: string) => unwrap(client.DELETE("/api/threads/{tid}/reminder", { params: { path: { tid } } })),
  feedback: (tid: string, text: string, includeContent: boolean) =>
    unwrap(client.POST("/api/threads/{tid}/feedback", { params: { path: { tid } }, body: { text, include_content: includeContent } })),
  archive: (tid: string) => unwrap(client.POST("/api/threads/{tid}/archive", { params: { path: { tid } } })),
  unarchive: (tid: string) => unwrap(client.POST("/api/threads/{tid}/unarchive", { params: { path: { tid } } })),
  reopen: (tid: string) => unwrap(client.POST("/api/threads/{tid}/reopen", { params: { path: { tid } } })),
  complete: (tid: string, summary?: string) =>
    unwrap(client.POST("/api/threads/{tid}/complete", { params: { path: { tid } }, body: summary ? { summary } : {} })),
  /** One change for several tasks of a project (#176); each succeeds or is skipped on its own. */
  batch: (pid: string, action: BatchAction, ids: string[]) =>
    unwrap(client.POST("/api/projects/{pid}/threads/batch", { params: { path: { pid } }, body: { action, ids } })),
  remove: (tid: string) => unwrap(client.DELETE("/api/threads/{tid}", { params: { path: { tid } } })),
  messageAgent: (tid: string, handle: string, content: string) =>
    unwrap(client.POST("/api/threads/{tid}/agents/{handle}/message", { params: { path: { tid, handle } }, body: { content } })),
  cancelAgent: (tid: string, handle: string) => unwrap(client.POST("/api/threads/{tid}/agents/{handle}/cancel", { params: { path: { tid, handle } }, body: {} })),
  interruptMember: (tid: string, name: string) =>
    unwrap(client.POST("/api/threads/{tid}/members/{name}/interrupt", { params: { path: { tid, name } } })),
  messageMember: (tid: string, name: string, content: string) =>
    unwrap(client.POST("/api/threads/{tid}/members/{name}/message", { params: { path: { tid, name } }, body: { content }, ...idem() })),
  openPr: (tid: string, force = false) => unwrap(client.POST("/api/threads/{tid}/open-pr", { params: { path: { tid } }, body: { force } })),
  accept: (tid: string) => unwrap(client.POST("/api/threads/{tid}/accept", { params: { path: { tid } } })),
  reject: (tid: string, reason: string) => unwrap(client.POST("/api/threads/{tid}/reject", { params: { path: { tid } }, body: { reason } })),
};

export const nodes = {
  create: (name: string) => unwrap(client.POST("/api/nodes", { body: { name } })),
  update: (id: string, body: S["NodePatchInputBody"]) => unwrap(client.PATCH("/api/nodes/{id}", { params: { path: { id } }, body })),
  rotate: (id: string) => unwrap(client.POST("/api/nodes/{id}/token", { params: { path: { id } } })),
  /** 409 node_offline / no_release / upgrade_unsupported. */
  upgrade: (id: string, mode: "wait_idle" | "now" | "cancel" = "wait_idle") =>
    unwrap(client.POST("/api/nodes/{id}/upgrade", { params: { path: { id } }, body: { mode } })),
  remove: (id: string) => unwrap(client.DELETE("/api/nodes/{id}", { params: { path: { id } } })),
  /** 409 node_offline / usage_unsupported; the cards treat any failure as "keep the old numbers". */
  /** Asks the node to check its CLIs (and quota) now, up to 15 s; 409 unsupported_daemon / node_offline. */
  recheck: (id: string): Promise<NodeRecheck> => unwrap(client.POST("/api/nodes/{id}/recheck", { params: { path: { id } } })) as Promise<NodeRecheck>,
  refreshUsage: (id: string): Promise<UsageRefresh> => unwrap(client.POST("/api/nodes/{id}/usage/refresh", { params: { path: { id } } })),
  /** The user's scheduling thresholds (percent, 1–100); 422 out of range. */
  saveScheduling: (body: S["QuotaLimits"]) => unwrap(client.PUT("/api/me/scheduling", { body })),
};

/** Remote servers (api.md §3.9.1). A credential is only ever sent, never read back. */
export const servers = {
  create: (body: S["CreateServerInputBody"]) => unwrap(client.POST("/api/servers", { body })) as Promise<ServerView>,
  update: (id: string, body: S["UpdateServerInputBody"]) => unwrap(client.PATCH("/api/servers/{id}", { params: { path: { id } }, body })) as Promise<ServerView>,
  remove: (id: string) => unwrap(client.DELETE("/api/servers/{id}", { params: { path: { id } } })),
  test: (id: string) => unwrap(client.POST("/api/servers/{id}/test", { params: { path: { id } } })),
  resetHostKey: (id: string) => unwrap(client.POST("/api/servers/{id}/host-key/reset", { params: { path: { id } } })),
  setRoles: (id: string, roles: string[]) => unwrap(client.PUT("/api/servers/{id}/roles", { params: { path: { id } }, body: { roles } })) as Promise<ServerView>,
  applyRoles: () => unwrap(client.POST("/api/servers/apply-roles")),
  setProjectServers: (pid: string, list: { server_id: string; roles: string[] }[]) =>
    unwrap(client.PUT("/api/projects/{pid}/servers", { params: { path: { pid } }, body: { servers: list } })) as Promise<ProjectServersView>,
};

/** SSH keys (任务 #163): sealed on the server; only a generated key's private key comes back, once, from create. */
export const sshKeys = {
  create: (body: S["CreateSSHKeyInputBody"]) => unwrap(client.POST("/api/ssh-keys", { body })) as Promise<SshKeyCreated>,
  rename: (id: string, name: string) => unwrap(client.PATCH("/api/ssh-keys/{id}", { params: { path: { id } }, body: { name } })) as Promise<SshKeyView>,
  remove: (id: string) => unwrap(client.DELETE("/api/ssh-keys/{id}", { params: { path: { id } } })),
};

/** My own memory: every project of mine reads it (MEMORY.md + topic files). */
export const userMemory = {
  put: (name: string, body: S["MemoryBody"]) => unwrap(client.PUT("/api/me/memory/{name}", { params: { path: { name } }, body })),
  remove: (name: string) => unwrap(client.DELETE("/api/me/memory/{name}", { params: { path: { name } } })),
};

/** The user's shared folder (a bucket of the object store per user). */
export const sharedFolder = {
  enable: () => unwrap(client.POST("/api/storage/fs")),
};

export const roles = {
  save: (list: RoleView[], defaults: RoleDefaults): Promise<RolesBody> => unwrap(client.PUT("/api/roles", { body: { roles: list as S["Role"][], defaults } })) as Promise<RolesBody>,
  saveYaml: (yaml: string): Promise<RolesBody> => unwrap(client.PUT("/api/roles/yaml", { body: { yaml } })),
  randomLook: (role: string) => unwrap(client.POST("/api/roles/look/random", { body: { role } })),
};

export const skills = {
  /** zip: base64 of a zip file; files: a picked folder's text files. */
  create: (body: S["NewSkillInputBody"]) => unwrap(client.POST("/api/skills", { body })),
  remove: (id: string) => unwrap(client.DELETE("/api/skills/{id}", { params: { path: { id } } })),
  setIcon: (id: string, icon: string) => unwrap(client.PUT("/api/skills/{id}/icon", { params: { path: { id } }, body: { icon } })),
};

/** MCP servers of my library: env / header values are stored sealed and come back as ••••••. */
export const mcpServers = {
  create: (body: S["Draft"]) => unwrap(client.POST("/api/mcp-servers", { body })),
  update: (id: string, body: S["Draft"]) => unwrap(client.PUT("/api/mcp-servers/{id}", { params: { path: { id } }, body })),
  remove: (id: string) => unwrap(client.DELETE("/api/mcp-servers/{id}", { params: { path: { id } } })),
};

/** Creates flows with their delivery said (a 2.2 server takes none for "follow the project"). A server from before the
 * field refuses it: the default one is then left out, any other stays refused. */
async function createFlows<T>(drafts: FlowDraft[], send: (flows: FlowDraft[]) => Promise<T>): Promise<T> {
  const flows = drafts.map((d) => ({ ...d, delivery: d.delivery ?? DEFAULT_DELIVERY }));
  try {
    return await send(flows);
  } catch (e) {
    if (!fieldUnknown(e, "delivery") || flows.some((f) => f.delivery !== DEFAULT_DELIVERY)) throw e;
    return send(flows.map(({ delivery: _, ...flow }) => flow));
  }
}

/** Workflows (流程图): a lead follows its project's flow as a reference. */
export const workflows = {
  create: (draft: FlowDraft) => createFlows([draft], ([flow]) => unwrap(client.POST("/api/workflows", { body: flow! }))),
  /** All or none (one transaction). */
  createAll: (drafts: FlowDraft[]) => createFlows(drafts, (flows) => unwrap(client.POST("/api/workflows/batch", { body: { workflows: flows } }))),
  update: (id: string, body: FlowDraft) => unwrap(client.PUT("/api/workflows/{id}", { params: { path: { id } }, body })),
  remove: (id: string) => unwrap(client.DELETE("/api/workflows/{id}", { params: { path: { id } } })),
};

/** Standalone Git repositories and credentials (git-repos.md §6). Secrets are only ever sent. */
export const gitRepos = {
  create: (body: S["CreateGitRepoInputBody"]) => unwrap(client.POST("/api/git/repos", { body })) as Promise<GitRepoView>,
  update: (id: string, body: S["UpdateGitRepoInputBody"]) => unwrap(client.PATCH("/api/git/repos/{id}", { params: { path: { id } }, body })) as Promise<GitRepoView>,
  remove: (id: string) => unwrap(client.DELETE("/api/git/repos/{id}", { params: { path: { id } } })),
  test: (id: string) => unwrap(client.POST("/api/git/repos/{id}/test", { params: { path: { id } } })) as Promise<GitTestResult>,
  testDraft: (body: S["TestGitRepoInputBody"]) => unwrap(client.POST("/api/git/repos/test", { body })) as Promise<GitTestResult>,
  resetHostKey: (id: string) => unwrap(client.POST("/api/git/repos/{id}/host-key/reset", { params: { path: { id } } })) as Promise<GitRepoView>,
};

export const gitCredentials = {
  create: (body: S["GitCredentialInput"]) => unwrap(client.POST("/api/git/credentials", { body })) as Promise<GitCredentialView>,
  update: (id: string, body: S["UpdateGitCredInputBody"]) => unwrap(client.PATCH("/api/git/credentials/{id}", { params: { path: { id } }, body })) as Promise<GitCredentialView>,
  remove: (id: string) => unwrap(client.DELETE("/api/git/credentials/{id}", { params: { path: { id } } })),
};

export const git = {
  addToken: (body: S["NewConnectionInputBody"]) => unwrap(client.POST("/api/git/connections", { body })),
  remove: (id: string) => unwrap(client.DELETE("/api/git/connections/{id}", { params: { path: { id } } })),
  refresh: (id: string) => unwrap(client.POST("/api/git/connections/{id}/refresh", { params: { path: { id } } })),
  createApp: (organization: string) => unwrap(client.POST("/api/admin/github-app/manifest", { body: { organization } })),
  forgetApp: () => unwrap(client.DELETE("/api/admin/github-app")),
};

export const admin = {
  createUser: (body: S["AdminCreateUserInputBody"]) => unwrap(client.POST("/api/admin/users", { body })),
  updateUser: (id: string, body: S["UserPatchInputBody"]) => unwrap(client.PATCH("/api/admin/users/{id}", { params: { path: { id } }, body })),
  removeUser: (id: string) => unwrap(client.DELETE("/api/admin/users/{id}", { params: { path: { id } } })),
  rejectDeletion: (id: string) => unwrap(client.DELETE("/api/admin/users/{id}/deletion-request", { params: { path: { id } } })),
  resetPassword: (id: string) => unwrap(client.POST("/api/admin/users/{id}/password-reset", { params: { path: { id } } })),
  saveSettings: (body: AdminSettings): Promise<AdminSettings> => unwrap(client.PUT("/api/admin/settings", { body: body as S["AdminSettings"] })),
  saveCommands: (list: S["CustomCommand"][]) => unwrap(client.PUT("/api/admin/commands", { body: { commands: list } })),
  createSkill: (body: S["NewSkillInputBody"]) => unwrap(client.POST("/api/admin/skills", { body })),
  removeSkill: (id: string) => unwrap(client.DELETE("/api/admin/skills/{id}", { params: { path: { id } } })),
};

export const jobs = {
  run: (name: string) => unwrap(client.POST("/api/admin/jobs/{name}/run", { params: { path: { name } } })),
  update: (name: string, body: S["JobPatchInputBody"]) => unwrap(client.PATCH("/api/admin/jobs/{name}", { params: { path: { name } }, body })),
};

export const feedback = {
  setHandled: (id: string, handled: boolean) => unwrap(client.PATCH("/api/admin/feedback/{id}", { params: { path: { id } }, body: { handled } })),
};

export const inbox = {
  /** Marks 动态 seen up to `at` (pass the entry's raw created_at string, keeping microseconds). */
  markFeedSeen: (at: string) => unwrap(client.POST("/api/me/feed/seen", { body: { at } })),
};
