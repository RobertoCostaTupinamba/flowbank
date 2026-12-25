#!/usr/bin/env bash
# Prova que o sistema sobe inteiro e como operacao.md e servicos.md dizem. Rode com make smoke.
#
# Usa um projeto do Compose só dele, com volumes próprios que apaga no fim: não toca nos dados do projeto flowbank.
# Usa as mesmas portas, então o FlowBank precisa estar parado. Roda no bash 3.2 do macOS.
set -euo pipefail
cd "$(dirname "$0")/../.."

project=${SMOKE_PROJECT:-flowbank-smoke}
export COMPOSE_PROJECT_NAME=$project COMPOSE_PROFILES=
export COMPOSE_PARALLEL_LIMIT=1 # uma imagem por vez, para não tomar a memória da máquina
unset OTEL_EXPORTER_OTLP_ENDPOINT
work=$(mktemp -d)
probe_image=$(docker compose config --images | grep '^postgres:' | head -1) # tem bash, e a máquina já a tem

fail() { echo "FALHOU: $*" >&2; exit 1; }
step() { printf '\n== %s\n' "$*"; }
same() { [[ $2 == "$3" ]] || fail "$1: esperado [$2], veio [$3]"; echo "  ok  $1"; }
port() { docker compose config --format json | tr -d ' \n' | grep -o "\"target\":$1,\"published\":\"[0-9]*\"" | grep -o '[0-9]*"$' | tr -d '"'; }
id() { docker compose ps -aq "$1"; }
each() { docker inspect -f "$2" "$(id "$1")"; }
status() { curl -s -o /dev/null --max-time 5 -w '%{http_code}' "$@" || true; }
core_sql() { docker compose exec -T postgres-core psql -U postgres -Atq -v ON_ERROR_STOP=1 flowbank -c "$1"; }
until_is() { # descrição, valor, segundos, comando...
  local what=$1 want=$2 limit=$((SECONDS + $3)) got; shift 3
  while got=$("$@" 2>/dev/null || true); [[ $got != "$want" ]]; do
    ((SECONDS < limit)) || fail "$what: esperado [$want], veio [$got]"
    sleep 0.3
  done
  echo "  ok  $what"
}

# O que a especificação diz: serviço, redes, memória esperada e limite em MB, segredos.
services="postgres-core postgres-audit nats core-api core-admin core-worker provider audit risk gate"
spec() {
  case $1 in
    postgres-core) echo "core-db|150|512|ca.crt db_core_admin db_core_api db_core_auditor db_core_owner db_core_worker db_postgres postgres-core.crt postgres-core.key" ;;
    postgres-audit) echo "audit-db|60|256|ca.crt db_audit_app db_audit_owner db_postgres postgres-audit.crt postgres-audit.key" ;;
    nats) echo "bus|30|128|nats.crt nats.key nats_nkeys.conf" ;;
    core-api) echo "core-db|60|256|browser_key_app ca.crt db_core_api mfa_key" ;;
    core-admin) echo "core-db|40|256|browser_key_admin ca.crt db_core_admin mfa_key" ;;
    core-worker) echo "bus core-db partner|40|128|ca.crt core-worker-client.crt core-worker-client.key core-worker.crt core-worker.key db_core_worker nkey_core-worker webhook.pub" ;;
    provider) echo "partner|30|128|ca.crt provider.crt provider.key webhook.key" ;;
    audit) echo "audit-db bus core-db partner|30|256|audit-client.crt audit-client.key ca.crt checkpoint.key db_audit_app db_core_auditor nkey_audit" ;;
    risk) echo "bus|30|128|ca.crt nkey_risk" ;;
    gate) echo "core-db partner publish|10|64|" ;;
    core-migrate) echo "core-db||256|ca.crt db_core_owner mfa_key" ;;
    audit-migrate) echo "audit-db||128|ca.crt db_audit_owner" ;;
    nats-setup) echo "bus||128|ca.crt nkey_nats-setup" ;;
  esac
}
field() { spec "$1" | cut -d'|' -f"$2"; }

