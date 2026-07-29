import type { Asset, Campaign, HubEvent, HubSettings, HubTime, Me, NewUser, Partner, Player, PlayerCalendar, PlayerOccupancy, PlayerZone, ProvisionBundle, RuntimeView, SyncState, TenantUser, ValidateReport, WidgetTypeInfo } from "./types";

/** Сессия хаба (spec_18 §7): кука ходит сама, а вот CSRF-токен на мутациях
 *  надо подставлять. Хранится в модуле, а не в React-состоянии: его нужно знать
 *  каждому запросу, а не только тому компоненту, который его получил. */
let csrfToken = "";
export function setCSRF(t: string) {
  csrfToken = t;
}

/** onAuthLost — колбэк для 401. Приложение показывает экран входа, а не
 *  «ошибку загрузки»: истёкшая сессия — это не сбой, а нормальный конец дня. */
let onAuthLost: () => void = () => {};
export function setAuthLostHandler(f: () => void) {
  onAuthLost = f;
}

/** onPasswordChangeRequired — колбэк для 409 PASSWORD_CHANGE_REQUIRED.
 *  Гейт стоит на сервере (§7.2); здесь мы только показываем нужный экран. */
let onPasswordChangeRequired: () => void = () => {};
export function setPasswordChangeHandler(f: () => void) {
  onPasswordChangeRequired = f;
}

/** j<T> — универсальный обработчик fetch-ответа: выбрасывает Error при !ok,
 *  для 204 No Content возвращает undefined, иначе парсит тело как JSON.
 *
 *  401 и 409 PASSWORD_CHANGE_REQUIRED переводят приложение на нужный экран и
 *  всё равно выбрасывают: вызывающий не должен продолжать так, будто данные
 *  пришли. */
async function j<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const txt = await res.text().catch(() => "");
    if (res.status === 401) onAuthLost();
    if (res.status === 409 && txt.includes("PASSWORD_CHANGE_REQUIRED")) onPasswordChangeRequired();
    throw new Error(`${res.status} ${res.statusText}: ${txt}`);
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T);
}
const JSON_H = { "content-type": "application/json" };
const enc = encodeURIComponent;

/** post/put/del — мутации: подставляют CSRF-токен. Отдельные обёртки, а не
 *  ручной заголовок на каждом вызове: забыть его на новой ручке — значит
 *  получить 403 в проде, а не на ревью. */
