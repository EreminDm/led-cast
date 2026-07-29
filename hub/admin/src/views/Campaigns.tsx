import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, mediaUrl, parseApiError } from "../api";
import { useCan } from "../role";
import type {
  AlphaLayer,
  AlphaPlacement,
  AlphaSource,
  Asset,
  Campaign,
  CreativeVersion,
  Partner,
  Player,
  PlayerOccupancy,
  Quad,
  SlotBooking,
  TempThreshold,
  TimeSlot,
  ValidateReport,
  Widget,
} from "../types";
import { Field } from "./Players";

const today = () => new Date().toISOString().slice(0, 10);

const blankCampaign = (): Campaign => ({
  name: "",
  partnerId: "",
  contractSlotId: "",
  startDate: today(),
  endDate: today(),
  slotsPerPlayer: 1,
  status: "scheduled",
  creative: { durSec: 0, fit: "cover", base: [{ assetId: "" }], alpha: [] },
  targets: [],
});

// Единственное место системы, где оттенок означает принадлежность, а не состояние
// (DESIGN.md § The one exception). Тона намеренно приглушены: насыщенные спорили бы
// с акцентом, а различать восемь партнёров они обязаны, не перекрикивая его.
const PALETTE = [
  "var(--partner-1)", "var(--partner-2)", "var(--partner-3)", "var(--partner-4)",
  "var(--partner-5)", "var(--partner-6)", "var(--partner-7)", "var(--partner-8)",
];
function partnerColor(id: string): string {
  let h = 0;
  for (const ch of id) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return PALETTE[h % PALETTE.length];
}

// Календарь показывает не больше 6 недель — дальше планировать посуточно
// всё равно неудобно; сохранение работает для любого периода.
const MAX_CAL_DAYS = 42;

