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
console.log('app', app.id, app.attributes.name);
const builds = (await api('GET', `/v1/builds?filter[app]=${app.id}&sort=-uploadedDate&limit=5&include=preReleaseVersion,buildBetaDetail`));
for (const b of builds.data) console.log('build', b.id, b.attributes.version, b.attributes.processingState, 'enc', b.attributes.usesNonExemptEncryption, 'expired', b.attributes.expired);
for (const d of builds.included ?? []) console.log('incl', d.type, d.id, JSON.stringify(d.attributes));
const groups = (await api('GET', `/v1/apps/${app.id}/betaGroups`)).data;
for (const g of groups) console.log('group', g.id, JSON.stringify(g.attributes));
let pub = groups.find((g) => !g.attributes.isInternalGroup && g.attributes.publicLinkEnabled) ?? groups.find((g) => !g.attributes.isInternalGroup);
if (!pub) pub = (await api('POST', '/v1/betaGroups', { type: 'betaGroups', attributes: { name: 'Public', publicLinkEnabled: true, publicLinkLimitEnabled: false, feedbackEnabled: true }, relationships: { app: { data: { type: 'apps', id: app.id } } } }))?.data;
else if (!pub.attributes.publicLinkEnabled) pub = (await api('PATCH', `/v1/betaGroups/${pub.id}`, { type: 'betaGroups', id: pub.id, attributes: { publicLinkEnabled: true, publicLinkLimitEnabled: false } }))?.data;
console.log('PUBLIC GROUP', pub?.id, JSON.stringify(pub?.attributes));
const latest = builds.data.find((b) => b.attributes.processingState === 'VALID' && !b.attributes.expired);
if (latest && latest.attributes.usesNonExemptEncryption == null) await api('PATCH', `/v1/builds/${latest.id}`, { type: 'builds', id: latest.id, attributes: { usesNonExemptEncryption: false } });
if (pub && latest) console.log('add build', latest.attributes.version, (await api('POST', `/v1/betaGroups/${pub.id}/relationships/builds`, [{ type: 'builds', id: latest.id }])) !== null);
console.log('reviewDetail', JSON.stringify((await api('GET', `/v1/apps/${app.id}/betaAppReviewDetail`))?.data?.attributes));
console.log('localizations', JSON.stringify((await api('GET', `/v1/apps/${app.id}/betaAppLocalizations`))?.data?.map((l) => l.attributes)));
console.log('submissions', JSON.stringify((await api('GET', `/v1/betaAppReviewSubmissions?filter[build]=${latest?.id}`))?.data?.map((s) => s.attributes)));
if (SUBMIT === '1' && latest) console.log('submit', JSON.stringify((await api('POST', '/v1/betaAppReviewSubmissions', { type: 'betaAppReviewSubmissions', relationships: { build: { data: { type: 'builds', id: latest.id } } } }))?.data?.attributes));
