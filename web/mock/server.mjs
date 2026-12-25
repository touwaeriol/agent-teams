#!/usr/bin/env node
// The mock API (app.mjs) over HTTP, for `npm run dev:mock` and the screenshot runs.
import { createServer } from "node:http";
import { handle } from "./app.mjs";

const PORT = Number(process.env.MOCK_PORT ?? 3001);
createServer(handle).listen(PORT, () => console.log(`mock API on http://127.0.0.1:${PORT}`));