// isoLocal форматирует дату в YYYY-MM-DD по ЛОКАЛЬНОМУ времени —
// toISOString() здесь нельзя: он в UTC и сдвигает день (Алматы = UTC+5).
function isoLocal(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// dateRange перечисляет ISO-дни [start,end] включительно (с потолком).
function dateRange(start: string, end: string, cap = MAX_CAL_DAYS): string[] {
  if (!start || !end || end < start) return [];
  const out: string[] = [];
  const d = new Date(start + "T00:00:00");
  const stop = new Date(end + "T00:00:00");
  while (d <= stop && out.length < cap) {
    out.push(isoLocal(d));
    d.setDate(d.getDate() + 1);
  }
  return out;
}

const WEEKDAYS = ["вс", "пн", "вт", "ср", "чт", "пт", "сб"];
const weekday = (iso: string) => WEEKDAYS[new Date(iso + "T00:00:00").getDay()];
const fmtDay = (iso: string) => `${iso.slice(8, 10)}.${iso.slice(5, 7)}`;
const pickKey = (playerId: string, date: string) => `${playerId}|${date}`;

export function Campaigns({
  players,
  autoNew,
  initialTargets = [],
}: {
  players: Player[];
  autoNew?: boolean;
  initialTargets?: string[];
}) {
  const [campaigns, setCampaigns] = useState<Campaign[]>([]);
  const [partners, setPartners] = useState<Partner[]>([]);
  const [err, setErr] = useState("");

  // --- Черновик кампании (состояние поднято сюда: форма справа + большой
  // блок посуточного планирования ниже работают с одними данными).
  const [draft, setDraft] = useState<Campaign | null>(null);
  const [screens, setScreens] = useState<string[]>([]); // выбранные экраны
  const [mode, setMode] = useState<"auto" | "manual">("auto");
  // Ручные посуточные позиции: `${playerId}|${date}` → slotPos (одна на день).
  const [picks, setPicks] = useState<Record<string, number>>({});
  const [report, setReport] = useState<ValidateReport | null>(null);
  const [occ, setOcc] = useState<PlayerOccupancy[]>([]);

  const startEdit = useCallback((c: Campaign) => {
    setDraft(c);
    setScreens([...new Set(c.targets.map((t) => t.playerId))]);
    const loaded: Record<string, number> = {};
    for (const t of c.targets) if (t.slotPos > 0 && t.date) loaded[pickKey(t.playerId, t.date)] = t.slotPos;
    setPicks(loaded);
    setMode(Object.keys(loaded).length ? "manual" : "auto");
    setReport(null);
  }, []);

  useEffect(() => {
    if (autoNew) startEdit({ ...blankCampaign(), targets: initialTargets.map((id) => ({ playerId: id, slotPos: 0 })) });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const refresh = useCallback(async () => {
    try {
      const [c, p] = await Promise.all([api.campaigns(), api.partners()]);
      setCampaigns(c);
      setPartners(p);
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }, []);
  useEffect(() => {
    void refresh();
  }, [refresh]);

  const set = (patch: Partial<Campaign>) => setDraft((p) => (p ? { ...p, ...patch } : p));

  const days = useMemo(() => (draft ? dateRange(draft.startDate, draft.endDate) : []), [draft?.startDate, draft?.endDate]); // eslint-disable-line react-hooks/exhaustive-deps
  const datesOK = !!draft && !!draft.startDate && !!draft.endDate && draft.startDate <= draft.endDate;

  // Цели для валидации/сохранения из (режим, экраны, посуточные позиции).
  const targets = useMemo(() => {
    if (!draft) return [];
    if (mode === "auto") return screens.map((id) => ({ playerId: id, slotPos: 0 }));
    return screens.flatMap((id) =>
      days.filter((d) => picks[pickKey(id, d)]).map((d) => ({ playerId: id, slotPos: picks[pickKey(id, d)], date: d })),
    );
  }, [draft, mode, screens, picks, days]);

  // Занятость (позиция, день) по выбранным экранам — вход матрицы и календаря.
  useEffect(() => {
    if (!draft || !screens.length || !datesOK) {
      setOcc([]);
      return;
    }
    const t = setTimeout(() => {
      api.occupancy(screens, draft.startDate, draft.endDate, draft.id).then(setOcc).catch(() => setOcc([]));
    }, 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [JSON.stringify(screens), draft?.startDate, draft?.endDate, draft?.id]);
  const occByPlayer = useMemo(() => Object.fromEntries(occ.map((o) => [o.playerId, o])), [occ]);

  // Живая валидация (spec_6 §5.3).
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => {
    if (timer.current) clearTimeout(timer.current);
    if (!draft || targets.length === 0 || !datesOK) {
      setReport(null);
      return;
    }
    timer.current = setTimeout(async () => {
      try {
        setReport(await api.validateCampaign({ ...draft, name: draft.name || "—", targets }));
      } catch (e) {
        setReport(parseApiError(e).report ?? null);
      }
    }, 350);
    return () => {
      if (timer.current) clearTimeout(timer.current);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draft?.startDate, draft?.endDate, JSON.stringify(targets)]);
  const planByPlayer = useMemo(
    () => Object.fromEntries((report?.players ?? []).map((p) => [p.playerId, p])),
    [report],
  );

  // Переход в ручной режим: стартуем с текущей авто-раскладки из отчёта,
  // чтобы пользователь корректировал, а не начинал с нуля.
  const seedManual = useCallback(() => {
    if (mode === "manual") return;
    const seeded: Record<string, number> = {};
    for (const pp of report?.players ?? [])
      for (const a of pp.assigned) seeded[pickKey(pp.playerId, a.date)] = a.slotPos;
    setPicks(seeded);
    setMode("manual");
  }, [mode, report]);

  const switchMode = (m: "auto" | "manual") => {
    if (m === "manual") seedManual();
    else {
      setMode("auto");
      setPicks({});
    }
  };

  // Клик по ячейке (экран, день, позиция): одна позиция на день — повторный
  // клик снимает, клик по другой позиции переставляет.
  const pickDay = (playerId: string, date: string, pos: number) => {
    seedManual();
    setPicks((prev) => {
      const key = pickKey(playerId, date);
      const next = { ...prev };
      if (next[key] === pos) delete next[key];
      else next[key] = pos;
      return next;
    });
  };

  // Клик по сводной матрице: позиция на все дни (или снять со всех).
  const pickAll = (playerId: string, pos: number) => {
    seedManual();
    setPicks((prev) => {
      const next = { ...prev };
      const allSet = days.every((d) => next[pickKey(playerId, d)] === pos);
      for (const d of days) {
        const key = pickKey(playerId, d);
        if (allSet) delete next[key];
        else next[key] = pos;
      }
      return next;
    });
  };

  const toggleScreen = (id: string) => {
    setScreens((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
    setPicks((prev) => Object.fromEntries(Object.entries(prev).filter(([k]) => !k.startsWith(id + "|"))));
  };

  const conflicts = report ? !report.ok : false;
  const manualIncomplete =
    mode === "manual" && screens.some((id) => days.some((d) => !picks[pickKey(id, d)]));

  const close = () => {
    setDraft(null);
    setScreens([]);
    setPicks({});
    setReport(null);
  };

  return (
    <div className="space-y-8">
      {err && <div className="text-xs text-[var(--danger)] break-all">{err}</div>}
      {/* Редактор кампании — на всю ширину (spec_13 §11); список скрыт на время правки. */}
      {draft ? (
        <CampaignForm
          c={draft}
          set={set}
          partners={partners}
          players={players}
          screens={screens}
          toggleScreen={toggleScreen}
          mode={mode}
          switchMode={switchMode}
          targets={targets}
          conflicts={conflicts}
          manualIncomplete={manualIncomplete}
          calendar={
            screens.length > 0 && datesOK ? (
              <SlotPlanner
                players={players.filter((p) => screens.includes(p.id))}
                days={days}
                longPeriod={dateRange(draft.startDate, draft.endDate, 9999).length > MAX_CAL_DAYS}
                occByPlayer={occByPlayer}
                picks={picks}
                mode={mode}
                planByPlayer={planByPlayer}
                onPickDay={pickDay}
                onPickAll={pickAll}
              />
            ) : null
          }
          onSaved={async () => {
            close();
            await refresh();
          }}
          onCancel={close}
          setReport={setReport}
        />
      ) : (
        <CampaignList
          campaigns={campaigns}
          players={players}
          onNew={() => startEdit(blankCampaign())}
          onEdit={startEdit}
          onDelete={async (id) => {
            if (confirm("Удалить кампанию?")) {
              await api.deleteCampaign(id);
              await refresh();
            }
          }}
        />
      )}

      <OccupancyGrid players={players} campaigns={campaigns} />
    </div>
  );
}

function CampaignList({
  campaigns,
  players,
  onNew,
  onEdit,
  onDelete,
}: {
  campaigns: Campaign[];
  players: Player[];
  onNew: () => void;
  onEdit: (c: Campaign) => void;
  onDelete: (id: string) => void;
}) {
  // Правки кампаний — операционка (spec_18 §8): наблюдателю только чтение.
  const canOperate = useCan("operator");
  const [nameQ, setNameQ] = useState("");
  const [selPartners, setSelPartners] = useState<string[]>([]);
  const [selStatuses, setSelStatuses] = useState<string[]>([]);
  const [detail, setDetail] = useState<Campaign | null>(null);

  const partnerOpts = useMemo(() => {
    const seen = new Set<string>();
    const opts: { value: string; label: string }[] = [];
    for (const c of campaigns) {
      if (c.partnerId && !seen.has(c.partnerId)) {
        seen.add(c.partnerId);
        opts.push({ value: c.partnerId, label: c.partnerName || c.partnerId });
      }
    }
    return opts.sort((a, b) => a.label.localeCompare(b.label));
  }, [campaigns]);

  const filtered = useMemo(() => {
    const q = nameQ.toLowerCase();
    return campaigns.filter((c) => {
      if (q && !c.name.toLowerCase().includes(q)) return false;
      if (selPartners.length && !selPartners.includes(c.partnerId)) return false;
      if (selStatuses.length && !selStatuses.includes(c.status)) return false;
      return true;
    });
  }, [campaigns, nameQ, selPartners, selStatuses]);

  const hasFilter = !!nameQ || selPartners.length > 0 || selStatuses.length > 0;

  return (
    <section>
      <div className="marker">
        Кампании{hasFilter ? ` · ${filtered.length} из ${campaigns.length}` : ` · ${String(campaigns.length).padStart(2, "0")}`}
        <span className="marker-ord">01</span>
        {canOperate && (
          <button className="btn-sky btn-lg marker-action" onClick={onNew}>
            + Кампания
          </button>
        )}
      </div>

      {/* Фильтры */}
      <div className="mb-4 flex flex-wrap gap-2">
        <input
          className="input flex-1 min-w-[160px]"
          placeholder="Поиск по названию…"
          value={nameQ}
          onChange={(e) => setNameQ(e.target.value)}
        />
        <MultiSelect
          label="Партнёр"
          options={partnerOpts}
          selected={selPartners}
          onChange={setSelPartners}
        />
        <MultiSelect
          label="Статус"
          options={[
            { value: "scheduled", label: "запланирована" },
            { value: "active", label: "активна" },
            { value: "completed", label: "завершена" },
            { value: "canceled", label: "отменена" },
          ]}
          selected={selStatuses}
          onChange={setSelStatuses}
        />
      </div>

      <div className="table-box">
        <table className="data">
          <thead>
            <tr>
              <th>Кампания</th>
              <th>Партнёр</th>
              <th>Период</th>
              <th>Экраны</th>
              <th>Статус</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((c) => {
              const screenCount = new Set(c.targets.map((t) => t.playerId)).size;
              return (
                <tr
                  key={c.id}
                  className="cursor-pointer"
                  onClick={() => setDetail(c)}
                >
                  <td>
                    <div className="cell-name">{c.name}</div>
                    <div className="cell-sub">{c.creative?.kind ?? "—"}</div>
                  </td>
                  <td>
                    <span className="inline-flex items-center gap-2 text-[13px]">
                      <span className="h-2 w-2 shrink-0" style={{ background: partnerColor(c.partnerId) }} />
                      {c.partnerName || c.partnerId || "—"}
                    </span>
                  </td>
                  <td className="whitespace-nowrap font-mono text-[11px] text-[var(--text-muted)]">
                    {c.startDate} → {c.endDate}
                  </td>
                  <td className="font-mono tabular-nums">{screenCount}</td>
                  <td>
                    <StatusChip status={c.status} />
                  </td>
                  <td
                    className="whitespace-nowrap text-right"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {canOperate && c.status !== "completed" && c.status !== "canceled" && (
                      <button className="btn-ghost mr-1" onClick={() => onEdit(c)}>
                        Изм.
                      </button>
                    )}
                    {canOperate && c.status !== "completed" && (
                      <button className="btn-danger" onClick={() => c.id && onDelete(c.id)}>
                        ×
                      </button>
                    )}
                  </td>
                </tr>
              );
            })}
            {filtered.length === 0 && (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-[var(--text-soft)]">
                  {hasFilter ? "Ничего не найдено — измените фильтры." : "Пока нет кампаний."}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {detail && (
        <CampaignDetail
          campaign={detail}
          players={players}
          onClose={() => setDetail(null)}
          onEdit={() => {
            setDetail(null);
            onEdit(detail);
          }}
        />
      )}
    </section>
  );
}

function CampaignForm({
  c,
  set,
  partners,
  players,
  screens,
  toggleScreen,
  mode,
  switchMode,
  targets,
  conflicts,
  manualIncomplete,
  calendar,
  onSaved,
  onCancel,
  setReport,
}: {
  c: Campaign;
  set: (patch: Partial<Campaign>) => void;
  partners: Partner[];
  players: Player[];
  screens: string[];
  toggleScreen: (id: string) => void;
  mode: "auto" | "manual";
  switchMode: (m: "auto" | "manual") => void;
  targets: Campaign["targets"];
  conflicts: boolean;
  manualIncomplete: boolean;
  calendar?: ReactNode;
  onSaved: () => void;
  onCancel: () => void;
  setReport: (r: ValidateReport | null) => void;
}) {
  const [err, setErr] = useState("");
  const [saving, setSaving] = useState(false);
  const cr = c.creative!;
  const setCreative = (patch: Partial<NonNullable<Campaign["creative"]>>) =>
    set({ creative: { ...cr, ...patch } });

  // Жёсткая привязка контента (spec_6 §4.5/§9.2): только ролики партнёра.
  const [assets, setAssets] = useState<Asset[]>([]);
  useEffect(() => {
    if (!c.partnerId) {
      setAssets([]);
      return;
    }
    api.partnerAssets(c.partnerId).then(setAssets).catch(() => setAssets([]));
  }, [c.partnerId]);

  // Смена партнёра сбрасывает креатив (ролики привязаны к партнёру, spec_6 §9.2).
  const pickPartner = (partnerId: string) =>
    set({ partnerId, creative: { durSec: 0, fit: cr.fit || "cover", base: [{ assetId: "" }], alpha: [] } });

  // Поиск по экранам: динамическая фильтрация (на ~100 экранах без него никак).
  const [screenQuery, setScreenQuery] = useState("");
  const visiblePlayers = players.filter(
    (p) =>
      p.name.toLowerCase().includes(screenQuery.toLowerCase()) ||
      p.id.toLowerCase().includes(screenQuery.toLowerCase()),
  );

  // Даты: конечная не может быть раньше начальной — подтягивается автоматически.
  const setStart = (startDate: string) =>
    set(c.endDate && startDate > c.endDate ? { startDate, endDate: startDate } : { startDate });
  const setEnd = (endDate: string) => set(endDate < c.startDate ? { endDate: c.startDate } : { endDate });

  // Готовность креатива зеркалит серверный ValidateCreative (spec_13 §12, spec_15 §3).
  const creativeReady =
    cr.base.length > 0 &&
    cr.base.every((v) => v.assetId && widgetValid(v.widget)) &&
    cr.alpha.every((l) =>
      l.source === "api"
        ? true
        : (l.versions?.length ?? 0) > 0 &&
          (l.versions ?? []).every((v) => v.assetId) &&
          (l.placement !== "regions" || (l.regions?.length ?? 0) > 0),
    );
  const canSave =
    c.partnerId !== "" && c.name.trim() !== "" && screens.length > 0 && creativeReady && !conflicts && !manualIncomplete;

  async function save() {
    setSaving(true);
    setErr("");
    try {
      await api.saveCampaign({ ...c, targets });
      onSaved();
    } catch (e) {
      const p = parseApiError(e);
      if (p.report) setReport(p.report);
      setErr(p.code === "SLOT_CONFLICT" ? "Конфликт слотов — устраните в календаре и сохраните заново." : p.message);
    } finally {
      setSaving(false);
    }
  }

  const partnerReady = !!c.partnerId;
  // Референс-экран для модели областей альфы: первый выбранный с заданным разрешением
  // (координаты фигур — в px панели, spec_13 §6.2); дефолт — вертикальный 1080×1920.
  const refScreen = players.find((p) => screens.includes(p.id) && (p.width ?? 0) > 0 && (p.height ?? 0) > 0);
  const refW = refScreen?.width || 1080;
  const refH = refScreen?.height || 1920;

  return (
    <section className="rounded border border-[var(--line)] p-4 space-y-4">
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold flex items-center gap-2">
          {c.id ? "Кампания" : "Новая кампания"}
          {/* Статусом управляет система (spec_6 §4.2/§8). */}
          {c.id && <StatusChip status={c.status} />}
        </h3>
        <button className="btn-ghost" onClick={onCancel} title="Закрыть">×</button>
      </div>

      {/* Шаг 1: партнёр (открывает его ролики, spec_6 §9.2) + мета кампании. */}
      <div className="grid md:grid-cols-3 gap-2 items-end">
        <Field label="1. Партнёр">
          <select className="input" value={c.partnerId} onChange={(e) => pickPartner(e.target.value)}>
            <option value="">— выберите партнёра —</option>
            {partners.map((p) => (
              <option key={p.id} value={p.id}>{p.name}</option>
            ))}
          </select>
        </Field>
        <Field label="Название">
          <input className="input" value={c.name} placeholder="Летняя кампания" onChange={(e) => set({ name: e.target.value })} />
        </Field>
        <Field label="Контракт №">
          <input className="input" value={c.contractSlotId} placeholder="K-100" onChange={(e) => set({ contractSlotId: e.target.value })} />
        </Field>
      </div>

      {/* Шаг 2: целевые экраны. */}
      <div className="border-t border-[var(--line)] pt-3">
        <div className="label mb-1">2. Экраны ({screens.length})</div>
        <input className="input mb-2 max-w-xs" placeholder="Поиск экрана…" value={screenQuery} onChange={(e) => setScreenQuery(e.target.value)} />
        <div className="max-h-40 overflow-y-auto grid sm:grid-cols-2 lg:grid-cols-3 gap-x-4 gap-y-1 pr-1">
          {visiblePlayers.map((p) => (
            <label key={p.id} className="flex items-center gap-2 text-sm cursor-pointer">
              <input type="checkbox" className="h-4 w-4 accent-[var(--primary)]" checked={screens.includes(p.id)} onChange={() => toggleScreen(p.id)} />
              <span className="flex-1 truncate">{p.name}</span>
              <span className="text-[var(--text-soft)] text-xs">{p.id}</span>
            </label>
          ))}
          {visiblePlayers.length === 0 && (
            <div className="text-xs text-[var(--text-soft)]">{players.length === 0 ? "Нет экранов в реестре." : "Ничего не найдено."}</div>
          )}
        </div>
      </div>

      {/* Шаг 3: даты, режим слотов и календарь занятости (spec_13 §11.1). */}
      <div className="border-t border-[var(--line)] pt-3 space-y-2">
        <div className="label">3. Даты и слоты</div>
        <div className="flex flex-wrap items-end gap-3">
          <Field label="С"><input className="input" type="date" value={c.startDate} onChange={(e) => setStart(e.target.value)} /></Field>
          <Field label="По"><input className="input" type="date" min={c.startDate} value={c.endDate} onChange={(e) => setEnd(e.target.value)} /></Field>
          <div className="flex items-center gap-2 pb-0.5">
            <span className="label mb-0">Слоты</span>
            <div className="segmented">
              <button className={mode === "auto" ? "is-on" : ""} onClick={() => switchMode("auto")}>автоматически</button>
              <button className={mode === "manual" ? "is-on" : ""} onClick={() => switchMode("manual")}>вручную</button>
            </div>
          </div>
        </div>
        {calendar ?? (screens.length === 0 && <p className="text-[11px] text-[var(--text-soft)]">Выберите экраны — появится календарь занятости.</p>)}
      </div>

      {/* Шаг 4: креатив — версии базы + альфа-слои (spec_13 §11.3). */}
      <div className="border-t border-[var(--line)] pt-3 space-y-2">
        <div className="label">4. Креатив{partnerReady ? "" : " — сначала выберите партнёра"}</div>
        {partnerReady && assets.length === 0 && (
          <p className="text-[11px] text-[var(--warning)]">У партнёра нет роликов — загрузите на вкладке «Партнёры».</p>
        )}
        <div className="grid lg:grid-cols-2 gap-4">
          <div className="space-y-2">
            <div className="text-xs text-[var(--text-muted)]">Базовый ролик · версии (ротация по циклам, §5)</div>
            <VersionRows versions={cr.base} assets={assets} partnerReady={partnerReady} withWidget onChange={(base) => setCreative({ base, durSec: shortestBaseDur(base, assets) })} />
            <div className="grid grid-cols-2 gap-2 pt-1">
              <label className="text-[11px] text-[var(--text-soft)]">Fit
                <select className="input mt-0.5" value={cr.fit} onChange={(e) => setCreative({ fit: e.target.value })}>
                  <option value="cover">cover</option>
                  <option value="contain">contain</option>
                </select>
              </label>
              <label className="text-[11px] text-[var(--text-soft)]">Длит., с (авто = короткий)
                <input className="input mt-0.5 tabular-nums" type="number" min={0} value={cr.durSec} onChange={(e) => setCreative({ durSec: Number(e.target.value) || 0 })} />
              </label>
            </div>
          </div>
          <div className="space-y-2">
            <div className="text-xs text-[var(--text-muted)]">Альфа-слои (поверх ролика в его слоте, §6)</div>
            <AlphaLayers alpha={cr.alpha} assets={assets} partnerReady={partnerReady} refW={refW} refH={refH} onChange={(alpha) => setCreative({ alpha })} />
          </div>
        </div>
      </div>

      {manualIncomplete && (
        <div className="text-xs text-[var(--warning)]/90">Ручной режим: каждому дню каждого экрана нужна позиция — заполните календарь.</div>
      )}
      {conflicts && <div className="text-xs text-[var(--danger)]">Есть конфликты слотов — переставьте позиции в календаре, смените даты или снимите спорные экраны.</div>}
      {err && <div className="text-xs text-[var(--danger)] break-words">{err}</div>}
      <div className="flex gap-2 pt-3 border-t border-[var(--line)]">
        <button className="btn-sky btn-lg" disabled={!canSave || saving} onClick={save}>{saving ? "…" : "Сохранить"}</button>
        <button className="btn-ghost btn-lg" onClick={onCancel}>Отмена</button>
      </div>
    </section>
  );
}

// VersionRows — версии элемента (база или local-альфа-слой) с +/− (spec_13 §5/§11.3).
// Порядок строк = порядок ротации по циклам. Последнюю строку убрать нельзя (нужна ≥1).
// withWidget (только для базы, spec_15 §5): показывает «+ Виджет» на строке версии.
function VersionRows({ versions, assets, partnerReady, onChange, withWidget }: {
  versions: CreativeVersion[];
  assets: Asset[];
  partnerReady: boolean;
  onChange: (v: CreativeVersion[]) => void;
  withWidget?: boolean;
}) {
  const setAt = (i: number, patch: Partial<CreativeVersion>) => onChange(versions.map((v, j) => (j === i ? { ...v, ...patch } : v)));
  const add = () => onChange([...versions, { assetId: "" }]);
  const del = (i: number) => onChange(versions.filter((_, j) => j !== i));
  const addWidget = (i: number, type: "time_of_day" | "temperature") =>
    setAt(i, {
      widget:
        type === "time_of_day"
          ? { type, timeOfDay: { slots: [{ fromMin: 360, toMin: 720, assetId: "" }] } }
          : { type, temperature: { citySource: "screen", staleAfterMin: 60, thresholds: [{ atOrAboveC: 20, assetId: "" }] } },
    });
  return (
    <div className="space-y-1">
      {versions.map((v, i) => (
        <div key={i} className="space-y-1">
          <div className="flex items-center gap-1">
            <span className="text-[var(--text-soft)] text-[11px] w-4 tabular-nums text-right">{i + 1}</span>
            <select className="input flex-1 text-xs" disabled={!partnerReady} value={v.assetId} onChange={(e) => setAt(i, { assetId: e.target.value })}>
              <option value="">{assets.length ? "— файл —" : "нет файлов"}</option>
              {assets.map((a) => (
                <option key={a.id} value={a.id}>{a.name} ({a.kind})</option>
              ))}
            </select>
            <input className="input w-14 text-xs" placeholder="RU" title="ярлык версии (язык)" value={v.label ?? ""} onChange={(e) => setAt(i, { label: e.target.value })} />
            {withWidget && !v.widget && (
              <select
                className="input w-[7.5rem] text-[11px]"
                title="повесить виджет на эту версию"
                disabled={!partnerReady}
                value=""
                onChange={(e) => e.target.value && addWidget(i, e.target.value as "time_of_day" | "temperature")}
              >
                <option value="">+ Виджет</option>
                <option value="time_of_day">по времени</option>
                <option value="temperature">по погоде</option>
              </select>
            )}
            <button className="btn-ghost px-2" title="убрать версию" disabled={versions.length <= 1} onClick={() => del(i)}>−</button>
          </div>
          {withWidget && v.widget?.type === "time_of_day" && (
            <TimeWidgetEditor
              widget={v.widget}
              baseAssetId={v.assetId}
              assets={assets}
              partnerReady={partnerReady}
              onChange={(widget) => setAt(i, { widget })}
              onRemove={() => setAt(i, { widget: undefined })}
            />
          )}
          {withWidget && v.widget?.type === "temperature" && (
            <TempWidgetEditor
              widget={v.widget}
              baseAssetId={v.assetId}
              assets={assets}
              partnerReady={partnerReady}
              onChange={(widget) => setAt(i, { widget })}
              onRemove={() => setAt(i, { widget: undefined })}
            />
          )}
        </div>
      ))}
      <button className="btn-ghost text-[11px]" disabled={!partnerReady} onClick={add}>+ версия</button>
    </div>
  );
}

// --- time_of_day-виджет: редактор окон на строке версии (spec_15 §9) ---
const MAX_TIME_SLOTS = 8; // = model.WidgetMaxTimeSlots

// hhmm ↔ минуты от полуночи для <input type="time">.
const minToHHMM = (m: number) => `${String(Math.floor(m / 60) % 24).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
const hhmmToMin = (s: string): number => {
  const [h, m] = s.split(":").map(Number);
  return (Number.isFinite(h) ? h : 0) * 60 + (Number.isFinite(m) ? m : 0);
};
// Активно ли окно в минуту now (полуинтервал [from,to) + переход через полночь).
const slotContains = (s: TimeSlot, now: number): boolean =>
  s.fromMin === s.toMin ? false : s.fromMin < s.toMin ? now >= s.fromMin && now < s.toMin : now >= s.fromMin || now < s.toMin;
// Индексы попарно пересекающихся окон (с учётом полуночи) — для подсветки.
function overlappingSlots(slots: TimeSlot[]): Set<number> {
  const bad = new Set<number>();
  const ivs = slots.flatMap((s, i) =>
    s.fromMin === s.toMin ? [] : s.fromMin < s.toMin ? [{ a: s.fromMin, b: s.toMin, i }] : [{ a: s.fromMin, b: 1440, i }, { a: 0, b: s.toMin, i }],
  );
  for (let x = 0; x < ivs.length; x++)
    for (let y = x + 1; y < ivs.length; y++)
      if (ivs[x].i !== ivs[y].i && ivs[x].a < ivs[y].b && ivs[y].a < ivs[x].b) {
        bad.add(ivs[x].i);
        bad.add(ivs[y].i);
      }
  return bad;
}

const MAX_THRESHOLDS = 5; // = model.WidgetMaxThresholds

// widgetValid — структурная готовность виджета версии (spec_14 §3 / spec_15 §3).
// Пусто/нет виджета → ок.
function widgetValid(w?: Widget): boolean {
  if (!w) return true;
  if (w.type === "time_of_day") {
    const slots = w.timeOfDay?.slots ?? [];
    if (slots.length === 0 || slots.length > MAX_TIME_SLOTS) return false;
    if (!slots.every((s) => s.assetId && s.fromMin !== s.toMin)) return false;
    return overlappingSlots(slots).size === 0;
  }
  if (w.type === "temperature") {
    const t = w.temperature;
    if (!t) return false;
    if (t.citySource === "fixed" && !t.fixedCity?.trim()) return false;
    const th = t.thresholds;
    if (th.length === 0 || th.length > MAX_THRESHOLDS) return false;
    if (!th.every((x) => x.assetId)) return false;
    // строго по возрастанию atOrAboveC
    return th.every((x, i) => i === 0 || x.atOrAboveC > th[i - 1].atOrAboveC);
  }
  return false;
}

function TimeWidgetEditor({ widget, baseAssetId, assets, partnerReady, onChange, onRemove }: {
  widget: Widget;
  baseAssetId: string;
  assets: Asset[];
  partnerReady: boolean;
  onChange: (w: Widget) => void;
  onRemove: () => void;
}) {
  const slots = widget.timeOfDay?.slots ?? [];
  const setSlots = (next: TimeSlot[]) => onChange({ type: "time_of_day", timeOfDay: { slots: next } });
  const setAt = (i: number, patch: Partial<TimeSlot>) => setSlots(slots.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  // Автосортировка по началу окна применяется при изменении времени.
  const sortByStart = (next: TimeSlot[]) => [...next].sort((a, b) => a.fromMin - b.fromMin);
  const add = () => setSlots([...slots, { fromMin: 720, toMin: 1080, assetId: "" }]);
  const del = (i: number) => setSlots(slots.filter((_, j) => j !== i));
  const bad = overlappingSlots(slots);
  const baseName = assets.find((a) => a.id === baseAssetId)?.name ?? "базовый ролик";

  // Живой предпросмотр: что сыграет прямо сейчас (местное время браузера, spec_15 §9).
  const now = new Date();
  const nowMin = now.getHours() * 60 + now.getMinutes();
  const hit = slots.find((s) => s.assetId && slotContains(s, nowMin));
  const nowName = hit ? assets.find((a) => a.id === hit.assetId)?.name ?? "ролик окна" : baseName;

  return (
    <div className="ml-5 space-y-1.5 border border-[var(--line)] bg-[var(--surface-muted)] p-2.5">
      <div className="flex items-center justify-between">
        <span className="text-[11px] font-medium text-[var(--primary)]">Виджет: ротация по времени</span>
        <button className="btn-ghost px-2 text-[11px]" title="убрать виджет с версии" onClick={onRemove}>убрать виджет</button>
      </div>
      <p className="text-[10px] text-[var(--text-soft)]">
        Вне окон играет базовый ролик версии ({baseName}). Время — местное для каждого экрана. Всё в одном слоте.
      </p>
      {slots.map((s, i) => {
        const overnight = s.fromMin > s.toMin;
        return (
          <div key={i} className={`flex items-center gap-1 rounded px-1 ${bad.has(i) ? "bg-[var(--danger-soft)]" : ""}`}>
            <input type="time" className="input text-xs w-[5.5rem]" value={minToHHMM(s.fromMin)} disabled={!partnerReady}
              onChange={(e) => setSlots(sortByStart(slots.map((x, j) => (j === i ? { ...x, fromMin: hhmmToMin(e.target.value) } : x))))} />
            <span className="text-[var(--text-soft)] text-[11px]">–</span>
            <input type="time" className="input text-xs w-[5.5rem]" value={minToHHMM(s.toMin)} disabled={!partnerReady}
              onChange={(e) => setAt(i, { toMin: hhmmToMin(e.target.value) })} />
            <select className="input flex-1 text-xs" disabled={!partnerReady} value={s.assetId} onChange={(e) => setAt(i, { assetId: e.target.value })}>
              <option value="">{assets.length ? "— ролик —" : "нет файлов"}</option>
              {assets.map((a) => (
                <option key={a.id} value={a.id}>{a.name} ({a.kind})</option>
              ))}
            </select>
            <input className="input w-14 text-xs" placeholder="Утро" title="ярлык окна" value={s.label ?? ""} onChange={(e) => setAt(i, { label: e.target.value })} />
            {overnight && <span className="text-[10px] text-[var(--warning)]" title="окно оборачивается через полночь">↻</span>}
            <button className="btn-ghost px-2" title="убрать окно" disabled={slots.length <= 1} onClick={() => del(i)}>−</button>
          </div>
        );
      })}
      {bad.size > 0 && <p className="text-[10px] text-[var(--danger)]">Окна пересекаются — разведите по времени.</p>}
      <div className="flex items-center justify-between">
        <button className="btn-ghost text-[11px]" disabled={!partnerReady || slots.length >= MAX_TIME_SLOTS} onClick={add}>+ окно</button>
        <span className="text-[10px] text-[var(--text-soft)]">сейчас {minToHHMM(nowMin)} → {nowName}</span>
      </div>
    </div>
  );
}

// AlphaLayers — список альфа-слоёв с +/− (spec_13 §6/§11.3). Порядок = z-order снизу вверх.
function AlphaLayers({ alpha, assets, partnerReady, refW, refH, onChange }: {
  alpha: AlphaLayer[];
  assets: Asset[];
  partnerReady: boolean;
  refW: number;
  refH: number;
  onChange: (a: AlphaLayer[]) => void;
}) {
  const setAt = (i: number, patch: Partial<AlphaLayer>) => onChange(alpha.map((l, j) => (j === i ? { ...l, ...patch } : l)));
  const add = () => onChange([...alpha, { placement: "fullscreen", source: "local", versions: [{ assetId: "" }], regions: [] }]);
  const del = (i: number) => onChange(alpha.filter((_, j) => j !== i));
  return (
    <div className="space-y-2">
      {alpha.map((l, i) => (
        <AlphaLayerCard key={i} idx={i} layer={l} assets={assets} partnerReady={partnerReady} refW={refW} refH={refH} onChange={(patch) => setAt(i, patch)} onDelete={() => del(i)} />
      ))}
      {alpha.length === 0 && <p className="text-[11px] text-[var(--text-soft)]">Слоёв нет. Добавьте, если нужен альфа-канал поверх ролика.</p>}
      <button className="btn-ghost text-[11px]" disabled={!partnerReady} onClick={add}>+ альфа-слой</button>
    </div>
  );
}

const PLACEMENT_LABEL: Record<AlphaPlacement, string> = { fullscreen: "весь экран", adzone: "по рекламе", regions: "область" };

function AlphaLayerCard({ idx, layer, assets, partnerReady, refW, refH, onChange, onDelete }: {
  idx: number;
  layer: AlphaLayer;
  assets: Asset[];
  partnerReady: boolean;
  refW: number;
  refH: number;
  onChange: (patch: Partial<AlphaLayer>) => void;
  onDelete: () => void;
}) {
  return (
    <div className="space-y-2 border border-[var(--line)] bg-[var(--surface)] p-3">
      <div className="flex items-center justify-between">
        <span className="label mb-0">Слой {idx + 1}</span>
        <button className="btn-ghost px-2" title="убрать слой" onClick={onDelete}>×</button>
      </div>
      <div className="segmented w-full">
        {(["fullscreen", "adzone", "regions"] as AlphaPlacement[]).map((pl) => (
          <button key={pl} className={`flex-1 ${layer.placement === pl ? "is-on" : ""}`} onClick={() => onChange({ placement: pl })}>
            {PLACEMENT_LABEL[pl]}
          </button>
        ))}
      </div>
      {layer.placement === "regions" && (
        <RegionsEditor regions={layer.regions ?? []} refW={refW} refH={refH} onChange={(regions) => onChange({ regions })} />
      )}
      <div className="segmented w-full">
        {(["local", "api"] as AlphaSource[]).map((s) => (
          <button key={s} className={`flex-1 ${layer.source === s ? "is-on" : ""}`} onClick={() => onChange({ source: s })}>
            {s === "local" ? "файл" : "API-интеграция"}
          </button>
        ))}
      </div>
      {layer.source === "local" ? (
        <VersionRows versions={layer.versions ?? [{ assetId: "" }]} assets={assets} partnerReady={partnerReady} onChange={(versions) => onChange({ versions })} />
      ) : (
        <div>
          <input className="input font-mono text-[11px]" placeholder="https://api.example/asset" value={layer.apiUrl ?? ""} onChange={(e) => onChange({ apiUrl: e.target.value })} />
          <p className="text-[10px] text-[var(--warning)] mt-1">интеграция — будущая спека (spec_14); слой пока не попадёт в раздачу.</p>
        </div>
      )}
    </div>
  );
}

// RegionsEditor — фигуры-четырёхугольники слоя (spec_13 §6.2): 4 угла в px панели,
// можно скошенные. Несколько фигур = несколько областей.
function RegionsEditor({ regions, refW, refH, onChange }: {
  regions: Quad[];
  refW: number;
  refH: number;
  onChange: (r: Quad[]) => void;
}) {
  // Первичная фигура — квадрат 10×10 px в левом-верхнем углу (spec_13 §6.2).
  const blank = (): Quad => ({ tl: { x: 0, y: 0 }, tr: { x: 10, y: 0 }, br: { x: 10, y: 10 }, bl: { x: 0, y: 10 } });
  const add = () => onChange([...regions, blank()]);
  const del = (i: number) => onChange(regions.filter((_, j) => j !== i));
  const setCorner = (i: number, corner: keyof Quad, axis: "x" | "y", val: number) =>
    onChange(regions.map((q, j) => (j === i ? { ...q, [corner]: { ...q[corner], [axis]: val } } : q)));
  return (
    <div className="space-y-1.5">
      {regions.length > 0 && (
        <div className="flex flex-col items-center gap-0.5">
          <RegionCanvas regions={regions} refW={refW} refH={refH} onChange={onChange} />
          <span className="text-[10px] text-[var(--text-soft)]">модель экрана {refW}×{refH} px · тяни точки</span>
        </div>
      )}
      {regions.map((q, i) => (
        <div key={i} className="rounded border border-[var(--line)] p-1.5">
          <div className="flex items-center justify-between mb-1">
            <span className="text-[10px] text-[var(--text-soft)]">фигура {i + 1} · px панели</span>
            <button className="btn-ghost px-1.5 text-[11px]" title="убрать фигуру" onClick={() => del(i)}>−</button>
          </div>
          <div className="grid grid-cols-2 gap-1">
            {(["tl", "tr", "bl", "br"] as (keyof Quad)[]).map((corner) => (
              <div key={corner} className="flex items-center gap-1">
                <span className="text-[10px] text-[var(--text-soft)] w-5 uppercase">{corner}</span>
                <input className="input text-[11px] tabular-nums w-full px-1" type="number" title={`${corner} x`} value={q[corner].x} onChange={(e) => setCorner(i, corner, "x", Number(e.target.value) || 0)} />
                <input className="input text-[11px] tabular-nums w-full px-1" type="number" title={`${corner} y`} value={q[corner].y} onChange={(e) => setCorner(i, corner, "y", Number(e.target.value) || 0)} />
              </div>
            ))}
          </div>
        </div>
      ))}
      {regions.length === 0 && <p className="text-[10px] text-[var(--warning)]">добавьте хотя бы одну фигуру</p>}
      <button className="btn-ghost text-[11px]" onClick={add}>+ фигура</button>
    </div>
  );
}

// RegionCanvas — модель экрана с перетаскиваемыми углами фигур (spec_13 §6.2/§11.4).
// Масштаб ~1:5 (0.2), ужимается под крупные панели. Координаты углов — px панели.
function RegionCanvas({ regions, refW, refH, onChange }: {
  regions: Quad[];
  refW: number;
  refH: number;
  onChange: (r: Quad[]) => void;
}) {
  const corners: (keyof Quad)[] = ["tl", "tr", "br", "bl"];
  const k = Math.min(0.2, 220 / refW, 420 / refH);
  const cw = Math.max(1, Math.round(refW * k));
  const ch = Math.max(1, Math.round(refH * k));
  const svgRef = useRef<SVGSVGElement | null>(null);
  const drag = useRef<{ ri: number; c: keyof Quad } | null>(null);
  const move = (clientX: number, clientY: number) => {
    if (!drag.current || !svgRef.current) return;
    const r = svgRef.current.getBoundingClientRect();
    const x = Math.round(Math.max(0, Math.min(refW, (clientX - r.left) / k)));
    const y = Math.round(Math.max(0, Math.min(refH, (clientY - r.top) / k)));
    const { ri, c } = drag.current;
    onChange(regions.map((q, j) => (j === ri ? { ...q, [c]: { x, y } } : q)));
  };
  return (
    <svg
      ref={svgRef}
      width={cw}
      height={ch}
      className="border border-[var(--line-strong)] bg-black/40 touch-none"
      onPointerMove={(e) => move(e.clientX, e.clientY)}
      onPointerUp={() => (drag.current = null)}
    >
      {regions.map((q, ri) => (
        <g key={ri}>
          <polygon
            points={corners.map((c) => `${q[c].x * k},${q[c].y * k}`).join(" ")}
            fill="rgba(139,92,246,0.25)"
            stroke="rgb(167,139,250)"
            strokeWidth={1}
          />
          {corners.map((c) => (
            <circle
              key={c}
              cx={q[c].x * k}
              cy={q[c].y * k}
              r={4}
              fill="rgb(167,139,250)"
              style={{ cursor: "grab" }}
              onPointerDown={(e) => {
                drag.current = { ri, c };
                svgRef.current?.setPointerCapture(e.pointerId);
              }}
            />
          ))}
        </g>
      ))}
    </svg>
  );
}

// --- temperature-виджет: редактор порогов на строке версии (spec_14 §10) ---

// thresholdsAscending — индексы порогов, нарушающих строгое возрастание (для подсветки).
function badThresholds(ths: TempThreshold[]): Set<number> {
  const bad = new Set<number>();
  ths.forEach((x, i) => {
    if (i > 0 && x.atOrAboveC <= ths[i - 1].atOrAboveC) {
      bad.add(i);
      bad.add(i - 1);
    }
  });
  return bad;
}

function TempWidgetEditor({ widget, baseAssetId, assets, partnerReady, onChange, onRemove }: {
  widget: Widget;
  baseAssetId: string;
  assets: Asset[];
  partnerReady: boolean;
  onChange: (w: Widget) => void;
  onRemove: () => void;
}) {
  const t = widget.temperature ?? { citySource: "screen" as const, staleAfterMin: 60, thresholds: [] };
  const ths = t.thresholds;
  const patch = (p: Partial<typeof t>) => onChange({ type: "temperature", temperature: { ...t, ...p } });
  const setTh = (i: number, p: Partial<TempThreshold>) => patch({ thresholds: ths.map((x, j) => (j === i ? { ...x, ...p } : x)) });
  const sortByTemp = (next: TempThreshold[]) => [...next].sort((a, b) => a.atOrAboveC - b.atOrAboveC);
  const addTh = () => patch({ thresholds: [...ths, { atOrAboveC: (ths.at(-1)?.atOrAboveC ?? 15) + 5, assetId: "" }] });
  const delTh = (i: number) => patch({ thresholds: ths.filter((_, j) => j !== i) });
  const bad = badThresholds(ths);
  const baseName = assets.find((a) => a.id === baseAssetId)?.name ?? "базовый ролик";

  // Живой предпросмотр текущей t° города (spec_14 §10): дёргаем хаб GET /api/weather.
  const [temp, setTemp] = useState<number | null>(null);
  const [tempErr, setTempErr] = useState("");
  const previewCity = t.citySource === "fixed" ? (t.fixedCity ?? "").trim() : "";
  const fetchTemp = async () => {
    setTempErr("");
    setTemp(null);
    try {
      const r = await api.weather(previewCity);
      setTemp(r.tempC);
    } catch (e) {
      setTempErr(parseApiError(e).message);
    }
  };
  // Какой ролик сыграет при temp (правило §3).
  const picked = temp == null ? null : ths.filter((x) => x.assetId && x.atOrAboveC <= temp).sort((a, b) => b.atOrAboveC - a.atOrAboveC)[0];
  const pickedName = temp == null ? "" : picked ? assets.find((a) => a.id === picked.assetId)?.name ?? "ролик" : baseName;

  return (
    <div className="ml-5 rounded border border-orange-500/30 bg-orange-500/5 p-2 space-y-1.5">
      <div className="flex items-center justify-between">
        <span className="text-[11px] font-medium text-orange-300">Виджет: по температуре</span>
        <button className="btn-ghost px-2 text-[11px]" title="убрать виджет с версии" onClick={onRemove}>убрать виджет</button>
      </div>
      <p className="text-[10px] text-[var(--text-soft)]">
        Ниже первого порога / при неизвестной t° играет базовый ролик версии ({baseName}). Температура — уличная в городе экрана.
      </p>
      <div className="flex items-center gap-2 text-[11px]">
        <span className="text-[var(--text-muted)]">Город:</span>
        <label className="flex items-center gap-1"><input type="radio" checked={t.citySource === "screen"} onChange={() => patch({ citySource: "screen" })} /> по экрану</label>
        <label className="flex items-center gap-1"><input type="radio" checked={t.citySource === "fixed"} onChange={() => patch({ citySource: "fixed" })} /> фиксированный</label>
        {t.citySource === "fixed" && (
          <input className="input w-28 text-xs" placeholder="Алматы" value={t.fixedCity ?? ""} onChange={(e) => patch({ fixedCity: e.target.value })} />
        )}
      </div>
      {ths.map((x, i) => (
        <div key={i} className={`flex items-center gap-1 rounded px-1 ${bad.has(i) ? "bg-[var(--danger-soft)]" : ""}`}>
          <span className="text-[var(--text-soft)] text-[11px]">t° ≥</span>
          <input type="number" className="input w-16 text-xs" value={x.atOrAboveC}
            onChange={(e) => patch({ thresholds: sortByTemp(ths.map((y, j) => (j === i ? { ...y, atOrAboveC: Number(e.target.value) } : y))) })} disabled={!partnerReady} />
          <span className="text-[var(--text-soft)] text-[11px]">°C →</span>
          <select className="input flex-1 text-xs" disabled={!partnerReady} value={x.assetId} onChange={(e) => setTh(i, { assetId: e.target.value })}>
            <option value="">{assets.length ? "— ролик —" : "нет файлов"}</option>
            {assets.map((a) => (<option key={a.id} value={a.id}>{a.name} ({a.kind})</option>))}
          </select>
          <input className="input w-14 text-xs" placeholder="Жара" title="ярлык порога" value={x.label ?? ""} onChange={(e) => setTh(i, { label: e.target.value })} />
          <button className="btn-ghost px-2" title="убрать порог" disabled={ths.length <= 1} onClick={() => delTh(i)}>−</button>
        </div>
      ))}
      {bad.size > 0 && <p className="text-[10px] text-[var(--danger)]">Пороги должны строго возрастать.</p>}
      <div className="flex items-center justify-between">
        <button className="btn-ghost text-[11px]" disabled={!partnerReady || ths.length >= MAX_THRESHOLDS} onClick={addTh}>+ порог</button>
        <div className="flex items-center gap-2 text-[10px] text-[var(--text-soft)]">
          {t.citySource === "screen" ? (
            <span>t° берётся из города каждого экрана</span>
          ) : (
            <>
              <button className="btn-ghost px-2 text-[10px]" disabled={!previewCity} onClick={() => void fetchTemp()}>показать t° сейчас</button>
              {tempErr && <span className="text-[var(--danger)]">{tempErr}</span>}
              {temp != null && <span>сейчас {temp}° → {pickedName}</span>}
            </>
          )}
        </div>
      </div>
    </div>
  );
}

// shortestBaseDur — длительность слота = минимальная длительность среди базовых
// версий (альфа не учитываем, spec_13 §5); 0 если ни одна не разрешилась.
function shortestBaseDur(base: CreativeVersion[], assets: Asset[]): number {
  const durs = base
    .map((v) => assets.find((a) => a.id === v.assetId)?.durSec ?? 0)
    .filter((d) => d > 0);
  return durs.length ? Math.min(...durs) : 0;
}

const STATUS_CHIP: Record<string, string> = {
  scheduled: "status-progress",   // ждёт своего дня — янтарь, как всякая незавершённая работа
  active:    "status-online",
  completed: "status-unknown",
  canceled:  "status-failed",
};
const STATUS_LABEL: Record<string, string> = {
  scheduled: "запланирована",
  active:    "активна",
  completed: "завершена",
  canceled:  "отменена",
};
function StatusChip({ status }: { status: string }) {
  return (
    <span className={`status ${STATUS_CHIP[status] ?? "status-unknown"}`}>
      {STATUS_LABEL[status] ?? status}
    </span>
  );
}

function MultiSelect({
  label,
  options,
  selected,
  onChange,
}: {
  label: string;
  options: { value: string; label: string }[];
  selected: string[];
  onChange: (v: string[]) => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const h = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", h);
    return () => document.removeEventListener("mousedown", h);
  }, []);

  const toggle = (v: string) =>
    onChange(selected.includes(v) ? selected.filter((x) => x !== v) : [...selected, v]);

  const active = selected.length > 0;

  return (
    <div ref={ref} className="relative">
      <button
        className={`input flex items-center gap-1.5 min-w-[120px] justify-between text-left ${active ? "border-[var(--primary)]" : ""}`}
        onClick={() => setOpen((o) => !o)}
      >
        <span className={active ? "text-white" : "text-[var(--text-muted)]"}>
          {active ? `${label} (${selected.length})` : label}
        </span>
        <span className="text-[var(--text-soft)] ml-2">▾</span>
      </button>
      {open && (
        <div className="absolute z-20 top-full mt-1 left-0 min-w-full bg-[#1c1c2e] border border-[var(--line)] rounded shadow-xl py-1">
          {options.map((o) => (
            <label
              key={o.value}
              className="flex items-center gap-2 px-3 py-1.5 text-sm cursor-pointer hover:bg-[var(--surface-muted)] select-none"
            >
              <input
                type="checkbox"
                className="accent-[var(--primary)]"
                checked={selected.includes(o.value)}
                onChange={() => toggle(o.value)}
              />
              {o.label}
            </label>
          ))}
          {active && (
            <button
              className="w-full text-left px-3 py-1.5 text-xs text-[var(--text-soft)] hover:text-[var(--text-muted)] border-t border-[var(--line-soft)] mt-1"
              onClick={() => { onChange([]); setOpen(false); }}
            >
              Сбросить
            </button>
          )}
        </div>
      )}
    </div>
  );
}

const CREATIVE_KIND: Record<string, string> = {
  standard: "без альфы",
  alpha_overlay: "альфа-оверлей",
  alpha_fullscreen: "альфа на весь экран",
};

const WIDGET_LABEL: Record<string, string> = {
  time_of_day: "по времени",
  temperature: "по t°",
};

// fmtMin — минуты от полуночи → HH:MM (окна виджета time_of_day, spec_15 §3).
function fmtMin(m: number): string {
  const h = Math.floor(m / 60) % 24;
  const min = ((m % 60) + 60) % 60;
  return `${String(h).padStart(2, "0")}:${String(min).padStart(2, "0")}`;
}

// WidgetSummary — читаемая сводка виджета версии для деталей кампании: окна времени
// или пороги температуры с целевыми роликами и фолбэком на базу (spec_14/15).
function WidgetSummary({ widget, assetName }: { widget: Widget; assetName: (id?: string) => string }) {
  if (widget.type === "time_of_day") {
    const tod = widget.timeOfDay;
    const slots = tod?.slots ?? [];
    return (
      <div className="mt-1.5 space-y-0.5 text-xs text-[var(--text-muted)]">
        {slots.map((s, i) => (
          <div key={i} className="flex items-center gap-1.5">
            <span className="tabular-nums text-[var(--text-soft)]">{fmtMin(s.fromMin)}–{fmtMin(s.toMin)}</span>
            <span className="text-[var(--text-soft)]">→</span>
            <span className="truncate">{assetName(s.assetId)}</span>
            {s.label && <span className="text-[var(--text-soft)]">· {s.label}</span>}
          </div>
        ))}
        <div className="text-[var(--text-soft)]">вне окон → базовый ролик версии</div>
      </div>
    );
  }
  if (widget.type === "temperature") {
    const t = widget.temperature;
    const ths = t?.thresholds ?? [];
    return (
      <div className="mt-1.5 space-y-0.5 text-xs text-[var(--text-muted)]">
        <div className="text-[var(--text-soft)]">
          город: {t?.citySource === "fixed" ? (t?.fixedCity || "не задан") : "экрана"}
          {t?.staleAfterMin ? ` · устаревает через ${t.staleAfterMin} мин` : ""}
          {t?.hysteresisC ? ` · гистерезис ±${t.hysteresisC}°` : ""}
        </div>
        {[...ths].sort((a, b) => b.atOrAboveC - a.atOrAboveC).map((th, i) => (
          <div key={i} className="flex items-center gap-1.5">
            <span className="tabular-nums text-[var(--text-soft)]">≥ {th.atOrAboveC}°</span>
            <span className="text-[var(--text-soft)]">→</span>
            <span className="truncate">{assetName(th.assetId)}</span>
            {th.label && <span className="text-[var(--text-soft)]">· {th.label}</span>}
          </div>
        ))}
        <div className="text-[var(--text-soft)]">ниже порогов → базовый ролик версии</div>
      </div>
    );
  }
  return null;
}

function CampaignDetail({
  campaign,
  players,
  onClose,
  onEdit,
}: {
  campaign: Campaign;
  players: Player[];
  onClose: () => void;
  onEdit: () => void;
}) {
  const playerMap = useMemo(
    () => Object.fromEntries(players.map((p) => [p.id, p.name])),
    [players],
  );
  const screens = useMemo(
    () => [...new Set(campaign.targets.map((t) => t.playerId))],
    [campaign],
  );

  const [mainAsset, setMainAsset] = useState<Asset | null>(null);
  const [overlayAsset, setOverlayAsset] = useState<Asset | null>(null);
  // Карта id→ассет партнёра: имена для версий базы и целей виджета/альфа-слоёв.
  const [assetMap, setAssetMap] = useState<Record<string, Asset>>({});

  useEffect(() => {
    if (!campaign.partnerId) return;
    api.partnerAssets(campaign.partnerId).then((assets) => {
      setAssetMap(Object.fromEntries(assets.map((a) => [a.id, a])));
      setMainAsset(assets.find((a) => a.id === campaign.creative?.assetId) ?? null);
      setOverlayAsset(assets.find((a) => a.id === campaign.creative?.overlayAssetId) ?? null);
    }).catch(() => {});
  }, [campaign.partnerId, campaign.creative?.assetId, campaign.creative?.overlayAssetId]);

  const cr = campaign.creative;
  const base = cr?.base ?? [];
  const alpha = cr?.alpha ?? [];
  const assetName = (id?: string) => (id ? assetMap[id]?.name ?? id : "—");

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm"
      onClick={onClose}
    >
      <div
        className="bg-[#111118] border border-[var(--line)] rounded-lg w-full max-w-lg max-h-[85vh] overflow-y-auto p-6 space-y-5 mx-4"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Шапка */}
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 className="font-semibold text-base">{campaign.name}</h2>
            <div className="text-xs text-[var(--text-soft)] mt-0.5 font-mono">{campaign.id}</div>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            {campaign.status !== "completed" && campaign.status !== "canceled" && (
              <button className="btn-ghost text-xs" onClick={onEdit}>
                Изменить
              </button>
            )}
            <button className="text-[var(--text-soft)] hover:text-white leading-none text-lg" onClick={onClose}>
              ×
            </button>
          </div>
        </div>

        {/* Основные поля */}
        <div className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm">
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Партнёр</div>
            <div className="flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full shrink-0" style={{ background: partnerColor(campaign.partnerId) }} />
              {campaign.partnerName || campaign.partnerId || "—"}
            </div>
          </div>
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Статус</div>
            <StatusChip status={campaign.status} />
          </div>
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Период</div>
            <div>{campaign.startDate} → {campaign.endDate}</div>
          </div>
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Контракт</div>
            <div>{campaign.contractSlotId || "—"}</div>
          </div>
        </div>

        {/* Превью основного ролика */}
        <div className="border-t border-[var(--line)] pt-4 space-y-3">
          <div className="text-xs text-[var(--text-soft)]">
            Креатив · {CREATIVE_KIND[campaign.creative?.kind ?? ""] ?? campaign.creative?.kind ?? "—"}
          </div>

          {mainAsset ? (
            <>
              {mainAsset.kind === "video" ? (
                <video
                  key={mainAsset.id}
                  src={mediaUrl(mainAsset.path)}
                  className="w-full rounded bg-black max-h-64 object-contain"
                  controls
                  autoPlay
                  muted
                  loop
                />
              ) : (
                <img
                  src={mediaUrl(mainAsset.path)}
                  alt={mainAsset.name}
                  className="w-full rounded bg-black max-h-64 object-contain"
                />
              )}
              <AssetMeta asset={mainAsset} durOverride={campaign.creative?.durSec} />
            </>
          ) : (
            <div className="h-24 rounded bg-[var(--surface-muted)] flex items-center justify-center text-xs text-[var(--text-soft)]">
              {campaign.creative?.assetId ? "Загрузка…" : "Файл не выбран"}
            </div>
          )}

          {/* Оверлей — показываем только если выбран */}
          {(campaign.creative?.overlayAssetId) && (
            <div className="space-y-2">
              <div className="text-xs text-[var(--text-soft)]">Альфа-оверлей</div>
              {overlayAsset ? (
                <>
                  {overlayAsset.kind === "video" ? (
                    <video
                      key={overlayAsset.id}
                      src={mediaUrl(overlayAsset.path)}
                      className="w-full rounded bg-black max-h-40 object-contain"
                      controls
                      muted
                      loop
                    />
                  ) : (
                    <img
                      src={mediaUrl(overlayAsset.path)}
                      alt={overlayAsset.name}
                      className="w-full rounded bg-black max-h-40 object-contain"
                    />
                  )}
                  <AssetMeta asset={overlayAsset} />
                </>
              ) : (
                <div className="h-16 rounded bg-[var(--surface-muted)] flex items-center justify-center text-xs text-[var(--text-soft)]">
                  Загрузка…
                </div>
              )}
            </div>
          )}
        </div>

        {/* Параметры слота (spec_13 §4) */}
        <div className="border-t border-[var(--line)] pt-4 grid grid-cols-2 gap-x-6 gap-y-3 text-sm">
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Длительность слота</div>
            <div>{cr?.durSec && cr.durSec > 0 ? `${cr.durSec} с` : "по длине ролика"}</div>
          </div>
          <div>
            <div className="text-xs text-[var(--text-soft)] mb-1">Заполнение</div>
            <div>{cr?.fit === "contain" ? "вписать (contain)" : "заполнить (cover)"}</div>
          </div>
        </div>

        {/* Версии базового ролика + виджеты (spec_13 §5, spec_14/15) */}
        <div className="border-t border-[var(--line)] pt-4">
          <div className="text-xs text-[var(--text-soft)] mb-3">Версии базового ролика ({base.length})</div>
          <div className="space-y-2">
            {base.map((v, i) => (
              <div key={i} className="rounded bg-[var(--surface-muted)] px-2.5 py-2 text-sm">
                <div className="flex items-center gap-2">
                  <span className="text-[var(--text-soft)] text-xs shrink-0">#{i + 1}</span>
                  <span className="flex-1 truncate" title={assetName(v.assetId)}>{assetName(v.assetId)}</span>
                  {v.label && <span className="rounded bg-[var(--surface-soft)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] shrink-0">{v.label}</span>}
                  {v.widget && (
                    <span className="chip shrink-0">
                      {WIDGET_LABEL[v.widget.type] ?? v.widget.type}
                    </span>
                  )}
                </div>
                {v.widget && <WidgetSummary widget={v.widget} assetName={assetName} />}
              </div>
            ))}
            {base.length === 0 && <div className="text-xs text-[var(--text-soft)]">Версии не заданы.</div>}
          </div>
        </div>

        {/* Альфа-слои (spec_13 §6) */}
        {alpha.length > 0 && (
          <div className="border-t border-[var(--line)] pt-4">
            <div className="text-xs text-[var(--text-soft)] mb-3">Альфа-слои ({alpha.length})</div>
            <div className="space-y-2">
              {alpha.map((l, i) => (
                <div key={i} className="rounded bg-[var(--surface-muted)] px-2.5 py-2 text-sm">
                  <div className="flex items-center gap-2">
                    <span className="text-[var(--text-soft)] text-xs shrink-0">#{i + 1}</span>
                    <span className="rounded bg-[var(--surface-soft)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] shrink-0">{PLACEMENT_LABEL[l.placement]}</span>
                    <span className="text-[var(--text-soft)] text-xs">{l.source === "api" ? "API" : "локальный"}</span>
                    {l.placement === "regions" && (l.regions?.length ?? 0) > 0 && (
                      <span className="text-[var(--text-soft)] text-xs">· {l.regions?.length} обл.</span>
                    )}
                  </div>
                  {l.source === "api" ? (
                    <div className="mt-1 text-xs text-[var(--text-muted)] truncate" title={l.apiUrl}>{l.apiUrl || "URL не задан"}</div>
                  ) : (
                    <div className="mt-1 space-y-0.5 text-xs text-[var(--text-muted)]">
                      {(l.versions ?? []).map((v, j) => (
                        <div key={j} className="flex items-center gap-1.5">
                          <span className="text-[var(--text-soft)]">v{j + 1}</span>
                          <span className="truncate">{assetName(v.assetId)}</span>
                          {v.label && <span className="text-[var(--text-soft)]">· {v.label}</span>}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Экраны */}
        <div className="border-t border-[var(--line)] pt-4">
          <div className="text-xs text-[var(--text-soft)] mb-3">Экраны ({screens.length})</div>
          <div className="space-y-1">
            {screens.map((pid) => {
              const slotCount = campaign.targets.filter((t) => t.playerId === pid).length;
              return (
                <div key={pid} className="flex items-center gap-2 bg-[var(--surface-muted)] rounded px-2.5 py-1.5 text-sm">
                  <span className="flex-1 truncate">{playerMap[pid] ?? pid}</span>
                  <span className="text-[var(--text-soft)] text-xs shrink-0">{slotCount} бр.</span>
                </div>
              );
            })}
            {screens.length === 0 && (
              <div className="text-xs text-[var(--text-soft)]">Экраны не назначены.</div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function AssetMeta({ asset, durOverride }: { asset: Asset; durOverride?: number }) {
  const dur = durOverride || asset.durSec;
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs text-[var(--text-muted)]">
      <div className="col-span-2 truncate font-medium text-[var(--text)]" title={asset.name}>
        {asset.name}
      </div>
      <dt className="text-[var(--text-soft)]">Тип</dt>
      <dd>{asset.kind}</dd>
      {dur > 0 && (
        <>
          <dt className="text-[var(--text-soft)]">Длительность</dt>
          <dd>{dur} с</dd>
        </>
      )}
      {asset.width > 0 && (
        <>
          <dt className="text-[var(--text-soft)]">Разрешение</dt>
          <dd>{asset.width}×{asset.height}</dd>
        </>
      )}
      <dt className="text-[var(--text-soft)]">Размер</dt>
      <dd>{(asset.size / 1024 / 1024).toFixed(1)} МБ</dd>
    </dl>
  );
}

// SlotPlanner — большой блок планирования (spec_6 §9.2): сверху сводная
// матрица «экран × позиция» на весь период, ниже — посуточный календарь
// (строки — дни с разбивкой по неделям, колонки — позиции #1..#14).
function SlotPlanner({
  players,
  days,
  longPeriod,
  occByPlayer,
  picks,
  mode,
  planByPlayer,
  onPickDay,
  onPickAll,
}: {
  players: Player[];
  days: string[];
  longPeriod: boolean;
  occByPlayer: Record<string, PlayerOccupancy>;
  picks: Record<string, number>;
  mode: "auto" | "manual";
  planByPlayer: Record<string, ValidateReport["players"][number]>;
  onPickDay: (playerId: string, date: string, pos: number) => void;
  onPickAll: (playerId: string, pos: number) => void;
}) {
  return (
    <section className="rounded border border-[var(--line)] p-4 space-y-5">
      <div className="flex items-center gap-3">
        <h2 className="text-sm font-semibold text-[var(--text)]">Планирование слотов</h2>
        <span className="text-[11px] text-[var(--text-soft)]">
          клик по дню — позиция на этот день · клик в сводной строке — на весь период
        </span>
        {longPeriod && <span className="text-[11px] text-[var(--warning)]">период длинный — календарь показывает первые {MAX_CAL_DAYS} дней</span>}
      </div>

      {players.map((p) => {
        const o = occByPlayer[p.id];
        const adSlots = o?.adSlots || p.adSlots || 14;
        // Занятость: date → pos → бронь; и по позициям — в сколько дней занята.
        const byDay = new Map<string, Map<number, SlotBooking>>();
        const busyDays = new Map<number, number>();
        for (const b of o?.occupied ?? []) {
          if (!byDay.has(b.date)) byDay.set(b.date, new Map());
          byDay.get(b.date)!.set(b.slotPos, b);
          busyDays.set(b.slotPos, (busyDays.get(b.slotPos) ?? 0) + 1);
        }
        const plan = planByPlayer[p.id];
        const autoByDay = new Map<string, number>();
        if (mode === "auto") for (const a of plan?.assigned ?? []) autoByDay.set(a.date, a.slotPos);

        return (
          <div key={p.id} className="space-y-2">
            {/* Сводная строка: экран × позиции на весь период («в общем понимании»). */}
            <div className="flex items-center gap-3">
              <span className="text-sm font-medium w-48 truncate" title={p.name}>
                {p.name}
              </span>
              <div className="flex gap-0.5">
                {Array.from({ length: adSlots }, (_, i) => {
                  const pos = i + 1;
                  const busy = busyDays.get(pos) ?? 0;
                  const chosenDays = days.filter((d) => picks[pickKey(p.id, d)] === pos).length;
                  const conflictDays = days.filter(
                    (d) => picks[pickKey(p.id, d)] === pos && byDay.get(d)?.has(pos),
                  ).length;
                  let cls = "slot-free";
                  let title = `#${pos}: свободен весь период`;
                  if (conflictDays > 0) {
                    cls = "slot-conflict";
                    title = `#${pos}: выбран, но занят в ${conflictDays} дн. — переставьте в календаре`;
                  } else if (chosenDays === days.length && days.length > 0) {
                    cls = "slot-chosen";
                    title = `#${pos}: выбран на все дни`;
                  } else if (chosenDays > 0) {
                    cls = "slot-chosen-part";
                    title = `#${pos}: выбран на ${chosenDays} из ${days.length} дн.`;
                  } else if (busy === days.length && days.length > 0) {
                    cls = "slot-busy";
                    title = `#${pos}: занят весь период`;
                  } else if (busy > 0) {
                    cls = "slot-busy-part";
                    title = `#${pos}: занят в ${busy} из ${days.length} дн.`;
                  } else if (mode === "auto" && [...autoByDay.values()].includes(pos)) {
                    cls = "slot-auto";
                    title = `#${pos}: авто-назначение`;
                  }
                  return (
                    <button
                      key={pos}
                      className={`slot ${cls}`}
                      title={title}
                      onClick={() => onPickAll(p.id, pos)}
                    >
                      {pos}
                    </button>
                  );
                })}
              </div>
              <span className={`text-xs ${(plan?.free ?? adSlots) > 0 ? "text-[var(--text-soft)]" : "text-[var(--danger)]"}`}>
                мин. свободно {plan?.free ?? "…"}
              </span>
              {plan && <PlanBadge plan={plan} />}
            </div>

            {/* Посуточный календарь: строки — дни (недели разделены), колонки — позиции. */}
            <div className="max-h-72 overflow-y-auto rounded border border-[var(--line-soft)] w-fit">
              {days.map((d) => {
                const dayOcc = byDay.get(d);
                const chosen = picks[pickKey(p.id, d)];
                const autoPos = autoByDay.get(d);
                const uncovered = mode === "manual" && !chosen;
                return (
                  <div
                    key={d}
                    className={`flex items-center gap-2 px-2 py-0.5 ${weekday(d) === "пн" ? "border-t-2 border-[var(--line-strong)]" : "border-t border-[var(--line-soft)]"} first:border-t-0`}
                  >
                    <span className={`text-[11px] w-14 tabular-nums ${uncovered ? "text-[var(--warning)]" : "text-[var(--text-soft)]"}`} title={uncovered ? "нет позиции на этот день" : ""}>
                      {weekday(d)} {fmtDay(d)}
                    </span>
                    <div className="flex gap-0.5">
                      {Array.from({ length: adSlots }, (_, i) => {
                        const pos = i + 1;
                        const b = dayOcc?.get(pos);
                        const isChosen = chosen === pos;
                        let cls = "slot-free";
                        let title = `#${pos} свободен ${fmtDay(d)}`;
                        if (b && isChosen) {
                          cls = "slot-conflict";
                          title = `#${pos} выбран, но занят: ${b.partnerName || b.partnerId} — переставьте`;
                        } else if (b) {
                          cls = "slot-busy";
                          title = `#${pos} занят: ${b.partnerName || b.partnerId}`;
                        } else if (isChosen) {
                          cls = "slot-chosen";
                          title = `#${pos} выбран на ${fmtDay(d)}`;
                        } else if (mode === "auto" && autoPos === pos) {
                          cls = "slot-auto";
                          title = `#${pos} — авто на ${fmtDay(d)} (клик = вручную)`;
                        }
                        return (
                          <button
                            key={pos}
                            className={`slot slot-sm ${cls}`}
                            title={title}
                            disabled={!!b && !isChosen}
                            onClick={() => onPickDay(p.id, d, pos)}
                          >
                            {pos}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        );
      })}
    </section>
  );
}

function PlanBadge({ plan }: { plan: ValidateReport["players"][number] }) {
  if (plan.ok) {
    const uniq = [...new Set(plan.assigned.map((a) => a.slotPos))].sort((a, b) => a - b);
    const label = uniq.length === 1 ? `→ #${uniq[0]}` : `→ по дням (#${uniq.join(", #")})`;
    return <span className="status status-online">{label}</span>;
  }
  const c = plan.conflicts[0];
  let why = "нет места";
  if (c) {
    const day = c.date ? fmtDay(c.date) : "";
    if (c.reason === "out of range") why = `#${c.slotPos} вне диапазона`;
    else if (c.reason === "no free slot") why = `${day}: нет свободных слотов`;
    else if (c.reason === "no slot chosen") why = `${day}: не выбран слот`;
    else why = `${day}: #${c.slotPos} занят ${c.partnerName || c.partnerId || ""}`;
  }
  const extra = plan.conflicts.length > 1 ? ` (+${plan.conflicts.length - 1})` : "";
  return (
    <span className="px-1.5 py-0.5 rounded text-[11px] bg-[var(--danger-soft)] text-[var(--danger)]" title={why}>
      × {why}
      {extra}
    </span>
  );
}

// Сетка занятости по одной дате (обзор всей вкладки): посуточные брони.
function OccupancyGrid({ players, campaigns }: { players: Player[]; campaigns: Campaign[] }) {
  const [date, setDate] = useState(today());
  const maxSlots = Math.min(14, Math.max(14, ...players.map((p) => p.adSlots || 14)));
  const occ = useMemo(() => {
    const m: Record<string, Record<number, Campaign>> = {};
    for (const c of campaigns) {
      if (c.status !== "scheduled" && c.status !== "active") continue;
      for (const t of c.targets) {
        if (t.date !== date) continue;
        (m[t.playerId] ??= {})[t.slotPos] = c;
      }
    }
    return m;
  }, [campaigns, date]);

  return (
    <section>
      <div className="marker">
        Занятость слотов<span className="marker-ord">02</span>
      </div>
      <div className="mb-4">
        <input className="input w-44" type="date" value={date} onChange={(e) => setDate(e.target.value)} />
      </div>
      <div className="overflow-x-auto rounded border border-[var(--line)]">
        <table className="text-xs border-collapse">
          <thead>
            <tr className="text-[var(--text-soft)]">
              <th className="px-2 py-1 text-left sticky left-0 bg-[var(--canvas)]">Экран</th>
              {Array.from({ length: maxSlots }, (_, i) => (
                <th key={i} className="px-1 py-1 w-7 text-center">
                  {i + 1}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {players.map((p) => (
              <tr key={p.id} className="border-t border-[var(--line-soft)]">
                <td className="px-2 py-1 whitespace-nowrap sticky left-0 bg-[var(--canvas)]">{p.name}</td>
                {Array.from({ length: maxSlots }, (_, i) => {
                  const c = occ[p.id]?.[i + 1];
                  return (
                    <td
                      key={i}
                      title={c ? `${c.partnerName || c.partnerId}: ${c.name}` : ""}
                      className="w-7 h-6 text-center border-l border-[var(--line-soft)]"
                      style={c ? { background: partnerColor(c.partnerId) } : undefined}
                    />
                  );
                })}
              </tr>
            ))}
            {players.length === 0 && (
              <tr>
                <td className="px-2 py-4 text-[var(--text-soft)]">Нет экранов.</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