# Containers de fora em execução. Os do testcontainers ficam de fora: nascem e morrem com os testes de alguém.
foreign() {
  local c
  for c in $(docker ps -q); do
    docker inspect -f '{{if not (or (eq (index .Config.Labels "com.docker.compose.project") "'"$project"'") (index .Config.Labels "org.testcontainers"))}}{{.Name}} {{.State.StartedAt}}{{end}}' "$c" 2>/dev/null || true
  done | grep . | sort || true
}

step "Antes de começar"
for target in 18080 18081 18090; do ports="${ports:-} $(port $target)"; done
ports="$ports ${GRAFANA_PORT:-$( (sed -n 's/^GRAFANA_PORT=//p' .env 2>/dev/null; echo 18300) | head -1)}"
for p in $ports; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then
    rm -rf "$work"
    fail "a porta $p já está em uso. Nada foi iniciado nem parado. Pare quem a usa (se for o FlowBank: docker compose down) ou troque a porta no .env"
  fi
done
if [[ -n $(docker ps -aq --filter "label=com.docker.compose.project=$project")$(docker volume ls -q --filter "label=com.docker.compose.project=$project") ]]; then
  rm -rf "$work"
  fail "já existe um projeto $project. Se sobrou de uma prova interrompida, apague com: docker compose -p $project down -v"
fi
[[ -d secrets ]] || make secrets
uid=$(sed -n 's/^FLOWBANK_UID=//p' .env 2>/dev/null | tail -1)
uid=${uid:-1000}
foreign > "$work/before"
echo "  containers de fora em execução: $(grep -c . "$work/before" || true)"

finish() {
  local code=$? name
  trap - EXIT
  if ((code)); then
    docker compose ps -a >&2 || true
    docker compose logs --tail 15 >&2 || true
  fi
  step "Fim: apaga só o projeto $project"
  docker rm -f "$project-intruder" "$project-outside" >/dev/null 2>&1 || true
  docker network rm "$project-outside" >/dev/null 2>&1 || true
  docker compose down -v --rmi local --remove-orphans >/dev/null 2>&1 || { echo "FALHOU: não consegui apagar o projeto $project" >&2; code=1; }
  foreign > "$work/after"
  while read -r name; do
    grep -qxF "$name" "$work/after" || { echo "FALHOU: container de fora parou ou reiniciou durante a prova: $name" >&2; code=1; }
  done < "$work/before"
  rm -rf "$work"
  if ((code)); then echo "make smoke: FALHOU" >&2; else echo "  ok  containers de fora com os mesmos horários de início"; echo "make smoke: tudo certo em ${SECONDS}s"; fi
  exit "$code"
}
trap finish EXIT
trap 'exit 130' INT TERM

step "Construir e subir"
docker compose build -q
docker compose up -d --wait --quiet-pull 2> "$work/up" || { cat "$work/up" >&2; fail "docker compose up"; }
same "containers em execução" "$(printf '%s\n' $services | sort | xargs)" "$(docker compose ps --services | sort | xargs)"
for s in core-migrate audit-migrate nats-setup; do same "$s terminou" "exited 0" "$(each $s '{{.State.Status}} {{.State.ExitCode}}')"; done

