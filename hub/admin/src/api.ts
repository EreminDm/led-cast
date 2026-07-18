import type { Asset, Campaign, HubSettings, HubTime, Partner, Player, PlayerCalendar, PlayerOccupancy, PlayerZone, ProvisionBundle, RuntimeView, SyncState, ValidateReport, WidgetTypeInfo } from "./types";

/** j<T> — универсальный обработчик fetch-ответа: выбрасывает Error при !ok,
 *  для 204 No Content возвращает undefined, иначе парсит тело как JSON. */
async function j<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const txt = await res.text().catch(() => "");
    throw new Error(`${res.status} ${res.statusText}: ${txt}`);
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T);
}
const JSON_H = { "content-type": "application/json" };
const enc = encodeURIComponent;

export const api = {
  // Плееры
  players: () => fetch("/api/players").then(j<Player[]>),
  savePlayer: (p: Player) =>
    fetch("/api/players", { method: "POST", headers: JSON_H, body: JSON.stringify(p) }).then(j<Player>),
  deletePlayer: (id: string) => fetch(`/api/players/${enc(id)}`, { method: "DELETE" }).then(j<void>),
  pingPlayer: (id: string) => fetch(`/api/players/${enc(id)}/ping`, { method: "POST" }).then(j<Player>),
  playerZones: (baseUrl: string, apiToken?: string) =>
    fetch("/api/players/zones", {
      method: "POST",
      headers: JSON_H,
      body: JSON.stringify({ baseUrl, apiToken: apiToken ?? "" }),
    }).then(j<PlayerZone[]>),
  // Автогенерация subject-safe id из имени с гарантией уникальности (spec_7.3 §3.1).
  genPlayerId: (from: string) =>
    fetch(`/api/players/gen-id?from=${enc(from)}`).then(j<{ id: string }>),
  // Провижининг pull-плеера (spec_7.9 §4.1): конфиг-бандл с секретами + ротация токена.
  provision: (id: string) => fetch(`/api/players/${enc(id)}/provision`).then(j<ProvisionBundle>),
  rotateToken: (id: string) =>
    fetch(`/api/players/${enc(id)}/rotate-token`, { method: "POST" }).then(j<ProvisionBundle>),

  // Каталог типов виджетов (spec_14 §2, spec_15 §8)
  widgets: () => fetch("/api/widgets").then(j<WidgetTypeInfo[]>),
  // Текущая t° города для предпросмотра температурного виджета (spec_14 §7/§10)
  weather: (city: string) =>
    fetch(`/api/weather?city=${enc(city)}`).then(j<{ city: string; tempC: number; observedAt: string; source: string; stale: boolean }>),

  // Партнёры и их библиотеки (spec_6 §4.5/§7)
  partners: () => fetch("/api/partners").then(j<Partner[]>),
  savePartner: (p: Partner) =>
    fetch("/api/partners", { method: "POST", headers: JSON_H, body: JSON.stringify(p) }).then(j<Partner>),
  deletePartner: (id: string) => fetch(`/api/partners/${enc(id)}`, { method: "DELETE" }).then(j<void>),
  partnerAssets: (id: string) => fetch(`/api/partners/${enc(id)}/assets`).then(j<Asset[]>),
  assets: () => fetch("/api/assets").then(j<Asset[]>), // полный список — для блока «Без партнёра» (legacy)

  // Медиатека: ролик всегда загружается конкретному партнёру
  uploadAsset: (file: File, partnerId: string, kind?: string) => {
    const fd = new FormData();
    fd.append("file", file);
    fd.append("partnerId", partnerId);
    if (kind) fd.append("kind", kind);
    return fetch("/api/assets", { method: "POST", body: fd }).then(j<Asset>);
  },
  deleteAsset: (id: string) => fetch(`/api/assets/${enc(id)}`, { method: "DELETE" }).then(j<void>),

  // Кампании
  campaigns: () => fetch("/api/campaigns").then(j<Campaign[]>),
  saveCampaign: (c: Campaign) =>
    fetch("/api/campaigns", { method: "POST", headers: JSON_H, body: JSON.stringify(c) }).then(j<Campaign>),
  deleteCampaign: (id: string) => fetch(`/api/campaigns/${enc(id)}`, { method: "DELETE" }).then(j<void>),
  validateCampaign: (c: Campaign) =>
    fetch("/api/campaigns/validate", { method: "POST", headers: JSON_H, body: JSON.stringify(c) }).then(
      j<ValidateReport>,
    ),
  occupancy: (players: string[], start: string, end: string, exclude?: string) =>
    fetch(
      `/api/occupancy?players=${enc(players.join(","))}&start=${enc(start)}&end=${enc(end)}${exclude ? `&exclude=${enc(exclude)}` : ""}`,
    ).then(j<PlayerOccupancy[]>),

  // Время и настройки hub (spec_7.1)
  time: () => fetch("/api/time", { cache: "no-store" }).then(j<HubTime>),
  settings: () => fetch("/api/settings").then(j<HubSettings>),
  saveSettings: (s: Partial<HubSettings>) =>
    fetch("/api/settings", { method: "PUT", headers: JSON_H, body: JSON.stringify(s) }).then(j<HubSettings>),

  // Раздача (push) + рантайм (pull, spec_7.8)
  listSync: () => fetch("/api/sync").then(j<SyncState[]>),
  runtime: () => fetch("/api/runtime").then(j<RuntimeView[]>),
  playerCalendar: (id: string) => fetch(`/api/players/${enc(id)}/runtime/calendar`).then(j<PlayerCalendar>),
  syncPlayer: (id: string, date?: string) =>
    fetch(`/api/players/${enc(id)}/sync${date ? `?date=${date}` : ""}`, { method: "POST" }).then(j<SyncState>),
  syncAll: (date?: string) =>
    fetch(`/api/sync${date ? `?date=${date}` : ""}`, { method: "POST" }).then(j<SyncState[]>),
};

/** mediaUrl строит URL медиатеки hub по относительному пути ролика: /media/<path>. */
export function mediaUrl(path: string): string {
  return path ? `/media/${path}` : "";
}

// SLOT_CONFLICT / прочие структурированные ошибки бэкенда.
export function parseApiError(e: unknown): { code?: string; report?: ValidateReport; message: string } {
  const msg = String(e);
  // trim: Go json.Encoder добавляет "\n" в конец тела — иначе $ не совпадёт.
  const m = msg.trim().match(/\{.*\}$/s);
  if (m) {
    try {
      const body = JSON.parse(m[0]);
      return { code: body.code, report: body.players ? { ok: body.ok ?? false, players: body.players } : undefined, message: body.error ?? msg };
    } catch {
      /* ignore */
    }
  }
  return { message: msg };
}
