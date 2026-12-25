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

sql -c "CREATE DATABASE $database OWNER ${roles[0]}"

mv "$PGDATA/PG_VERSION.incomplete" "$PGDATA/PG_VERSION"
