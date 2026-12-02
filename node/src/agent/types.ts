import type { SessionOpen } from "../protocol.js";

/** The top-level session.open fields a translator reads beside the AgentSpec. */
export type TranslateTop = Pick<SessionOpen, "skills" | "mcp_servers">;

/** One runtime's native options for an AgentSpec, and what the runtime cannot honour (ignored, not emulated). */
export interface RuntimeTranslation<T> {
  options: T;
  unsupported: string[];
}
