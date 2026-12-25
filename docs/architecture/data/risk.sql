-- FlowBank: esquema do serviço risk, em SQLite. Pode ser apagado: é refeito relendo os eventos.

CREATE TABLE seen_events (event_id TEXT PRIMARY KEY) STRICT;  -- evento repetido não conta duas vezes

CREATE TABLE movements (
  transaction_id      TEXT PRIMARY KEY,
  type                TEXT NOT NULL,
  status              TEXT NOT NULL,
  source_user_id      TEXT,
  destination_user_id TEXT,
  amount_cents        INTEGER NOT NULL,
  occurred_at         TEXT NOT NULL  -- hora do fato, não da chegada: eventos atrasados caem na janela certa
) STRICT;
CREATE INDEX movements_out ON movements (source_user_id, occurred_at);
CREATE INDEX movements_in  ON movements (destination_user_id, occurred_at);

CREATE TABLE signals (  -- falhas de código, senha trocada, aprovações e consultas de administrador
  event_id    TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL,  -- de quem se suspeita: em consulta e aprovação, o administrador
  kind        TEXT NOT NULL,
  occurred_at TEXT NOT NULL
) STRICT;
CREATE INDEX signals_user ON signals (user_id, kind, occurred_at);

CREATE TABLE alerts (
  id           TEXT PRIMARY KEY,  -- UUID v5 de regra, pessoa e dia
  rule         TEXT NOT NULL,
  user_id      TEXT NOT NULL,
  day          TEXT NOT NULL,     -- dia, em America/Sao_Paulo, do fato que completou a condição
  raised_at    TEXT NOT NULL,
  published_at TEXT,
  UNIQUE (rule, user_id, day)
) STRICT;

CREATE TABLE dead_messages (  -- o risk não alcança o banco do core: guarda e conta as suas
  event_id    TEXT PRIMARY KEY,
  payload     TEXT NOT NULL,
  last_error  TEXT,
  created_at  TEXT NOT NULL,
  replayed_at TEXT
) STRICT;
