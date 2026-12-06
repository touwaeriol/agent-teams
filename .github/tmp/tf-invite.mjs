// Temporary: create/enable a TestFlight public link for ai.prophey.agentteams and print state.
import crypto from 'node:crypto';
const { ASC_API_KEY_ID: kid, ASC_API_ISSUER_ID: iss, ASC_API_KEY_P8: p8, SUBMIT } = process.env;
const b64 = (o) => Buffer.from(typeof o === 'string' ? o : JSON.stringify(o)).toString('base64url');
const now = Math.floor(Date.now() / 1000);
const head = b64({ alg: 'ES256', kid, typ: 'JWT' }), body = b64({ iss, iat: now, exp: now + 1100, aud: 'appstoreconnect-v1' });
const sig = crypto.sign('sha256', Buffer.from(`${head}.${body}`), { key: p8, dsaEncoding: 'ieee-p1363' }).toString('base64url');
const jwt = `${head}.${body}.${sig}`;
async function api(method, path, data) {
  const r = await fetch(`https://api.appstoreconnect.apple.com${path}`, { method, headers: { Authorization: `Bearer ${jwt}`, 'Content-Type': 'application/json' }, body: data ? JSON.stringify({ data }) : undefined });
  const t = await r.text(); const j = t ? JSON.parse(t) : {};
  if (!r.ok) { console.log(`!! ${method} ${path} -> ${r.status}`, JSON.stringify(j.errors ?? j)); return null; }
  return j;
}
const app = (await api('GET', '/v1/apps?filter[bundleId]=ai.prophey.agentteams')).data[0];
const desc = 'Agent Teams 让你在自己的机器上运行 AI 编程员工团队（Claude Code、Codex）。连接服务器后，可以和项目统筹对话、创建讨论串分派任务、跟进进度并查看成果和 PR。';
const loc = (await api('GET', `/v1/apps/${app.id}/betaAppLocalizations`)).data.find((l) => l.attributes.locale === 'zh-Hans');
console.log('desc', (await api('PATCH', `/v1/betaAppLocalizations/${loc.id}`, { type: 'betaAppLocalizations', id: loc.id, attributes: { description: desc } })) !== null);
const build = (await api('GET', `/v1/builds?filter[app]=${app.id}&sort=-uploadedDate&limit=1`)).data[0];
console.log('build', build.attributes.version, build.attributes.processingState);
const pub = (await api('GET', `/v1/apps/${app.id}/betaGroups`)).data.find((g) => g.attributes.name === 'Public');
console.log('add', (await api('POST', `/v1/betaGroups/${pub.id}/relationships/builds`, [{ type: 'builds', id: build.id }])) !== null);
console.log('submit', JSON.stringify((await api('POST', '/v1/betaAppReviewSubmissions', { type: 'betaAppReviewSubmissions', relationships: { build: { data: { type: 'builds', id: build.id } } } }))?.data?.attributes));
console.log('beta', JSON.stringify((await api('GET', `/v1/builds/${build.id}/buildBetaDetail`))?.data?.attributes));
