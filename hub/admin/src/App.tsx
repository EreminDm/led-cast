import { useCallback, useEffect, useState } from "react";
import { api } from "./api";
import type { Player } from "./types";
import { Players } from "./views/Players";
import { Partners } from "./views/Partners";
import { Campaigns } from "./views/Campaigns";
import { Widgets } from "./views/Widgets";
import { Sync } from "./views/Sync";
import { Settings } from "./views/Settings";

// Порядок вкладок = шаги алгоритма оператора (spec_6 §1.1) + Виджеты (spec_15 §8) +
// Настройки (spec_7.1).
const TABS = ["Экраны", "Партнёры", "Кампании", "Виджеты", "Раздача", "Настройки"] as const;
type Tab = (typeof TABS)[number];

export function App() {
  const hash = typeof location !== "undefined" ? location.hash : "";
  const autoNew = hash.startsWith("#new");
  // Диплинк «#new/p1,p5» — открыть создание кампании с преднабором экранов.
  const initialTargets =
    autoNew && hash.indexOf("/") >= 0
      ? hash.slice(hash.indexOf("/") + 1).split(",").map((s) => s.trim()).filter(Boolean)
      : [];
  const tabFromHash = (): Tab => {
    if (autoNew || hash.startsWith("#campaigns")) return "Кампании";
    if (hash.startsWith("#partners")) return "Партнёры";
    if (hash.startsWith("#widgets")) return "Виджеты";
    if (hash.startsWith("#sync")) return "Раздача";
    if (hash.startsWith("#settings")) return "Настройки";
    return "Экраны";
  };
  const [tab, setTab] = useState<Tab>(tabFromHash());
  const [players, setPlayers] = useState<Player[]>([]);

  const refreshPlayers = useCallback(async () => {
    try {
      setPlayers(await api.players());
    } catch {
      /* показывается во вкладках */
    }
  }, []);

  useEffect(() => {
    void refreshPlayers();
    const t = setInterval(refreshPlayers, 10_000); // фоновый пинг обновляет статусы
    return () => clearInterval(t);
  }, [refreshPlayers]);

  return (
    <div className="min-h-full">
      <header className="border-b border-white/10 px-6 py-3 flex items-center gap-4">
        <div>
          <h1 className="text-lg font-semibold">ledcast hub</h1>
          <p className="text-xs text-white/40">планнер кампаний · control-plane над парком экранов</p>
        </div>
        <nav className="ml-6 flex gap-1">
          {TABS.map((t) => (
            <button
              key={t}
              onClick={() => setTab(t)}
              className={`px-3 py-1.5 rounded text-sm transition ${
                tab === t ? "bg-sky-600 text-white" : "text-white/60 hover:bg-white/10"
              }`}
            >
              {t}
            </button>
          ))}
        </nav>
      </header>

      <main className="p-6">
        {tab === "Экраны" && <Players players={players} refresh={refreshPlayers} />}
        {tab === "Партнёры" && <Partners />}
        {tab === "Кампании" && <Campaigns players={players} autoNew={autoNew} initialTargets={initialTargets} />}
        {tab === "Виджеты" && <Widgets />}
        {tab === "Раздача" && <Sync players={players} />}
        {tab === "Настройки" && <Settings />}
      </main>
    </div>
  );
}
