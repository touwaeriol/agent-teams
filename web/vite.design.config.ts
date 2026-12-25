// The static design demo (#175): `npx vite build -c vite.design.config.ts` → dist-design/. One classic script that
// answers its own API calls (src/design/demo), relative addresses only, fonts inlined (a sandboxed page is another
// origin to its own files). The pages around it are src/design/demo/host/, copied as they are.
import { readFileSync } from "node:fs";
import path from "node:path";
import type { Plugin } from "vite";
import base from "./vite.config";

const at = (p: string) => path.resolve(__dirname, p);

const ZH = "\0zh-locale";

/** A @fontsource stylesheet's Latin woff2 faces, with absolute file addresses. */
function latin(file: string): string {
  const faces = readFileSync(file, "utf8").match(/@font-face\s*{[^}]*}/g) ?? [];
  return faces
    .filter((f) => /-latin-\d+-normal\.woff2/.test(f))
    .map((f) => f.replace(/,\s*url\([^)]*\.woff\)\s*format\(["']woff["']\)/g, "").replace(/url\(\.\//g, `url(${path.dirname(file)}/`))
    .join("\n");
}

/** The demo is Chinese only, and its fonts are the Latin and symbol files the pages use. */
const slim: Plugin = {
  name: "design-slim",
  enforce: "pre",
  resolveId: (id) => (/locales\/(en|ko|ja)\.json$/.test(id) ? "\0no-locale" : /locales\/zh-CN\.json$/.test(id) ? ZH : id === "node:crypto" ? at("src/design/demo/nodeShim.ts") : null),
  load(id) {
    if (id === "\0no-locale") return "export default {}";
    if (id !== ZH) return null;
    // Keys are the Chinese texts themselves: write each once.
    const texts = Object.entries(JSON.parse(readFileSync(at("src/i18n/locales/zh-CN.json"), "utf8")) as Record<string, string>);
    const same = texts.filter(([k, v]) => k === v).map(([k]) => k);
    return `export default { ...Object.fromEntries(${JSON.stringify(same)}.map((k) => [k, k])), ...${JSON.stringify(Object.fromEntries(texts.filter(([k, v]) => k !== v)))} };`;
  },
  // The product's own addresses stay out of what is published.
  renderChunk: (code) => code.replaceAll("agent.prophey.ai", "console.example.com").replaceAll("ai.prophey.", "com.example.").replaceAll("touwaeriol/", "acme/"),
  transform(code, id) {
    if (id.endsWith("/src/styles/fonts.css")) return [...code.matchAll(/@import "(.+)";/g)].map((m) => latin(at(`node_modules/${m[1]}`))).join("\n");
    return /@fontsource\/.+\.css$/.test(id) ? latin(id) : null;
  },
};

export default {
  ...base,
  base: "./",
  publicDir: at("src/design/demo/host"),
  plugins: [slim, ...(base.plugins ?? [])],
  define: { ...base.define, "process.env": JSON.stringify({ MOCK_STORAGE: "off" }) },
  build: {
    outDir: at("dist-design"),
    emptyOutDir: true,
    modulePreload: false,
    cssCodeSplit: false,
    assetsInlineLimit: 1_000_000,
    chunkSizeWarningLimit: 5000,
    rollupOptions: {
      input: at("src/design/demo/main.ts"),
      output: { format: "iife", inlineDynamicImports: true, entryFileNames: "app.js", assetFileNames: "app[extname]" },
    },
  },
};
