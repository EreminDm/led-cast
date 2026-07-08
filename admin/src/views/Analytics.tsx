import { useCallback, useEffect, useState } from "react";
import { api, mediaUrl } from "../api";
import type { CountRow, Partner, PlayEvent, ScreenTimeRow } from "../types";

function fmtDur(s: number): string {
  const t = Math.round(s);
  const m = Math.floor(t / 60);
  const sec = t % 60;
  return m > 0 ? `${m}м ${sec}с` : `${sec}с`;
}
function fmtTime(iso: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return d.toLocaleString("ru-RU", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

export function Analytics({ partners, onChange }: { partners: Partner[]; onChange: () => void }) {
  const [name, setName] = useState("");
  const [partner, setPartner] = useState("");
  const [screen, setScreen] = useState<ScreenTimeRow[]>([]);
  const [counts, setCounts] = useState<CountRow[]>([]);
  const [plays, setPlays] = useState<PlayEvent[]>([]);
  const [shot, setShot] = useState<string>(""); // полноэкранный просмотр
  const [err, setErr] = useState("");

  const load = useCallback(async () => {
    try {
      const q = { name: name.trim(), partner };
      const [st, ct, pl] = await Promise.all([api.screenTime(q), api.counts(q), api.plays({ ...q, limit: 200 })]);
      setScreen(st);
      setCounts(ct);
      setPlays(pl);
      setErr("");
    } catch (e) {
      setErr(String(e));
    }
  }, [name, partner]);

  useEffect(() => {
    void load();
  }, [load]);

  const partnerName = (id: string) => partners.find((p) => p.id === id)?.name ?? id;

  return (
    <div className="space-y-5">
      {/* фильтр */}
      <section className="flex flex-wrap items-end gap-3">
        <label className="text-sm">
          <div className="text-white/50 mb-1">Имя ролика</div>
          <input className="input w-56" placeholder="подстрока…" value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <label className="text-sm">
          <div className="text-white/50 mb-1">Партнёр</div>
          <select className="input w-48" value={partner} onChange={(e) => setPartner(e.target.value)}>
            <option value="">— все —</option>
            {partners.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <button className="btn-sky" onClick={() => void load()}>
          Обновить
        </button>
        {err && <span className="text-red-300 text-xs">{err}</span>}
      </section>

      <div className="grid gap-5 lg:grid-cols-2">
        {/* Share of Voice / экранное время */}
        <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
          <h2 className="text-sm font-semibold text-white/80 mb-3">Экранное время / Share of Voice (по партнёрам)</h2>
          <table className="w-full text-sm">
            <thead className="text-white/40 text-left">
              <tr>
                <th className="font-medium pb-1">Партнёр</th>
                <th className="font-medium pb-1 text-right">Показы</th>
                <th className="font-medium pb-1 text-right">Экранное время</th>
                <th className="font-medium pb-1 text-right">Доля</th>
              </tr>
            </thead>
            <tbody>
              {screen.map((r) => (
                <tr key={r.partnerId || "—"} className="border-t border-white/5">
                  <td className="py-1.5">{r.partnerId ? r.partnerName || partnerName(r.partnerId) : <span className="text-white/40">— без партнёра —</span>}</td>
                  <td className="py-1.5 text-right">{r.plays}</td>
                  <td className="py-1.5 text-right">{fmtDur(r.screenTimeS)}</td>
                  <td className="py-1.5 text-right">
                    <div className="inline-flex items-center gap-2">
                      <span className="w-16 h-1.5 bg-white/10 rounded overflow-hidden inline-block">
                        <span className="block h-full bg-sky-500" style={{ width: `${r.sharePct}%` }} />
                      </span>
                      <span className="tabular-nums">{r.sharePct}%</span>
                    </div>
                  </td>
                </tr>
              ))}
              {screen.length === 0 && (
                <tr>
                  <td colSpan={4} className="py-3 text-white/40">
                    нет данных
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </section>

        {/* Подсчёт показов */}
        <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
          <h2 className="text-sm font-semibold text-white/80 mb-3">Сколько раз проигран ролик / слот</h2>
          <table className="w-full text-sm">
            <thead className="text-white/40 text-left">
              <tr>
                <th className="font-medium pb-1">Ролик</th>
                <th className="font-medium pb-1">Плейлист / слот</th>
                <th className="font-medium pb-1 text-right">Показов</th>
              </tr>
            </thead>
            <tbody>
              {counts.map((r, i) => (
                <tr key={i} className="border-t border-white/5">
                  <td className="py-1.5">{r.assetName || r.assetId}</td>
                  <td className="py-1.5 text-white/60">
                    {r.playlistId} <span className="text-white/30">#{r.slotIndex}</span>
                  </td>
                  <td className="py-1.5 text-right tabular-nums">{r.count}</td>
                </tr>
              ))}
              {counts.length === 0 && (
                <tr>
                  <td colSpan={3} className="py-3 text-white/40">
                    нет данных
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </section>
      </div>

      {/* История показов */}
      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-3">История показов ({plays.length})</h2>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-white/40 text-left">
              <tr>
                <th className="font-medium pb-1">#</th>
                <th className="font-medium pb-1">Время</th>
                <th className="font-medium pb-1">Плеер</th>
                <th className="font-medium pb-1">Зона/слот</th>
                <th className="font-medium pb-1">Ролик</th>
                <th className="font-medium pb-1">Партнёр</th>
                <th className="font-medium pb-1 text-right">Длит.</th>
                <th className="font-medium pb-1">Скриншоты</th>
              </tr>
            </thead>
            <tbody>
              {plays.map((e) => (
                <tr key={e.id} className="border-t border-white/5 align-top">
                  <td className="py-1.5 tabular-nums text-white/50">{e.sequence}</td>
                  <td className="py-1.5 whitespace-nowrap">{fmtTime(e.startedAt)}</td>
                  <td className="py-1.5 text-white/60">{e.playerName || e.playerId}</td>
                  <td className="py-1.5 text-white/60">
                    {e.zoneId} <span className="text-white/30">#{e.slotIndex}</span>
                  </td>
                  <td className="py-1.5">
                    {e.assetName || e.assetId}
                    {e.overlayAssetId && <span className="text-white/40"> + α:{e.overlayName || e.overlayAssetId}</span>}
                  </td>
                  <td className="py-1.5">{e.partnerName || <span className="text-white/30">—</span>}</td>
                  <td className="py-1.5 text-right tabular-nums">{fmtDur(e.durationS)}</td>
                  <td className="py-1.5">
                    <div className="flex gap-1">
                      {e.shots.map((s) => (
                        <img
                          key={s.id}
                          src={mediaUrl(s.path)}
                          title={s.phase}
                          onClick={() => setShot(mediaUrl(s.path))}
                          className="h-10 w-auto rounded border border-white/10 cursor-pointer hover:border-sky-400"
                        />
                      ))}
                      {e.shots.length === 0 && <span className="text-white/30 text-xs">—</span>}
                    </div>
                  </td>
                </tr>
              ))}
              {plays.length === 0 && (
                <tr>
                  <td colSpan={8} className="py-3 text-white/40">
                    нет показов
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      <PartnersManager partners={partners} onChange={onChange} />

      {/* модалка полноэкранного скриншота */}
      {shot && (
        <div className="fixed inset-0 z-50 bg-black/80 flex items-center justify-center p-6" onClick={() => setShot("")}>
          <img src={shot} className="max-h-full max-w-full rounded shadow-2xl" />
        </div>
      )}
    </div>
  );
}

function PartnersManager({ partners, onChange }: { partners: Partner[]; onChange: () => void }) {
  const [id, setId] = useState("");
  const [name, setName] = useState("");
  const [err, setErr] = useState("");

  async function add() {
    if (!id.trim() || !name.trim()) {
      setErr("нужны id и имя");
      return;
    }
    try {
      await api.savePartner({ id: id.trim(), name: name.trim() });
      setId("");
      setName("");
      setErr("");
      onChange();
    } catch (e) {
      setErr(String(e));
    }
  }
  async function del(pid: string) {
    await api.deletePartner(pid);
    onChange();
  }

  return (
    <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
      <h2 className="text-sm font-semibold text-white/80 mb-3">Партнёры / рекламодатели</h2>
      <div className="flex flex-wrap items-end gap-2 mb-3">
        <input className="input w-40" placeholder="id (pepsi)" value={id} onChange={(e) => setId(e.target.value)} />
        <input className="input w-56" placeholder="название (Pepsi)" value={name} onChange={(e) => setName(e.target.value)} />
        <button className="btn-sky" onClick={add}>
          + партнёр
        </button>
        {err && <span className="text-red-300 text-xs">{err}</span>}
      </div>
      <ul className="flex flex-wrap gap-2">
        {partners.map((p) => (
          <li key={p.id} className="flex items-center gap-2 bg-white/5 rounded px-2 py-1 text-sm">
            <span>{p.name}</span>
            <span className="text-white/30">{p.id}</span>
            <button className="text-white/40 hover:text-red-300" onClick={() => void del(p.id)}>
              ✕
            </button>
          </li>
        ))}
        {partners.length === 0 && <li className="text-white/40 text-sm">партнёров нет</li>}
      </ul>
    </section>
  );
}
