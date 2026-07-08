import { useCallback, useEffect, useState } from "react";
import { api } from "./api";
import type { Asset, Composition, Partner, Playlist, Schedule, Status } from "./types";
import { Live } from "./views/Live";
import { Library } from "./views/Library";
import { Playlists } from "./views/Playlists";
import { Schedules } from "./views/Schedules";
import { Analytics } from "./views/Analytics";

type Tab = "live" | "library" | "playlists" | "schedules" | "analytics";

const TABS: { id: Tab; label: string }[] = [
  { id: "live", label: "Эфир" },
  { id: "library", label: "Библиотека" },
  { id: "playlists", label: "Плейлисты" },
  { id: "schedules", label: "Расписание" },
  { id: "analytics", label: "Аналитика" },
];

export function App() {
  const [tab, setTab] = useState<Tab>("live");
  const [comp, setComp] = useState<Composition | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [playlists, setPlaylists] = useState<Playlist[]>([]);
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [partners, setPartners] = useState<Partner[]>([]);
  const [status, setStatus] = useState<Status | null>(null);
  const [err, setErr] = useState<string>("");

  const refresh = useCallback(async () => {
    try {
      const [c, a, p, s, pt] = await Promise.all([
        api.state(),
        api.assets(),
        api.playlists(),
        api.schedules(),
        api.partners(),
      ]);
      setComp(c);
      setAssets(a);
      setPlaylists(p);
      setSchedules(s);
      setPartners(pt);
      setErr("");
    } catch (e) {
      setErr(String(e));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // Поллинг статуса рендерера + активной композиции (переключения планировщика).
  useEffect(() => {
    let prevComp = "";
    const tick = async () => {
      try {
        const s = await api.status();
        setStatus(s);
        if (prevComp && prevComp !== s.compositionId) void refresh(); // композиция сменилась
        prevComp = s.compositionId;
      } catch {
        setStatus(null);
      }
    };
    void tick();
    const iv = setInterval(tick, 1500);
    return () => clearInterval(iv);
  }, [refresh]);

  return (
    <div className="min-h-full flex flex-col">
      <header className="flex items-center gap-4 px-5 py-3 border-b border-white/10 bg-black/30">
        <h1 className="text-lg font-bold tracking-wide">
          ledcast <span className="text-white/40 font-normal">admin</span>
        </h1>
        <nav className="flex gap-1">
          {TABS.map((t) => (
            <button
              key={t.id}
              onClick={() => setTab(t.id)}
              className={`px-3 py-1.5 rounded-md text-sm transition ${
                tab === t.id ? "bg-sky-600 text-white" : "text-white/70 hover:bg-white/10"
              }`}
            >
              {t.label}
            </button>
          ))}
        </nav>
        <div className="ml-auto">
          <StatusPill status={status} />
        </div>
      </header>

      {err && <div className="px-5 py-2 bg-red-900/40 text-red-200 text-sm">{err}</div>}

      <main className="flex-1 overflow-auto p-5">
        {tab === "live" && comp && <Live comp={comp} playlists={playlists} assets={assets} status={status} onChange={refresh} />}
        {tab === "library" && <Library assets={assets} onChange={refresh} />}
        {tab === "playlists" && <Playlists playlists={playlists} assets={assets} partners={partners} onChange={refresh} />}
        {tab === "schedules" && <Schedules schedules={schedules} onChange={refresh} />}
        {tab === "analytics" && <Analytics partners={partners} onChange={refresh} />}
      </main>
    </div>
  );
}

function StatusPill({ status }: { status: Status | null }) {
  const online = !!status && status.renderer.clients > 0;
  const hbAge = status?.renderer.lastHeartbeat
    ? Math.round((Date.now() - status.renderer.lastHeartbeat) / 1000)
    : null;
  return (
    <div className="flex items-center gap-2 text-sm">
      <span className={`inline-block w-2.5 h-2.5 rounded-full ${online ? "bg-green-400" : "bg-red-500"}`} />
      <span className="text-white/70">
        {online ? `renderer online (${status!.renderer.clients})` : "renderer offline"}
        {hbAge !== null && ` · hb ${hbAge}s`}
        {status && ` · ${status.compositionId}`}
      </span>
    </div>
  );
}
