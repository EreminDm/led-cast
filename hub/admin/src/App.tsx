import { useCallback, useEffect, useState } from "react";
import { api, setAuthLostHandler, setCSRF, setPasswordChangeHandler } from "./api";
import type { Me, Player, Role } from "./types";
import { Players } from "./views/Players";
import { Partners } from "./views/Partners";
import { Campaigns } from "./views/Campaigns";
import { Widgets } from "./views/Widgets";
import { Sync } from "./views/Sync";
import { Settings } from "./views/Settings";
import { RoleProvider } from "./role";
import { ChangePassword, Login } from "./views/Login";
import { Users } from "./views/Users";
import { Journal } from "./views/Journal";

// Порядок вкладок = шаги алгоритма оператора (spec_6 §1.1) + Виджеты (spec_15 §8) +
// Настройки (spec_7.1) + разделы администратора клиента (spec_18 §11.3).
const TABS = [
  "Экраны", "Партнёры", "Кампании", "Виджеты", "Раздача", "Настройки",
  "Пользователи", "Журнал",
] as const;
type Tab = (typeof TABS)[number];

// Минимальная роль для раздела (spec_18 §8). Скрытие раздела — УДОБСТВО, а не
// защита: сервер отвечает 403 независимо от того, что нарисовано в навигации.
// Показывать вкладку, которая гарантированно ответит отказом, — значит врать.
const TAB_ROLE: Partial<Record<Tab, Role>> = {
  "Пользователи": "admin",
  "Журнал": "admin",
};

// rank — старшинство ролей: admin > operator > viewer.
const RANK: Record<Role, number> = { admin: 3, operator: 2, viewer: 1 };
const allowed = (tab: Tab, role: Role) => RANK[role] >= RANK[TAB_ROLE[tab] ?? "viewer"];

// Счётчик рядом с разделом. Ключ есть только у тех разделов, где число что-то значит;
// у Раздачи и Настроек его нет и в макете (spec_16 T16.4).
type CountKey = "Экраны" | "Партнёры" | "Кампании" | "Виджеты";
type Counts = Partial<Record<CountKey, number>>;

/** App — гейт входа поверх рабочего приложения (spec_18 §7).
 *
 *  Три состояния: не знаем (проверяем сессию), не вошли, надо сменить пароль.
 *  Ни одно из них не показывает разделов: до входа их не существует, и рисовать
 *  их пустыми было бы ложью о том, что данные загружаются. */
export function App() {
  // undefined = ещё не знаем, null = не вошли.
  const [me, setMe] = useState<Me | null | undefined>(undefined);
  const [mustChange, setMustChange] = useState(false);

  const loadMe = useCallback(async () => {
    try {
      const m = await api.me();
      setCSRF(m.csrf);
      setMe(m);
      setMustChange(m.user.mustChange);
    } catch {
      setMe(null);
    }
  }, []);

  useEffect(() => {
    // 401 в любом запросе — сессия кончилась. Это не сбой, а нормальный конец
    // дня: показываем вход, а не «ошибку загрузки».
    setAuthLostHandler(() => setMe(null));
    setPasswordChangeHandler(() => setMustChange(true));
    void loadMe();
  }, [loadMe]);

  if (me === undefined) return <div className="auth-page" />;
  if (me === null) {
    return (
      <Login
        onDone={(needChange) => {
          setMustChange(needChange);
          void loadMe();
        }}
      />
    );
  }
  if (mustChange) {
    return (
      <ChangePassword
        onDone={() => {
          setMustChange(false);
          void loadMe();
        }}
      />
    );
  }
  return <Workspace me={me} onLogout={() => setMe(null)} />;
}

