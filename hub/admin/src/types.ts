// Доменные типы hub (spec_6). Зеркалят JSON бэкенда.

export type PlayerStatus = "online" | "offline" | "unknown";

// Режим раздачи (spec_7.2): push — hub ходит на плеер; pull — плеер за NAT сам
// забирает план (GET /plan) и медиа, baseUrl необязателен.
export type PlayerMode = "push" | "pull";

// Блоки экрана (spec_8) = зоны рендерера: реклама / время / социальный.
export type PlayerBlock = "ad" | "info" | "social";

// Ориентация раскладки блоков (spec_9): vertical — сверху вниз, horizontal —
// слева направо. "" = авто по длинной стороне.
export type ScreenOrientation = "vertical" | "horizontal" | "";

// Блок экрана с долей площади (spec_9). pct — процент вдоль оси раскладки.
export interface ScreenBlock {
  kind: PlayerBlock;
  pct: number;
}

export interface Player {
  id: string;
  name: string;
  city: string;
  timezone?: string; // IANA-таймзона экрана для местного времени виджетов (spec_15 §6); пусто = TZ парка
  mode?: PlayerMode; // пусто = push (обратная совместимость)
  baseUrl: string;
  apiToken?: string;
  adZoneId: string;
  adSlots: number;
  // Экран (spec_8/9): разрешение панели, ориентация раскладки и блоки с долями.
  // 0/0/пусто = не задано (плеер оставляет дефолт); orientation/pct пусты → авто.
  width?: number;
  height?: number;
  orientation?: ScreenOrientation;
  blocks?: ScreenBlock[];
  status: PlayerStatus;
  lastSeenAt?: string;
  // Пусто у нового плеера — поле выставляет бэкенд; "" в JSON ломает time.Time.
  createdAt?: string;
  // Лицензия экрана (spec_17). licenseKey задаёт оператор — он уезжает в
  // /provision и дальше в LEDCAST_LICENSE_KEY на самом экране.
  licenseKey?: string;
  // Ниже — НАБЛЮДЕНИЕ, а не настройка: кэш вердикта лицензионного сервиса,
  // который хаб получает, ретранслируя хартбиты плеера. Форма их не отправляет.
  licenseState?: LicenseState;
  licenseCheckedAt?: string;
  licenseExpiresAt?: string;
}

// Состояние лицензии (spec_17 §11.2). Пусто = не проверялась: так выглядит
// экран до первого хартбита и весь парк, поднятый до лицензирования.
export type LicenseState =
  | ""
  | "ok"
  | "conflict"
  | "revoked"
  | "suspended"
  | "expired"
  | "unknown_key"
  | "bound_mismatch";

// Конфиг-бандл pull-плеера (spec_7.9 §4.1): GET /players/{id}/provision +
// POST /players/{id}/rotate-token. Содержит секреты (pullToken, natsCreds).
export interface ProvisionBundle {
  playerId: string;
  mode: PlayerMode;
  hubUrl: string;
  pullToken: string;
  natsUrl: string;
  subject: string;
  natsCreds?: string;
}

// Зона плеера (его GET /api/zones, проксируется hub'ом) — для выбора adZoneId.
export interface PlayerZone {
  zoneId: string;
  kind: string;
  playlistId: string;
  active: boolean;
  ready: boolean;
  missingAssets: string[];
}

export interface Partner {
  id: string;
  name: string;
}

// Настройки hub (spec_7.1 + spec_7.2): TZ парка, ручная коррекция часов,
// публичный URL для абсолютных ссылок медиа и горизонт плана pull-раздачи.
export interface HubSettings {
  tz: string;
  clockOffsetSec: number;
  publicBaseUrl: string;
  planHorizonDays: number;
}

// Ответ GET /api/time — время hub как источник истины для парка (spec_7.1).
export interface HubTime {
  now: string;
  utc: string;
  unixMs: number;
  tz: string;
  offsetSec: number;
  date: string;
}

// Занятость позиций экрана на период (GET /api/occupancy) — матрица планнера.
export interface SlotBooking {
  slotPos: number;
  date: string; // YYYY-MM-DD — занятость посуточная
  campaignId: string;
  partnerId: string;
  partnerName: string;
}
export interface PlayerOccupancy {
  playerId: string;
  name: string;
  adSlots: number;
  occupied: SlotBooking[];
}

