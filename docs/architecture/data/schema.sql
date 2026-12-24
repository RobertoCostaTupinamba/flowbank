-- FlowBank: esquema de referência do PostgreSQL 18.
-- Vira a primeira migração. Executado pelo papel flowbank_owner;
-- api e worker conectam como flowbank_app, criado antes deste script.
--
-- Dinheiro: BIGINT em centavos de real. Nenhuma coluna usa float, numeric ou money.
-- Sinal nos lançamentos: positivo aumenta o saldo da conta, negativo diminui.

-- ---------------------------------------------------------------- identidade

CREATE TABLE users (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  email         text NOT NULL UNIQUE CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
  display_name  text NOT NULL CHECK (length(display_name) BETWEEN 1 AND 80),
  password_hash text NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
  token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),  -- SHA-256 do token; o token não é gravado
  user_id    uuid NOT NULL REFERENCES users,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

-- -------------------------------------------------------------------- ledger

CREATE TABLE accounts (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  kind          text NOT NULL DEFAULT 'wallet' CHECK (kind IN ('wallet', 'simulated_funding')),
  user_id       uuid REFERENCES users,
  name          text CHECK (length(name) BETWEEN 1 AND 50),
  balance_cents bigint NOT NULL DEFAULT 0,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT account_shape CHECK (
    (kind = 'wallet' AND user_id IS NOT NULL AND name IS NOT NULL) OR
    (kind = 'simulated_funding' AND user_id IS NULL AND name IS NULL)),
  CONSTRAINT wallet_not_negative CHECK (kind <> 'wallet' OR balance_cents >= 0),
  -- 2^53 - 1: maior inteiro que o JavaScript representa sem perda.
  CONSTRAINT balance_js_safe CHECK (balance_cents BETWEEN -9007199254740991 AND 9007199254740991)
);
CREATE INDEX accounts_user ON accounts (user_id);
CREATE UNIQUE INDEX accounts_single_funding ON accounts (kind) WHERE kind = 'simulated_funding';

-- Contrapartida de todos os depósitos simulados. Seu saldo é negativo por definição.
INSERT INTO accounts (id, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'simulated_funding');

CREATE TABLE transactions (
  id                      uuid PRIMARY KEY DEFAULT uuidv7(),
  type                    text NOT NULL CHECK (type IN ('deposit', 'transfer', 'reversal')),
  status                  text NOT NULL CHECK (status IN ('completed', 'rejected')),
  rejection_code          text CHECK (rejection_code IN ('insufficient_funds')),
  source_account_id       uuid NOT NULL REFERENCES accounts,
  destination_account_id  uuid NOT NULL REFERENCES accounts,
  amount_cents            bigint NOT NULL CHECK (amount_cents BETWEEN 1 AND 100000000),
  description             text CHECK (length(description) BETWEEN 1 AND 140),
  reverses_transaction_id uuid REFERENCES transactions,
  initiated_by            uuid NOT NULL REFERENCES users,
  idempotency_key         uuid NOT NULL,
  request_hash            bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  trace_id                text NOT NULL CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  created_at              timestamptz NOT NULL DEFAULT clock_timestamp(),
  CONSTRAINT different_accounts CHECK (source_account_id <> destination_account_id),
  CONSTRAINT rejection_has_code CHECK ((status = 'rejected') = (rejection_code IS NOT NULL)),
  CONSTRAINT reversal_has_original CHECK ((type = 'reversal') = (reverses_transaction_id IS NOT NULL)),
  CONSTRAINT idempotency UNIQUE (initiated_by, idempotency_key)
);
-- Um estorno rejeitado por falta de saldo pode ser tentado de novo; concluído, só um.
CREATE UNIQUE INDEX transactions_single_reversal ON transactions (reverses_transaction_id) WHERE status = 'completed';
CREATE INDEX transactions_source ON transactions (source_account_id, id DESC);
CREATE INDEX transactions_destination ON transactions (destination_account_id, id DESC);

CREATE TABLE ledger_entries (
  -- Gerado com a conta travada: dentro de uma conta, a ordem do id é a ordem dos lançamentos.
  id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  transaction_id      uuid NOT NULL REFERENCES transactions,
  account_id          uuid NOT NULL REFERENCES accounts,
  amount_cents        bigint NOT NULL CHECK (amount_cents <> 0),
  balance_after_cents bigint NOT NULL,  -- preenchido pelo gatilho
  UNIQUE (transaction_id, account_id)
);
CREATE INDEX ledger_entries_account ON ledger_entries (account_id, id DESC);

-- O lançamento é o único caminho para mudar saldo: flowbank_app não tem UPDATE em balance_cents.
CREATE FUNCTION apply_entry() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE accounts SET balance_cents = balance_cents + NEW.amount_cents
   WHERE id = NEW.account_id
  RETURNING balance_cents INTO NEW.balance_after_cents;
  RETURN NEW;
END $$;
CREATE TRIGGER apply_entry BEFORE INSERT ON ledger_entries
  FOR EACH ROW EXECUTE FUNCTION apply_entry();

-- Conferido no COMMIT. Vale para qualquer código que escreva nas duas tabelas.
CREATE FUNCTION check_transaction() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  t        transactions;
  original transactions;
  total    int;
  matching int;
  src      accounts;
  dst      accounts;
