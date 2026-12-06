// Guards the iOS WKWebView scroll lock, Capacitor config, and local utility page anti-bounce styles.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const read = (rel) => readFileSync(new URL(rel, import.meta.url), "utf8");
const readJson = (rel) => JSON.parse(read(rel));

test("capacitor.config.json locks iOS scrolling, keyboard resize, and matches package.json version", () => {
  const pkg = readJson("../package.json");
  const cfg = readJson("../capacitor.config.json");
  assert.equal(cfg.ios?.scrollEnabled, false);
  assert.equal(cfg.ios?.contentInset, "never");
  assert.equal(cfg.plugins?.Keyboard?.resize, "none");
  assert.equal(cfg.appendUserAgent, `AgentTeamsApp/${pkg.version}`);
});

test("clients/connect/page.css prevents rubber-band bounce and horizontal drag on html and body", () => {
  const css = read("../../clients/connect/page.css");
  const htmlRule = css.match(/(?:^|\n)html\s*\{([^}]*)\}/)?.[1] ?? "";
  const bodyRule = css.match(/(?:^|\n)body\s*\{([^}]*)\}/)?.[1] ?? "";
  assert.match(htmlRule, /overscroll-behavior:\s*none;/);
  assert.match(bodyRule, /overflow-x:\s*hidden;/);
  assert.match(bodyRule, /overflow-y:\s*auto;/);
  assert.match(bodyRule, /overscroll-behavior:\s*none;/);
});

test("SceneDelegate uses LockedBridgeViewController to lock WKWebView.scrollView and KVO-guard it", () => {
  const swift = read("../ios/App/App/SceneDelegate.swift");
  assert.match(swift, /final class LockedBridgeViewController:\s*CAPBridgeViewController/);
  assert.match(swift, /window\?\.rootViewController\s*=\s*LockedBridgeViewController\(\)/);
  assert.doesNotMatch(swift, /window\?\.rootViewController\s*=\s*CAPBridgeViewController\(\)/);

  for (const snippet of [
    "scrollView.bounces = false",
    "scrollView.alwaysBounceVertical = false",
    "scrollView.alwaysBounceHorizontal = false",
    "scrollView.bouncesZoom = false",
    "scrollView.isScrollEnabled = false",
    "scrollView.contentInsetAdjustmentBehavior = .never",
    "scrollView.setContentOffset(.zero, animated: false)",
    "scrollView.observe(\\.contentOffset",
    "scrollView.observe(\\.isScrollEnabled",
    "scrollView.observe(\\.bounces",
  ]) {
    assert.ok(swift.includes(snippet), `SceneDelegate.swift lacks ${snippet}`);
  }
});
