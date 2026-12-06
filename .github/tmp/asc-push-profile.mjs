import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const {
  ASC_API_KEY_ID: kid,
  ASC_API_ISSUER_ID: iss,
  ASC_API_KEY_P8: p8,
  IOS_DIST_P12: p12B64,
  IOS_DIST_P12_PASSWORD: p12Password,
} = process.env;

for (const [k, v] of Object.entries({
  ASC_API_KEY_ID: kid,
  ASC_API_ISSUER_ID: iss,
  ASC_API_KEY_P8: p8,
  IOS_DIST_P12: p12B64,
  IOS_DIST_P12_PASSWORD: p12Password,
})) {
  if (!v) {
    console.error(`missing required env: ${k}`);
    process.exit(1);
  }
}

function extractLocalP12Cert() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'asc-p12-'));
  try {
    const p12Path = path.join(dir, 'dist.p12');
    fs.writeFileSync(p12Path, Buffer.from(p12B64, 'base64'));
    const env = { ...process.env, P12_PASS: p12Password };
    let pem;
    try {
      pem = execFileSync('openssl', ['pkcs12', '-in', p12Path, '-clcerts', '-nokeys', '-passin', 'env:P12_PASS'], {
        env,
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'pipe'],
      });
    } catch {
      pem = execFileSync('openssl', ['pkcs12', '-legacy', '-in', p12Path, '-clcerts', '-nokeys', '-passin', 'env:P12_PASS'], {
        env,
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'pipe'],
      });
    }
    return new crypto.X509Certificate(pem);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const normSerial = (s) => String(s || '').replace(/^0+/, '').toUpperCase();
const localCert = extractLocalP12Cert();

const b64url = (o) => Buffer.from(typeof o === 'string' ? o : JSON.stringify(o)).toString('base64url');
const now = Math.floor(Date.now() / 1000);
const head = b64url({ alg: 'ES256', kid, typ: 'JWT' });
const payload = b64url({ iss, iat: now, exp: now + 900, aud: 'appstoreconnect-v1' });
const sig = crypto.sign('sha256', Buffer.from(`${head}.${payload}`), { key: p8, dsaEncoding: 'ieee-p1363' }).toString('base64url');
const jwt = `${head}.${payload}.${sig}`;

async function asc(method, urlPath, bodyData) {
  const res = await fetch(`https://api.appstoreconnect.apple.com${urlPath}`, {
    method,
    headers: {
      Authorization: `Bearer ${jwt}`,
      ...(bodyData ? { 'Content-Type': 'application/json' } : {}),
    },
    body: bodyData ? JSON.stringify({ data: bodyData }) : undefined,
  });
  const text = await res.text();
  let json = {};
  if (text) {
    try {
      json = JSON.parse(text);
    } catch {
      json = {};
    }
  }
  console.log(`${method} ${urlPath} -> ${res.status}`);
  if (!res.ok) {
    const safeErrors = Array.isArray(json.errors)
      ? json.errors.map((e) => ({ status: e.status, code: e.code, title: e.title, detail: e.detail }))
      : [{ status: String(res.status), title: res.statusText }];
    console.error('ASC API error:', JSON.stringify(safeErrors));
    process.exit(1);
  }
  return json;
}

function matchesLocalCert(certResource) {
  const content = certResource?.attributes?.certificateContent;
  if (content) {
    const remote = new crypto.X509Certificate(Buffer.from(content, 'base64'));
    if (remote.fingerprint256 === localCert.fingerprint256) return true;
  }
  const remoteSerial = certResource?.attributes?.serialNumber;
  return Boolean(remoteSerial && normSerial(remoteSerial) === normSerial(localCert.serialNumber));
}

const BUNDLE_IDENTIFIER = 'ai.prophey.agentteams';
const PROFILE_NAME = 'Agent Teams App Store';

