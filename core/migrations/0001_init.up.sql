-- FlowBank: esquema de referência do serviço core, PostgreSQL 18.
-- Vira a primeira migração. Executado por core_owner. Os papéis abaixo são criados antes:
--   core_api (clientes), core_admin (administradores), core_worker (tarefas), core_auditor (só leitura).
--
-- Dinheiro: BIGINT em centavos de real. Nenhuma coluna usa float, numeric ou money.
-- Sinal nos lançamentos: positivo aumenta o saldo da conta, negativo diminui.
-- Dentro de um gatilho SECURITY DEFINER, current_user é core_owner e session_user é quem conectou.

-- ---------------------------------------------------------------- identidade

CREATE TABLE users (
  id                uuid PRIMARY KEY DEFAULT uuidv7(),
  role              text NOT NULL DEFAULT 'customer' CHECK (role IN ('customer', 'admin')),  -- 'admin' só pelo terminal
  email             text NOT NULL UNIQUE CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
  display_name      text NOT NULL CHECK (length(display_name) BETWEEN 1 AND 80),
  password_hash     text NOT NULL,
  daily_limit_cents bigint NOT NULL DEFAULT 500000 CHECK (daily_limit_cents BETWEEN 0 AND 100000000),
  browser_epoch     int NOT NULL DEFAULT 0,  -- sobe quando as outras sessões caem; invalida os cookies de navegador conhecido
  created_at        timestamptz NOT NULL DEFAULT now(),
  disabled_at       timestamptz CHECK (disabled_at IS NULL OR role = 'admin')  -- administrador removido; só por remove_admin
);

CREATE TABLE sessions (
  token_hash     bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),  -- SHA-256 do token; o token não é gravado
  user_id        uuid NOT NULL REFERENCES users,
  audience       text NOT NULL CHECK (audience IN ('app', 'admin')),
  stage          text NOT NULL CHECK (stage IN ('password', 'full')),  -- 'password': falta o segundo fator
  strong_auth_at timestamptz,  -- último código do aplicativo aceito nesta sessão; código de recuperação não conta
  created_at     timestamptz NOT NULL DEFAULT now(),
  last_seen_at   timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE second_factors (
  user_id            uuid PRIMARY KEY REFERENCES users,
  secret_ciphertext  bytea,        -- o que vale; AES-256-GCM, a chave não fica no banco
  confirmed_at       timestamptz,  -- quando foi ligado ou trocado; o teto de R$ 1.000,00 vale por mais 24 horas
  pending_ciphertext bytea,        -- o que ainda não recebeu um código correto; pedir de novo o substitui
  pending_expires_at timestamptz,  -- 10 minutos depois de pedido; vencido, é como se não existisse
  last_used_step     bigint NOT NULL DEFAULT 0,  -- do segredo que vale: um código só serve uma vez, o passo tem de crescer
  CHECK ((secret_ciphertext IS NULL) = (confirmed_at IS NULL)),
  CHECK ((pending_ciphertext IS NULL) = (pending_expires_at IS NULL)),
  CHECK (secret_ciphertext IS NOT NULL OR pending_ciphertext IS NOT NULL)
);

CREATE TABLE recovery_codes (
  user_id   uuid NOT NULL REFERENCES users,
  code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
  used_at   timestamptz,
  PRIMARY KEY (user_id, code_hash)
);

-- Contadores de tentativas de login, código e cadastro, comuns a todas as réplicas.
CREATE TABLE auth_counters (
  audience          text NOT NULL CHECK (audience IN ('app', 'admin')),  -- um processo não zera os contadores do outro
  bucket            text NOT NULL,
  window_started_at timestamptz NOT NULL DEFAULT now(),
  failures          int NOT NULL DEFAULT 1,
  PRIMARY KEY (audience, bucket)
);

-- -------------------------------------------------------------------- ledger

CREATE TABLE accounts (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  kind          text NOT NULL DEFAULT 'wallet' CHECK (kind IN ('wallet', 'provider_settlement')),
  user_id       uuid REFERENCES users,
  name          text CHECK (length(name) BETWEEN 1 AND 50),
  balance_cents bigint NOT NULL DEFAULT 0,
  frozen_at     timestamptz,  -- só muda por admin_actions
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT account_shape CHECK (
    (kind = 'wallet' AND user_id IS NOT NULL AND name IS NOT NULL) OR
    (kind = 'provider_settlement' AND user_id IS NULL AND name IS NULL AND frozen_at IS NULL)),
  CONSTRAINT wallet_not_negative CHECK (kind <> 'wallet' OR balance_cents >= 0),
  -- 2^53 - 1: maior inteiro que o JavaScript representa sem perda.
  CONSTRAINT balance_js_safe CHECK (balance_cents BETWEEN -9007199254740991 AND 9007199254740991)
);
CREATE INDEX accounts_user ON accounts (user_id);
CREATE UNIQUE INDEX accounts_single_settlement ON accounts (kind) WHERE kind = 'provider_settlement';

-- Contrapartida dos depósitos. Seu saldo negativo é o total recebido do provedor.
INSERT INTO accounts (id, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'provider_settlement');

CREATE TABLE deposits (
  id                    uuid PRIMARY KEY DEFAULT uuidv7(),  -- é também a referência enviada ao provedor
  user_id               uuid NOT NULL REFERENCES users,
  wallet_id             uuid NOT NULL REFERENCES accounts,
  amount_cents          bigint NOT NULL CHECK (amount_cents BETWEEN 1 AND 1000000),
  status                text NOT NULL DEFAULT 'requested' CHECK (status IN
                          ('requested', 'awaiting_payment', 'credited', 'declined', 'expired', 'under_review', 'closed')),
  provider_charge_id    text UNIQUE,
  payment_url           text,
  provider_amount_cents bigint,  -- valor informado pelo provedor, quando diverge
  idempotency_key       uuid NOT NULL,
  request_hash          bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  trace_id              text NOT NULL CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  attempts              int NOT NULL DEFAULT 0,
  next_check_at         timestamptz NOT NULL DEFAULT now(),
  business_day          date NOT NULL DEFAULT (now() AT TIME ZONE 'America/Sao_Paulo')::date,
  created_at            timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at            timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (user_id, idempotency_key)
);
CREATE INDEX deposits_to_check ON deposits (next_check_at) WHERE status IN ('requested', 'awaiting_payment');

