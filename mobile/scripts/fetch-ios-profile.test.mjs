import assert from "node:assert/strict";
import crypto from "node:crypto";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { DEFAULT_PROFILE_NAME, fetchAppStoreProfile, signAscJwt } from "./fetch-ios-profile.mjs";

const { privateKey, publicKey } = crypto.generateKeyPairSync("ec", { namedCurve: "P-256" });
const pemKey = privateKey.export({ type: "pkcs8", format: "pem" });

test("signAscJwt builds a valid ES256 token for appstoreconnect-v1", () => {
  const token = signAscJwt({ keyId: "KEY123", issuerId: "ISS456", privateKey: `\n${pemKey}\n`, now: 1700000000 });
  const parts = token.split(".");
  assert.equal(parts.length, 3);
  const header = JSON.parse(Buffer.from(parts[0], "base64url").toString("utf8"));
  const payload = JSON.parse(Buffer.from(parts[1], "base64url").toString("utf8"));
  assert.deepEqual(header, { alg: "ES256", kid: "KEY123", typ: "JWT" });
  assert.deepEqual(payload, { iss: "ISS456", iat: 1700000000, exp: 1700000600, aud: "appstoreconnect-v1" });
  const ok = crypto.verify(
    "sha256",
    Buffer.from(`${parts[0]}.${parts[1]}`),
    { key: publicKey, dsaEncoding: "ieee-p1363" },
    Buffer.from(parts[2], "base64url"),
  );
  assert.equal(ok, true);
});

test("fetchAppStoreProfile selects the active IOS_APP_STORE profile and decodes bytes", async () => {
  let calledUrl = "";
  let authHeader = "";
  const rawBytes = Buffer.from("mock-mobileprovision-binary");
  const profile = await fetchAppStoreProfile({
    keyId: "KEY123",
    issuerId: "ISS456",
    privateKey: pemKey,
    fetchImpl: async (url, init) => {
      calledUrl = String(url);
      authHeader = init.headers.Authorization;
      return {
        ok: true,
        status: 200,
        json: async () => ({
          data: [
            {
              id: "OLD1",
              attributes: {
                name: DEFAULT_PROFILE_NAME,
                profileType: "IOS_APP_STORE",
                profileState: "INVALID",
                profileContent: Buffer.from("stale").toString("base64"),
              },
            },
            {
              id: "ACT2",
              attributes: {
                name: DEFAULT_PROFILE_NAME,
                profileType: "IOS_APP_STORE",
                profileState: "ACTIVE",
                expirationDate: "2027-12-04T05:12:48.000+00:00",
                profileContent: rawBytes.toString("base64"),
              },
            },
          ],
        }),
      };
    },
  });

  assert.match(calledUrl, /^https:\/\/api\.appstoreconnect\.apple\.com\/v1\/profiles\?/);
  assert.match(calledUrl, /filter%5Bname%5D=Agent\+Teams\+App\+Store/);
  assert.match(calledUrl, /filter%5BprofileType%5D=IOS_APP_STORE/);
  assert.match(calledUrl, /filter%5BprofileState%5D=ACTIVE/);
  assert.match(authHeader, /^Bearer /);
  assert.equal(profile.id, "ACT2");
  assert.deepEqual(profile.bytes, rawBytes);
});

test("fetchAppStoreProfile surfaces HTTP errors and missing active profiles", async () => {
  await assert.rejects(
    () =>
      fetchAppStoreProfile({
        keyId: "KEY123",
        issuerId: "ISS456",
        privateKey: pemKey,
        fetchImpl: async () => ({
          ok: false,
          status: 403,
          statusText: "Forbidden",
          json: async () => ({ errors: [{ code: "FORBIDDEN_ERROR", detail: "not allowed" }] }),
        }),
      }),
    /403.*FORBIDDEN_ERROR: not allowed/,
  );

  await assert.rejects(
    () =>
      fetchAppStoreProfile({
        keyId: "KEY123",
        issuerId: "ISS456",
        privateKey: pemKey,
        fetchImpl: async () => ({ ok: true, status: 200, json: async () => ({ data: [] }) }),
      }),
    /not found/,
  );
});

test("mobile.yml fetches the provisioning profile via ASC API instead of IOS_PROVISION_PROFILE", () => {
  const workflow = readFileSync(new URL("../../.github/workflows/mobile.yml", import.meta.url), "utf8");
  assert.doesNotMatch(workflow, /IOS_PROVISION_PROFILE/);
  assert.match(workflow, /node scripts\/fetch-ios-profile\.mjs "\$profile"/);
});
