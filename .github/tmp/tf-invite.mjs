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
const EMAIL = process.env.EMAIL;
const app = (await api('GET', '/v1/apps?filter[bundleId]=ai.prophey.agentteams')).data[0];
const internal = (await api('GET', `/v1/apps/${app.id}/betaGroups`)).data.find((g) => g.attributes.isInternalGroup);
console.log('internal group', internal?.id);
const users = await api('GET', `/v1/users?filter[username]=${encodeURIComponent(EMAIL)}`);
console.log('users', JSON.stringify(users?.data?.map((u) => ({ id: u.id, ...u.attributes }))));
const invs = await api('GET', `/v1/userInvitations?filter[email]=${encodeURIComponent(EMAIL)}`);
console.log('invitations', JSON.stringify(invs?.data?.map((u) => u.attributes)));
if (users && !users.data.length && invs && !invs.data.length)
  console.log('invite', JSON.stringify((await api('POST', '/v1/userInvitations', { type: 'userInvitations', attributes: { email: EMAIL, firstName: 'wanaide01', lastName: 'Tester', roles: ['DEVELOPER'], allAppsVisible: true, provisioningAllowed: false } }))?.data?.attributes));
const t = await api('POST', '/v1/betaTesters', { type: 'betaTesters', attributes: { email: EMAIL, firstName: 'wanaide01', lastName: 'Tester' }, relationships: { betaGroups: { data: [{ type: 'betaGroups', id: internal.id }] } } });
console.log('betaTester', JSON.stringify(t?.data?.attributes));