CREATE TABLE transactions (
  id                      uuid PRIMARY KEY DEFAULT uuidv7(),
  type                    text NOT NULL CHECK (type IN ('deposit', 'transfer', 'reversal')),
  status                  text NOT NULL CHECK (status IN ('completed', 'rejected')),
  rejection_code          text CHECK (rejection_code IN ('insufficient_funds', 'daily_limit_exceeded', 'wallet_frozen')),
  source_account_id       uuid NOT NULL REFERENCES accounts,
  destination_account_id  uuid NOT NULL REFERENCES accounts,
  amount_cents            bigint NOT NULL CHECK (amount_cents BETWEEN 1 AND 100000000),
  description             text CHECK (length(description) BETWEEN 1 AND 140),
  deposit_id              uuid UNIQUE REFERENCES deposits,
  reverses_transaction_id uuid UNIQUE REFERENCES transactions,
  initiated_by            uuid NOT NULL REFERENCES users,
  idempotency_key         uuid NOT NULL,  -- em depósito e estorno, o id do pedido
  request_hash            bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  trace_id                text NOT NULL CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  -- Dia do limite. now() não muda durante a transação do banco: o mesmo dia vale na leitura e na gravação.
  business_day            date NOT NULL DEFAULT (now() AT TIME ZONE 'America/Sao_Paulo')::date,
  created_at              timestamptz NOT NULL DEFAULT clock_timestamp(),
  CONSTRAINT different_accounts CHECK (source_account_id <> destination_account_id),
  CONSTRAINT rejection_has_code CHECK ((status = 'rejected') = (rejection_code IS NOT NULL)),
  CONSTRAINT only_transfers_are_rejected CHECK (status = 'completed' OR type = 'transfer'),
  CONSTRAINT deposit_has_request CHECK ((type = 'deposit') = (deposit_id IS NOT NULL)),
  CONSTRAINT reversal_has_original CHECK ((type = 'reversal') = (reverses_transaction_id IS NOT NULL)),
  -- Com o tipo: sem ele, uma transferência poderia ocupar a chave do crédito de um depósito.
  CONSTRAINT idempotency UNIQUE (initiated_by, type, idempotency_key)
);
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

-- Quanto cada pessoa já movimentou no dia, em America/Sao_Paulo.
CREATE TABLE daily_usage (
  user_id    uuid NOT NULL REFERENCES users,
  day        date NOT NULL,
  kind       text NOT NULL CHECK (kind IN ('transfer', 'deposit')),
  used_cents bigint NOT NULL DEFAULT 0 CHECK (used_cents >= 0),
  PRIMARY KEY (user_id, day, kind)
);

-- ------------------------------------------------------- estorno e atos de admin

CREATE TABLE reversal_requests (
  id                 uuid PRIMARY KEY DEFAULT uuidv7(),
  transaction_id     uuid NOT NULL REFERENCES transactions,
  requested_by       uuid NOT NULL REFERENCES users,
  reason             text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  amount_cents       bigint NOT NULL,      -- preenchido pelo gatilho
  required_approvals int NOT NULL,         -- preenchido pelo gatilho: 2 acima de R$ 1.000,00
  status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'expired')),
  denied_by          uuid REFERENCES users,
  denial_reason      text CHECK (length(denial_reason) BETWEEN 1 AND 500),
  idempotency_key    uuid NOT NULL,
  request_hash       bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  trace_id           text NOT NULL CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  created_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
  decided_at         timestamptz,
  UNIQUE (requested_by, idempotency_key),
  CHECK (num_nonnulls(denied_by, denial_reason) = CASE status WHEN 'denied' THEN 2 ELSE 0 END)
);
-- Um pedido por transferência. Só um pedido vencido pode ser refeito.
CREATE UNIQUE INDEX reversal_requests_single ON reversal_requests (transaction_id) WHERE status <> 'expired';

CREATE TABLE reversal_approvals (
  request_id  uuid NOT NULL REFERENCES reversal_requests,
  admin_id    uuid NOT NULL REFERENCES users,
  approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id, admin_id)  -- a segunda aprovação é sempre de outra pessoa
);

-- Todo ato de administrador é uma linha aqui, e o gatilho aplica o efeito.
-- core_admin não tem permissão para mudar carteira, limite ou segundo fator de outro modo.
CREATE TABLE admin_actions (
  id                uuid PRIMARY KEY DEFAULT uuidv7(),
  kind              text NOT NULL CHECK (kind IN ('freeze_wallet', 'lower_limit', 'revoke_sessions', 'close_deposit',
                                                  'unfreeze_wallet', 'raise_limit', 'reset_second_factor')),
  target_user_id    uuid REFERENCES users,
  target_wallet_id  uuid REFERENCES accounts,
  target_deposit_id uuid REFERENCES deposits,
  new_limit_cents   bigint CHECK (new_limit_cents BETWEEN 0 AND 100000000),
  reason            text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  status            text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'denied', 'cancelled', 'expired')),
  requested_by      uuid NOT NULL REFERENCES users,
  requested_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
  decided_by        uuid REFERENCES users,
  decided_at        timestamptz,
  trace_id          text NOT NULL CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  CONSTRAINT action_target CHECK (num_nonnulls(target_user_id, target_wallet_id, target_deposit_id) = 1 AND CASE
    WHEN kind IN ('freeze_wallet', 'unfreeze_wallet') THEN target_wallet_id IS NOT NULL
    WHEN kind = 'close_deposit' THEN target_deposit_id IS NOT NULL
    ELSE target_user_id IS NOT NULL END),
  CONSTRAINT limit_has_value CHECK ((kind IN ('lower_limit', 'raise_limit')) = (new_limit_cents IS NOT NULL)),
  CONSTRAINT second_person CHECK (status <> 'applied' OR kind IN ('freeze_wallet', 'lower_limit', 'revoke_sessions', 'close_deposit')
                                  OR (decided_by IS NOT NULL AND decided_by <> requested_by))
);
-- Um pedido em aberto por alvo e tipo: um segundo, esquecido, não pode desfazer uma proteção mais nova.
CREATE UNIQUE INDEX admin_actions_single ON admin_actions (kind, coalesce(target_user_id, target_wallet_id, target_deposit_id))
  WHERE status = 'pending';

