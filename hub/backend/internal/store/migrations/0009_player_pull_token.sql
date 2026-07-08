-- spec_7.9 §3.1 — per-player pull-токен: секрет, которым pull-плеер
-- аутентифицируется к hub (GET /plan, POST /report) и файл-серверу (/media).
-- Это тот же --hub-token, что плеер шлёт bearer'ом (7.4/7.7). Генерируется при
-- создании плеера; ротация через POST /api/players/{id}/rotate-token.
ALTER TABLE players ADD COLUMN pull_token TEXT NOT NULL DEFAULT '';
