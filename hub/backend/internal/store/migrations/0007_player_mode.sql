-- spec_7.2 §3.1: режим раздачи плеера.
--   push (дефолт) — hub сам ходит на плеер (spec_6 §8), прежнее поведение;
--   pull          — плеер за NAT сам забирает план (GET /plan) и медиа.
-- Существующие плееры остаются push (обратная совместимость).
ALTER TABLE players ADD COLUMN mode TEXT NOT NULL DEFAULT 'push';