// 1. Find Bundle ID & capabilities
const bundles = await asc('GET', `/v1/bundleIds?filter[identifier]=${encodeURIComponent(BUNDLE_IDENTIFIER)}`);
const bundle = (bundles.data || []).find((b) => b.attributes?.identifier === BUNDLE_IDENTIFIER);
if (!bundle) {
  console.error(`bundleId not found: ${BUNDLE_IDENTIFIER}`);
  process.exit(1);
}
console.log('bundleId:', JSON.stringify({ id: bundle.id, identifier: bundle.attributes.identifier, platform: bundle.attributes.platform }));

let capsResp = await asc('GET', `/v1/bundleIds/${bundle.id}/bundleIdCapabilities`);
let capTypes = (capsResp.data || []).map((c) => c.attributes?.capabilityType);
console.log('capabilities before:', JSON.stringify(capTypes));

if (!capTypes.includes('PUSH_NOTIFICATIONS')) {
  await asc('POST', '/v1/bundleIdCapabilities', {
    type: 'bundleIdCapabilities',
    attributes: { capabilityType: 'PUSH_NOTIFICATIONS' },
    relationships: {
      bundleId: { data: { type: 'bundleIds', id: bundle.id } },
    },
  });
  capsResp = await asc('GET', `/v1/bundleIds/${bundle.id}/bundleIdCapabilities`);
  capTypes = (capsResp.data || []).map((c) => c.attributes?.capabilityType);
  console.log('capabilities after:', JSON.stringify(capTypes));
} else {
  console.log('PUSH_NOTIFICATIONS already enabled');
}

// 2. Find existing "Agent Teams App Store" IOS_APP_STORE profile and verify certificate against IOS_DIST_P12
const profilesResp = await asc(
  'GET',
  `/v1/profiles?filter[name]=${encodeURIComponent(PROFILE_NAME)}&filter[profileType]=IOS_APP_STORE`,
);
const existingProfiles = (profilesResp.data || []).filter(
  (p) => p.attributes?.name === PROFILE_NAME && p.attributes?.profileType === 'IOS_APP_STORE',
);

let matchedCertId = null;

for (const prof of existingProfiles) {
  console.log(
    'existing profile:',
    JSON.stringify({
      id: prof.id,
      name: prof.attributes?.name,
      profileState: prof.attributes?.profileState,
      expirationDate: prof.attributes?.expirationDate,
    }),
  );
  const profCerts = await asc('GET', `/v1/profiles/${prof.id}/certificates`);
  const certSummaries = (profCerts.data || []).map((c) => {
    const matched = matchesLocalCert(c);
    if (matched) matchedCertId = c.id;
    return {
      id: c.id,
      certificateType: c.attributes?.certificateType,
      expirationDate: c.attributes?.expirationDate,
      matchesDistP12: matched,
    };
  });
  console.log('profile certificates:', JSON.stringify(certSummaries));
}

if (!matchedCertId) {
  const allCerts = await asc('GET', '/v1/certificates?limit=200');
  const found = (allCerts.data || []).find((c) => matchesLocalCert(c));
  if (!found) {
    console.error('no certificate in App Store Connect matches IOS_DIST_P12');
    process.exit(1);
  }
  matchedCertId = found.id;
  console.log('matched certificate from /v1/certificates:', JSON.stringify({ id: found.id, expirationDate: found.attributes?.expirationDate }));
}

for (const prof of existingProfiles) {
  await asc('DELETE', `/v1/profiles/${prof.id}`);
}

const created = await asc('POST', '/v1/profiles', {
  type: 'profiles',
  attributes: {
    name: PROFILE_NAME,
    profileType: 'IOS_APP_STORE',
  },
  relationships: {
    bundleId: {
      data: { type: 'bundleIds', id: bundle.id },
    },
    certificates: {
      data: [{ type: 'certificates', id: matchedCertId }],
    },
  },
});

const newProf = created.data;
console.log(
  'created profile:',
  JSON.stringify({
    id: newProf?.id,
    name: newProf?.attributes?.name,
    profileType: newProf?.attributes?.profileType,
    profileState: newProf?.attributes?.profileState,
    expirationDate: newProf?.attributes?.expirationDate,
    certificateId: matchedCertId,
  }),
);
