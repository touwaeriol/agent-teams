// Voice input API: the composer's config and client secrets, the admin's 语音 channels and route.
import { useQuery } from "@tanstack/vue-query";
import { client, unwrap } from "./client";
import type { components } from "./schema";

type S = components["schemas"];
type In = S["VoiceChannelInput"];
export type VoiceConfig = S["VoiceConfig"];
export type VoiceDelay = NonNullable<In["delay"]>;
export type VoiceNoise = Exclude<NonNullable<In["noise_reduction"]>, "">;
export type VoiceTransport = Exclude<NonNullable<In["transport"]>, "">;
/** A field of the channel form only some types use (VoiceChannelType.options). */
export type VoiceOption = "base_url" | "noise_reduction" | "delay" | "transport";
export type VoiceModel = S["VoiceModel"];
export type VoiceRoute = S["VoiceRoute"];
export type VoiceAdminInput = S["VoiceAdminInput"];
export type VoiceChannelInput = In;
export type VoiceTestInput = S["VoiceTestInput"];
export type VoiceTestResult = S["VoiceTestOutputBody"];

// The server always sends these arrays and only its own enum values (types without the option send "").
export type VoiceChannelType = Omit<S["VoiceChannelType"], "models" | "transports" | "options"> & { models: VoiceModel[]; transports: string[]; options: string[] };
export type VoiceChannel = Omit<S["VoiceChannel"], "models" | "noise_reduction" | "delay" | "transport"> & {
  models: string[];
  noise_reduction: VoiceNoise | "";
  delay: VoiceDelay;
  transport: VoiceTransport;
};
export type VoiceAdmin = Omit<S["VoiceAdmin"], "channels" | "types"> & { channels: VoiceChannel[]; types: VoiceChannelType[] };

const admin = (call: Promise<{ data?: S["VoiceAdmin"]; error?: unknown; response: Response }>) => unwrap(call) as Promise<VoiceAdmin>;
const channelPath = (id: string) => ({ params: { path: { id } } });

export const voiceKeys = {
  config: ["voice", "config"] as const,
  admin: ["admin", "voice"] as const,
};

/** Whether the mic button shows (admin enabled voice with a usable key) and the languages. */
export const useVoiceConfig = () =>
  useQuery({ queryKey: voiceKeys.config, queryFn: () => unwrap(client.GET("/api/voice/config")), staleTime: 5 * 60_000, retry: false });

export const useVoiceAdmin = () => useQuery({ queryKey: voiceKeys.admin, queryFn: () => admin(client.GET("/api/admin/voice")) });

export const voice = {
  /** Only for webrtc channels: the others answer 409 voice_no_direct. */
  session: (language: string) => unwrap(client.POST("/api/voice/session", { body: { language }, signal: AbortSignal.timeout(10_000) })),
  save: (body: VoiceAdminInput) => admin(client.PUT("/api/admin/voice", { body })),
  createChannel: (body: VoiceChannelInput) => admin(client.POST("/api/admin/voice/channels", { body })),
  updateChannel: (id: string, body: VoiceChannelInput) => admin(client.PUT("/api/admin/voice/channels/{id}", { body, ...channelPath(id) })),
  /** 409 voice_channel_in_use for the routed channel. */
  removeChannel: (id: string) => admin(client.DELETE("/api/admin/voice/channels/{id}", channelPath(id))),
  test: (body: VoiceTestInput) => unwrap(client.POST("/api/admin/voice/test", { body })),
};
