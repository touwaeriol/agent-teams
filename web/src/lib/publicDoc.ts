// A public Markdown document page (/node-docker.md): heading anchors and outline, code highlighting and the
// text a code block's copy button copies. Imported only by pages/PublicDoc.vue, so lowlight stays in its chunk.
import type { Element, ElementContent, Root, RootContent } from "hast";
import bash from "highlight.js/lib/languages/bash";
import ini from "highlight.js/lib/languages/ini";
import json from "highlight.js/lib/languages/json";
import yaml from "highlight.js/lib/languages/yaml";
import { createLowlight } from "lowlight";

const lowlight = createLowlight({ bash, ini, json, yaml });
lowlight.registerAlias({ bash: ["shell", "console"], ini: ["env", "dotenv"] });

export interface OutlineItem {
  id: string;
  text: string;
  depth: 2 | 3;
}

export interface DocInfo {
  /** The first level-one heading ("" when there is none). */
  title: string;
  /** The h2 / h3 headings, in order. */
  outline: OutlineItem[];
}

type Node = Root | ElementContent;

/** The plain text of a hast node. */
export function textOf(node: Node): string {
  if (node.type === "text") return node.value;
  return "children" in node ? node.children.map((c) => textOf(c as Node)).join("") : "";
}

/** GitHub-style slug: lowercase, letters (any script) and digits kept, spaces become "-", other characters dropped. */
export function slugify(text: string): string {
  return (
    text
      .trim()
      .toLowerCase()
      .replace(/[^\p{L}\p{N}\s_-]/gu, "")
      .replace(/\s+/g, "-") || "section"
  );
}

/** A slugger that makes repeated slugs unique ("a", "a-1", "a-2"). */
export function slugger(): (text: string) => string {
  const seen = new Set<string>();
  return (text) => {
    const base = slugify(text);
    let slug = base;
    for (let n = 1; seen.has(slug); n++) slug = `${base}-${n}`;
    seen.add(slug);
    return slug;
  };
}

const HEADING = /^h([1-6])$/;

function elements(node: Root | Element): Element[] {
  return (node.children as RootContent[]).filter((c): c is Element => c.type === "element");
}

/** Gives every heading an id and a hover "#" link, and returns the title and the h2 / h3 outline. */
export function anchorHeadings(tree: Root): DocInfo {
  const slug = slugger();
  const info: DocInfo = { title: "", outline: [] };
  const walk = (node: Root | Element): void => {
    for (const el of elements(node)) {
      const depth = Number(HEADING.exec(el.tagName)?.[1] ?? 0);
      if (!depth) {
        walk(el);
        continue;
      }
      const text = textOf(el).trim();
      const id = slug(text);
      el.properties.id = id;
      el.children.push({ type: "element", tagName: "a", properties: { href: `#${id}`, className: ["doc-anchor"], ariaHidden: "true", tabIndex: -1 }, children: [{ type: "text", value: "#" }] });
      if (depth === 1 && !info.title) info.title = text;
      if (depth === 2 || depth === 3) info.outline.push({ id, text, depth });
    }
  };
  walk(tree);
  return info;
}

/** The language of a fenced code block (`language-bash` → "bash"). */
function codeLanguage(code: Element): string {
  const classes = code.properties.className;
  const cls = Array.isArray(classes) ? classes.map(String).find((c) => c.startsWith("language-")) : undefined;
  return cls?.slice("language-".length) ?? "";
}

/** Colours the code blocks whose language is registered (bash/sh, yaml, json, ini/env); others stay plain. */
export function highlightCode(node: Root | Element): void {
  for (const el of elements(node)) {
    const code = el.tagName === "pre" ? elements(el).find((c) => c.tagName === "code") : undefined;
    if (!code) {
      highlightCode(el);
      continue;
    }
    const lang = codeLanguage(code);
    if (!lowlight.registered(lang)) continue;
    code.children = lowlight.highlight(lang, textOf(code)).children as ElementContent[];
    code.properties.className = [...((code.properties.className as string[]) ?? []), "hljs"];
  }
}

/** Anchors, outline and highlighting of a document tree (from markdownTree). */
export function decorateDoc(tree: Root): DocInfo {
  highlightCode(tree);
  return anchorHeadings(tree);
}

/** What a code block's copy button copies: the code as written, without the line ending Markdown adds. */
export function codeText(text: string): string {
  return text.replace(/\r?\n$/, "");
}

/** The raw source of a document page: the same address with ?raw=1 (the server sends Markdown, not the app). */
export function rawPath(path: string): string {
  return `${path}?raw=1`;
}