-- ------------------------------------------------------- mensagens e avisos

CREATE TABLE outbox_events (
  id           uuid PRIMARY KEY DEFAULT uuidv7(),
  seq          bigint UNIQUE,  -- sem lacunas; atribuído na publicação, por um só publicador
  type         text NOT NULL,
  -- No texto, que é o que sai: um número curto aqui pode ter mil vezes mais algarismos lá. 16 KiB também limitam os
  -- níveis de aninhamento, que o Go recusa acima de 10.000. Um evento que não sai para a fila de todos.
  data         jsonb NOT NULL CHECK (octet_length(data::text) <= 16384),
  trace_id     text CHECK (trace_id ~ '^[0-9a-f]{32}$'),
  occurred_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
  published_at timestamptz
);
CREATE INDEX outbox_subject ON outbox_events ((data->>'id'));
CREATE INDEX outbox_unpublished ON outbox_events (seq) WHERE published_at IS NULL;
CREATE INDEX outbox_unnumbered ON outbox_events (id) WHERE seq IS NULL;  -- numerar custa o mesmo com qualquer fila

-- Webhook recebido: gravado antes de responder ao provedor, processado depois.
CREATE TABLE webhook_inbox (
  webhook_id      text PRIMARY KEY,  -- o mesmo aviso repetido não entra duas vezes
  body            bytea NOT NULL,    -- bytes exatos: a assinatura é conferida de novo ao processar
  signed_at       timestamptz NOT NULL,
  signature       text NOT NULL,
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processed', 'dead')),
  attempts        int NOT NULL DEFAULT 0,  -- contada ao reservar, antes de processar
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  last_error      text,
  received_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_inbox_pending ON webhook_inbox (next_attempt_at) WHERE status = 'pending';

CREATE TABLE notifications (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id        uuid NOT NULL REFERENCES users,
  event_id       uuid NOT NULL,
  kind           text NOT NULL CHECK (kind IN ('transfer_received', 'deposit_credited', 'deposit_failed', 'reversal_requested',
                                               'reversal_approved', 'reversal_denied', 'reversal_expired', 'wallet_frozen',
                                               'wallet_unfrozen', 'limit_changed', 'security_changed')),
  transaction_id uuid REFERENCES transactions,
  created_at     timestamptz NOT NULL DEFAULT now(),
  read_at        timestamptz,
  UNIQUE (event_id, user_id)  -- evento entregue duas vezes não duplica a notificação
);
CREATE INDEX notifications_user ON notifications (user_id, id DESC);

CREATE TABLE risk_alerts (
  id              uuid PRIMARY KEY,  -- vem do serviço risk; repetido não duplica
  rule            text NOT NULL CHECK (length(rule) BETWEEN 1 AND 50),
  subject_user_id uuid NOT NULL REFERENCES users,
  transaction_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(transaction_ids) <= 100),  -- com folga no limite do evento de conclusão
  detected_at     timestamptz NOT NULL,
  status          text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'dismissed', 'confirmed')),
  resolved_by     uuid REFERENCES users,
  resolution      text CHECK (length(resolution) BETWEEN 1 AND 500),
  resolved_at     timestamptz,
  CHECK ((status = 'open') = (resolved_by IS NULL)),
  CHECK ((status = 'open') = (resolution IS NULL)),
  CONSTRAINT not_own_alert CHECK (resolved_by <> subject_user_id)
);

-- Prova assinada pelo serviço audit, guardada por quem é auditado.
CREATE TABLE audit_checkpoints (
  position    bigint NOT NULL,
  signed_at   timestamptz NOT NULL,  -- faz parte da chave: sem eventos novos, a posição se repete e a hora não
  head_hash   bytea NOT NULL CHECK (octet_length(head_hash) = 32),
  signature   bytea NOT NULL CHECK (octet_length(signature) = 64),  -- bytes assinados: auditoria-e-risco.md
  received_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (position, signed_at)
);

CREATE TABLE dead_messages (
  event_id   uuid NOT NULL,
  consumer   text NOT NULL,
  payload    text NOT NULL,
  last_error text,
  created_at timestamptz NOT NULL DEFAULT now(),
  replayed_at timestamptz,
  PRIMARY KEY (event_id, consumer)
);

-- -------------------------------------------------------------- reconciliação

CREATE TABLE reconciliation_runs (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  started_at    timestamptz NOT NULL,
  finished_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
  finding_count int NOT NULL CHECK (finding_count >= 0)
);

CREATE TABLE reconciliation_findings (
  run_id     uuid NOT NULL REFERENCES reconciliation_runs,
  check_name text NOT NULL,
  subject_id uuid,
  expected   bigint,
  actual     bigint
);
CREATE INDEX reconciliation_findings_run ON reconciliation_findings (run_id);

-- ------------------------------------------------------------- regras: eventos

