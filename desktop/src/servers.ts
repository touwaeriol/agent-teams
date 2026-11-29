// The shared server-address logic (clients/connect/servers.js, plain JS so the local pages load it
// without a build). Built app: the copy in dist/connect/ (scripts/copy-static.mjs); tests: the source.
import type * as Servers from "../../clients/connect/servers";

export type { ServerState } from "../../clients/connect/servers";

const builtCopy = __dirname.endsWith("dist");
// eslint-disable-next-line @typescript-eslint/no-require-imports
export const servers: typeof Servers = require(builtCopy ? "./connect/servers.js" : "../../clients/connect/servers.js");
