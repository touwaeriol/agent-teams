// 语音输入 channels: which fields a type shows, model names, the request bodies, statuses and the route.
import { describe, expect, it } from "vitest";
import type { VoiceChannel, VoiceChannelType } from "@/api/voice";
import {
  anyOptionShown,
  channelBody,
  channelForm,
  channelProblem,
  channelStatus,
  emptyChannelForm,
  fieldShown,
  keyMask,
  modelName,
  modelOptions,
  routeChannels,
  routeTo,
  savedTestBody,
  testBody,
  typeIcon,
} from "@/lib/voice/channels";

const openai: VoiceChannelType = {
  type: "openai",
  name: "OpenAI",
  models: [
    { id: "gpt-realtime-whisper", name: "gpt-realtime-whisper" },
    { id: "gpt-4o-transcribe", name: "gpt-4o-transcribe" },
  ],
  default_model: "gpt-realtime-whisper",
  transports: ["relay", "webrtc"],
  options: ["base_url", "noise_reduction", "delay", "transport"],
};
const doubao: VoiceChannelType = {
  type: "doubao",
  name: "豆包",
  models: [{ id: "volc.seedasr.sauc.duration", name: "Seed-ASR 2.0 小时版" }],
  default_model: "volc.seedasr.sauc.duration",
  transports: ["relay"],
  options: [],
};
const types = [openai, doubao];
const channel = (over: Partial<VoiceChannel> = {}): VoiceChannel => ({
  id: "c1",
  name: "豆包-主",
  type: "doubao",
  models: ["volc.seedasr.sauc.duration"],
  key_set: true,
  key_last4: "ab12",
  base_url: "",
  noise_reduction: "",
  delay: "",
  transport: "relay",
  usable: true,
  ...over,
});

describe("voice channels", () => {
  it("names preset models and keeps custom ids as they are", () => {
    expect(modelName(types, "doubao", "volc.seedasr.sauc.duration")).toBe("Seed-ASR 2.0 小时版");
    expect(modelName(types, "doubao", "my-model")).toBe("my-model");
    expect(modelName(types, "gone", "x")).toBe("x");
    expect(modelOptions(doubao, ["volc.seedasr.sauc.duration", "my-model"]).map((m) => m.id)).toEqual(["volc.seedasr.sauc.duration", "my-model"]);
  });

  it("shows the fields the type lists, 延迟 only with the default model", () => {
    const f = emptyChannelForm(openai);
    expect(["base_url", "noise_reduction", "delay", "transport"].filter((o) => fieldShown(openai, f, o as never))).toEqual(["base_url", "noise_reduction", "delay", "transport"]);
    expect(fieldShown(openai, { models: ["gpt-4o-transcribe"] }, "delay")).toBe(false);
    expect(fieldShown(openai, { models: ["gpt-4o-transcribe"] }, "base_url")).toBe(true);
    expect(["base_url", "noise_reduction", "delay", "transport"].some((o) => fieldShown(doubao, emptyChannelForm(doubao), o as never))).toBe(false);
    expect(fieldShown(undefined, f, "base_url")).toBe(false);
    expect(anyOptionShown(openai, f)).toBe(true);
    expect(anyOptionShown(doubao, emptyChannelForm(doubao))).toBe(false);
  });

  it("sends only the type's fields and the key when typed", () => {
    const d = { ...emptyChannelForm(doubao), name: " 豆包-主 ", api_key: " test-key " };
    expect(channelBody(doubao, d)).toEqual({ type: "doubao", name: "豆包-主", models: ["volc.seedasr.sauc.duration"], api_key: "test-key" });
    const o = { ...emptyChannelForm(openai), name: "OpenAI", models: ["gpt-4o-transcribe"], base_url: " https://example.test/v1 " };
    expect(channelBody(openai, o)).toEqual({ type: "openai", name: "OpenAI", models: ["gpt-4o-transcribe"], base_url: "https://example.test/v1", noise_reduction: "near_field", transport: "relay" });
    const edit = channelForm(channel());
    expect(edit.api_key).toBe("");
    expect(edit.noise_reduction).toBe("near_field"); // 豆包 sends "": the form still holds a valid choice
    expect(channelBody(doubao, edit)).not.toHaveProperty("api_key");
  });

  it("tests the typed settings, with the saved key when editing", () => {
    const f = channelForm(channel());
    expect(testBody(doubao, f, "c1")).toEqual({ type: "doubao", channel_id: "c1", model: "volc.seedasr.sauc.duration" });
    expect(testBody(doubao, { ...f, api_key: "k" })).toEqual({ type: "doubao", api_key: "k", model: "volc.seedasr.sauc.duration" });
    const c = channel({ models: ["a", "b"] });
    expect(savedTestBody(c, { channel_id: "c1", model: "b" }).model).toBe("b");
    expect(savedTestBody(c, { channel_id: "other", model: "b" }).model).toBe("a");
  });

  it("asks for a name, a model and a new channel's key", () => {
    const f = { ...emptyChannelForm(doubao), name: "x", api_key: "k" };
    expect(channelProblem(f, false)).toBe("");
    expect(channelProblem({ ...f, name: " " }, false)).toBe("请填写名称");
    expect(channelProblem({ ...f, models: [] }, false)).toBe("至少选一个模型");
    expect(channelProblem({ ...f, api_key: "" }, false)).toBe("请填写 API Key");
    expect(channelProblem({ ...f, api_key: "" }, true)).toBe("");
  });

  it("marks the current channel and masks keys", () => {
    const route = { channel_id: "c1", model: "volc.seedasr.sauc.duration" };
    expect(channelStatus(channel(), route)).toEqual({ kind: "current", label: "当前" });
    expect(channelStatus(channel({ id: "c2" }), route)).toEqual({ kind: "usable", label: "可用" });
    expect(channelStatus(channel({ id: "c2", usable: false }), route).label).toBe("不可用");
    expect(channelStatus(channel({ id: "c2", key_set: false, usable: false }), route).label).toBe("未填 Key");
    expect(keyMask(channel())).toBe("••••ab12");
    expect(keyMask(channel({ key_set: false }))).toBe("");
  });

  it("gives each type its icon, others a grey initial", () => {
    expect(typeIcon("doubao")).toEqual({ color: "#3370FF", letter: "豆" });
    expect(typeIcon("azure", "azure speech")).toEqual({ color: "#8A8F98", letter: "A" });
  });

  it("routes only to channels with a key, preferring the type's default model", () => {
    expect(routeChannels([channel(), channel({ id: "c2", key_set: false })]).map((c) => c.id)).toEqual(["c1"]);
    expect(routeTo(channel({ type: "openai", models: ["gpt-4o-transcribe", "gpt-realtime-whisper"] }), types)).toEqual({ channel_id: "c1", model: "gpt-realtime-whisper" });
    expect(routeTo(channel({ models: ["custom"] }), types)).toEqual({ channel_id: "c1", model: "custom" });
    expect(routeTo(channel({ models: [] }), types).model).toBe("");
  });
});
