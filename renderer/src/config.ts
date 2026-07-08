import type { Composition } from "./types";

// ВНИМАНИЕ: параметры из §13 спеки (заполнить под конкретное железо).
// canvas = физическое разрешение панели (px), рендер 1:1 без масштабирования (§5.5).
// Геометрия зон — доли экрана; ниже временные значения-плейсхолдеры.
export const RENDERER_VERSION = "0.0.0-m0";

// Дефолтная композиция (до прихода setComposition по WS).
// Вертикальная панель (портрет) 720×1280; три полноширотных блока сверху вниз:
// info 20% (256) · social 20% (256) · ad 60% (768).
export const DEFAULT_COMPOSITION: Composition = {
  id: "default",
  name: "default",
  canvas: { w: 720, h: 1280 }, // §13.1 — заменить на реальное разрешение панели
  zones: [
    { id: "zone-info", kind: "info", rect: { x: 0, y: 0, w: 720, h: 256 }, playlist: "" },
    { id: "zone-social", kind: "social", rect: { x: 0, y: 256, w: 720, h: 256 }, playlist: "" },
    { id: "zone-ad", kind: "ad", rect: { x: 0, y: 512, w: 720, h: 768 }, playlist: "" },
  ],
  layers: [
    {
      id: "layer-ad-overlay",
      kind: "ad_overlay",
      z: 50,
      target: "zone-ad",
      source: "",
      opacity: 1,
      visible: false,
      enter: { kind: "fade", durMs: 400 },
      exit: { kind: "fade", durMs: 400 },
    },
    {
      id: "layer-fullscreen",
      kind: "fullscreen",
      z: 100,
      target: "",
      source: "",
      opacity: 1,
      visible: false,
      enter: { kind: "fade", durMs: 400 },
      exit: { kind: "fade", durMs: 400 },
    },
  ],
};

// URL stub-страницы зоны по её типу (M0/M1 заглушки; в M2 — реальные зоны).
export function zoneStubURL(kind: string): string {
  return `./zones/${kind}.html`;
}
