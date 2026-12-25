#!/bin/bash
# Cria os papéis e o banco audit na primeira subida. A imagem o executa como o seu superusuário, por conexão local.
set -euo pipefail

for role in audit_owner audit_app; do
  if [[ ! -s /run/secrets/db_$role ]]; then
    echo "init.sh: segredo db_$role ausente ou vazio" >&2
    exit 1
  fi
  # O psql lê a senha do arquivo: ela não passa por argumento nem variável de ambiente.
  # log_min_error_statement impede que um erro copie o comando, com a senha, para o log do servidor.
  ROLE=$role psql -v ON_ERROR_STOP=1 -v role="$role" --no-psqlrc --quiet --username "$POSTGRES_USER" --dbname postgres <<'SQL'
SET log_min_error_statement = panic;
\set password `cat "/run/secrets/db_$ROLE"`
CREATE ROLE :"role" LOGIN PASSWORD :'password';
SQL
done

psql -v ON_ERROR_STOP=1 --no-psqlrc --quiet --username "$POSTGRES_USER" --dbname postgres \
  -c 'CREATE DATABASE audit OWNER audit_owner'