export interface Asset {
  id: string;
  partnerId: string; // владелец ролика (spec_6 §4.5); "" только у legacy
  kind: string;
  name: string;
  path: string;
  thumb: string;
  sha256: string;
  size: number;
  width: number;
  height: number;
  durationS: number;
  durSec: number; // секунд показа: видео — своя длина, картинка — 5 (авто)
  createdAt: string;
}

export type CreativeKind = "standard" | "alpha_overlay" | "alpha_fullscreen"; // legacy (spec_13 §13)

// Окно time_of_day-виджета (spec_15 §3): полуинтервал [fromMin,toMin) минут от
// полуночи местного времени экрана + ролик окна.
export interface TimeSlot {
  fromMin: number;
  toMin: number;
  assetId: string;
  label?: string;
}
export interface TimeOfDayWidget {
  slots: TimeSlot[];
}
// Порог температурного виджета (spec_14 §3): при t° ≥ atOrAboveC играет assetId.
export interface TempThreshold {
  atOrAboveC: number;
  assetId: string;
  label?: string;
}
export interface TemperatureWidget {
  citySource: "screen" | "fixed";
  fixedCity?: string;
  thresholds: TempThreshold[];
  staleAfterMin: number;
  hysteresisC?: number;
}
// Виджет версии (spec_14/15 §2): селектор ролика по сигналу.
export interface Widget {
  type: "time_of_day" | "temperature";
  timeOfDay?: TimeOfDayWidget;
  temperature?: TemperatureWidget;
}

export interface CreativeVersion {
  assetId: string;
  label?: string; // напр. язык (RU/KZ); порядок в списке = порядок ротации (spec_13 §5)
  widget?: Widget; // опц. виджет версии (spec_15 §5); вешается на каждую версию отдельно
}

export type AlphaPlacement = "fullscreen" | "adzone" | "regions"; // spec_13 §6
export type AlphaSource = "local" | "api"; // spec_13 §7

export interface Point {
  x: number;
  y: number;
}
export interface Quad {
  tl: Point;
  tr: Point;
  br: Point;
  bl: Point;
}

export interface AlphaLayer {
  id?: string;
  placement: AlphaPlacement;
  regions?: Quad[]; // при placement="regions": ≥1 фигура (px панели)
  source: AlphaSource;
  versions?: CreativeVersion[]; // при source="local": ≥1 версия (ротация §5)
  apiUrl?: string; // при source="api" (spec_14, заглушка)
}

export interface Creative {
  id?: string;
  campaignId?: string;
  durSec: number; // длительность слота (0 = длина текущей базовой версии)
  fit: string; // cover | contain
  base: CreativeVersion[]; // ≥1 версия базового ролика (spec_13 §4)
  alpha: AlphaLayer[]; // 0..K альфа-слоёв, z-order по индексу
  // legacy-зеркало (spec_13 §13): сервер заполняет из base[0]/alpha[0]; фронт не задаёт.
  kind?: CreativeKind;
  assetId?: string;
  overlayAssetId?: string;
}

export type CampaignStatus = "draft" | "scheduled" | "active" | "completed" | "canceled";

// Посуточная цель/бронь: slotPos=0 — авто на каждый день; date="" — на все
// дни периода; date=YYYY-MM-DD — на конкретный день (в хранилище всегда с датой).
export interface CampaignTarget {
  playerId: string;
  slotPos: number;
  date?: string;
}

export interface Campaign {
  id?: string;
  name: string;
  partnerId: string;
  partnerName?: string;
  contractSlotId: string;
  startDate: string;
  endDate: string;
  slotsPerPlayer: number;
  status: CampaignStatus;
  createdAt?: string;
  creative?: Creative | null;
  targets: CampaignTarget[];
}

// Отчёт движка конфликтов (spec_6 §5).
export interface Conflict {
  campaignId?: string;
  partnerId?: string;
  partnerName?: string;
  slotPos?: number;
  date?: string; // день конфликта
  reason?: string; // occupied | out of range | no free slot | no slot chosen
}
export interface DaySlot {
  date: string;
  slotPos: number;
}
export interface PlayerPlan {
  playerId: string;
  ok: boolean;
  assigned: DaySlot[]; // назначения по дням
  free: number; // минимум свободных позиций среди дней периода
  conflicts: Conflict[];
}
export interface ValidateReport {
  ok: boolean;
  players: PlayerPlan[];
}

