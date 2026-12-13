import { createClient } from "@getmikan/sdk";

const REQUEST_TIMEOUT_MS = 25000;
const CACHE_TTL_MS = 15000;
const ENTITY_TTL_MS = 2000;
const MAX_ENTITY_CACHE = 256;

const integer = (value) => {
  const valid = typeof value === "number" && Number.isFinite(value);
  return { Int64: valid ? Math.trunc(value) : 0, Valid: valid };
};
const unix = (value) => {
  if (!value) return null;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : null;
};
const num = (value) => (typeof value === "number" && Number.isFinite(value) ? value : 0);
const arr = (value) => (Array.isArray(value) ? value : []);

function user(row) {
  return {
    SDKLink: row.sub_url || "",
    SDKOwner: row.telegram?.id || 0,
    ID: row.id,
    Name: row.name,
    Status: row.state,
    TariffID: integer(row.tariff_id),
    ExpiresAt: integer(unix(row.expires_at)),
    TrafficLimit: integer(row.traffic_limit),
    DeviceLimit: integer(row.device_limit),
    DeviceMode: row.device_mode,
    UsedUp: num(row.used_up),
    UsedDown: num(row.used_down),
    TotalUp: num(row.total_up),
    TotalDown: num(row.total_down),
    BillingDay: integer(row.billing_day),
    ResetStrategy: row.reset_strategy,
    Source: row.source,
    SDKResetsAt: unix(row.resets_at),
    SpeedLimit: integer(row.speed_limit),
    CreatedAt: unix(row.created_at),
    OnlineAt: integer(unix(row.online_at)),
  };
}

