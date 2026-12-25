// Just enough of Node's Buffer and node:crypto for the mock API (web/mock) to run in a page.
type Encoding = "utf8" | "base64";

const fromBase64 = (s: string) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
const encode = (v: string, enc?: Encoding) => (enc === "base64" ? fromBase64(v) : new TextEncoder().encode(v));

export class NodeBuffer extends Uint8Array {
  static override from(v: unknown, enc?: unknown): NodeBuffer {
    const bytes = typeof v === "string" ? encode(v, enc as Encoding) : new Uint8Array(v as ArrayLike<number>);
    const out = new NodeBuffer(bytes.length);
    out.set(bytes);
    return out;
  }
  static alloc = (n: number) => new NodeBuffer(n);
  static byteLength = (s: string) => new TextEncoder().encode(s).length;
  static concat(list: Uint8Array[]): NodeBuffer {
    const out = new NodeBuffer(list.reduce((n, b) => n + b.length, 0));
    let at = 0;
    for (const b of list) {
      out.set(b, at);
      at += b.length;
    }
    return out;
  }
  override toString(enc: Encoding = "utf8"): string {
    if (enc !== "base64") return new TextDecoder().decode(this);
    let s = "";
    for (let i = 0; i < this.length; i += 0x8000) s += String.fromCharCode(...this.subarray(i, i + 0x8000));
    return btoa(s);
  }
  // Also finds a run of bytes, as the multipart parser asks.
  override indexOf(needle: number | string | Uint8Array, start = 0): number {
    if (typeof needle === "number") return super.indexOf(needle, start);
    const want = typeof needle === "string" ? new TextEncoder().encode(needle) : needle;
    for (let i = start; i <= this.length - want.length; i++) if (want.every((b, j) => this[i + j] === b)) return i;
    return -1;
  }
}

/** Not a real digest: the demo only shows that there is one. */
export function createHash() {
  let h = 0x811c9dc5;
  const self = {
    update(data: Uint8Array | string) {
      for (const b of typeof data === "string" ? new TextEncoder().encode(data) : data) h = Math.imul(h ^ b, 0x01000193) >>> 0;
      return self;
    },
    digest: () => h.toString(16).padStart(8, "0").repeat(8),
  };
  return self;
}