step "Endereços"
app=http://127.0.0.1:$(port 18080) admin=http://127.0.0.1:$(port 18081) provider=http://127.0.0.1:$(port 18090)
ready() { echo "$(status "$app/healthz") $(status "$app/readyz") $(status "$admin/healthz") $(status "$admin/readyz")"; }
until_is "saúde do cliente e do administrador" "200 200 200 200" 15 ready
same "página do provedor" 200 "$(status "$provider/")"
same "rota protegida sem sessão" "401 401" "$(status "$app/v1/me") $(status "$admin/v1/me")"
page() { # endereço: título, e o código do script que a página pede
  local html; html=$(curl -s --max-time 5 "$1/")
  echo "$(sed -n 's:.*<title>\(.*\)</title>.*:\1:p' <<< "$html") $(status "$1$(grep -o '/assets/[^"]*\.js' <<< "$html" | head -1)")"
}
titles="$(sed -n 's:.*<title>\(.*\)</title>.*:\1:p' web/app/index.html) 200|$(sed -n 's:.*<title>\(.*\)</title>.*:\1:p' web/admin/index.html) 200"
same "cada endereço serve a sua aplicação" "$titles" "$(page "$app")|$(page "$admin")"
for s in audit risk; do
  is_ready() { docker compose logs --no-log-prefix $s | grep -c '"msg":"pronto"'; }
  until_is "$s registrou que está pronto" 1 15 is_ready
done

step "Isolamento de cada container"
# Um alvo só da prova, em outra rede e com a porta publicada no computador, para tentar sair sem tocar no que é dos outros.
docker network create "$project-outside" >/dev/null
docker run -d --rm --name "$project-outside" --network "$project-outside" --user "$uid:$uid" --cap-drop ALL -p 127.0.0.1::18999 "$probe_image" \
  perl -MIO::Socket::INET -e '$s = IO::Socket::INET->new(LocalPort => 18999, Listen => 64) or die; while (1) { $s->accept }' >/dev/null
# Rede, endereço e porta de quem escuta, para tentar a partir de cada um.
listens() { docker inspect -f '{{range $n, $v := .NetworkSettings.Networks}}{{$n}} {{$v.IPAddress}}{{println}}{{end}}' "$1" | grep . | sed "s/^${project}_//; s/\$/ $2/"; }
{
  for pair in postgres-core:5432 postgres-audit:5432 nats:4222 core-worker:8443 provider:8443 core-api:18080 core-admin:18081 provider:18090; do
    listens "$(id "${pair%:*}")" "${pair#*:}"
  done
  for target in 18080 18081 18090; do listens "$(id gate)" $target | sed 's/^[^ ]*/gate/'; done
  listens "$project-outside" 18999 | sed 's/^[^ ]*/fora/'
  echo "fora host.docker.internal $(docker port "$project-outside" 18999 | sed 's/.*://')"
} > "$work/targets"
# Dentro da rede e dos processos do container: quem é o processo 1 e que endereços respondem.
cat > "$work/probe" <<'P'
awk '/^(Uid|CapEff|NoNewPrivs):/ { printf "%s ", $2 } END { print "" }' /proc/1/status
awk '$2 == "00000000" { print "saída" }' /proc/net/route
while read -r net ip port; do
  { timeout 2 bash -c "exec 3<>/dev/tcp/$ip/$port" 2>/dev/null && echo "$net" >&4; } &
done 4>&1
wait
P
for s in $services; do
  docker run --rm -i --name "$project-probe-$s" --network "container:$(id "$s")" --pid "container:$(id "$s")" --user "$uid:$uid" \
    --cap-drop ALL "$probe_image" bash -c "$(cat "$work/probe")" < "$work/targets" > "$work/seen-$s" 2>&1 &
done
wait
for s in $services; do
  reach=$(sed 1d "$work/seen-$s" | LC_ALL=C sort -u | xargs)
  case $s in
    gate) want="core-db fora gate partner saída" ;; # prova também que os alvos de fora respondem
    *) want=$(field "$s" 1) ;;
  esac
  same "$s: usuário, capacidades, sem novos privilégios e redes que alcança" "$uid 0000000000000000 1 $want" "$(head -1 "$work/seen-$s")$reach"
done
for s in $services core-migrate audit-migrate nats-setup; do
  same "$s: redes, limite de memória, segredos, só leitura" \
    "$(field "$s" 1)|$(($(field "$s" 3) * 1048576))|$(field "$s" 4)|true [ALL] [no-new-privileges:true] $uid:$uid" \
    "$(each "$s" '{{range $n, $v := .NetworkSettings.Networks}}{{println $n}}{{end}}' | grep . | sed "s/^${project}_//" | sort | xargs)|$(
      each "$s" '{{.HostConfig.Memory}}')|$(
      each "$s" '{{range .Mounts}}{{println .Destination}}{{end}}' | sed -n 's:^/run/secrets/::p' | LC_ALL=C sort | xargs)|$(
      each "$s" '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}} {{.HostConfig.SecurityOpt}} {{.Config.User}}')"
