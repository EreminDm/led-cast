import type { Composition, RendererMessage, Size, WsEnvelope } from "./types";

// Обработчики команд Server → Renderer (§6.2). Неиспользуемые в текущем
// milestone команды просто логируются.
export interface CommandHandlers {
  setComposition(comp: Composition): void;
  reloadZone?(zoneId: string): void;
  setZonePlaylist?(payload: unknown): void;
  preload?(payload: unknown): void;
  swapZone?(payload: unknown): void;
  showLayer?(payload: unknown): void;
  hideLayer?(payload: unknown): void;
  patchLayer?(payload: unknown): void;
  // Состояние лицензии (spec_17 §8.2) — не команда композиции, но приходит
  // тем же каналом: зоны это отдельные iframe со своим контекстом, и достучаться
  // до них из модуля main-фрейма нельзя.
  license?(payload: unknown): void;
}

export interface WsClientOptions {
  rendererVersion: string;
  canvas: Size;
  heartbeatMs?: number;
  handlers: CommandHandlers;
}

// WsClient — соединение renderer ↔ backend (§6.2).
// При reconnect всегда шлёт hello → получает полное состояние (§12).
export class WsClient {
  private url: string;
  private opts: WsClientOptions;
  private ws: WebSocket | null = null;
  private heartbeatTimer: number | null = null;
  private reconnectTimer: number | null = null;
  private backoffMs = 500;
  private closedByUser = false;

  constructor(opts: WsClientOptions) {
    this.opts = opts;
    const proto = location.protocol === "https:" ? "wss" : "ws";
    this.url = `${proto}://${location.host}/ws`;
  }

  connect(): void {
    this.closedByUser = false;
    this.open();
  }

  close(): void {
    this.closedByUser = true;
    this.clearTimers();
    this.ws?.close();
    this.ws = null;
  }

  private open(): void {
    const ws = new WebSocket(this.url);
    this.ws = ws;

    ws.onopen = () => {
      console.info("[ledcast] ws open");
      this.backoffMs = 500;
      this.send({
        type: "hello",
        target: null,
        payload: { rendererVersion: this.opts.rendererVersion, canvas: this.opts.canvas },
      });
      this.startHeartbeat();
    };

    ws.onmessage = (ev) => this.dispatch(ev.data);

    ws.onclose = () => {
      console.warn("[ledcast] ws closed");
      this.stopHeartbeat();
      if (!this.closedByUser) this.scheduleReconnect();
    };

    ws.onerror = () => {
      // onclose последует за onerror — реконнект там.
      this.ws?.close();
    };
  }

  private dispatch(raw: unknown): void {
    if (typeof raw !== "string") return;
    let env: WsEnvelope;
    try {
      env = JSON.parse(raw);
    } catch {
      console.warn("[ledcast] ws bad json");
      return;
    }
    const h = this.opts.handlers;
    const p = env.payload as any;
    switch (env.type) {
      case "setComposition":
        h.setComposition(p as Composition);
        break;
      case "reloadZone":
        h.reloadZone?.(p?.zoneId);
        break;
      case "setZonePlaylist":
        h.setZonePlaylist?.(p);
        break;
      case "preload":
        h.preload?.(p);
        break;
      case "swapZone":
        h.swapZone?.(p);
        break;
      case "showLayer":
        h.showLayer?.(p);
        break;
      case "hideLayer":
        h.hideLayer?.(p);
        break;
      case "patchLayer":
        h.patchLayer?.(p);
        break;
      // Состояние лицензии (spec_17 §8.2). Приходит по тому же каналу, что и
      // команды композиции: зоны — отдельные iframe со своим контекстом, и
      // достучаться до них из модуля main-фрейма нельзя.
      case "license":
        h.license?.(p);
        break;
      default:
        console.warn("[ledcast] ws unknown command", env.type);
    }
  }

  send(msg: RendererMessage): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(msg));
    }
  }

  private startHeartbeat(): void {
    const interval = this.opts.heartbeatMs ?? 3000;
    this.stopHeartbeat();
    this.heartbeatTimer = window.setInterval(() => {
      this.send({ type: "heartbeat", target: null, payload: { ts: Date.now() } });
    }, interval);
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer !== null) return;
    const delay = this.backoffMs;
    console.info(`[ledcast] ws reconnect in ${delay}ms`);
    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null;
      this.backoffMs = Math.min(this.backoffMs * 2, 8000); // экспоненциальный бэкофф до 8с
      this.open();
    }, delay);
  }

  private clearTimers(): void {
    this.stopHeartbeat();
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }
}
