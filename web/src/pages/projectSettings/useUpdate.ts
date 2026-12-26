import { useQueryClient } from "@tanstack/vue-query";
import { projects } from "@/api/actions";
import { useOptimisticAction } from "@/api/mutations";
import { conversationModels, keys } from "@/api/queries";
import type { ProjectUpdate, ProjectView } from "@/api/views";
import { withUpdate } from "./logic";

/** PATCH the project; switches and selects show and save at once, and go back when the server refuses. An agent pick refreshes the agents the chat boxes show. */
export function useUpdate(pid: () => string, success?: string) {
  const client = useQueryClient();
  return useOptimisticAction((body: ProjectUpdate) => projects.update(pid(), body), {
    key: () => keys.project(pid()),
    apply: (view: ProjectView, body) => withUpdate(view, body),
    invalidate: [keys.projects],
    success,
    onSuccess: (_, body) => {
      if ("coordinator_pick" in body || "lead_pick" in body) void client.invalidateQueries(conversationModels);
      if ("archived" in body || "merge_policy" in body) void client.invalidateQueries({ queryKey: keys.myWaiting });
    },
  });
}