done
same "portas publicadas, só em 127.0.0.1" "$(printf '127.0.0.1:%s\n' "$(port 18080)" "$(port 18081)" "$(port 18090)" | sort | xargs)" \
  "$(for s in $services; do each "$s" '{{range $p, $b := .NetworkSettings.Ports}}{{range $b}}{{.HostIp}}:{{.HostPort}}{{println}}{{end}}{{end}}'; done | grep . | sort | xargs)"

step "Imagens e segredos"
for s in core-api core-admin core-worker provider audit risk gate; do
  docker cp -q "$(id $s):/usr/bin/flowbank" "$work/binary"
  own=${s%%-*} carries=""
  for name in core provider audit risk; do
    if LC_ALL=C grep -aqF "flowbank/$name." "$work/binary"; then carries="$carries $name"; fi
  done
  if LC_ALL=C grep -aqF 'flowbank/cmd/gate' "$work/binary"; then carries="$carries gate"; fi
  if LC_ALL=C grep -aqF '<kill|pause|error>' "$work/binary"; then carries="$carries faultinject"; fi
  shell=$(docker export "$(id $s)" | tar t | grep -cE '(^|/)(sh|bash|busybox)$' || true)
  same "$s: só o próprio código, sem faultinject nem shell" " $own 0" "$carries $shell"
