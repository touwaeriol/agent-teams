// Temporary: lets the bundled app (Bearer, CORS) talk to web/mock/server.mjs (cookies, CSRF).
import { createServer, request } from "node:http";
const [port, upstream] = [Number(process.argv[2]), Number(process.argv[3])];
createServer((req, res) => {
  const cors = {
    "Access-Control-Allow-Origin": req.headers.origin || "*",
    "Access-Control-Allow-Credentials": "true",
    "Access-Control-Allow-Methods": "GET,POST,PUT,PATCH,DELETE,OPTIONS",
    "Access-Control-Allow-Headers": req.headers["access-control-request-headers"] || "*",
    "Access-Control-Expose-Headers": "X-Session-Token, X-Media-Ticket",
  };
  console.log(req.method, req.url);
  if (req.method === "OPTIONS") return void res.writeHead(204, cors).end();
  if (req.url === "/healthz") return void res.writeHead(200, { ...cors, "Content-Type": "application/json" }).end('{"ok":true,"version":"mock"}');
  if (req.url === "/api/me/notifications") return void res.writeHead(200, { ...cors, "Content-Type": "application/json" }).end('{"push":{"vapid_public_key":""}}');
  const headers = { ...req.headers, cookie: "agent_teams_session=mock; agent_teams_csrf=csrf-mock", "x-csrf-token": "csrf-mock" };
  const up = request({ host: "127.0.0.1", port: upstream, method: req.method, path: req.url, headers }, (r) => {
    const h = { ...r.headers, ...cors };
    delete h["set-cookie"];
    if (req.url.startsWith("/auth/login")) Object.assign(h, { "X-Session-Token": "mock", "X-Media-Ticket": "mock" });
    res.writeHead(r.statusCode, h);
    r.pipe(res);
  });
  up.on("error", () => res.writeHead(502, cors).end());
  req.pipe(up);
}).listen(port, "127.0.0.1");
