-- FlowBank: esquema do provedor fictício, em SQLite. PRAGMA foreign_keys = ON; journal_mode = WAL.

CREATE TABLE payer_accounts (  -- origem controlada: contas fictícias com saldo finito
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  balance_cents INTEGER NOT NULL CHECK (typeof(balance_cents) = 'integer' AND balance_cents >= 0)
) STRICT;

CREATE TABLE charges (
  id               TEXT PRIMARY KEY,
  reference        TEXT NOT NULL UNIQUE,  -- id do depósito no core: repetir o pedido devolve a mesma cobrança
  page_token_hash  BLOB NOT NULL UNIQUE,  -- SHA-256 do token no endereço da página de pagamento
  amount_cents     INTEGER NOT NULL CHECK (amount_cents BETWEEN 1 AND 1000000),
  status           TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'paid', 'declined', 'expired', 'returned')),
  payer_account_id TEXT REFERENCES payer_accounts,
  created_at       TEXT NOT NULL,
  expires_at       TEXT NOT NULL,
  settled_at       TEXT,
  CHECK ((status IN ('paid', 'returned')) = (payer_account_id IS NOT NULL))
) STRICT;

CREATE TABLE webhook_deliveries (  -- gravada junto com a mudança da cobrança
  id              TEXT PRIMARY KEY,  -- vai no cabeçalho webhook-id e não muda nas repetições
  charge_id       TEXT NOT NULL REFERENCES charges,
  body            TEXT NOT NULL,
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TEXT NOT NULL,
  delivered_at    TEXT,
  last_error      TEXT
) STRICT;