-- O evento nasce do próprio registro. Nenhum código da aplicação pode esquecê-lo nem inventá-lo.
CREATE FUNCTION emit_event() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE r jsonb := to_jsonb(NEW) - ARRAY['request_hash', 'idempotency_key', 'payment_url', 'attempts', 'next_check_at', 'updated_at', 'trace_id'];
BEGIN
  -- Texto livre de cliente fica no core. O motivo escrito por administrador vai, porque é parte do ato.
  IF TG_TABLE_NAME = 'reversal_requests' THEN
    r := r - 'reason';
  ELSIF TG_TABLE_NAME = 'transactions' THEN
    r := (r - 'description') || jsonb_build_object(
      'source_user_id', (SELECT user_id FROM accounts WHERE id = NEW.source_account_id),
      'destination_user_id', (SELECT user_id FROM accounts WHERE id = NEW.destination_account_id));
  END IF;
  INSERT INTO outbox_events (type, data, trace_id) VALUES (TG_ARGV[0], r, to_jsonb(NEW)->>'trace_id');
  RETURN NULL;
END $$;
CREATE TRIGGER emit AFTER INSERT ON transactions FOR EACH ROW EXECUTE FUNCTION emit_event('core.transaction.recorded.v1');
CREATE TRIGGER emit_created AFTER INSERT ON deposits FOR EACH ROW EXECUTE FUNCTION emit_event('core.deposit.changed.v1');
CREATE TRIGGER emit_changed AFTER UPDATE ON deposits FOR EACH ROW WHEN (OLD.status <> NEW.status) EXECUTE FUNCTION emit_event('core.deposit.changed.v1');
CREATE TRIGGER emit_created AFTER INSERT ON reversal_requests FOR EACH ROW EXECUTE FUNCTION emit_event('core.reversal_request.changed.v1');
CREATE TRIGGER emit_changed AFTER UPDATE ON reversal_requests FOR EACH ROW WHEN (OLD.status <> NEW.status) EXECUTE FUNCTION emit_event('core.reversal_request.changed.v1');
CREATE TRIGGER emit AFTER INSERT ON reversal_approvals FOR EACH ROW EXECUTE FUNCTION emit_event('core.reversal_approval.recorded.v1');
CREATE TRIGGER emit AFTER INSERT OR UPDATE ON admin_actions FOR EACH ROW EXECUTE FUNCTION emit_event('core.admin_action.changed.v1');
CREATE TRIGGER emit AFTER UPDATE ON risk_alerts FOR EACH ROW EXECUTE FUNCTION emit_event('core.alert.resolved.v1');

-- Acesso, falhas e consultas de administrador não têm linha própria: entram por aqui.
-- actor é quem fez, nulo se não se sabe; subject é a conta atingida. O formato de details está em events.schema.json.
CREATE FUNCTION record_security_event(action text, actor uuid, subject uuid, details jsonb, trace text) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  INSERT INTO outbox_events (type, data, trace_id)
  VALUES ('core.security.recorded.v1',
          jsonb_build_object('action', action, 'actor_user_id', actor, 'subject_user_id', subject,
                             'process', session_user, 'details', details), trace)
$$;

-- ---------------------------------------------------------- regras: identidade

