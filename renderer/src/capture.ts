import html2canvas from "html2canvas";
import type { Size, Zone } from "./types";

// captureScreen снимает кадр ВСЕГО экрана (spec_5 §6). Зоны — это iframe'ы, а
// html2canvas не заглядывает внутрь чужих фреймов; поэтому растеризуем КАЖДУЮ
// зону отдельно по её contentDocument и собираем по rect. Поверх DOM-растра
// зоны дорисовываем точный кадр играющего <video> (html2canvas его не снимает).
export async function captureScreen(
  _screenEl: HTMLElement,
  zoneEls: Map<string, HTMLIFrameElement>,
  zones: Zone[],
  size: Size,
  shotWidth: number,
): Promise<Blob | null> {
  const full = document.createElement("canvas");
  full.width = size.w;
  full.height = size.h;
  const ctx = full.getContext("2d");
  if (!ctx) return null;
  ctx.fillStyle = "#000";
  ctx.fillRect(0, 0, size.w, size.h);

  for (const z of zones) {
    const doc = zoneEls.get(z.id)?.contentDocument;
    if (!doc || !doc.body) continue;
    // 1. DOM зоны (часы/social/картинки) через html2canvas.
    try {
      const sub = await html2canvas(doc.body, {
        width: z.rect.w,
        height: z.rect.h,
        backgroundColor: null,
        logging: false,
        useCORS: true,
        scale: 1,
      });
      ctx.drawImage(sub, z.rect.x, z.rect.y, z.rect.w, z.rect.h);
    } catch {
      /* зону не удалось растеризовать — оставляем чёрной */
    }
    // 2. поверх — точный кадр играющего видео.
    const video = pickVisibleVideo(doc);
    if (video) {
      try {
        ctx.drawImage(video, z.rect.x, z.rect.y, z.rect.w, z.rect.h);
      } catch {
        /* tainted/недекодировано */
      }
    }
  }

  const out = downscale(full, shotWidth);
  return await new Promise((resolve) => out.toBlob((b) => resolve(b), "image/jpeg", 0.6));
}

// pickVisibleVideo — самый «видимый» (макс. эффективная непрозрачность) кадр video
// в документе зоны (у ZonePlayer активный слот opacity=1, скрытый 0).
function pickVisibleVideo(doc: Document): HTMLVideoElement | null {
  const els = Array.from(doc.querySelectorAll("video")) as HTMLVideoElement[];
  let best: HTMLVideoElement | null = null;
  let bestOpacity = -1;
  for (const el of els) {
    if (el.readyState < 2) continue; // нет кадра
    let opacity = 1;
    let node: HTMLElement | null = el;
    while (node && node !== doc.body) {
      const o = parseFloat(getComputedStyle(node).opacity || "1");
      if (!Number.isNaN(o)) opacity *= o;
      node = node.parentElement;
    }
    if (opacity > bestOpacity) {
      bestOpacity = opacity;
      best = el;
    }
  }
  return bestOpacity > 0.5 ? best : null;
}

function downscale(src: HTMLCanvasElement, width: number): HTMLCanvasElement {
  if (width <= 0 || src.width <= width) return src;
  const ratio = width / src.width;
  const out = document.createElement("canvas");
  out.width = width;
  out.height = Math.round(src.height * ratio);
  out.getContext("2d")?.drawImage(src, 0, 0, out.width, out.height);
  return out;
}
