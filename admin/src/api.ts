import type {
  Asset,
  Composition,
  CountRow,
  Layer,
  Partner,
  PlanWeek,
  PlayEvent,
  Playlist,
  Schedule,
  ScreenTimeRow,
  Status,
  Transition,
} from "./types";

// Фильтры аналитики (spec_5 §7.3).
export interface PlaysQuery {
  from?: string;
  to?: string;
  name?: string;
  partner?: string;
  limit?: number;
}
function qs(q: PlaysQuery): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== "") p.set(k, String(v));
  const s = p.toString();
  return s ? `?${s}` : "";
}

async function j<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const txt = await res.text().catch(() => "");
    throw new Error(`${res.status} ${res.statusText}: ${txt}`);
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T);
}
const JSON_H = { "content-type": "application/json" };

export const api = {
  status: () => fetch("/api/status").then(j<Status>),
  state: () => fetch("/api/state").then(j<Composition>),
  composition: (id: string) => fetch(`/api/compositions/${id}`).then(j<Composition>),

  assets: () => fetch("/api/assets").then(j<Asset[]>),
  deleteAsset: (id: string) => fetch(`/api/assets/${id}`, { method: "DELETE" }).then(j<void>),
  upload: (file: File, kind: string) => {
    const fd = new FormData();
    fd.append("file", file);
    if (kind) fd.append("kind", kind);
    return fetch("/api/assets", { method: "POST", body: fd }).then(j<Asset>);
  },

  playlists: () => fetch("/api/playlists").then(j<Playlist[]>),
  savePlaylist: (pl: Playlist) =>
    fetch("/api/playlists", { method: "POST", headers: JSON_H, body: JSON.stringify(pl) }).then(j<Playlist>),
  setZonePlaylist: (zoneId: string, playlistId: string) =>
    fetch(`/api/zones/${zoneId}/playlist`, { method: "PUT", headers: JSON_H, body: JSON.stringify({ playlistId }) }).then(
      j<unknown>,
    ),

  showLayer: (id: string, transition?: Transition) =>
    fetch(`/api/layers/${id}/show`, { method: "POST", headers: JSON_H, body: JSON.stringify({ transition }) }).then(
      j<Layer>,
    ),
  hideLayer: (id: string, transition?: Transition) =>
    fetch(`/api/layers/${id}/hide`, { method: "POST", headers: JSON_H, body: JSON.stringify({ transition }) }).then(
      j<Layer>,
    ),
  patchLayer: (id: string, patch: { opacity?: number; source?: string }) =>
    fetch(`/api/layers/${id}`, { method: "PATCH", headers: JSON_H, body: JSON.stringify(patch) }).then(j<Layer>),

  takeover: (body: { source?: string; opacity?: number; transition?: Transition }) =>
    fetch("/api/takeover", { method: "POST", headers: JSON_H, body: JSON.stringify(body) }).then(j<Layer>),
  takeoverClear: () => fetch("/api/takeover", { method: "DELETE" }).then(j<Layer>),

  // Недельный календарь плана + прогресс загрузки медиа (spec_10).
  planWeek: () => fetch("/api/plan/week").then(j<PlanWeek>),
  syncNow: () => fetch("/api/plan/sync", { method: "POST" }).then(j<unknown>),

  schedules: () => fetch("/api/schedules").then(j<Schedule[]>),
  saveSchedule: (sc: Schedule) =>
    fetch("/api/schedules", { method: "POST", headers: JSON_H, body: JSON.stringify(sc) }).then(j<Schedule>),
  deleteSchedule: (id: string) => fetch(`/api/schedules/${id}`, { method: "DELETE" }).then(j<void>),

  // Партнёры (spec_5).
  partners: () => fetch("/api/partners").then(j<Partner[]>),
  savePartner: (p: Partner) =>
    fetch("/api/partners", { method: "POST", headers: JSON_H, body: JSON.stringify(p) }).then(j<Partner>),
  deletePartner: (id: string) => fetch(`/api/partners/${id}`, { method: "DELETE" }).then(j<void>),

  // Аналитика (spec_5).
  plays: (q: PlaysQuery = {}) => fetch(`/api/analytics/plays${qs(q)}`).then(j<PlayEvent[]>),
  counts: (q: PlaysQuery = {}) => fetch(`/api/analytics/counts${qs(q)}`).then(j<CountRow[]>),
  screenTime: (q: PlaysQuery = {}) => fetch(`/api/analytics/screentime${qs(q)}`).then(j<ScreenTimeRow[]>),
};

export function mediaUrl(path: string): string {
  return path ? `/media/${path}` : "";
}
