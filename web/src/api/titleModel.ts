// The session title model: whether it is on (the session menu's 用模型重新生成标题) and the admin's settings.
import { useQuery } from "@tanstack/vue-query";
import { client, unwrap } from "./client";
import type { components } from "./schema";

type S = components["schemas"];
export type TitleModelAdmin = S["TitleModelAdmin"];
export type TitleModelInput = S["TitleModelInput"];

export const titleModelKeys = {
  config: ["title-model", "config"] as const,
  admin: ["admin", "title-model"] as const,
};

export const useTitleModelConfig = () =>
  useQuery({ queryKey: titleModelKeys.config, queryFn: () => unwrap(client.GET("/api/title-model/config")), staleTime: 5 * 60_000, retry: false });

export const useTitleModelAdmin = () => useQuery({ queryKey: titleModelKeys.admin, queryFn: () => unwrap(client.GET("/api/admin/title-model")) });

export const titleModel = {
  save: (body: TitleModelInput) => unwrap(client.PUT("/api/admin/title-model", { body })),
  test: (body: S["TitleModelTestInputBody"]) => unwrap(client.POST("/api/admin/title-model/test", { body })),
  /** Names a session with the model, also over a title the user typed (title_state goes pending). */
  regenerate: (pid: string) => unwrap(client.POST("/api/projects/{pid}/title", { params: { path: { pid } } })),
};