BEGIN
  IF TG_TABLE_NAME = 'transactions' THEN
    t := NEW;
  ELSE
    SELECT * INTO t FROM transactions WHERE id = NEW.transaction_id;
  END IF;

  SELECT count(*),
         count(*) FILTER (WHERE (account_id = t.source_account_id      AND amount_cents = -t.amount_cents)
                             OR (account_id = t.destination_account_id AND amount_cents =  t.amount_cents))
    INTO total, matching
    FROM ledger_entries WHERE transaction_id = t.id;
  IF t.status = 'completed' AND (total <> 2 OR matching <> 2) THEN
    RAISE EXCEPTION 'transaction % is not balanced', t.id USING ERRCODE = 'integrity_constraint_violation';
  ELSIF t.status = 'rejected' AND total <> 0 THEN
    RAISE EXCEPTION 'rejected transaction % has entries', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;

  SELECT * INTO src FROM accounts WHERE id = t.source_account_id;
  SELECT * INTO dst FROM accounts WHERE id = t.destination_account_id;
  IF dst.kind <> 'wallet' OR src.kind <> (CASE t.type WHEN 'deposit' THEN 'simulated_funding' ELSE 'wallet' END) THEN
    RAISE EXCEPTION 'transaction % uses the wrong kind of account', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;

  -- Quem pede é o dono da carteira que paga; no depósito, o da carteira que recebe.
  IF t.initiated_by <> (CASE t.type WHEN 'deposit' THEN dst.user_id ELSE src.user_id END) THEN
    RAISE EXCEPTION 'transaction % was not initiated by the wallet owner', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;

  IF t.type = 'reversal' THEN
    SELECT * INTO original FROM transactions WHERE id = t.reverses_transaction_id;
    IF (original.type, original.status, original.amount_cents, original.source_account_id, original.destination_account_id)
       IS DISTINCT FROM
       ('transfer', 'completed', t.amount_cents, t.destination_account_id, t.source_account_id) THEN
      RAISE EXCEPTION 'reversal % does not mirror its original', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
  END IF;
  RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER check_transaction AFTER INSERT ON transactions
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transaction();
CREATE CONSTRAINT TRIGGER check_transaction AFTER INSERT ON ledger_entries
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transaction();

-- Histórico financeiro só recebe INSERT, inclusive quando quem escreve é o dono das tabelas.
CREATE FUNCTION forbid_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END $$;
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON transactions
  FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON ledger_entries
  FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();

-- ------------------------------------------------------- eventos e notificações

CREATE TABLE outbox_events (
  id              uuid PRIMARY KEY DEFAULT uuidv7(),
  type            text NOT NULL CHECK (type IN ('transfer.completed.v1', 'reversal.completed.v1')),
  transaction_id  uuid NOT NULL REFERENCES transactions,
  data            jsonb NOT NULL,
  traceparent     text,  -- contexto W3C, liga o trace do worker ao da requisição
  occurred_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'dead')),
  attempts        int NOT NULL DEFAULT 0,  -- contada ao reservar o evento, antes de entregar
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  last_error      text,
  delivered_at    timestamptz,
  UNIQUE (transaction_id, type)
);
CREATE INDEX outbox_pending ON outbox_events (next_attempt_at) WHERE status = 'pending';

CREATE TABLE notifications (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id        uuid NOT NULL REFERENCES users,
  event_id       uuid NOT NULL,
  kind           text NOT NULL CHECK (kind IN ('transfer_received', 'transfer_refunded')),
  transaction_id uuid NOT NULL REFERENCES transactions,
  created_at     timestamptz NOT NULL DEFAULT now(),
  read_at        timestamptz,
  UNIQUE (event_id, user_id)  -- evento entregue duas vezes não duplica a notificação
);
CREATE INDEX notifications_user ON notifications (user_id, id DESC);
CREATE INDEX notifications_unread ON notifications (user_id) WHERE read_at IS NULL;

-- -------------------------------------------------------------- reconciliação

CREATE TABLE reconciliation_runs (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  started_at    timestamptz NOT NULL,
  finished_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
  finding_count int NOT NULL CHECK (finding_count >= 0)
);

CREATE TABLE reconciliation_findings (
  run_id         uuid NOT NULL REFERENCES reconciliation_runs,
  check_name     text NOT NULL,
  account_id     uuid,
  transaction_id uuid,
  expected       bigint,
  actual         bigint
);
CREATE INDEX reconciliation_findings_run ON reconciliation_findings (run_id);

-- ----------------------------------------------------------------- permissões

REVOKE ALL ON ALL TABLES IN SCHEMA public FROM flowbank_app;
GRANT USAGE ON SCHEMA public TO flowbank_app;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO flowbank_app;
GRANT INSERT ON users, notifications, reconciliation_runs, reconciliation_findings TO flowbank_app;
-- Sem id nem created_at: a aplicação não escolhe a data de uma transação.
GRANT INSERT (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, description,
              reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id) ON transactions TO flowbank_app;
GRANT INSERT, DELETE ON sessions TO flowbank_app;
GRANT INSERT (user_id, name) ON accounts TO flowbank_app;
-- SELECT ... FOR UPDATE exige UPDATE em ao menos uma coluna; name não afeta dinheiro.
GRANT UPDATE (name) ON accounts TO flowbank_app;
GRANT INSERT (transaction_id, account_id, amount_cents) ON ledger_entries TO flowbank_app;
GRANT INSERT (type, transaction_id, data, traceparent) ON outbox_events TO flowbank_app;
GRANT UPDATE (status, attempts, next_attempt_at, last_error, delivered_at) ON outbox_events TO flowbank_app;
GRANT UPDATE (read_at) ON notifications TO flowbank_app;
