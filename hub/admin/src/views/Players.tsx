import { useEffect, useState } from "react";
import { api, parseApiError } from "../api";
import type { Player, PlayerBlock, PlayerStatus, PlayerZone, ProvisionBundle, ScreenBlock } from "../types";
import { RES_PRESETS, resKey, resLabel } from "../resolutions";
import { ScreenPreview } from "../ScreenPreview";

// Блоки экрана (spec_8) в порядке отображения; ключ = kind зоны рендерера.
const BLOCK_OPTS: { key: PlayerBlock; label: string }[] = [
  { key: "ad", label: "Реклама" },
  { key: "info", label: "Время" },
  { key: "social", label: "Социальный" },
];
const BLOCK_LABEL: Record<PlayerBlock, string> = { ad: "Реклама", info: "Время", social: "Социальный" };

const MIN_PCT = 5;
const BAND: Record<string, number> = { info: 12, social: 20 }; // авто-веса полос (spec_8 §6)

// autoBlocks — доли по умолчанию для набора (реклама доминирует), сумма 100.
function autoBlocks(kinds: PlayerBlock[]): ScreenBlock[] {
  const ks = (["info", "social", "ad"] as PlayerBlock[]).filter((k) => kinds.includes(k));
  if (ks.length === 0) return [];
  const pcts: number[] = [];
  if (ks.includes("ad")) {
    const used = ks.filter((k) => k !== "ad").reduce((s, k) => s + BAND[k], 0);
    for (const k of ks) pcts.push(k === "ad" ? 100 - used : BAND[k]);
  } else {
    const total = ks.reduce((s, k) => s + BAND[k], 0) || ks.length;
    let acc = 0;
    ks.forEach((k, i) => {
      const v = i === ks.length - 1 ? 100 - acc : Math.round((BAND[k] / total) * 100);
      acc += v;
      pcts.push(v);
    });
  }
  return ks.map((k, i) => ({ kind: k, pct: pcts[i] }));
}

const autoOrient = (w: number, h: number): "vertical" | "horizontal" => (h >= w ? "vertical" : "horizontal");
const sumPct = (b: ScreenBlock[]) => b.reduce((s, x) => s + x.pct, 0);

const BLANK: Player = {
  id: "",
  name: "",
  city: "",
  mode: "pull",
  baseUrl: "",
  apiToken: "",
  adZoneId: "",
  adSlots: 12,
  width: 0,
  height: 0,
  orientation: "",
  blocks: autoBlocks(["ad"]),
  status: "unknown",
};