CREATE FUNCTION is_active_admin(who uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT EXISTS (SELECT FROM users WHERE id = who AND role = 'admin' AND disabled_at IS NULL)
$$;

-- core_admin não lê senha de cliente: só recebe o hash por aqui, e só de administrador ativo.
CREATE FUNCTION admin_credentials(address text) RETURNS TABLE (id uuid, password_hash text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT u.id, u.password_hash FROM users u WHERE u.email = address AND u.role = 'admin' AND u.disabled_at IS NULL
$$;

-- core_admin não enxerga o segundo fator de clientes; precisa só saber se existe.
CREATE FUNCTION has_second_factor(who uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT EXISTS (SELECT FROM second_factors WHERE user_id = who AND confirmed_at IS NOT NULL)
$$;

-- Saída de um administrador, pelo terminal. O que ele aprovou e ainda não se completou deixa de contar.
CREATE FUNCTION remove_admin(who uuid) RETURNS void
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE users SET disabled_at = clock_timestamp(), password_hash = '!' WHERE id = who AND role = 'admin' AND disabled_at IS NULL;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'no active administrator %', who USING ERRCODE = 'FB004';
  END IF;
  DELETE FROM sessions WHERE user_id = who;
  DELETE FROM second_factors WHERE user_id = who;
  DELETE FROM recovery_codes WHERE user_id = who;
  UPDATE admin_actions SET status = 'cancelled', decided_at = clock_timestamp() WHERE requested_by = who AND status = 'pending';
  PERFORM record_security_event('admin_removed', NULL, who, '{}', NULL);
END $$;

-- -------------------------------------------------------------- regras: dinheiro

-- O lançamento é o único caminho para mudar saldo: nenhum papel da aplicação tem UPDATE em balance_cents.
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

-- Soma ao uso do dia e recusa o que passar do limite. A linha travada enfileira operações da mesma pessoa,
-- mesmo saindo de carteiras diferentes.
CREATE FUNCTION spend_daily_limit() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  who  uuid;
  what text;
  used bigint;
  cap  bigint;
BEGIN
  IF TG_TABLE_NAME = 'deposits' THEN
    who := NEW.user_id; what := 'deposit'; cap := 1000000;
  ELSE
    SELECT s.user_id INTO who FROM accounts s, accounts d
     WHERE s.id = NEW.source_account_id AND d.id = NEW.destination_account_id AND s.user_id <> d.user_id;
    IF who IS NULL THEN RETURN NULL; END IF;  -- entre carteiras próprias não conta
    what := 'transfer';
    SELECT daily_limit_cents INTO cap FROM users WHERE id = who;
  END IF;
  INSERT INTO daily_usage AS u (user_id, day, kind, used_cents)
  VALUES (who, NEW.business_day, what, NEW.amount_cents)
  ON CONFLICT (user_id, day, kind) DO UPDATE SET used_cents = u.used_cents + EXCLUDED.used_cents
  RETURNING used_cents INTO used;
  IF used > cap THEN
    RAISE EXCEPTION 'daily % limit exceeded', what USING ERRCODE = 'FB001';
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER spend_limit AFTER INSERT ON transactions
  FOR EACH ROW WHEN (NEW.type = 'transfer' AND NEW.status = 'completed') EXECUTE FUNCTION spend_daily_limit();
CREATE TRIGGER spend_limit AFTER INSERT ON deposits FOR EACH ROW EXECUTE FUNCTION spend_daily_limit();

-- Trava e devolve o uso de hoje, para a api responder antes de o gatilho recusar. "Hoje" é o mesmo dia de business_day.
CREATE FUNCTION lock_daily_transfers(who uuid, OUT used bigint, OUT cap bigint)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE today date := (now() AT TIME ZONE 'America/Sao_Paulo')::date;
BEGIN
  INSERT INTO daily_usage (user_id, day, kind) VALUES (who, today, 'transfer') ON CONFLICT DO NOTHING;
  SELECT d.used_cents, u.daily_limit_cents INTO used, cap
    FROM daily_usage d JOIN users u ON u.id = d.user_id
   WHERE d.user_id = who AND d.day = today AND d.kind = 'transfer' FOR UPDATE OF d;
END $$;

-- Conferido no COMMIT. Vale para qualquer código que escreva nas duas tabelas.
CREATE FUNCTION check_transaction() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  t        transactions;
  original transactions;
  dep      deposits;
  req      reversal_requests;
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

  SELECT count(*), count(*) FILTER (WHERE (account_id = t.source_account_id      AND amount_cents = -t.amount_cents)
                                       OR (account_id = t.destination_account_id AND amount_cents =  t.amount_cents))
    INTO total, matching FROM ledger_entries WHERE transaction_id = t.id;
  IF t.status = 'completed' AND (total <> 2 OR matching <> 2) THEN
    RAISE EXCEPTION 'transaction % is not balanced', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  IF t.status = 'rejected' AND total <> 0 THEN
    RAISE EXCEPTION 'rejected transaction % has entries', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;

  -- Cada processo só cria o seu tipo de movimento, mesmo que seja invadido.
  IF session_user NOT IN (current_user, CASE t.type WHEN 'transfer' THEN 'core_api' WHEN 'deposit' THEN 'core_worker' ELSE 'core_admin' END) THEN
    RAISE EXCEPTION '% cannot create a %', session_user, t.type USING ERRCODE = 'insufficient_privilege';
  END IF;

  SELECT * INTO src FROM accounts WHERE id = t.source_account_id;
  SELECT * INTO dst FROM accounts WHERE id = t.destination_account_id;
  IF dst.kind <> 'wallet' OR src.kind <> (CASE t.type WHEN 'deposit' THEN 'provider_settlement' ELSE 'wallet' END) THEN
    RAISE EXCEPTION 'transaction % uses the wrong kind of account', t.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;

  IF t.type = 'transfer' THEN
    IF t.initiated_by <> src.user_id THEN
      RAISE EXCEPTION 'transfer % was not initiated by the payer', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF t.status = 'completed' AND src.frozen_at IS NOT NULL THEN
      RAISE EXCEPTION 'transfer % leaves a frozen wallet', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;

  ELSIF t.type = 'deposit' THEN
    SELECT * INTO dep FROM deposits WHERE id = t.deposit_id;
    IF (dep.status, dep.wallet_id, dep.user_id, dep.amount_cents, dep.id)
       IS DISTINCT FROM ('credited', t.destination_account_id, t.initiated_by, t.amount_cents, t.idempotency_key) THEN
      RAISE EXCEPTION 'deposit % does not match its request', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;

  ELSE
    SELECT * INTO original FROM transactions WHERE id = t.reverses_transaction_id;
    IF (original.type, original.status, original.amount_cents, original.source_account_id, original.destination_account_id)
       IS DISTINCT FROM ('transfer', 'completed', t.amount_cents, t.destination_account_id, t.source_account_id) THEN
      RAISE EXCEPTION 'reversal % does not mirror a completed transfer', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    SELECT * INTO req FROM reversal_requests WHERE id = t.idempotency_key;
    IF (req.transaction_id, req.requested_by, req.status) IS DISTINCT FROM (original.id, t.initiated_by, 'approved')
       OR (SELECT count(*) FROM reversal_approvals WHERE request_id = req.id AND is_active_admin(admin_id)) < req.required_approvals THEN
      RAISE EXCEPTION 'reversal % was not approved', t.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
  END IF;
  RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER check_transaction AFTER INSERT ON transactions
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transaction();
CREATE CONSTRAINT TRIGGER check_transaction AFTER INSERT ON ledger_entries
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transaction();

-- ------------------------------------------------------- regras: pedidos e atos

CREATE FUNCTION open_wallet_check() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_TABLE_NAME = 'accounts' THEN
    PERFORM 1 FROM users WHERE id = NEW.user_id AND role = 'customer';
    IF NEW.kind = 'wallet' AND NOT FOUND THEN
      RAISE EXCEPTION 'only customers own wallets' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
  ELSE
    PERFORM 1 FROM accounts WHERE id = NEW.wallet_id AND user_id = NEW.user_id AND frozen_at IS NULL;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'wallet cannot request deposits' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER check_owner BEFORE INSERT ON accounts FOR EACH ROW EXECUTE FUNCTION open_wallet_check();
CREATE TRIGGER check_wallet BEFORE INSERT ON deposits FOR EACH ROW EXECUTE FUNCTION open_wallet_check();

-- Pagamento avisado depois de vencido ou recusado ainda pode ser creditado. Creditado e encerrado são finais.
CREATE FUNCTION deposit_moves_forward() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status IN ('credited', 'closed')
     OR (OLD.status = 'under_review' AND NEW.status <> 'closed')
     OR (NEW.status = 'closed' AND current_user <> 'core_owner') THEN
    RAISE EXCEPTION 'deposit cannot go from % to %', OLD.status, NEW.status USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER moves_forward BEFORE UPDATE OF status ON deposits FOR EACH ROW
  WHEN (OLD.status <> NEW.status) EXECUTE FUNCTION deposit_moves_forward();

CREATE FUNCTION open_reversal_request() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  SELECT t.amount_cents, CASE WHEN t.amount_cents > 100000 THEN 2 ELSE 1 END
    INTO NEW.amount_cents, NEW.required_approvals
    FROM transactions t JOIN accounts a ON a.id = t.source_account_id JOIN accounts b ON b.id = t.destination_account_id
   WHERE t.id = NEW.transaction_id AND t.type = 'transfer' AND t.status = 'completed'
     AND a.user_id = NEW.requested_by AND b.user_id <> NEW.requested_by  -- entre carteiras próprias, basta transferir de volta
     AND t.created_at >= clock_timestamp() - interval '2160 hours';
  IF NOT FOUND THEN
    RAISE EXCEPTION 'transaction is not reversible by this user' USING ERRCODE = 'FB002';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER open_request BEFORE INSERT ON reversal_requests FOR EACH ROW EXECUTE FUNCTION open_reversal_request();

CREATE FUNCTION reversal_is_open() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  req  reversal_requests;
  goal text := 'approved';
  who  uuid;
BEGIN
  IF TG_TABLE_NAME = 'reversal_requests' THEN
    req := OLD; goal := NEW.status; who := NEW.denied_by;
  ELSE
    SELECT * INTO req FROM reversal_requests WHERE id = NEW.request_id FOR UPDATE;
    who := NEW.admin_id;
  END IF;
  -- Vencer é tarefa do core_worker; decidir, do core_admin, sempre em nome de um administrador ativo.
  IF session_user = (CASE goal WHEN 'expired' THEN 'core_admin' ELSE 'core_worker' END) OR (who IS NOT NULL AND NOT is_active_admin(who)) THEN
    RAISE EXCEPTION '% cannot make a request %', session_user, goal USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF req.status <> 'pending' OR (goal = 'expired') <> (req.created_at < clock_timestamp() - interval '7 days') THEN
    RAISE EXCEPTION 'request % cannot become %', req.id, goal USING ERRCODE = 'FB003';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER still_open BEFORE UPDATE ON reversal_requests FOR EACH ROW EXECUTE FUNCTION reversal_is_open();
CREATE TRIGGER still_open BEFORE INSERT ON reversal_approvals FOR EACH ROW EXECUTE FUNCTION reversal_is_open();

-- Não existe estorno aprovado e não executado. As aprovações são contadas em check_transaction, a partir do movimento.
CREATE FUNCTION approval_moves_money() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM 1 FROM transactions WHERE type = 'reversal' AND idempotency_key = NEW.id AND reverses_transaction_id = NEW.transaction_id;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'request % was approved without a reversal', NEW.id USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER moves_money AFTER UPDATE ON reversal_requests
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.status = 'approved') EXECUTE FUNCTION approval_moves_money();

-- Aplica o ato. Os que aliviam uma proteção ficam pendentes até outra pessoa confirmar, em até 24 horas.
CREATE FUNCTION run_admin_action() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE late constant interval := interval '24 hours';
BEGIN
  IF TG_OP = 'INSERT' THEN
    -- Um ato novo por alvo de cada vez: sem isto, a proteção não veria um pedido ainda não gravado, e ele sobreviveria a ela.
    -- O mesmo vale para quem pede, contra remove_admin.
    PERFORM pg_advisory_xact_lock(hashtextextended(coalesce(NEW.target_wallet_id, NEW.target_user_id, NEW.target_deposit_id)::text, 1));
    PERFORM FROM users WHERE id = NEW.requested_by FOR SHARE;
    NEW.status := CASE WHEN NEW.kind IN ('unfreeze_wallet', 'raise_limit', 'reset_second_factor') THEN 'pending' ELSE 'applied' END;
    NEW.decided_by := NULL;
    NEW.decided_at := CASE WHEN NEW.status = 'applied' THEN clock_timestamp() END;
    -- Um pedido vencido que o core_worker ainda não marcou não impede um novo.
    UPDATE admin_actions SET status = 'expired', decided_at = clock_timestamp()
     WHERE status = 'pending' AND kind = NEW.kind AND requested_at < clock_timestamp() - late;
    IF NEW.kind = 'raise_limit' AND NOT EXISTS
       (SELECT FROM users WHERE id = NEW.target_user_id AND role = 'customer' AND daily_limit_cents < NEW.new_limit_cents) THEN
      RAISE EXCEPTION 'raise_limit only goes up' USING ERRCODE = 'FB004';
    END IF;
  ELSE
    IF OLD.status <> 'pending' OR (NEW.status IN ('applied', 'expired')
       AND (NEW.status = 'expired') <> (OLD.requested_at < clock_timestamp() - late)) THEN
      RAISE EXCEPTION 'action % cannot become %', OLD.id, NEW.status USING ERRCODE = 'FB003';
    END IF;
    -- Direto de um processo: core_admin decide e core_worker vence. Cancelar, só por outra regra deste arquivo.
    IF pg_trigger_depth() = 1 AND NEW.status <> ALL (CASE session_user
         WHEN 'core_admin' THEN ARRAY['applied', 'denied'] WHEN 'core_worker' THEN ARRAY['expired'] ELSE ARRAY[NEW.status] END) THEN
      RAISE EXCEPTION '% cannot make an action %', session_user, NEW.status USING ERRCODE = 'insufficient_privilege';
    END IF;
  END IF;
  IF (TG_OP = 'INSERT' AND NOT is_active_admin(NEW.requested_by))
     OR (TG_OP = 'UPDATE' AND NEW.status IN ('applied', 'denied') AND NOT is_active_admin(NEW.decided_by)) THEN
    RAISE EXCEPTION 'only administrators act' USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.status <> 'applied' THEN RETURN NEW; END IF;

  -- Uma proteção nova cancela o pedido antigo de aliviá-la, antes de travar o alvo.
  UPDATE admin_actions SET status = 'cancelled', decided_at = clock_timestamp()
   WHERE status = 'pending' AND ((NEW.kind = 'freeze_wallet' AND kind = 'unfreeze_wallet' AND target_wallet_id = NEW.target_wallet_id)
                              OR (NEW.kind = 'lower_limit' AND kind = 'raise_limit' AND target_user_id = NEW.target_user_id));

  CASE NEW.kind
    WHEN 'freeze_wallet' THEN
      UPDATE accounts SET frozen_at = coalesce(frozen_at, clock_timestamp()) WHERE id = NEW.target_wallet_id AND kind = 'wallet';
    WHEN 'unfreeze_wallet' THEN
      UPDATE accounts SET frozen_at = NULL WHERE id = NEW.target_wallet_id;
    WHEN 'lower_limit' THEN
      UPDATE users SET daily_limit_cents = NEW.new_limit_cents WHERE id = NEW.target_user_id AND daily_limit_cents >= NEW.new_limit_cents;
    WHEN 'raise_limit' THEN
      UPDATE users SET daily_limit_cents = NEW.new_limit_cents WHERE id = NEW.target_user_id AND daily_limit_cents < NEW.new_limit_cents;
    WHEN 'revoke_sessions' THEN
      UPDATE users SET browser_epoch = browser_epoch + 1 WHERE id = NEW.target_user_id AND role = 'customer';
      DELETE FROM sessions WHERE user_id = NEW.target_user_id AND audience = 'app';
      RETURN NEW;  -- não ter sessão aberta não é erro
    WHEN 'close_deposit' THEN
      UPDATE deposits SET status = 'closed', updated_at = clock_timestamp() WHERE id = NEW.target_deposit_id AND status = 'under_review';
    WHEN 'reset_second_factor' THEN
      UPDATE users SET browser_epoch = browser_epoch + 1 WHERE id = NEW.target_user_id AND role = 'customer';
      DELETE FROM sessions WHERE user_id = NEW.target_user_id;
      DELETE FROM recovery_codes WHERE user_id = NEW.target_user_id;
      DELETE FROM second_factors f USING users u WHERE f.user_id = NEW.target_user_id AND u.id = f.user_id AND u.role = 'customer';
  END CASE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'action % has no valid target', NEW.kind USING ERRCODE = 'FB004';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER run_action BEFORE INSERT OR UPDATE ON admin_actions FOR EACH ROW EXECUTE FUNCTION run_admin_action();

-- A própria pessoa só pode baixar o seu limite, e por aqui; subir, só por admin_actions.
CREATE FUNCTION lower_own_limit(who uuid, new_limit bigint, trace text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(who::text, 1));  -- a mesma trava de run_admin_action
  UPDATE admin_actions SET status = 'cancelled', decided_at = clock_timestamp()
   WHERE status = 'pending' AND kind = 'raise_limit' AND target_user_id = who;
  UPDATE users SET daily_limit_cents = new_limit WHERE id = who AND role = 'customer' AND daily_limit_cents >= new_limit;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'the limit only goes down' USING ERRCODE = 'FB004';
  END IF;
  PERFORM record_security_event('limit_lowered', who, who, jsonb_build_object('new_limit_cents', new_limit), trace);
END $$;

-- Conclusão de alerta: uma vez, por administrador ativo.
CREATE FUNCTION alert_is_open() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF OLD.status <> 'open' THEN
    RAISE EXCEPTION 'alert % is already resolved', OLD.id USING ERRCODE = 'FB003';
  END IF;
  IF NOT is_active_admin(NEW.resolved_by) THEN
    RAISE EXCEPTION 'only administrators resolve alerts' USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER still_open BEFORE UPDATE ON risk_alerts FOR EACH ROW EXECUTE FUNCTION alert_is_open();

-- Histórico só recebe INSERT, inclusive quando quem escreve é o dono das tabelas.
CREATE FUNCTION forbid_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END $$;
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON transactions       FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON ledger_entries     FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON reversal_approvals FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_checkpoints  FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE DELETE OR TRUNCATE ON admin_actions FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE DELETE OR TRUNCATE ON outbox_events FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();

-- ----------------------------------------------------------------- permissões

REVOKE ALL ON ALL TABLES IN SCHEMA public FROM PUBLIC;
REVOKE EXECUTE ON ALL FUNCTIONS IN SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO core_api, core_admin, core_worker;
GRANT EXECUTE ON FUNCTION record_security_event TO core_api, core_admin, core_worker;

-- Linha a linha: core_api não enxerga administradores nem as sessões deles, e core_admin só abre sessões de administrador.
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE second_factors ENABLE ROW LEVEL SECURITY;
ALTER TABLE recovery_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE auth_counters ENABLE ROW LEVEL SECURITY;
CREATE POLICY read_by_process ON users FOR SELECT USING (role = 'customer' OR current_user <> 'core_api');
CREATE POLICY sign_up ON users FOR INSERT WITH CHECK (role = 'customer');
CREATE POLICY change_by_process ON users FOR UPDATE USING (role = CASE current_user WHEN 'core_api' THEN 'customer' ELSE 'admin' END);
CREATE POLICY by_process ON sessions USING (audience = CASE current_user WHEN 'core_api' THEN 'app' WHEN 'core_admin' THEN 'admin' ELSE audience END);
CREATE POLICY by_process ON auth_counters USING (audience = CASE current_user WHEN 'core_api' THEN 'app' WHEN 'core_admin' THEN 'admin' ELSE audience END);
CREATE POLICY by_process ON second_factors USING ((SELECT role FROM users WHERE id = user_id) = CASE current_user WHEN 'core_api' THEN 'customer' ELSE 'admin' END);
CREATE POLICY by_process ON recovery_codes USING ((SELECT role FROM users WHERE id = user_id) = CASE current_user WHEN 'core_api' THEN 'customer' ELSE 'admin' END);

-- Autenticação: os dois processos que atendem pessoas.
GRANT SELECT, INSERT, UPDATE, DELETE ON sessions, second_factors, recovery_codes, auth_counters TO core_api, core_admin;
GRANT UPDATE (password_hash, browser_epoch) ON users TO core_api, core_admin;

GRANT SELECT ON users, accounts, deposits, transactions, ledger_entries, daily_usage, reversal_requests, notifications TO core_api;
GRANT INSERT (email, display_name, password_hash) ON users TO core_api;
GRANT INSERT (user_id, name) ON accounts TO core_api;
GRANT INSERT (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id) ON deposits TO core_api;
GRANT INSERT (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id) ON reversal_requests TO core_api;
GRANT UPDATE (read_at) ON notifications TO core_api;
GRANT EXECUTE ON FUNCTION lock_daily_transfers, lower_own_limit TO core_api;

GRANT SELECT ON accounts, deposits, transactions, ledger_entries, daily_usage, reversal_requests, reversal_approvals, admin_actions,
                risk_alerts, audit_checkpoints, reconciliation_runs, reconciliation_findings, outbox_events TO core_admin;
GRANT SELECT (id, role, email, display_name, daily_limit_cents, browser_epoch, created_at, disabled_at) ON users TO core_admin;
GRANT EXECUTE ON FUNCTION admin_credentials, has_second_factor, is_active_admin TO core_admin;
-- Só o que serve para contar: nem corpo nem conteúdo.
GRANT SELECT (consumer, created_at, replayed_at) ON dead_messages TO core_admin;
GRANT SELECT (status, received_at) ON webhook_inbox TO core_admin;
GRANT INSERT (request_id, admin_id) ON reversal_approvals TO core_admin;
GRANT UPDATE (status, denied_by, denial_reason, decided_at) ON reversal_requests TO core_admin;
GRANT INSERT (kind, target_user_id, target_wallet_id, target_deposit_id, new_limit_cents, reason, requested_by, trace_id) ON admin_actions TO core_admin;
GRANT UPDATE (status, decided_by, decided_at) ON admin_actions TO core_admin;
GRANT UPDATE (status, resolved_by, resolution, resolved_at) ON risk_alerts TO core_admin;

GRANT SELECT ON accounts, deposits, transactions, ledger_entries, daily_usage, reversal_requests, admin_actions, outbox_events, webhook_inbox, notifications,
                risk_alerts, audit_checkpoints, dead_messages, reconciliation_runs, reconciliation_findings, auth_counters, sessions TO core_worker;
GRANT UPDATE (status, provider_charge_id, payment_url, provider_amount_cents, attempts, next_check_at, updated_at) ON deposits TO core_worker;
GRANT UPDATE (status, decided_at) ON reversal_requests, admin_actions TO core_worker;  -- só para vencer, e os gatilhos conferem
GRANT UPDATE (replayed_at, last_error) ON dead_messages TO core_worker;  -- se morre de novo, vale a causa nova
GRANT UPDATE (seq, published_at) ON outbox_events TO core_worker;
GRANT INSERT (webhook_id, body, signed_at, signature) ON webhook_inbox TO core_worker;
GRANT UPDATE (status, attempts, next_attempt_at, last_error) ON webhook_inbox TO core_worker;
GRANT INSERT ON notifications, audit_checkpoints, dead_messages, reconciliation_runs, reconciliation_findings TO core_worker;
GRANT INSERT (id, rule, subject_user_id, transaction_ids, detected_at) ON risk_alerts TO core_worker;
GRANT DELETE ON auth_counters, sessions TO core_worker;  -- limpeza do que venceu

-- Movimento de dinheiro: o tipo que cada um pode criar é conferido em check_transaction.
-- Sem id nem created_at: a aplicação não escolhe a data de uma transação.
GRANT INSERT (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, description, deposit_id,
              reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id) ON transactions TO core_api, core_admin, core_worker;
GRANT INSERT (transaction_id, account_id, amount_cents) ON ledger_entries TO core_api, core_admin, core_worker;
-- SELECT ... FOR UPDATE exige UPDATE em ao menos uma coluna; name não afeta dinheiro.
GRANT UPDATE (name) ON accounts TO core_api, core_admin, core_worker;

-- O auditor lê só estas visões. Elas são um contrato: mudar uma coluna cria outra versão.
CREATE SCHEMA audit_export;
CREATE VIEW audit_export.transactions_v1 AS
  SELECT id, type, status, rejection_code, source_account_id, destination_account_id, amount_cents, deposit_id,
         reverses_transaction_id, initiated_by, business_day, created_at FROM transactions;
CREATE VIEW audit_export.balances_v1 AS SELECT id, balance_cents, frozen_at FROM accounts;
CREATE VIEW audit_export.checkpoints_v1 AS SELECT position, signed_at, head_hash, signature FROM audit_checkpoints;
CREATE VIEW audit_export.published_v1 AS SELECT id, seq, occurred_at, published_at FROM outbox_events;
GRANT USAGE ON SCHEMA audit_export TO core_auditor;
GRANT SELECT ON ALL TABLES IN SCHEMA audit_export TO core_auditor;
