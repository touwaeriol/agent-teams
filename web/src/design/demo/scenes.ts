// 直接看这个状态: each scene does by itself what a user would, with real events on the real page, right after it opened.
const wait = (ms: number) => new Promise((done) => setTimeout(done, ms));
async function find(selector: string): Promise<HTMLElement> {
  for (let i = 0; i < 100; i++) {
    const el = document.querySelector<HTMLElement>(selector);
    if (el) return el;
    await wait(50);
  }
  throw new Error(`scene: no ${selector}`);
}

const row = (no: number) => find(`[data-task-row="${no}"]`);
async function rightClick(no: number) {
  const el = await row(no);
  el.scrollIntoView({ block: "center" });
  const r = el.getBoundingClientRect();
  el.focus({ preventScroll: true });
  el.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2, clientX: r.left + 220, clientY: r.top + 22 }));
}
async function pick(...nos: number[]) {
  for (const no of nos) (await row(no)).dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ctrlKey: true, metaKey: true }));
  await wait(120);
}
const press = async (selector: string) => (await find(selector)).click();

const finger = (el: Element, type: string, x: number, y: number) =>
  el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerType: "touch", isPrimary: true, pointerId: 7, clientX: x, clientY: y }));
async function hold(no: number) {
  const el = await row(no);
  el.scrollIntoView({ block: "center" });
  const r = el.getBoundingClientRect();
  finger(el, "pointerdown", r.left + 120, r.top + 20);
  await wait(560);
  finger(el, "pointerup", r.left + 120, r.top + 20);
  await wait(350);
}
async function tap(no: number) {
  const el = await row(no);
  const r = el.getBoundingClientRect();
  finger(el, "pointerdown", r.left + 120, r.top + 20);
  finger(el, "pointerup", r.left + 120, r.top + 20);
  el.click();
}
async function swipe(no: number) {
  const el = await row(no);
  el.scrollIntoView({ block: "center" });
  const r = el.getBoundingClientRect();
  finger(el, "pointerdown", r.right - 60, r.top + 25);
  for (let dx = 20; dx <= 200; dx += 20) {
    finger(el, "pointermove", r.right - 60 - dx, r.top + 25);
    await wait(16);
  }
  await wait(120);
  finger(el, "pointermove", r.right - 261, r.top + 25);
  finger(el, "pointerup", r.right - 261, r.top + 25);
}

const SCENES: Record<string, () => Promise<unknown>> = {
  "menu-running": () => rightClick(150),
  "menu-review": () => rightClick(156),
  "menu-done": () => rightClick(140),
  picked: async () => {
    (await row(156)).scrollIntoView({ block: "center" });
    await pick(154, 140, 139, 138);
  },
  confirm: async () => {
    await pick(151, 150, 154, 140, 139, 138);
    await press("[data-act=archive]");
  },
  skipped: async () => {
    await pick(156, 157, 140, 139, 138, 137, 136);
    await press("[data-act=archive]");
  },
  tidy: async () => {
    await press("[data-milestone-id=sm_2] button[aria-label=里程碑的操作]");
    await wait(250);
    await press(".at-menu .el-dropdown-menu__item:nth-child(2)");
  },
  hold: async () => {
    await hold(140);
    await tap(139);
    await tap(154);
  },
  swipe: () => swipe(140),
};

export function playScene(name: string | undefined): void {
  const scene = name ? SCENES[name] : undefined;
  if (!scene) return;
  void row(140)
    .then(() => wait(500))
    .then(scene)
    .catch((e: unknown) => console.error(e));
}
