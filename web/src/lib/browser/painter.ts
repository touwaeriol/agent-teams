import type { Frame, FrameSize } from "./wire";

type Decode = (jpeg: Blob) => Promise<ImageBitmap>;

/** Draws the newest picture; ones that come while another is being decoded are skipped. painted: from now on clicks go by this one. */
export function painter(canvas: () => HTMLCanvasElement | null, painted: (f: FrameSize) => void, decode: Decode = (b) => createImageBitmap(b)) {
  let next: Frame | null = null;
  let busy = false;
  let stopped = false;

  function draw(f: Frame, picture: ImageBitmap) {
    const el = canvas();
    const ctx = el?.getContext("2d", { alpha: false });
    if (!el || !ctx) return;
    // Setting the size clears the canvas.
    if (el.width !== f.width || el.height !== f.height) Object.assign(el, { width: f.width, height: f.height });
    ctx.drawImage(picture, 0, 0, f.width, f.height);
    const { jpeg: _jpeg, ...size } = f;
    painted(size);
  }
  async function run() {
    busy = true;
    while (next && !stopped) {
      const f = next;
      next = null;
      const picture = await decode(new Blob([f.jpeg], { type: "image/jpeg" })).catch(() => null);
      if (picture && !stopped) draw(f, picture);
      picture?.close();
    }
    busy = false;
  }
  return {
    show(f: Frame) {
      next = f;
      if (!busy) void run();
    },
    stop: () => void (stopped = true),
  };
}