export type SyncStatus = "pending" | "syncing" | "synced" | "failed" | "skipped";
export interface SyncState {
  playerId: string;
  day: string;
  status: SyncStatus;
  reason?: string;
  items: number;
  updatedAt?: string;
}

// Рантайм-снапшот pull-плеера (spec_7.8): что играет + готовность + онлайн.
export interface RuntimeView {
  playerId: string;
  appliedRevision: string;
  playingDate: string;
  playingPlaylist: string;
  playingItems: number;
  playingActive: boolean;
  currentCreativeId?: string;
  mediaReady: number;
  mediaTotal: number;
  diskFreeBytes: number;
  transfersActive: number;
  agentVersion: string;
  hubNow: string;
  reportedAt: string;
  mediaBytesReady: number; // spec_11: байтовый прогресс окна
  mediaBytesTotal: number;
  online: boolean; // производное: по свежести репорта
  ageSec: number; // возраст последнего репорта
  mediaPercent: number; // файловый %
  downloadPercent: number; // байтовый % (spec_11; фолбэк на файловый)
}

// Модалка «Раздача» (spec_11 §5.2): недельный план экрана + статусы слотов из
// отчёта плеера. Зеркало /api/plan/week плеера, собранное на hub.
export type CalSlotState = "free" | "ready" | "downloading" | "verifying" | "pending" | "failed" | "unknown";
export interface CalContent {
  assetSha: string;
  name: string;
  kind: string;
  sizeBytes: number;
  durSec: number;
  creativeId?: string;
  partnerId?: string;
  contractSlotId?: string;
  hasOverlay?: boolean;
}
export interface CalSlot {
  pos: number;
  state: CalSlotState;
  percent?: number;
  content?: CalContent | null;
}
export interface CalDay {
  date: string;
  isToday: boolean;
  capacity: number;
  filled: number;
  slots: CalSlot[];
}
export interface CalMedia {
  ready: number;
  total: number;
  bytesReady: number;
  bytesTotal: number;
  percent: number;
}
export interface PlayerCalendar {
  playerId: string;
  reported: boolean;
  online: boolean;
  reportedAt?: string;
  ageSec: number;
  appliedRevision?: string;
  planRevision?: string;
  planStale: boolean;
  timezone?: string;
  today: string;
  media: CalMedia;
  days: CalDay[];
}

// Карточка типа виджета из реестра хаба (spec_14 §2, spec_15 §8) — для каталога.
export interface WidgetTypeInfo {
  type: string;
  title: string;
  summary: string;
  howTo: string;
  maxN: number;
}

// --- Многоклиентность и вход (spec_18) ---

// Роли клиента (§4.3). Разделительная линия между admin и operator проведена
// по СЕКРЕТАМ: provision и rotate-token отдают pull-токен экрана.
export type Role = "admin" | "operator" | "viewer";

export interface Tenant {
  id: string;
  name: string;
  status: "active" | "suspended" | "deleted";
  screenQuota: number; // -1 = ещё не известна (§9.5)
  createdAt: string;
}

// Учётка. Секретов здесь нет и быть не может: password_hash и totp_secret
// помечены на бэкенде json:"-" и наружу не уходят никогда.
export interface TenantUser {
  id: string;
  tenantId: string;
  login: string;
  role: Role;
  status: "active" | "disabled";
  mustChange: boolean;
  origin: "superadmin" | "tenant"; // кем заведена (§9.3)
  totpEnabled: boolean;
  createdAt: string;
  lastLoginAt: string;
}

// Ответ /api/auth/me: кто я, в каком клиенте и CSRF для мутаций.
export interface Me {
  user: TenantUser;
  tenant: Tenant;
  csrf: string;
  // Идёт ли просмотр контура от имени поставщика (spec_18 §10). Режим строго
  // read-only, и человек обязан это видеть — отсюда плашка поверх интерфейса.
  ownerView: boolean;
}

// Ответ на создание учётки. tempPassword показывается ОДИН РАЗ (§9.1).
export interface NewUser {
  id: string;
  login: string;
  role: Role;
  tempPassword: string;
}

// Запись журнала (§7.5). Таблица append-only: правок и удалений не бывает.
export interface HubEvent {
  id: number;
  at: string;
  tenantId?: string;
  userId?: string;
  kind: string;
  target?: string;
  ip?: string;
  detail?: string;
}