function Workspace({ me, onLogout }: { me: Me; onLogout: () => void }) {
  const role = me.user.role;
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
    if (hash.startsWith("#users")) return "Пользователи";
    if (hash.startsWith("#journal")) return "Журнал";
    return "Экраны";
  };
  // Раздел из адреса может оказаться недоступен по роли — тогда открываем
  // «Экраны». Иначе оператор, которому прислали ссылку на #users, упёрся бы в
  // пустой экран с 403.
  const initialTab = tabFromHash();
  const [tab, setTab] = useState<Tab>(allowed(initialTab, role) ? initialTab : "Экраны");
  const [players, setPlayers] = useState<Player[]>([]);
  const [counts, setCounts] = useState<Counts>({});
  // Был ли хоть один удачный ответ. Без этого сайдбар на недоступном hub печатает
  // «0 / 0 онлайн» и счётчик «0» — то есть утверждает, что парк пуст, вместо того
  // чтобы признать, что не знает. Пустой список приходит и при ошибке тоже.
  const [known, setKnown] = useState(false);

  const refreshPlayers = useCallback(async () => {
    try {
      setPlayers(await api.players());
      setKnown(true);
    } catch {
      /* показывается во вкладках */
    }
  }, []);

  useEffect(() => {
    void refreshPlayers();
    const t = setInterval(refreshPlayers, 10_000); // фоновый пинг обновляет статусы
    return () => clearInterval(t);
  }, [refreshPlayers]);

  // Счётчики разделов. Опрашиваются при монтировании и при переключении раздела, а не по
  // таймеру: партнёры, кампании и виджеты меняются только руками оператора — он тут же и
  // находится. Экраны считаются из `players`, который и так обновляется каждые 10 с.
  // Раздел, который не ответил, остаётся без числа — пустое место честнее устаревшего.
  useEffect(() => {
    let alive = true;
    void (async () => {
      const [partners, campaigns, widgets] = await Promise.all([
        api.partners().then((r) => r.length).catch(() => undefined),
        api.campaigns().then((r) => r.length).catch(() => undefined),
        api.widgets().then((r) => r.length).catch(() => undefined),
      ]);
      if (alive) setCounts({ "Партнёры": partners, "Кампании": campaigns, "Виджеты": widgets });
    })();
    return () => {
      alive = false;
    };
  }, [tab]);

  return (
    // Роль — в контекст: вьюхам она нужна, чтобы не показывать действия,
    // которые сервер всё равно отклонит (spec_18 §8, см. role.tsx).
    <RoleProvider value={role}>
    <div className={`flex min-h-full${me.ownerView ? " with-owner-banner" : ""}`}>
    {me.ownerView && <OwnerViewBanner tenant={me.tenant.name} />}
      <Sidebar
        tab={tab}
        onPick={setTab}
        role={role}
        players={players}
        known={known}
        counts={known ? { ...counts, "Экраны": players.length } : counts}
      />
      <main className="flex min-w-0 flex-1 flex-col">
        <div className="page-head">
          <span className="page-title">{tab}</span>
          <HubClock />
          <WhoAmI me={me} onLogout={onLogout} />
        </div>
        <div className="seam" />
        <div className="min-w-0 flex-1 px-8 pb-12 pt-6">
          {tab === "Экраны" && <Players players={players} refresh={refreshPlayers} />}
          {tab === "Партнёры" && <Partners />}
          {tab === "Кампании" && <Campaigns players={players} autoNew={autoNew} initialTargets={initialTargets} />}
          {tab === "Виджеты" && <Widgets />}
          {tab === "Раздача" && <Sync players={players} />}
          {tab === "Настройки" && <Settings />}
          {tab === "Пользователи" && <Users meId={me.user.id} />}
          {tab === "Журнал" && <Journal />}
        </div>
      </main>
    </div>
    </RoleProvider>
  );
}

/** WhoAmI — кто вошёл и в каком клиенте (spec_18 §11.3).
 *
 *  Имя клиента в шапке обязательно: человек, работающий на двух клиентов,
 *  получает две учётки (§4.2) и должен видеть, где он сейчас находится. Без
 *  этого он однажды заведёт кампанию не тому. */
/** OwnerViewBanner — плашка режима наблюдения (spec_18 §10).
 *
 *  Полоса поверх интерфейса, а не тост и не бейдж в углу: человек обязан
 *  видеть, что он смотрит чужой контур и ничего изменить не может. Незаметное
 *  предупреждение здесь равносильно его отсутствию. */
function OwnerViewBanner({ tenant }: { tenant: string }) {
  return (
    <div className="owner-banner">
      Просмотр контура <b>{tenant}</b> от имени поставщика. Изменения недоступны.
      Клиент видит этот вход в своём журнале.
    </div>
  );
}

