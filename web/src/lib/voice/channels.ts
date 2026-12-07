// 语音输入 channels (管理 → 平台设置): the form rules of a channel, model names, the status of each
// channel and the choices of the 当前使用 route, as plain functions (tested in voice-channels.test.ts).
// Which optional fields a channel has comes from its type's options, never from the type's name.
import { $t } from "@/i18n";
import type { Tone } from "@/components/common/tone";
import type { VoiceChannel, VoiceChannelInput, VoiceChannelType, VoiceDelay, VoiceModel, VoiceNoise, VoiceOption, VoiceRoute, VoiceTestInput, VoiceTransport } from "@/api/voice";

export interface ChannelForm {
  type: string;
  name: string;
  models: string[];
  api_key: string;
  base_url: string;
  noise_reduction: VoiceNoise;
  delay: VoiceDelay;
  transport: VoiceTransport;
}

export const TRANSPORT_LABEL: Record<string, string> = {
  relay: $t("经服务器中转（默认）"),
  webrtc: $t("浏览器直连 OpenAI（更低延迟，需要浏览器能访问 api.openai.com）"),
};
export const NOISE_LABEL: Record<VoiceNoise, string> = { near_field: $t("近场（耳麦、笔记本麦克风）"), far_field: $t("远场（会议室麦克风）"), off: $t("关闭") };
export const DELAY_LABEL: Record<VoiceDelay, string> = {
  "": $t("默认"),
  minimal: $t("最低（minimal）"),
  low: $t("低（low）"),
  medium: $t("中（medium）"),
  high: $t("高（high）"),
  xhigh: $t("最高（xhigh）"),
};
/** What the dialog says about a type (types not listed here get no note). */
export const TYPE_NOTE: Record<string, string> = {
  openai: $t("OpenAI 实时转写。默认经本平台服务器中转，API Key 只在服务器上。"),
  doubao: $t("声音一律经本平台服务器中转。API Key 在火山引擎新版控制台的「API 调用」页创建。"),
};
export const KEY_PLACEHOLDER: Record<string, string> = { openai: "sk-…" };

export const typeOf = (types: VoiceChannelType[], type: string) => types.find((t) => t.type === type);

/** A model's display name: the preset's name, else the id itself (a custom model). */
export const modelName = (types: VoiceChannelType[], type: string, id: string) => typeOf(types, type)?.models.find((m) => m.id === id)?.name ?? id;

/** The model picker's choices: the type's presets, then the custom ids already chosen. */
export function modelOptions(t: VoiceChannelType | undefined, chosen: string[]): VoiceModel[] {
  const presets = t?.models ?? [];
  const custom = chosen.filter((id) => !presets.some((m) => m.id === id)).map((id) => ({ id, name: id }));
  return [...presets, ...custom];
}

/** Whether the form shows an optional field: the type uses it (延迟 only for the type's default model, gpt-realtime-whisper). */
export function fieldShown(t: VoiceChannelType | undefined, form: Pick<ChannelForm, "models">, field: VoiceOption): boolean {
  if (!t?.options.includes(field)) return false;
  return field !== "delay" || form.models.includes(t.default_model);
}

export const emptyChannelForm = (t: VoiceChannelType | undefined): ChannelForm => ({
  type: t?.type ?? "",
  name: "",
  models: t?.default_model ? [t.default_model] : [],
  api_key: "",
  base_url: "",
  noise_reduction: "near_field",
  delay: "",
  transport: (t?.transports[0] as VoiceTransport | undefined) ?? "relay",
});

/** The edit form of a saved channel: the key empty (留空不改). */
export const channelForm = (c: VoiceChannel): ChannelForm => ({
  type: c.type,
  name: c.name,
  models: [...c.models],
  api_key: "",
  base_url: c.base_url,
  noise_reduction: c.noise_reduction,
  delay: c.delay,
  transport: c.transport || "relay",
});

const OPTION_VALUE: Record<VoiceOption, (f: ChannelForm) => string> = {
  base_url: (f) => f.base_url.trim(),
  noise_reduction: (f) => f.noise_reduction,
  delay: (f) => f.delay,
  transport: (f) => f.transport,
};

/** The fields the type uses and the key when one was typed. */
function settings(t: VoiceChannelType | undefined, f: ChannelForm): Omit<VoiceChannelInput, "name" | "models"> {
  const out: Record<string, string> = { type: f.type };
  for (const o of Object.keys(OPTION_VALUE) as VoiceOption[]) if (fieldShown(t, f, o)) out[o] = OPTION_VALUE[o](f);
  if (f.api_key.trim()) out.api_key = f.api_key.trim();
  return out as Omit<VoiceChannelInput, "name" | "models">;
}

export const channelBody = (t: VoiceChannelType | undefined, f: ChannelForm): VoiceChannelInput => ({ ...settings(t, f), name: f.name.trim(), models: f.models });

/** 测试连接 from the dialog: the typed settings, with the saved key of the channel being edited when none is typed. */
export const testBody = (t: VoiceChannelType | undefined, f: ChannelForm, savedId?: string): VoiceTestInput => ({
  ...settings(t, f),
  ...(savedId ? { channel_id: savedId } : {}),
  model: f.models[0] ?? t?.default_model ?? "",
});

/** 测试 on a saved channel: its key and the model the route uses when it is the current one. */
export const savedTestBody = (c: VoiceChannel, route: VoiceRoute): VoiceTestInput => ({
  channel_id: c.id,
  type: c.type,
  model: route.channel_id === c.id && route.model ? route.model : (c.models[0] ?? ""),
});

/** Why the form cannot be saved yet ("" when it can). */
export function channelProblem(f: ChannelForm, editing: boolean): string {
  if (!f.name.trim()) return $t("请填写名称");
  if (!f.models.length) return $t("至少选一个模型");
  if (!editing && !f.api_key.trim()) return $t("请填写 API Key");
  return "";
}

export const keyMask = (c: Pick<VoiceChannel, "key_set" | "key_last4">) => (c.key_set ? `••••${c.key_last4}` : "");

export interface ChannelStatus {
  tone: Tone;
  label: string;
  current: boolean;
}

export function channelStatus(c: VoiceChannel, route: VoiceRoute): ChannelStatus {
  const current = route.channel_id === c.id;
  if (current) return { tone: "primary", label: $t("当前"), current };
  if (!c.key_set) return { tone: "warn", label: $t("未填 Key"), current };
  return c.usable ? { tone: "ok", label: $t("可用"), current } : { tone: "bad", label: $t("不可用"), current };
}

/** The channels 当前使用 can switch to: those with a key. */
export const routeChannels = (channels: VoiceChannel[]) => channels.filter((c) => c.key_set);

/** Switching 当前使用 to a channel: its type's default model when it has it, else its first. */
export function routeTo(c: VoiceChannel, types: VoiceChannelType[]): VoiceRoute {
  const def = typeOf(types, c.type)?.default_model;
  return { channel_id: c.id, model: def && c.models.includes(def) ? def : (c.models[0] ?? "") };
}
