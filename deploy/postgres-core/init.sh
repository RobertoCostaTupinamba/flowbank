#!/bin/bash
# Cria os papéis e o banco flowbank na primeira subida. A imagem o executa como o seu superusuário, por conexão local.
set -Eeuo pipefail

database=flowbank
roles=(core_owner core_api core_admin core_worker core_auditor) # o primeiro é o dono do banco

sql() { psql -v ON_ERROR_STOP=1 --no-psqlrc --quiet --username "$POSTGRES_USER" --dbname postgres "$@"; }

existing=$(sql -At -c "SELECT rolname FROM pg_roles WHERE rolname = '${roles[0]}'")
if [[ -n $existing ]]; then
  echo "init.sh: o papel $existing já existe; nada foi alterado" >&2
  exit 1
fi

# Sem PG_VERSION, a imagem se recusa a subir o que já está em PGDATA. Ele só volta quando tudo terminou:
# uma falha, ou o processo morto no meio, não deixa um banco incompleto passar por pronto no próximo início.
mv "$PGDATA/PG_VERSION" "$PGDATA/PG_VERSION.incomplete"
trap 'echo "init.sh: criação incompleta; corrija a causa e apague o volume deste banco antes de subir de novo" >&2' ERR

for role in "${roles[@]}"; do
  if ! password=$(cat "/run/secrets/db_$role") || [[ -z $password ]]; then
    echo "init.sh: segredo db_$role ausente, ilegível ou vazio" >&2
    false
  fi
done
unset password

for role in "${roles[@]}"; do
  # O psql lê a senha do arquivo: ela não passa por argumento nem variável de ambiente.
  # Os SET impedem que o comando, com a senha, vá para o log do servidor.
  ROLE=$role sql -v role="$role" <<'SQL'
SET log_statement = none;
SET log_min_duration_statement = -1;
SET log_min_error_statement = panic;
\set password `cat "/run/secrets/db_$ROLE"`
CREATE ROLE :"role" LOGIN PASSWORD :'password';
SQL
done

# Um papel invadido não toma as conexões dos outros. Das 97 que a imagem deixa a quem não é superusuário, sobram 5 para
# o dono: migração, admin create, cópia e terminal. Cada limite cobre duas cópias do processo, com a conexão do /readyz.
sql <<'SQL'
ALTER ROLE core_api     CONNECTION LIMIT 42;  -- 2 × (20 + 1)
ALTER ROLE core_admin   CONNECTION LIMIT 22;  -- 2 × (10 + 1)
ALTER ROLE core_worker  CONNECTION LIMIT 20;  -- 2 × (8 + 1), e 2 para os comandos de terminal
ALTER ROLE core_auditor CONNECTION LIMIT 8;   -- 2 × 2, e 4 para os comandos e o psql
SQL

sql -c "CREATE DATABASE $database OWNER ${roles[0]}"

# As travas nomeadas valem para o banco inteiro, e o PostgreSQL deixa todos usarem.
# Aqui, cada papel só recebe a que usa.
# As de um bigint e as de dois integer nunca se encontram:
# core_api não alcança a do publicador, que é do core_worker.
# Só o superusuário muda funções do sistema; por isso não está na migração.
sql --dbname "$database" <<'SQL'
DO $$
DECLARE f regprocedure;
BEGIN
  FOR f IN
    SELECT oid FROM pg_proc
    WHERE pronamespace = 'pg_catalog'::regnamespace AND proname LIKE '%advisory%'
  LOOP
    EXECUTE format('REVOKE EXECUTE ON FUNCTION %s FROM PUBLIC', f);
    EXECUTE format('GRANT EXECUTE ON FUNCTION %s TO core_owner', f);  -- migrações e gatilhos
  END LOOP;
END $$;
GRANT EXECUTE ON FUNCTION pg_advisory_xact_lock(bigint) TO core_api;                -- repetição da mesma chave
GRANT EXECUTE ON FUNCTION pg_try_advisory_lock(integer, integer) TO core_worker;    -- um só publicador
SQL

mv "$PGDATA/PG_VERSION.incomplete" "$PGDATA/PG_VERSION"
