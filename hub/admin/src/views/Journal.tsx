// Журнал событий клиента (spec_18 §7.5). Раздел виден только роли admin:
// он показывает действия коллег.
//
// Таблица append-only по контракту — ни правок, ни удалений здесь нет и быть
// не может. Когда клиент позвонит со словами «у меня пропала кампания»,
// единственное, что на это ответит, — эта лента.

import { useEffect, useState } from "react";
import { api, parseApiError } from "../api";
import type { HubEvent } from "../types";

// Человеческие названия видов событий. Неизвестный вид показывается как есть:
// новый вид на бэкенде не должен исчезать из ленты только потому, что его сюда
// забыли вписать.
const KIND: Record<string, string> = {
  login_ok: "вход",
  login_fail: "неудачный вход",
  logout: "выход",
  password_changed: "смена пароля",
  password_reset: "сброс пароля",
  user_created: "заведена учётка",
  user_enabled: "учётка включена",
  user_disabled: "учётка отключена",
  player_saved: "экран сохранён",
  player_deleted: "экран удалён",
  provision_viewed: "просмотр конфига экрана",
  token_rotated: "ротация токена экрана",
  campaign_saved: "кампания сохранена",
  campaign_deleted: "кампания удалена",
  asset_deleted: "ролик удалён",
  sync_triggered: "раздача",
  tenant_suspended: "клиент отключён",
  owner_view_opened: "просмотр поставщиком",
};

// Виды, которые стоит подсветить: выдача секретов и неудачные входы. Остальное
// — обычная работа, красить её незачем.
const WARN = new Set(["login_fail", "provision_viewed", "token_rotated", "owner_view_opened"]);

export function Journal() {
  const [events, setEvents] = useState<HubEvent[]>([]);
  const [err, setErr] = useState("");

  useEffect(() => {
    let alive = true;
    void (async () => {
      try {
        const e = await api.events();
        if (alive) {
          setEvents(e);
          setErr("");
        }
      } catch (e) {
        if (alive) setErr(parseApiError(e).message);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  return (
    <div className="flex flex-col gap-6">
      <div className="marker">Журнал<span className="marker-ord">01</span></div>
      <p className="lede">
        Кто и что делал в вашем контуре. Записи только добавляются — изменить или
        удалить их нельзя.
      </p>
      {err && <div className="alert">{err}</div>}
      <div className="table-box">
        <table className="data">
          <thead>
            <tr>
              <th>Когда</th>
              <th>Событие</th>
              <th>Объект</th>
              <th>Адрес</th>
              <th>Подробности</th>
            </tr>
          </thead>
          <tbody>
            {events.map((e) => (
              <tr key={e.id}>
                <td className="font-mono">{e.at.slice(0, 16).replace("T", " ")}</td>
                <td>
                  <span className={`ev-kind${WARN.has(e.kind) ? " is-warn" : ""}`}>
                    {KIND[e.kind] ?? e.kind}
                  </span>
                </td>
                <td className="font-mono">{e.target || "—"}</td>
                <td className="font-mono">{e.ip || "—"}</td>
                <td className="u-note">{e.detail || ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {events.length === 0 && !err && <p className="lede">Пока ничего не происходило.</p>}
    </div>
  );
}
