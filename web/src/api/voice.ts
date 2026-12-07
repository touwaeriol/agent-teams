// Voice input API: the composer's config and client secrets, the admin's 语音 channels and route.
import { useQuery } from "@tanstack/vue-query";
import type { VoiceSessionInfo } from "@/lib/voice/openai";
import { client, unwrap } from "./client";
import type { components } from "./schema";

type S = components["schemas"];
export type VoiceConfig = S["VoiceConfig"];

// The channel routes are written by hand until schema.d.ts is regenerated from the server's
// openapi.json; then each type below becomes S["…"] and `loose` goes (the typed client.X calls
// show any mismatch).
export type VoiceDelay = "" | "minimal" | "low" | "medium" | "high" | "xhigh";
export type VoiceNoise = "near_field" | "far_field" | "off";
export type VoiceTransport = "relay" | "webrtc";
/** A field of the channel form only some types use (VoiceChannelType.options). */
export type VoiceOption = "base_url" | "noise_reduction" | "delay" | "transport";

export interface VoiceModel {
  id: string;
  name: string;
}

export interface VoiceChannelType {
  type: string;
  name: string;
  models: VoiceModel[];
  default_model: string;
  transports: string[];
  options: string[];
}

export interface VoiceChannel {
  id: string;
  name: string;
  type: string;
  models: string[];
  key_set: boolean;
  key_last4: string;
  base_url: string;
  noise_reduction: VoiceNoise;
  delay: VoiceDelay;
  transport: VoiceTransport;
  usable: boolean;
}

export interface VoiceRoute {
  channel_id: string;
  model: string;
}

export interface VoiceAdmin {
  enabled: boolean;
  route: VoiceRoute;
  usable: boolean;
  channels: VoiceChannel[];
  types: VoiceChannelType[];
  updated_at: string;
}

export interface VoiceAdminInput {
  enabled: boolean;
  route: VoiceRoute;
}

export interface VoiceChannelInput {
  name: string;
  type: string;
  models: string[];
  /** Omit to keep the saved key (edit). */
  api_key?: string;
  base_url?: string;
  noise_reduction?: VoiceNoise;
  delay?: VoiceDelay;
  transport?: VoiceTransport;
}

export interface VoiceTestInput extends Omit<VoiceChannelInput, "name" | "models"> {
  /** Test with this saved channel's key when api_key is omitted. */
  channel_id?: string;
  model: string;
}

export interface VoiceTestResult {
  ok: boolean;
  model: string;
  latency_ms: number;
}

type LooseCall = (path: string, init?: { body?: unknown; params?: { path?: Record<string, string> } }) => Promise<{ data?: unknown; error?: unknown; response: Response }>;
const loose = client as unknown as Record<"GET" | "PUT" | "POST" | "DELETE", LooseCall>;
const call = async <T>(p: ReturnType<LooseCall>) => (await unwrap(p)) as T;
const channelPath = (id: string) => ({ params: { path: { id } } });

export const voiceKeys = {
  config: ["voice", "config"] as const,
  admin: ["admin", "voice"] as const,
};

/** Whether the mic button shows (admin enabled voice with a usable key) and the languages. */
export const useVoiceConfig = () =>
  useQuery({ queryKey: voiceKeys.config, queryFn: () => unwrap(client.GET("/api/voice/config")), staleTime: 5 * 60_000, retry: false });

export const useVoiceAdmin = () => useQuery({ queryKey: voiceKeys.admin, queryFn: () => call<VoiceAdmin>(loose.GET("/api/admin/voice")) });

export const voice = {
  session: async (language: string): Promise<VoiceSessionInfo> =>
    (await unwrap(client.POST("/api/voice/session", { body: { language }, signal: AbortSignal.timeout(10_000) }))) as VoiceSessionInfo,
  save: (body: VoiceAdminInput) => call<VoiceAdmin>(loose.PUT("/api/admin/voice", { body })),
  createChannel: (body: VoiceChannelInput) => call<VoiceAdmin>(loose.POST("/api/admin/voice/channels", { body })),
  updateChannel: (id: string, body: VoiceChannelInput) => call<VoiceAdmin>(loose.PUT("/api/admin/voice/channels/{id}", { body, ...channelPath(id) })),
  removeChannel: (id: string) => call<VoiceAdmin>(loose.DELETE("/api/admin/voice/channels/{id}", channelPath(id))),
  test: (body: VoiceTestInput) => call<VoiceTestResult>(loose.POST("/api/admin/voice/test", { body })),
};
