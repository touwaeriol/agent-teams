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
const b = await api('GET', `/v1/builds?filter[app]=${app.id}&sort=-uploadedDate&limit=3&include=preReleaseVersion`);
const ver = Object.fromEntries((b.included ?? []).map((v) => [v.id, v.attributes.version]));
for (const x of b.data) console.log('build', ver[x.relationships.preReleaseVersion.data.id], x.attributes.version, x.attributes.processingState);
for (const l of (await api('GET', `/v1/apps/${app.id}/betaAppLocalizations`))?.data ?? []) console.log('loc', l.attributes.locale, 'desc', !!l.attributes.description, 'privacy', l.attributes.privacyPolicyUrl);
