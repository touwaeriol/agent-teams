// Downloads the active App Store provisioning profile from the App Store Connect API
// using an ES256 JWT signed with the team API key (.p8), avoiding a static profile secret.
// The CLI fetches the profile of the edition being built (AGENT_TEAMS_EDITION, ../editions.json).
import crypto from "node:crypto";
import { writeFileSync } from "node:fs";
import { DEFAULT_EDITION, edition } from "./edition.mjs";

const ASC_ORIGIN = "https://api.appstoreconnect.apple.com";
export const DEFAULT_PROFILE_NAME = edition(DEFAULT_EDITION).iosProfile;

const b64url = (v) => Buffer.from(typeof v === "string" ? v : JSON.stringify(v)).toString("base64url");

export function signAscJwt({ keyId, issuerId, privateKey, now = Math.floor(Date.now() / 1000) }) {
  const header = b64url({ alg: "ES256", kid: keyId, typ: "JWT" });
  const payload = b64url({ iss: issuerId, iat: now, exp: now + 600, aud: "appstoreconnect-v1" });
  const sig = crypto.sign("sha256", Buffer.from(`${header}.${payload}`), {
    key: String(privateKey).trim(),
    dsaEncoding: "ieee-p1363",
  });
  return `${header}.${payload}.${sig.toString("base64url")}`;
}

export async function fetchAppStoreProfile({
  keyId,
  issuerId,
  privateKey,
  name = DEFAULT_PROFILE_NAME,
  fetchImpl = fetch,
}) {
  const token = signAscJwt({ keyId, issuerId, privateKey });
  const query = new URLSearchParams({
    "filter[name]": name,
    "filter[profileType]": "IOS_APP_STORE",
    "filter[profileState]": "ACTIVE",
  });
  const res = await fetchImpl(`${ASC_ORIGIN}/v1/profiles?${query}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    const detail = Array.isArray(body.errors)
      ? body.errors.map((e) => `${e.code ?? res.status}: ${e.detail ?? e.title ?? ""}`).join("; ")
      : res.statusText;
    throw new Error(`App Store Connect GET /v1/profiles failed (${res.status}): ${detail}`);
  }
  const match = (body.data ?? []).find(
    (p) =>
      p.attributes?.name === name &&
      p.attributes?.profileType === "IOS_APP_STORE" &&
      p.attributes?.profileState === "ACTIVE",
  );
  const content = match?.attributes?.profileContent;
  if (!content) {
    throw new Error(`Active IOS_APP_STORE profile "${name}" not found in App Store Connect`);
  }
  return {
    id: match.id,
    name: match.attributes.name,
    expirationDate: match.attributes.expirationDate,
    bytes: Buffer.from(content, "base64"),
  };
}

if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith("fetch-ios-profile.mjs")) {
  const outPath = process.argv[2];
  if (!outPath) throw new Error("usage: node scripts/fetch-ios-profile.mjs <output-path>");
  const profile = await fetchAppStoreProfile({
    keyId: process.env.ASC_API_KEY_ID,
    issuerId: process.env.ASC_API_ISSUER_ID,
    privateKey: process.env.ASC_API_KEY_P8,
    name: edition().iosProfile,
  });
  writeFileSync(outPath, profile.bytes);
  console.log(`Fetched profile "${profile.name}" (id=${profile.id}, expires=${profile.expirationDate})`);
}
