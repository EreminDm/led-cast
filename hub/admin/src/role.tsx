// Роль текущего пользователя для интерфейса (spec_18 §8).
//
// ⚠️ ЭТО НЕ ЗАЩИТА. Права проверяет сервер: он отвечает 403 независимо от
// того, что нарисовано на экране, и curl не видит ни одной здешней проверки.
//
// Смысл этого модуля другой: не показывать кнопку, которая гарантированно
// откажет. Кнопка «+ Экран» у оператора — это обещание, которого интерфейс не
// может сдержать; человек нажмёт её, получит отказ и решит, что система
// сломана. Скрыть — честнее, чем показать и отказать.

import { createContext, useContext } from "react";
import type { Role } from "./types";

const RANK: Record<Role, number> = { admin: 3, operator: 2, viewer: 1 };

const RoleContext = createContext<Role>("viewer");

export const RoleProvider = RoleContext.Provider;

/** useRole — роль текущего пользователя. */
export function useRole(): Role {
  return useContext(RoleContext);
}

/** useCan(min) — «роль не ниже указанной». Читается на месте применения:
 *  `const canEditScreens = useCan("admin")`. */
export function useCan(min: Role): boolean {
  return RANK[useContext(RoleContext)] >= RANK[min];
}