function mut(method: string, path: string, body?: unknown, extraHeaders?: Record<string, string>) {
  const headers: Record<string, string> = { "X-CSRF-Token": csrfToken, ...(extraHeaders ?? {}) };
  if (body !== undefined) headers["content-type"] = "application/json";
  return fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export const api = {
  // Плееры
  players: () => fetch("/api/players").then(j<Player[]>),
  savePlayer: (p: Player) => mut("POST", "/api/players", p).then(j<Player>),
  deletePlayer: (id: string) => mut("DELETE", `/api/players/${enc(id)}`).then(j<void>),
  pingPlayer: (id: string) => mut("POST", `/api/players/${enc(id)}/ping`).then(j<Player>),
  playerZones: (baseUrl: string, apiToken?: string) =>
    mut("POST", "/api/players/zones", { baseUrl, apiToken: apiToken ?? "" }).then(j<PlayerZone[]>),
  // Автогенерация subject-safe id из имени с гарантией уникальности (spec_7.3 §3.1).
  genPlayerId: (from: string) =>
    fetch(`/api/players/gen-id?from=${enc(from)}`).then(j<{ id: string }>),
  // Провижининг pull-плеера (spec_7.9 §4.1): конфиг-бандл с секретами + ротация токена.
  provision: (id: string) => fetch(`/api/players/${enc(id)}/provision`).then(j<ProvisionBundle>),
  rotateToken: (id: string) =>
    mut("POST", `/api/players/${enc(id)}/rotate-token`).then(j<ProvisionBundle>),

  // Каталог типов виджетов (spec_14 §2, spec_15 §8)
  widgets: () => fetch("/api/widgets").then(j<WidgetTypeInfo[]>),
  // Текущая t° города для предпросмотра температурного виджета (spec_14 §7/§10)
  weather: (city: string) =>
    fetch(`/api/weather?city=${enc(city)}`).then(j<{ city: string; tempC: number; observedAt: string; source: string; stale: boolean }>),

  // Партнёры и их библиотеки (spec_6 §4.5/§7)
  partners: () => fetch("/api/partners").then(j<Partner[]>),
  savePartner: (p: Partner) => mut("POST", "/api/partners", p).then(j<Partner>),
  deletePartner: (id: string) => mut("DELETE", `/api/partners/${enc(id)}`).then(j<void>),
  partnerAssets: (id: string) => fetch(`/api/partners/${enc(id)}/assets`).then(j<Asset[]>),
  assets: () => fetch("/api/assets").then(j<Asset[]>), // полный список — для блока «Без партнёра» (legacy)

  // Медиатека: ролик всегда загружается конкретному партнёру
  uploadAsset: (file: File, partnerId: string, kind?: string) => {
    const fd = new FormData();
    fd.append("file", file);
    fd.append("partnerId", partnerId);
    if (kind) fd.append("kind", kind);
    // multipart: content-type проставляет браузер (нужен boundary), поэтому
    // fetch напрямую — но CSRF всё равно обязателен.
    return fetch("/api/assets", {
      method: "POST",
      headers: { "X-CSRF-Token": csrfToken },
      body: fd,
    }).then(j<Asset>);
  },
  deleteAsset: (id: string) => mut("DELETE", `/api/assets/${enc(id)}`).then(j<void>),

  // Кампании
  campaigns: () => fetch("/api/campaigns").then(j<Campaign[]>),
  saveCampaign: (c: Campaign) => mut("POST", "/api/campaigns", c).then(j<Campaign>),
  deleteCampaign: (id: string) => mut("DELETE", `/api/campaigns/${enc(id)}`).then(j<void>),
  validateCampaign: (c: Campaign) =>
    mut("POST", "/api/campaigns/validate", c).then(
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
    mut("PUT", "/api/settings", s).then(j<HubSettings>),

  // Раздача (push) + рантайм (pull, spec_7.8)
  listSync: () => fetch("/api/sync").then(j<SyncState[]>),
  runtime: () => fetch("/api/runtime").then(j<RuntimeView[]>),
  playerCalendar: (id: string) => fetch(`/api/players/${enc(id)}/runtime/calendar`).then(j<PlayerCalendar>),
  syncPlayer: (id: string, date?: string) =>
    mut("POST", `/api/players/${enc(id)}/sync${date ? `?date=${date}` : ""}`).then(j<SyncState>),
  syncAll: (date?: string) =>
    mut("POST", `/api/sync${date ? `?date=${date}` : ""}`).then(j<SyncState[]>),

  // --- Вход и своя учётка (spec_18 §7) ---
  login: (login: string, password: string) =>
    fetch("/api/auth/login", { method: "POST", headers: JSON_H, body: JSON.stringify({ login, password }) })
      .then(j<{ mustChange: boolean; csrf: string }>),
  me: () => fetch("/api/auth/me").then(j<Me>),
  logout: () => mut("POST", "/api/auth/logout").then(j<void>),
  changePassword: (current: string, next: string, confirm: string) =>
    mut("POST", "/api/auth/password", { current, new: next, confirm }).then(j<{ csrf: string }>),

  // --- Пользователи клиента (spec_18 §9.3), только для роли admin ---
  users: () => fetch("/api/users").then(j<TenantUser[]>),
  createUser: (login: string, role: string) =>
    mut("POST", "/api/users", { login, role }).then(j<NewUser>),
  resetUser: (id: string) =>
    mut("POST", `/api/users/${enc(id)}/reset`).then(j<{ login: string; tempPassword: string }>),
  setUserStatus: (id: string, status: "active" | "disabled") =>
    mut("POST", `/api/users/${enc(id)}/status`, { status }).then(j<void>),

  // --- Журнал (spec_18 §7.5), только для роли admin ---
  events: (limit = 200) => fetch(`/api/events?limit=${limit}`).then(j<HubEvent[]>),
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
