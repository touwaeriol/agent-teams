// @vitest-environment jsdom
// The auth pages' password box: attributes reach the input, the eye button toggles visibility.
import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import PasswordInput from "@/pages/PasswordInput.vue";

describe("PasswordInput", () => {
  it("passes attributes to the input and shows / hides the password", async () => {
    const w = mount(PasswordInput, { props: { modelValue: "secret", required: true, autocomplete: "current-password" } });
    const input = w.get("input");
    expect(input.attributes("type")).toBe("password");
    expect(input.attributes("autocomplete")).toBe("current-password");
    expect(input.attributes("required")).toBeDefined();
    expect((input.element as HTMLInputElement).value).toBe("secret");

    await w.get("button").trigger("click");
    expect(input.attributes("type")).toBe("text");
    expect(w.get("button").attributes("aria-pressed")).toBe("true");

    await w.get("button").trigger("click");
    expect(input.attributes("type")).toBe("password");
  });
});
