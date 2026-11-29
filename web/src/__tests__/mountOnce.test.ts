// useMountOnce: false until first wanted, then true for good.
import { describe, expect, it } from "vitest";
import { effectScope, nextTick, ref } from "vue";
import { useMountOnce } from "@/lib/mountOnce";

describe("useMountOnce", () => {
  it("turns true the first time and stays true", async () => {
    const want = ref(false);
    const mounted = effectScope().run(() => useMountOnce(() => want.value))!;
    expect(mounted.value).toBe(false);
    want.value = true;
    await nextTick();
    expect(mounted.value).toBe(true);
    want.value = false;
    await nextTick();
    expect(mounted.value).toBe(true);
  });
  it("starts true when already wanted", () => {
    expect(effectScope().run(() => useMountOnce(() => true))!.value).toBe(true);
  });
});
