// @vitest-environment jsdom
// Public Markdown documents (/node-docker.md): slugs, outline, highlighting, what the copy buttons copy, the
// optional markdown.ts hooks, and the page itself (rendered from ?raw=1, public for signed-out visitors).
import { QueryClient } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import type { Element, Root } from "hast";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { markdownTree, renderMarkdown } from "@/lib/markdown";
import { anchorHeadings, codeText, decorateDoc, highlightCode, rawPath, slugger, slugify, textOf } from "@/lib/publicDoc";
import PublicDoc from "@/pages/PublicDoc.vue";
import { guard, makeRouter } from "@/router";

vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn() } }));

const find = (node: Root | Element, tag: string): Element[] =>
  node.children.flatMap((c) => (c.type === "element" ? [...(c.tagName === tag ? [c] : []), ...find(c, tag)] : []));

describe("slugs", () => {
  it("keeps CJK letters and digits, drops punctuation", () => {
    expect(slugify("3. 方式二：Docker Compose（推荐）")).toBe("3-方式二docker-compose推荐");
    expect(slugify("给 AI 助手的要点")).toBe("给-ai-助手的要点");
    expect(slugify("！？")).toBe("section");
  });
  it("makes repeated headings unique", () => {
    const slug = slugger();
    expect(["排错", "排错", "排错", "排错-1"].map(slug)).toEqual(["排错", "排错-1", "排错-2", "排错-1-1"]);
  });
});

describe("anchorHeadings", () => {
  const md = "# 标题\n\n## 一、准备\n\n### 细节\n\n#### 更深\n\n## 一、准备\n\n# 第二个一级";
  it("returns the first h1 as title and the h2/h3 outline with unique ids", () => {
    const info = anchorHeadings(markdownTree(md));
    expect(info.title).toBe("标题");
    expect(info.outline).toEqual([
      { id: "一准备", text: "一、准备", depth: 2 },
      { id: "细节", text: "细节", depth: 3 },
      { id: "一准备-1", text: "一、准备", depth: 2 },
    ]);
  });
  it("puts the id and a # link on every heading", () => {
    const tree = markdownTree(md);
    anchorHeadings(tree);
    const [h2] = find(tree, "h2");
    expect(h2.properties.id).toBe("一准备");
    expect(find(h2, "a")[0].properties).toMatchObject({ href: "#一准备", className: ["doc-anchor"] });
    expect(textOf(find(tree, "h4")[0])).toBe("更深#");
  });
});

describe("code blocks", () => {
  it("highlights registered languages and their aliases, leaves others plain", () => {
    const tree = markdownTree("```bash\necho \"$HOME\"\n```\n\n```sh\necho 1\n```\n\n```yaml\na: 1\n```\n\n```env\nA=1\n```\n\n```json\n{\"a\": 1}\n```\n\n```rust\nfn x() {}\n```");
    highlightCode(tree);
    const codes = find(tree, "code");
    expect(codes.slice(0, 5).every((c) => (c.properties.className as string[]).includes("hljs") && find(c, "span").length > 0)).toBe(true);
    expect(find(codes[5], "span")).toHaveLength(0);
    expect(textOf(codes[0])).toBe('echo "$HOME"\n');
  });
  it("copies the code without the trailing line ending", () => {
    expect(codeText("a\nb\n")).toBe("a\nb");
    expect(codeText("a\r\n")).toBe("a");
    expect(codeText("a\n\n")).toBe("a\n");
  });
  it("reads the source from ?raw=1", () => {
    expect(rawPath("/node-docker.md")).toBe("/node-docker.md?raw=1");
  });
});

describe("markdown.ts optional hooks", () => {
  const md = "# T\n\n```bash\nls\n```";
  const html = (vnode: ReturnType<typeof renderMarkdown>) => mount({ render: () => vnode }).html();
  it("renders the same without them", () => {
    expect(html(renderMarkdown(md, undefined, {}))).toBe(html(renderMarkdown(md)));
    expect(html(renderMarkdown(md))).not.toMatch(/id=|hljs/);
  });
  it("applies decorate and components when given", () => {
    const out = html(renderMarkdown(md, undefined, { decorate: decorateDoc, components: { pre: { template: '<div class="custom"><pre><slot /></pre></div>' } } }));
    expect(out).toContain('id="t"');
    expect(out).toContain("hljs");
    expect(out).toContain('class="custom"');
  });
});

describe("PublicDoc page", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("is a public route outside the shells", async () => {
    const router = makeRouter(new QueryClient(), createMemoryHistory());
    const route = router.resolve("/node-docker.md");
    expect(route.meta.public).toBe(true);
    expect(route.matched).toHaveLength(1);
    expect(guard(route, null)).toBe(true);
  });

  async function show(fetchImpl: () => Promise<Response>) {
    const fetchMock = vi.fn(fetchImpl);
    vi.stubGlobal("fetch", fetchMock);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/node-docker.md", component: PublicDoc }] });
    await router.push("/node-docker.md");
    const wrapper = mount(PublicDoc, { global: { plugins: [router] } });
    await flushPromises();
    return { wrapper, fetchMock };
  }

  it("renders the raw Markdown with outline, highlighting, copy buttons and the title", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const md = "# 节点指南\n\n<b>raw</b>\n\n## 安装\n\n```bash\ndocker run x\n```\n";
    const { wrapper, fetchMock } = await show(() => Promise.resolve(new Response(md)));
    expect(fetchMock).toHaveBeenCalledWith("/node-docker.md?raw=1", expect.anything());
    expect(document.title).toBe("节点指南");
    expect(wrapper.find("nav a").attributes("href")).toBe("#安装");
    expect(wrapper.find("h2#安装").exists()).toBe(true);
    expect(wrapper.find("code.hljs").exists()).toBe(true);
    expect(wrapper.find("b").exists()).toBe(false);
    expect(wrapper.text()).toContain("<b>raw</b>");
    expect(wrapper.find('a[href="/node-docker.md?raw=1"]').exists()).toBe(true);
    await wrapper.find("pre + button").trigger("click");
    expect(writeText).toHaveBeenLastCalledWith("docker run x");
    const copyAll = wrapper.findAll("button").find((b) => b.text().includes("AI"));
    await copyAll!.trigger("click");
    expect(writeText).toHaveBeenLastCalledWith(md);
  });

  it("shows the empty state when the document cannot be loaded", async () => {
    const { wrapper } = await show(() => Promise.resolve(new Response("no", { status: 500 })));
    expect(wrapper.text()).toContain("文档加载失败");
  });
});