function WhoAmI({ me, onLogout }: { me: Me; onLogout: () => void }) {
  const [busy, setBusy] = useState(false);
  return (
    <span className="whoami">
      <span className="whoami-tenant">{me.tenant.name}</span>
      <span className="whoami-sep">·</span>
      <span className="whoami-user">{me.user.login}</span>
      <span className="whoami-role">{ROLE_WORD[me.user.role]}</span>
      <button
        className="btn-ghost whoami-out"
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          try {
            await api.logout();
          } finally {
            onLogout();
          }
        }}
      >
        Выйти
      </button>
    </span>
  );
}

const ROLE_WORD: Record<Role, string> = {
  admin: "администратор",
  operator: "оператор",
  viewer: "наблюдатель",
};

// Часы хаба в шапке. Опрашиваются раз в 30 с, а не раз в секунду, как в Настройках:
// здесь строка с точностью до минуты, секунды показывать нечего. Пока ответа нет —
// строки нет вовсе; «—» на месте времени читалось бы как «полночь».
function HubClock() {
  const [line, setLine] = useState("");

  useEffect(() => {
    let alive = true;
    const tick = async () => {
      try {
        const t = await api.time();
        if (!alive) return;
        // `now` = «2026-07-20T14:56:32+05:00»: настенное время хаба уже лежит в
        // строке. Через `new Date()` оно уехало бы в зону браузера, и подпись
        // «Asia/Almaty» рядом с часом из Москвы стала бы враньём.
        setLine(`hub · ${t.date} · ${t.now.slice(11, 16)} · ${t.tz}`);
      } catch {
        if (alive) setLine("");
      }
    };
    void tick();
    const h = setInterval(tick, 30_000);
    return () => {
      alive = false;
      clearInterval(h);
    };
  }, []);

  return line ? <span className="page-clock">{line}</span> : null;
}

// Сайдбар — вариант B кита (страница `Sidebar`, компонент `Nav item`): порядковый номер,
// моноширинная подпись капсом, счётчик в рамке. Иконок нет намеренно — в системе их и не
// существует, шесть навигационных глифов варианта A нарисованы внутри фрейма, а не компонентами.
function Sidebar({
  tab,
  onPick,
  role,
  players,
  known,
  counts,
}: {
  tab: Tab;
  onPick: (t: Tab) => void;
  role: Role;
  players: Player[];
  known: boolean;
  counts: Counts;
}) {
  const online = players.filter((p) => p.status === "online").length;
  const tabs = TABS.filter((t) => allowed(t, role));

  return (
    <aside className="sidebar">
      <div className="sidebar-brand">
        <span className="sidebar-word">
          LEDCAST <b>HUB</b>
        </span>
      </div>
      {/* Шов: первые 96px акцентом, дальше линия (DESIGN.md § The seam). Единственное
          крупное красное пятно шелла. */}
      <div className="sidebar-seam" />

      <div className="marker sidebar-marker">Разделы</div>
      <nav className="sidebar-nav">
        {tabs.map((t, i) => (
          <button
            key={t}
            onClick={() => onPick(t)}
            className={`nav-item${t === tab ? " is-on" : ""}`}
            aria-current={t === tab ? "page" : undefined}
          >
            <span className="nav-index">{String(i + 1).padStart(2, "0")}</span>
            <span className="nav-label">{t}</span>
            {counts[t as CountKey] !== undefined && (
              <span className="nav-count">{counts[t as CountKey]}</span>
            )}
          </button>
        ))}
      </nav>

      <div className="sidebar-foot">
        <div className="marker sidebar-marker">Парк</div>
        <div className="park-readout">
          {/* Квадрат, не точка: § Square always. Зелёный только когда есть кто онлайн —
              светящийся маркер над погасшим парком был бы неправдой. */}
          <span className={`park-dot${known && online ? " is-live" : ""}`} />
          <span className="park-num">{known ? `${online} / ${players.length}` : "— / —"}</span>
          <span className="park-word">онлайн</span>
        </div>
        <p className="park-note">{known ? "обновление каждые 10 с" : "hub не отвечает"}</p>
      </div>
    </aside>
  );
}
