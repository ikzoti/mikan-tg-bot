// Local SDK bridge: shares a private Unix socket with the Go bot process.
// Panel API credentials stay strictly server-side and are never logged.
import http from "node:http";
import { chmod, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { spawn } from "node:child_process";
import { panel } from "./panel.js";

const MAX_BODY_BYTES = 65536;
const dir = await mkdtemp(join(tmpdir(), "mikan-sdk-"));
if (process.platform !== "win32") {
  await chmod(dir, 0o700);
}
const socket = join(dir, "sdk.sock");

let cachedClient = null;

function getClient(base, key) {
  if (!cachedClient || cachedClient.key !== key || cachedClient.base !== base) {
    cachedClient = { key, base, api: panel(base, key) };
  }
  return cachedClient.api;
}

const server = http.createServer(async (req, res) => {
  try {
    const url = new URL(req.url, "http://sdk");
    const key = req.headers["x-panel-key"];
    const base = req.headers["x-panel-url"];
    if (!key || !base || typeof key !== "string" || typeof base !== "string") {
      res.writeHead(503, { "content-type": "application/json" }).end(
        JSON.stringify({ error: { code: "unconfigured", message: "SDK не настроен" } }),
      );
      return;
    }
    const api = getClient(base, key);
    let data;
    if (req.method === "GET" && url.pathname === "/users") {
      const after = Math.max(0, Number(url.searchParams.get("after") || 0) || 0);
      const limit = Math.min(200, Math.max(1, Number(url.searchParams.get("limit") || 50) || 50));
      data = await api.list(after, limit);
    } else if (req.method === "GET" && /^\/users\/\d+$/.test(url.pathname)) {
      data = await api.subscription(Number(url.pathname.slice(7)));
    } else if (req.method === "GET" && url.pathname === "/tariffs") {
      data = await api.tariffNames();
    } else if (req.method === "POST" && url.pathname.startsWith("/bot/")) {
      const chunks = [];
      let size = 0;
      for await (const chunk of req) {
        size += chunk.length;
        if (size > MAX_BODY_BYTES) {
          throw Object.assign(new Error("payload too large"), { status: 413 });
        }
        chunks.push(chunk);
      }
      const rawBody = Buffer.concat(chunks).toString("utf8");
      let args;
      try {
        args = JSON.parse(rawBody);
      } catch {
        throw Object.assign(new Error("bad json"), { status: 400 });
      }
      if (!Array.isArray(args)) {
        throw Object.assign(new Error("args must be array"), { status: 400 });
      }
      data = { results: [await api.rpc(url.pathname.slice(5), args)] };
    } else {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify(data));
  } catch (err) {
    const status = Number.isInteger(err?.status) && err.status >= 400 && err.status < 600 ? err.status : 502;
    res.writeHead(status, { "content-type": "application/json" }).end(
      JSON.stringify({
        error: {
          code: status === 404 ? "not_found" : status === 400 ? "bad_request" : "sdk",
          message: "Ошибка SDK (" + status + ")",
        },
      }),
    );
  }
});

server.requestTimeout = 30000;
server.headersTimeout = 10000;
server.keepAliveTimeout = 60000;

await new Promise((ok, fail) => server.once("error", fail).listen(socket, ok));
if (process.platform !== "win32") {
  await chmod(socket, 0o600);
}

const bot = spawn(process.env.BOT_BINARY || "./mikan-tg-bot", [], {
  env: { ...process.env, MIKAN_SDK_SOCKET: socket },
  stdio: "inherit",
});

for (const sig of ["SIGTERM", "SIGINT"]) {
  process.on(sig, () => bot.kill(sig));
}

try {
  process.exitCode = await new Promise((ok, fail) => {
    bot.once("error", fail);
    bot.once("exit", (code, signal) => ok(code ?? (signal === "SIGTERM" ? 0 : 1)));
  });
} finally {
  server.closeAllConnections();
  server.close();
  await rm(dir, { recursive: true, force: true });
}
