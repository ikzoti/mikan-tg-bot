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

function isValidCredentials(base, key) {
  if (typeof base !== "string" || typeof key !== "string") return false;
  if (base.length === 0 || base.length > 512 || key.length === 0 || key.length > 256) return false;
  if (!key.startsWith("mk_") || /[\s\r\n\t]/.test(key)) return false;
  try {
    const u = new URL(base);
    if (u.protocol !== "https:" || !u.hostname || u.username || u.password || u.search || u.hash) {
      return false;
    }
    return u.pathname.replace(/\/+$/, "").endsWith("/api/v1");
  } catch {
    return false;
  }
}

function getClient(base, key, probe) {
  if (probe) {
    // Credential validation probes use an ephemeral client so warm SDK caches are never wiped.
    return panel(base, key);
  }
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
    if (!isValidCredentials(base, key)) {
      res.writeHead(400, { "content-type": "application/json" }).end(
        JSON.stringify({ error: { code: "bad_request", message: "Некорректные параметры SDK" } }),
      );
      return;
    }
    const probe = req.headers["x-sdk-probe"] === "1";
    const api = getClient(base, key, probe);
    let data;
    if (req.method === "GET" && url.pathname === "/users") {
      const after = Math.max(0, Math.trunc(Number(url.searchParams.get("after") || 0) || 0));
      const limit = Math.min(200, Math.max(1, Math.trunc(Number(url.searchParams.get("limit") || 50) || 50)));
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
          throw Object.assign(new Error("payload too large"), { status: 413, close: true });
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
    const headers = { "content-type": "application/json" };
    if (err?.close || status === 413) {
      headers.connection = "close";
    }
    res.writeHead(status, headers).end(
      JSON.stringify({
        error: {
          code: status === 404 ? "not_found" : status === 400 ? "bad_request" : "sdk",
          message: "Ошибка SDK (" + status + ")",
        },
      }),
    );
  }
});

// Match Go Connection.Client() 2m timeout (paginated /users sync) and stay above Go's 45s IdleConnTimeout.
server.requestTimeout = 120000;
server.headersTimeout = 10000;
server.keepAliveTimeout = 65000;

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
    bot.once("exit", (code, signal) => ok(code ?? (signal === "SIGTERM" || signal === "SIGINT" ? 0 : 1)));
  });
} finally {
  server.closeAllConnections();
  server.close();
  await rm(dir, { recursive: true, force: true });
}
