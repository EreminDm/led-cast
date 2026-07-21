// ScreenPreview (spec_9) — модель экрана в масштабе 1:10: включённые блоки нарисованы
// вдоль оси ориентации по своим долям; границы между блоками можно перетаскивать
// (сплиттеры) — доли соседей пересчитываются, сумма держится 100%.
import type { PlayerBlock, ScreenBlock } from "./types";

const META: Record<PlayerBlock, { label: string; cls: string }> = {
  // Оттенок в системе означает принадлежность только у партнёров (DESIGN.md
  // § The one exception). Блоки подписаны словами, поэтому цвет им не нужен —
  // различает их тон поверхности. Акцент только у рекламного: он и есть предмет
  // продукта, остальные полосы обслуживают его.
  ad: { label: "Реклама", cls: "bg-[var(--primary-soft)] border-[var(--primary-border)] text-[var(--text)]" },
  info: { label: "Время", cls: "bg-[var(--surface-soft)] border-[var(--line-strong)] text-[var(--text-muted)]" },
  social: { label: "Социальный", cls: "bg-[var(--surface-muted)] border-[var(--line-strong)] text-[var(--text-muted)]" },
};

const MIN_PCT = 5;
const MAX_W = 220;
const MAX_H = 300; // область под модель, px

export function ScreenPreview({
  w,
  h,
  orientation,
  blocks,
  onChange,
}: {
  w: number;
  h: number;
  orientation: "vertical" | "horizontal";
  blocks: ScreenBlock[];
  onChange: (b: ScreenBlock[]) => void;
}) {
  const vertical = orientation === "vertical";
  // масштаб 1:10, но не больше отведённой области (крупные панели ужимаем)
  const scale = Math.min(0.1, MAX_W / w, MAX_H / h);
  const boxW = Math.max(1, Math.round(w * scale));
  const boxH = Math.max(1, Math.round(h * scale));
  const axisPx = vertical ? boxH : boxW;

  // перетаскивание границы i↔i+1: слушатели на время драга, чтение долей из захвата
  function onDown(i: number, e: React.PointerEvent) {
    e.preventDefault();
    const start = vertical ? e.clientY : e.clientX;
    const a0 = blocks[i].pct;
    const sum = a0 + blocks[i + 1].pct;
    const snapshot = blocks;
    function move(ev: PointerEvent) {
      const pos = vertical ? ev.clientY : ev.clientX;
      let a = Math.round(a0 + ((pos - start) / axisPx) * 100);
      a = Math.max(MIN_PCT, Math.min(sum - MIN_PCT, a));
      onChange(
        snapshot.map((bl, idx) =>
          idx === i ? { ...bl, pct: a } : idx === i + 1 ? { ...bl, pct: sum - a } : bl,
        ),
      );
    }
    function up() {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
    }
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  }

  // кумулятивные границы (в %) для позиций сплиттеров
  let cum = 0;
  const bounds = blocks.slice(0, -1).map((bl) => (cum += bl.pct));

  return (
    <div
      className="relative mx-auto select-none overflow-hidden border border-[var(--line-strong)] bg-[var(--canvas)]"
      style={{ width: boxW, height: boxH, display: "flex", flexDirection: vertical ? "column" : "row" }}
    >
      {blocks.map((bl) => (
        <div
          key={bl.kind}
          className={`flex items-center justify-center overflow-hidden border text-center text-[10px] leading-tight ${META[bl.kind].cls}`}
          style={{ flexBasis: `${bl.pct}%`, flexGrow: 0, flexShrink: 0 }}
        >
          <span className="px-0.5">
            {META[bl.kind].label}
            <br />
            {bl.pct}%
          </span>
        </div>
      ))}
      {bounds.map((b, i) => (
        <div
          key={i}
          onPointerDown={(e) => onDown(i, e)}
          className="absolute bg-[var(--line-strong)] hover:bg-[var(--primary)]"
          style={
            vertical
              ? { left: 0, right: 0, top: `${b}%`, height: 7, transform: "translateY(-50%)", cursor: "row-resize" }
              : { top: 0, bottom: 0, left: `${b}%`, width: 7, transform: "translateX(-50%)", cursor: "col-resize" }
          }
        />
      ))}
    </div>
  );
}