export function panel(baseUrl, apiKey, fetchImpl = fetch) {
  const client = createClient({
    baseUrl,
    apiKey,
    fetch: (req) => {
      const signal = req.signal
        ? AbortSignal.any([req.signal, AbortSignal.timeout(REQUEST_TIMEOUT_MS)])
        : AbortSignal.timeout(REQUEST_TIMEOUT_MS);
      return fetchImpl(new Request(req, { redirect: "error", signal }));
    },
  });

  const get = async (path, params = {}) => {
    const { data, response } = await client.GET(path, { params });
    if (!response.ok) {
      throw Object.assign(new Error("SDK HTTP " + response.status), {
        status: response.status,
      });
    }
    return data;
  };

  const cache = new Map();
  async function cached(path) {
    const entry = cache.get(path);
    if (entry && entry.until > Date.now()) return entry.value;
    const value = get(path);
    cache.set(path, { value, until: Date.now() + CACHE_TTL_MS });
    try {
      return await value;
    } catch (error) {
      if (cache.get(path)?.value === value) {
        cache.delete(path);
      }
      throw error;
    }
  }

  // Short-lived bounded coalescing cache avoids duplicate /users/{id} and /bound-devices
  // round-trips while rendering a single Telegram screen (User + GrantsLeft + DeviceCount + SubURL).
  const entityCache = new Map();
  async function cachedEntity(key, load) {
    const now = Date.now();
    const entry = entityCache.get(key);
    if (entry && entry.until > now) return entry.value;
    if (entityCache.size >= MAX_ENTITY_CACHE) {
      for (const [k, v] of entityCache) {
        if (v.until <= now) entityCache.delete(k);
      }
      if (entityCache.size >= MAX_ENTITY_CACHE) {
        entityCache.delete(entityCache.keys().next().value);
      }
    }
    const value = load();
    entityCache.set(key, { value, until: now + ENTITY_TTL_MS });
    try {
      return await value;
    } catch (error) {
      if (entityCache.get(key)?.value === value) {
        entityCache.delete(key);
      }
      throw error;
    }
  }

  const fetchOne = (id) => get("/users/{id}", { path: { id } });
  const one = (id) => cachedEntity(`u:${id}`, () => fetchOne(id));
  const devices = (id) => cachedEntity(`d:${id}`, () => get("/users/{id}/bound-devices", { path: { id } }));
  const pools = (id) => cachedEntity(`p:${id}`, () => get("/users/{id}/pools", { path: { id } }));
  const plans = () => cached("/tariffs");

  function subscription(u, tariffs) {
    return {
      id: u.id,
      name: u.name,
      state: u.state,
      tariff_id: u.tariff_id,
      tariff_name: arr(tariffs).find((t) => t.id === u.tariff_id)?.name ?? "",
      expires_at: u.expires_at,
      tg_id: u.telegram?.id ?? null,
    };
  }

  return {
    async list(offset, limit) {
      const page = await get("/users", { query: { offset, limit } });
      const items = arr(page?.items);
      const tariffs = await plans();
      const users = [];
      for (let i = 0; i < items.length; i += 6) {
        const batch = await Promise.all(
          items.slice(i, i + 6).map(async (item) => {
            try {
              // Bypass entityCache during full background scans so active users' cached cards aren't evicted.
              return subscription(await fetchOne(item.id), tariffs);
            } catch (err) {
              if (err.status !== 404) throw err;
              return null;
            }
          }),
        );
        users.push(...batch.filter(Boolean));
      }
      const next = offset + items.length;
      const total = num(page?.total);
      return {
        users,
        next: items.length && next < total ? next : null,
      };
    },
    async tariffNames() {
      return arr(await plans()).map((tariff) => tariff.name);
    },
    async subscription(id) {
      return subscription(await one(id), await plans());
    },
    async rpc(method, args) {
      const [id] = args;
      switch (method) {
        case "Config":
          return (await cached("/telegram"))?.config;
        case "MiniAppURL":
          return (await cached("/telegram"))?.mini_app_url || "";
        case "Brand":
          return (await cached("/settings"))?.brand || "";
        case "SupportURL":
          return (await cached("/settings"))?.support_url || "";
        case "DeviceBinding":
          return !!(await cached("/settings"))?.device_binding;
        case "User":
          return user(await one(id));
        case "SubURL": {
          const uid = id && typeof id === "object" ? id.ID : id;
          if (!Number.isInteger(uid) || uid <= 0) {
            throw Object.assign(new Error("invalid user id"), { status: 400 });
          }
          return (await one(uid)).sub_url || "";
        }
        case "GrantsLeft":
          return num((await one(id)).traffic_extra);
        case "DeviceCount":
          return num((await one(id)).bound_devices);
        case "Devices":
          return arr(await devices(id)).map((d) => ({
            ID: d.id,
            UserID: id,
            Name: d.name,
            Hwid: d.hwid,
            Os: d.os,
            OsVersion: d.os_version,
            App: d.app,
            Model: d.model,
            LastIp: d.last_ip,
            LastSeen: unix(d.last_seen),
            CreatedAt: unix(d.created_at),
          }));
        case "DeviceTraffic":
          return Object.fromEntries(
            arr(await devices(id)).map((d) => [d.id, num(d.traffic_up) + num(d.traffic_down)]),
          );
        case "Pools":
          return arr(await pools(id))
            .filter((p) => p && p.traffic_limit != null)
            .map((p) => ({
              Name: p.name,
              Used: num(p.used_up) + num(p.used_down),
              Limit: num(p.traffic_limit),
              Extra: num(p.extra),
              Exhausted: !!p.exhausted,
            }));
        case "Tariff": {
          const t = arr(await plans()).find((t) => t.id === id);
          if (!t) {
            throw Object.assign(new Error("unknown tariff"), { status: 404 });
          }
          return {
            ID: t.id,
            Name: t.name,
            DurationDays: t.duration_days,
            DeviceLimit: integer(t.device_limit),
            TrafficLimit: integer(t.traffic_limit),
            PriceStars: integer(t.price_stars),
            PriceRub: integer(t.price_rub),
            Description: t.description,
            PriceLabel: t.price_label,
            OnSale: Number(t.on_sale ?? false),
            Sort: t.sort,
            SpeedLimit: integer(t.speed_limit),
            BillingDay: integer(t.billing_day),
            DeviceMode: t.device_mode,
            ResetStrategy: t.reset_strategy,
          };
        }
        case "Invalidate":
          if (id) {
            entityCache.delete(`u:${id}`);
            entityCache.delete(`d:${id}`);
            entityCache.delete(`p:${id}`);
          } else {
            entityCache.clear();
          }
          return true;
        default:
          throw Object.assign(new Error("unknown SDK operation"), { status: 404 });
      }
    },
  };
}