export function Players({ players, refresh }: { players: Player[]; refresh: () => void }) {
  const [editing, setEditing] = useState<Player | null>(null);
  const [config, setConfig] = useState<Player | null>(null); // pull-плеер для конфиг-бандла (spec_7.9)
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState("");

  async function run(fn: () => Promise<unknown>) {
    setErr("");
    try {
      await fn();
      refresh();
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }

  return (
    <div className="grid grid-cols-1 lg:grid-cols-[1fr_20rem] gap-6">
      <section>
        <div className="flex items-center justify-between mb-3">
          <h2 className="text-sm font-semibold text-white/70">Реестр экранов ({players.length})</h2>
          <button className="btn-sky" onClick={() => setEditing({ ...BLANK })}>
            + Экран
          </button>
        </div>
        {err && <div className="mb-3 text-xs text-rose-400 break-all">{err}</div>}
        <div className="overflow-x-auto rounded border border-white/10">
          <table className="w-full text-sm">
            <thead className="bg-white/5 text-white/50 text-xs">
              <tr>
                <th className="text-left px-3 py-2">Экран</th>
                <th className="text-left px-3 py-2">Адрес</th>
                <th className="text-center px-3 py-2">Слоты</th>
                <th className="text-left px-3 py-2">Статус</th>
                <th className="px-3 py-2"></th>
              </tr>
            </thead>
            <tbody>
              {players.map((p) => (
                <tr key={p.id} className="border-t border-white/5">
                  <td className="px-3 py-2">
                    <div className="font-medium">{p.name}</div>
                    <div className="text-xs text-white/40">
                      {p.id}
                      {p.city ? ` · ${p.city}` : ""}
                    </div>
                  </td>
                  <td className="px-3 py-2 text-xs text-white/60 font-mono break-all">
                    <ModeBadge mode={p.mode} />
                    <span className="ml-2">{(p.mode ?? "push") === "pull" ? p.baseUrl || "— (за NAT)" : p.baseUrl || "—"}</span>
                  </td>
                  <td className="px-3 py-2 text-center tabular-nums">{p.adSlots}</td>
                  <td className="px-3 py-2">
                    <StatusBadge status={p.status} />
                    {p.lastSeenAt && (
                      <div className="text-[11px] text-white/30">{new Date(p.lastSeenAt).toLocaleString()}</div>
                    )}
                  </td>
                  <td className="px-3 py-2 whitespace-nowrap text-right">
                    {(p.mode ?? "push") === "pull" ? (
                      <button className="btn-ghost mr-1" onClick={() => setConfig(p)} title="Конфиг для плеера (spec_7.9)">
                        Конфиг
                      </button>
                    ) : (
                      <button className="btn-ghost mr-1" disabled={busy === p.id} onClick={() => run(async () => { setBusy(p.id); await api.pingPlayer(p.id); setBusy(""); })}>
                        {busy === p.id ? "…" : "Пинг"}
                      </button>
                    )}
                    <button className="btn-ghost mr-1" onClick={() => setEditing(p)}>
                      Изм.
                    </button>
                    <button
                      className="btn-danger"
                      onClick={() => confirm(`Удалить экран ${p.id}?`) && run(() => api.deletePlayer(p.id))}
                    >
                      ✕
                    </button>
                  </td>
                </tr>
              ))}
              {players.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-3 py-6 text-center text-white/30">
                    Пока нет экранов — добавьте первый.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      {editing && (
        <PlayerForm
          player={editing}
          onSave={(p) => run(async () => { await api.savePlayer(p); setEditing(null); })}
          onCancel={() => setEditing(null)}
        />
      )}

      {config && <ProvisionModal player={config} onClose={() => setConfig(null)} />}
    </div>
  );
}

// ProvisionModal — конфиг pull-плеера (spec_7.9 §4.1): секреты маскируются,
// копируются по кнопке; creds скачиваются файлом; токен ротируется.
function ProvisionModal({ player, onClose }: { player: Player; onClose: () => void }) {
  const [b, setB] = useState<ProvisionBundle | null>(null);
  const [err, setErr] = useState("");
  const [reveal, setReveal] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let stale = false;
    api
      .provision(player.id)
      .then((r) => !stale && setB(r))
      .catch((e) => !stale && setErr(parseApiError(e).message));
    return () => {
      stale = true;
    };
  }, [player.id]);

  async function rotate() {
    if (!confirm(`Ротировать токен ${player.id}? Старый немедленно перестанет работать — плеер надо переконфигурировать.`)) return;
    setBusy(true);
    setErr("");
    try {
      setB(await api.rotateToken(player.id));
      setReveal(true);
    } catch (e) {
      setErr(parseApiError(e).message);
    }
    setBusy(false);
  }

  function downloadCreds() {
    if (!b?.natsCreds) return;
    const url = URL.createObjectURL(new Blob([b.natsCreds], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `${player.id}.creds`;
    a.click();
    URL.revokeObjectURL(url);
  }

  const mask = (s: string) => (reveal ? s : s.replace(/./g, "•").slice(0, 24));
  const flags = b
    ? [
        `--hub-url ${b.hubUrl || "https://hub.example.com"}`,
        `--hub-token ${reveal ? b.pullToken : "‹pull-token›"}`,
        b.natsUrl ? `--hub-nats-url ${b.natsUrl}` : "",
        b.natsCreds ? `--hub-nats-creds ${player.id}.creds` : "",
      ].filter(Boolean).join(" \\\n  ")
    : "";

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div className="w-full max-w-lg rounded-lg border border-white/10 bg-neutral-900 p-5" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between mb-3">
          <h3 className="text-sm font-semibold">
            Конфиг pull-экрана <span className="font-mono text-violet-300">{player.id}</span>
          </h3>
          <button className="btn-ghost" onClick={onClose}>
            ✕
          </button>
        </div>
        {err && <div className="mb-3 text-xs text-rose-400 break-all">{err}</div>}
        {!b && !err && <div className="text-xs text-white/40">Загрузка…</div>}
        {b && (
          <div className="space-y-2 text-sm">
            <Row label="Hub URL" value={b.hubUrl || "— (укажите publicBaseUrl в «Время/настройки»)"} />
            <Row label="NATS URL" value={b.natsUrl || "— (без nudge; только поллинг)"} />
            <Row label="Subject" value={b.subject} mono />
            <div>
              <label className="label">pull-токен (секрет)</label>
              <div className="flex gap-2 items-center">
                <code className="input font-mono flex-1 truncate">{mask(b.pullToken)}</code>
                <button className="btn-ghost" onClick={() => setReveal((v) => !v)}>
                  {reveal ? "Скрыть" : "Показать"}
                </button>
                <button className="btn-ghost" onClick={() => navigator.clipboard?.writeText(b.pullToken)}>
                  Копировать
                </button>
              </div>
            </div>
            <div>
              <label className="label">NATS creds</label>
              {b.natsCreds ? (
                <button className="btn-ghost" onClick={downloadCreds}>
                  ⬇ Скачать {player.id}.creds
                </button>
              ) : (
                <p className="text-[11px] text-white/40">
                  hub не хранит creds для этого плеера — провижиньте их отдельно (nsc), subject-scoped subscribe-only (spec_7.9 §4).
                </p>
              )}
            </div>
            <div>
              <label className="label">Флаги запуска плеера</label>
              <pre className="input font-mono text-[11px] whitespace-pre-wrap break-all">{flags}</pre>
            </div>
            <div className="flex gap-2 pt-1">
              <button className="btn-danger" disabled={busy} onClick={rotate}>
                {busy ? "…" : "Ротировать токен"}
              </button>
              <button className="btn-ghost" onClick={onClose}>
                Закрыть
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

function Row({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex justify-between gap-3">
      <span className="text-white/40 text-xs">{label}</span>
      <span className={`text-right break-all ${mono ? "font-mono" : ""}`}>{value}</span>
    </div>
  );
}

function ModeBadge({ mode }: { mode?: "push" | "pull" }) {
  const isPull = (mode ?? "push") === "pull";
  return (
    <span
      className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${
        isPull ? "bg-violet-500/20 text-violet-300" : "bg-sky-500/20 text-sky-300"
      }`}
    >
      {isPull ? "pull" : "push"}
    </span>
  );
}

export function StatusBadge({ status }: { status: PlayerStatus }) {
  const map: Record<PlayerStatus, string> = {
    online: "bg-emerald-500/20 text-emerald-300",
    offline: "bg-rose-500/20 text-rose-300",
    unknown: "bg-white/10 text-white/40",
  };
  const label: Record<PlayerStatus, string> = { online: "online", offline: "offline", unknown: "—" };
  return <span className={`px-2 py-0.5 rounded text-[11px] ${map[status]}`}>{label[status]}</span>;
}

// SUBJECT_SAFE — id, годный как уровень NATS-subject ledcast.pl.<id> (spec_7.3 §3);
// обязателен для pull. Зеркалит серверный ^[A-Za-z0-9_-]+$ (422 BAD_PLAYER_ID).
const SUBJECT_SAFE = /^[A-Za-z0-9_-]+$/;

function PlayerForm({ player, onSave, onCancel }: { player: Player; onSave: (p: Player) => void; onCancel: () => void }) {
  const [p, setP] = useState<Player>(player);
  const isNew = !player.id || !player.createdAt;
  const set = (patch: Partial<Player>) => setP((prev) => ({ ...prev, ...patch }));
  const isPull = (p.mode ?? "push") === "pull";
  const idValid = SUBJECT_SAFE.test(p.id);

  // Автогенерация subject-safe id из имени (сервер гарантирует уникальность).
  const [genBusy, setGenBusy] = useState(false);
  async function genId() {
    setGenBusy(true);
    try {
      const { id } = await api.genPlayerId(p.name);
      set({ id });
    } catch {
      /* игнор — оператор введёт вручную */
    }
    setGenBusy(false);
  }

  // Зоны тянем живьём с плеера (hub проксирует его GET /api/zones) — единый
  // источник истины; null = не получены (нет baseUrl / плеер офлайн).
  const [zones, setZones] = useState<PlayerZone[] | null>(null);
  const [zonesErr, setZonesErr] = useState("");
  useEffect(() => {
    if (!p.baseUrl) {
      setZones(null);
      setZonesErr("");
      return;
    }
    let stale = false;
    const t = setTimeout(() => {
      api
        .playerZones(p.baseUrl, p.apiToken)
        .then((zs) => {
          if (stale) return;
          setZones(zs);
          setZonesErr("");
        })
        .catch(() => {
          if (stale) return;
          setZones(null);
          setZonesErr("зоны не получены — экран недоступен, введи id вручную");
        });
    }, 400);
    return () => {
      stale = true;
      clearTimeout(t);
    };
  }, [p.baseUrl, p.apiToken]);

  return (
    <aside className="rounded border border-white/10 p-4 h-fit lg:sticky lg:top-6">
      <h3 className="text-sm font-semibold mb-3">{isNew ? "Новый экран" : `Экран ${p.id}`}</h3>
      <div className="space-y-2">
        <Field label="id (= player.json.id)">
          <div className="flex gap-2">
            <input
              className="input font-mono flex-1"
              value={p.id}
              disabled={!isNew}
              placeholder="p5"
              onChange={(e) => set({ id: e.target.value.replace(/[^A-Za-z0-9-]/g, "") })}
            />
            {isNew && (
              <button type="button" className="btn-ghost whitespace-nowrap" disabled={genBusy} onClick={genId}>
                {genBusy ? "…" : "Автогенерация"}
              </button>
            )}
          </div>
          {isNew && isPull && !idValid && (
            <p className="text-[11px] text-amber-400/80 mt-1">
              id для pull: только A–Z, 0–9 и «-» (subject NATS)
            </p>
          )}
        </Field>
        <Field label="Имя">
          <input className="input" value={p.name} placeholder="Экран №5 (Абая)" onChange={(e) => set({ name: e.target.value })} />
        </Field>
        <Field label="Город">
          <input className="input" value={p.city} placeholder="Almaty" onChange={(e) => set({ city: e.target.value })} />
        </Field>
        <Field label="Таймзона (виджеты)">
          <input className="input" value={p.timezone ?? ""} placeholder="пусто = TZ парка (напр. Asia/Almaty)" onChange={(e) => set({ timezone: e.target.value })} />
        </Field>
        <Field label="Режим раздачи">
          <div className="flex gap-2">
            {(["push", "pull"] as const).map((m) => (
              <button
                key={m}
                type="button"
                onClick={() => set({ mode: m })}
                className={`flex-1 rounded border px-2 py-1.5 text-xs ${
                  (p.mode ?? "push") === m
                    ? m === "pull"
                      ? "border-violet-400/60 bg-violet-500/20 text-violet-200"
                      : "border-sky-400/60 bg-sky-500/20 text-sky-200"
                    : "border-white/10 text-white/50 hover:border-white/20"
                }`}
              >
                {m === "push" ? "push (hub → экран)" : "pull (экран за NAT)"}
              </button>
            ))}
          </div>
          <p className="text-[11px] text-white/30 mt-1">
            {(p.mode ?? "push") === "pull"
              ? "Экран сам забирает план и медиа с hub."
              : "Hub сам раскатывает плейлист на экран по Base URL."}
          </p>
        </Field>
        {!isPull && (
          <>
            <Field label="Base URL">
              <input className="input font-mono" value={p.baseUrl} placeholder="http://10.0.0.5:8080" onChange={(e) => set({ baseUrl: e.target.value.trim() })} />
            </Field>
            <Field label="API-токен экрана">
              <input className="input font-mono" value={p.apiToken ?? ""} placeholder="(если задан на экране)" onChange={(e) => set({ apiToken: e.target.value })} />
            </Field>
          </>
        )}
        <div className="grid grid-cols-2 gap-2">
          <Field label="Ad zone id">
            {zones ? (
              <select className="input font-mono" value={p.adZoneId} onChange={(e) => set({ adZoneId: e.target.value })}>
                <option value="">auto (kind=ad)</option>
                {zones.map((z) => (
                  <option key={z.zoneId} value={z.zoneId}>
                    {z.zoneId} ({z.kind})
                  </option>
                ))}
                {p.adZoneId && !zones.some((z) => z.zoneId === p.adZoneId) && (
                  <option value={p.adZoneId}>{p.adZoneId} (нет на экране!)</option>
                )}
              </select>
            ) : (
              <input className="input font-mono" value={p.adZoneId} placeholder="auto" onChange={(e) => set({ adZoneId: e.target.value.trim() })} />
            )}
            {zonesErr && <p className="text-[11px] text-amber-400/80 mt-1">{zonesErr}</p>}
          </Field>
          <Field label="Слотов">
            <input className="input tabular-nums" type="number" min={1} max={100} value={p.adSlots} onChange={(e) => set({ adSlots: Number(e.target.value) || 12 })} />
          </Field>
        </div>
        <ScreenFields p={p} set={set} />
      </div>
      <div className="flex gap-2 mt-4">
        <button className="btn-sky" disabled={!p.id || !p.name || (isPull && !idValid)} onClick={() => onSave(p)}>
          Сохранить
        </button>
        <button className="btn-ghost" onClick={onCancel}>
          Отмена
        </button>
      </div>
    </aside>
  );
}

// ScreenFields (spec_9) — разрешение + блоки + визуальная модель экрана:
// тумблер ориентации, модель 1:10 с перетаскиваемыми границами и поля процентов.
// Всё уходит на hub и в план; плеер строит из этого композицию 1:1 с превью.
function ScreenFields({ p, set }: { p: Player; set: (patch: Partial<Player>) => void }) {
  const w = p.width ?? 0;
  const h = p.height ?? 0;
  const isPreset = RES_PRESETS.some((r) => r.w === w && r.h === h);
  const [custom, setCustom] = useState<boolean>(!!w && !isPreset);

  const raw = p.blocks ?? [];
  const enabled = raw.map((b) => b.kind);
  // Рабочие блоки: если доли не заданы (данные spec_8, pct=0) — показываем авто.
  const blocks: ScreenBlock[] = raw.length && sumPct(raw) > 0 ? raw : autoBlocks(enabled);
  const orient: "vertical" | "horizontal" = p.orientation ? p.orientation : autoOrient(w, h);
  const hasScreen = w > 0 && h > 0 && blocks.length > 0;

  const toggle = (kind: PlayerBlock) => {
    const next = enabled.includes(kind) ? enabled.filter((k) => k !== kind) : [...enabled, kind];
    set({ blocks: autoBlocks(next) }); // смена набора → пересчёт авто-долей
  };

  // Правка процента числом: клампим и раздаём остаток остальным пропорционально.
  const setPct = (kind: PlayerBlock, rawVal: number) => {
    if (blocks.length < 2) return;
    const i = blocks.findIndex((b) => b.kind === kind);
    const val = Math.max(MIN_PCT, Math.min(100 - MIN_PCT * (blocks.length - 1), Math.round(rawVal) || 0));
    const rem = 100 - val;
    const others = blocks.map((_, j) => j).filter((j) => j !== i);
    const oSum = others.reduce((s, j) => s + blocks[j].pct, 0) || others.length;
    const next = blocks.map((b) => ({ ...b }));
    next[i].pct = val;
    let acc = 0;
    others.forEach((j, k) => {
      next[j].pct = k === others.length - 1 ? rem - acc : Math.max(MIN_PCT, Math.round((blocks[j].pct / oSum) * rem));
      acc += next[j].pct;
    });
    set({ blocks: next });
  };

  return (
    <div className="rounded border border-white/10 p-2 space-y-2">
      <Field label="Разрешение экрана">
        <select
          className="input font-mono"
          value={custom ? "custom" : w && h ? resKey(w, h) : ""}
          onChange={(e) => {
            const v = e.target.value;
            if (v === "custom") return setCustom(true);
            setCustom(false);
            if (!v) return set({ width: 0, height: 0 });
            const [pw, ph] = v.split("x").map(Number);
            set({ width: pw, height: ph, orientation: p.orientation || autoOrient(pw, ph) });
          }}
        >
          <option value="">— не задано (дефолт экрана)</option>
          {RES_PRESETS.map((r) => (
            <option key={resKey(r.w, r.h)} value={resKey(r.w, r.h)}>
              {resLabel(r.w, r.h)}
            </option>
          ))}
          <option value="custom">Custom…</option>
        </select>
      </Field>
      {custom && (
        <div className="grid grid-cols-2 gap-2">
          <Field label="Ширина, px">
            <input className="input tabular-nums" type="number" min={1} max={10000} value={w || ""} onChange={(e) => set({ width: Number(e.target.value) || 0 })} />
          </Field>
          <Field label="Высота, px">
            <input className="input tabular-nums" type="number" min={1} max={10000} value={h || ""} onChange={(e) => set({ height: Number(e.target.value) || 0 })} />
          </Field>
        </div>
      )}
      <Field label="Блоки">
        <div className="flex gap-2">
          {BLOCK_OPTS.map(({ key, label }) => (
            <button
              key={key}
              type="button"
              onClick={() => toggle(key)}
              className={`flex-1 rounded border px-2 py-1.5 text-xs ${
                enabled.includes(key)
                  ? "border-emerald-400/60 bg-emerald-500/20 text-emerald-200"
                  : "border-white/10 text-white/40 hover:border-white/20"
              }`}
            >
              {label}
            </button>
          ))}
        </div>
      </Field>

      {!hasScreen && (
        <p className="text-[11px] text-white/30">
          Задай разрешение — появится модель экрана. Иначе плеер оставит свою композицию.
        </p>
      )}

      {hasScreen && (
        <>
          <Field label="Ориентация раскладки">
            <div className="flex gap-2">
              {(["vertical", "horizontal"] as const).map((o) => (
                <button
                  key={o}
                  type="button"
                  onClick={() => set({ orientation: o })}
                  className={`flex-1 rounded border px-2 py-1.5 text-xs ${
                    orient === o ? "border-sky-400/60 bg-sky-500/20 text-sky-200" : "border-white/10 text-white/50 hover:border-white/20"
                  }`}
                >
                  {o === "vertical" ? "Вертикально ↓" : "Горизонтально →"}
                </button>
              ))}
            </div>
          </Field>

          <div className="py-1">
            <ScreenPreview w={w} h={h} orientation={orient} blocks={blocks} onChange={(b) => set({ blocks: b })} />
            <p className="mt-1 text-center text-[10px] text-white/30">
              модель 1:10 — тяни границы блоков
            </p>
          </div>

          <div className="space-y-1">
            {blocks.map((b) => (
              <div key={b.kind} className="flex items-center gap-2 text-xs">
                <span className="w-24 text-white/60">{BLOCK_LABEL[b.kind]}</span>
                <input
                  className="input tabular-nums w-20"
                  type="number"
                  min={MIN_PCT}
                  max={100}
                  value={b.pct}
                  onChange={(e) => setPct(b.kind, Number(e.target.value))}
                />
                <span className="text-white/40">%</span>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  );
}

export function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <label className="label">{label}</label>
      {children}
    </div>
  );
}
