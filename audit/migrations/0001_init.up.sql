-- FlowBank: esquema do serviço audit, em um PostgreSQL próprio. Executado por audit_owner; o serviço conecta como audit_app.

CREATE TABLE journal (
  position    bigint PRIMARY KEY,           -- ordem de chegada, sem lacunas
  source_seq  bigint UNIQUE,                -- ordem no core; nulo se a mensagem for ilegível
  event_id    text NOT NULL UNIQUE,
  type        text NOT NULL,
  body        text NOT NULL,                -- texto exato recebido, inclusive se for inválido
  received_at timestamptz NOT NULL,
  prev_hash   bytea NOT NULL CHECK (octet_length(prev_hash) = 32),
  hash        bytea NOT NULL CHECK (octet_length(hash) = 32)  -- bytes exatos em auditoria-e-risco.md
);

CREATE TABLE checkpoints (
  position  bigint NOT NULL REFERENCES journal,
  signed_at timestamptz NOT NULL,  -- assinada também: sem eventos novos, a posição se repete e a hora não
  head_hash bytea NOT NULL,
  signature bytea NOT NULL CHECK (octet_length(signature) = 64),  -- Ed25519; bytes exatos em auditoria-e-risco.md
  PRIMARY KEY (position, signed_at)
);

-- Só divergência real. Atraso é contado em comparisons e some sozinho quando o que faltava chega.
CREATE TABLE findings (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  check_name  text NOT NULL,
  subject     text NOT NULL,
  detail      jsonb NOT NULL DEFAULT '{}',
  first_seen  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (check_name, subject)              -- a mesma divergência não se repete a cada conferência
);

CREATE TABLE comparisons (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  finished_at   timestamptz NOT NULL DEFAULT now(),
  up_to_seq     bigint NOT NULL,
  finding_count int NOT NULL,
  delay_count   int NOT NULL
);

CREATE FUNCTION forbid_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END $$;
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON journal     FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON checkpoints FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON findings    FOR EACH STATEMENT EXECUTE FUNCTION forbid_change();

GRANT USAGE ON SCHEMA public TO audit_app;
GRANT SELECT, INSERT ON journal, checkpoints, findings, comparisons TO audit_app;