done
patterns() {
  local f
  for f in secrets/db_* secrets/nkey_*; do case $f in *.pub) ;; *) cat "$f"; echo ;; esac; done
  for f in secrets/*.key; do sed -n 2p "$f"; done
  for f in secrets/mfa_key secrets/browser_key_*; do base64 < "$f"; od -An -v -tx1 "$f" | tr -d ' \n'; echo; done
}
count=$(patterns | grep -c .)
((count >= 25)) || fail "só $count segredos para procurar"
hide() { grep -cFf <(patterns | grep .) || true; }
same "a busca por segredos encontra um que está lá" 1 "$(cat secrets/db_core_api | hide)"
# shellcheck disable=SC2046
same "nenhum dos $count segredos em docker inspect, nas camadas da imagem nem no log" 0 \
  "$({ docker inspect $(docker compose ps -aq); for i in $(docker inspect -f '{{.Image}}' $(docker compose ps -aq) | sort -u); do docker history --no-trunc "$i"; done; docker compose logs; } | hide)"

memory() {
  local s used total=0
  printf '  %-15s %9s %9s %9s\n' "$1" medida esperada limite
  for s in $services; do
    used=$(docker stats --no-stream --format '{{.MemUsage}}' "$(id "$s")" | awk '{ n = $1 + 0; if ($1 ~ /GiB/) n *= 1024; if ($1 ~ /KiB/) n /= 1024; printf "%d", n + 0.5 }')
    total=$((total + used))
    printf '  %-15s %6s MB %6s MB %6s MB\n' "$s" "$used" "$(field "$s" 2)" "$(field "$s" 3)"
  done
  printf '  %-15s %6s MB %6s MB\n' total "$total" 512
  ((total <= 512)) || fail "a memória total passou da estimativa de 0,5 GB"
}
step "Memória"
memory "parado"

step "Administradores, eventos e reinício do banco"
create_admin() { go run ./tests/smoke/admin "$1" docker compose run --rm -T core-migrate admin create 2> "$work/admin" || { cat "$work/admin" >&2; fail "criar administrador"; }; echo "  ok  $1 criado"; }
admins() { core_sql "SELECT count(*) FROM users WHERE role = 'admin'"; }
create_admin primeiro@exemplo.test
started() { for s in core-api core-admin core-worker audit; do each $s '{{.State.StartedAt}}'; done | xargs; }
before=$(started)
docker compose restart postgres-core 2>/dev/null
until_is "o core volta sozinho depois que o postgres-core reinicia" "200 200 200 200" 30 ready
same "nenhum processo precisou reiniciar" "$before" "$(started)"
create_admin segundo@exemplo.test
same "administradores" 2 "$(admins)"
waiting() { core_sql "SELECT count(*) || ' ' || count(*) FILTER (WHERE published_at IS NULL) FROM outbox_events"; }
until_is "os dois eventos saíram para o NATS" "2 0" 30 waiting

step "Conjuntos de conexões"
# Com a tabela de sessões travada, cada pedido segura uma conexão até o prazo, e o conjunto enche. O ping é do /readyz, que tem uma
# conexão só dele.
core_sql "BEGIN; LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(3); COMMIT" >/dev/null & lock=$!
sleep 0.7
for i in $(seq 25); do
  status -b "flowbank_app=$(printf '%043d' "$i")" "$app/v1/me" > "$work/r$i" &
  status -b "flowbank_admin=$(printf '%043d' "$i")" "$admin/v1/me" >/dev/null &
done
pools() { core_sql "SELECT string_agg(usename || ' ' || n, ', ' ORDER BY usename) FROM (SELECT usename, count(*) n FROM pg_stat_activity WHERE usename IN ('core_api', 'core_admin') AND query <> '-- ping' GROUP BY 1) p"; }
until_is "20 no core-api e 10 no core-admin, e não mais" "core_admin 10, core_api 20" 2 pools
wait "$lock"
until_is "o core volta depois do aperto" "200 200 200 200" 15 ready

step "Conexões esgotadas, como em operacao.md"
docker run -d --rm --name "$project-intruder" --network "${project}_core-db" --user "$uid:$uid" --cap-drop ALL "$probe_image" bash -c '
  for n in 11 12 13 14 15; do
    eval "exec $n<>/dev/tcp/postgres-core/5432"
    printf "\0\0\0\051\0\003\0\0user\0core_api\0database\0flowbank\0\0" >&$n
  done
  sleep 20' >/dev/null
stuck() {
  docker compose exec -T postgres-core bash -c "cat /proc/[0-9]*/cmdline | tr '\0' '\n' |
    grep -oP '[0-9.]+(?=\([0-9]+\) authentication)' | sort | uniq -c" | xargs
}
intruder=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$project-intruder")
until_is "o primeiro comando conta as conexões paradas e diz o endereço" "5 $intruder" 8 stuck
found=$(docker compose exec -T postgres-core getent hosts "$intruder")
[[ $found == *"$project-intruder"* ]] || fail "getent não disse de quem é o endereço: $found"
echo "  ok  o segundo comando diz de que container é o endereço"
docker stop -t 1 "$project-intruder" >/dev/null
until_is "parar o container solta as conexões na hora" "" 5 stuck
same "o core continuou atendendo" "200 200 200 200" "$(ready)"

step "Memória"
memory "depois do uso"

step "Nada escrito fora dos volumes"
for s in $services; do
  same "$s" "" "$(docker diff "$(id "$s")" | grep -vE ' /(run|run/secrets.*|data|etc|etc/nats.*|docker-entrypoint-initdb.d.*|tmp|var|var/run.*|run/postgresql|var/lib|var/lib/postgresql)$' || true)"
done

step "Parar, apagar os containers e subir de novo"
docker compose stop 2>/dev/null
for s in $services; do same "$s terminou sozinho" "0 false" "$(each "$s" '{{.State.ExitCode}} {{.State.OOMKilled}}')"; done
docker compose down 2>/dev/null
docker compose up -d --wait 2> "$work/up" || { cat "$work/up" >&2; fail "o segundo docker compose up"; }
until_is "o core atende de novo" "200 200 200 200" 15 ready
same "os administradores continuam lá" 2 "$(admins)"
