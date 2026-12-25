#!/usr/bin/env bash
# Prova que o sistema sobe inteiro e como operacao.md e servicos.md dizem. Rode com make smoke.
#
# Usa um projeto do Compose só dele, com volumes próprios que apaga no fim: não toca nos dados do projeto flowbank.
# Usa as mesmas portas, então o FlowBank precisa estar parado. Roda no bash 3.2 do macOS.
set -euo pipefail
cd "$(dirname "$0")/../.."

project=${SMOKE_PROJECT:-flowbank-smoke}
export COMPOSE_PROJECT_NAME=$project COMPOSE_PROFILES= OTEL_EXPORTER_OTLP_ENDPOINT= # vazios, para valerem mais que o .env
export COMPOSE_PARALLEL_LIMIT=1 # uma imagem por vez, para não tomar a memória da máquina
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
[[ -d secrets ]] || make secrets
docker compose config --format json > "$work/config"
probe_image=$(grep -o '"image": "postgres:[^"]*' "$work/config" | sed 's/.*"//' | sort -u) # tem bash, e a máquina já a tem
uid=$(grep -o '"user": "[0-9]*' "$work/config" | sed 's/.*"//' | sort -u)

fail() { echo "FALHOU: $*" >&2; exit 1; }
step() { printf '\n== %s\n' "$*"; }
same() { [[ $2 == "$3" ]] || fail "$1: esperado [$2], veio [$3]"; echo "  ok  $1"; }
port() { tr -d ' \n' < "$work/config" | grep -o "\"target\":$1,\"published\":\"[0-9]*\"" | grep -o '[0-9]*"$' | tr -d '"'; }
id() { docker compose ps -aq "$1"; }
each() { docker inspect -f "$2" "$(id "$1")"; }
status() { curl -s -o /dev/null --max-time 5 -w '%{http_code}' "$@" || true; }
core_sql() { docker compose exec -T postgres-core psql -U postgres -Atq -v ON_ERROR_STOP=1 flowbank -c "$1"; }
((uid)) || fail "FLOWBANK_UID=0 no .env: os containers rodariam como root. Ponha o número do dono de secrets/, que id -u mostra"
# Roda o comando com prazo, em segundos, e em um grupo de processos só dele: um Ctrl+C não o alcança, e o prazo encerra todos.
within() {
  local limit=$((SECONDS + $1)) pid; shift
  set -m; "$@" & pid=$!; set +m
  while kill -0 "$pid" 2>/dev/null; do
    if ((SECONDS >= limit)); then kill -9 -- "-$pid"; wait "$pid" 2>/dev/null || true; return 124; fi
    sleep 0.1
  done
  wait "$pid"
}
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
once="core-migrate audit-migrate nats-setup"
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

# O que cada container enxerga montado: origem, destino e se grava.
mounts() {
  local n source
  for n in $(field "$1" 4); do
    source=$n
    [[ $n != db_postgres ]] || source=db_${1//-/_}
    echo "secrets/$source /run/secrets/$n false"
  done
  case $1 in
    postgres-*) printf '%s\n' "${1#postgres-}-data /var/lib/postgresql true" "deploy/$1/init.sh /docker-entrypoint-initdb.d/init.sh false" "tmpfs /tmp" "tmpfs /var/run/postgresql" ;;
    nats) printf '%s\n' "nats-data /data true" "deploy/nats/nats.conf /etc/nats/nats.conf false" ;;
    provider | risk) echo "$1-data /data true" ;;
  esac
}
# Todos os arquivos que o container pode ter, fora os que o Docker cria. As aplicações levam um código no nome dos seus.
files() {
  local n
  for n in $(field "$1" 4); do echo "run/secrets/$n"; done
  case $1 in
    nats) printf '%s\n' nats-server nats-server.conf etc/nats/nats.conf ;;
    core-api | core-admin) printf '%s\n' usr/bin/flowbank web/index.html web/assets/favicon.svg web/assets/index.css web/assets/index.js ;;
    *) echo usr/bin/flowbank ;;
  esac
}

# Containers de fora em execução, com o horário de início.
foreign() {
  local c all
  all=$(docker ps -q) || return
  for c in $all; do
    docker inspect -f '{{if ne (index .Config.Labels "com.docker.compose.project") "'"$project"'"}}{{.Name}} {{.State.StartedAt}}{{end}}' "$c" 2>/dev/null || true
  done | grep . | sort || true
}

step "Antes de começar"
for target in 18080 18081 18090; do ports="${ports:-} $(port $target)"; done
for p in $ports; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then
    fail "a porta $p já está em uso. Nada foi iniciado nem parado. Pare quem a usa (se for o FlowBank: docker compose down) ou troque a porta no .env"
  fi
done
if [[ -n $(docker ps -aq --filter "label=com.docker.compose.project=$project")$(docker volume ls -q --filter "label=com.docker.compose.project=$project") ]]; then
  fail "já existe um projeto $project. Se sobrou de uma prova interrompida, apague com: docker compose -p $project down -v"
fi
hour_ago=$(date -u -v-1H +%FT%T 2>/dev/null || date -u -d '1 hour ago' +%FT%T) # macOS ou Linux
foreign > "$work/before"
: > "$work/volumes"
echo "  containers de fora em execução: $(grep -c . "$work/before" || true)"

diagnose() { docker compose ps -a; docker compose logs --tail 15; }
# A imagem do postgres declara um volume, e ele não tem nome: anotado antes de remover o container, leftovers o reconhece depois.
remember() { docker inspect -f '{{range .Mounts}}{{println .Name}}{{end}}' "$@" 2>/dev/null | grep . >> "$work/volumes" || true; }
clean() {
  remember "$project-intruder" "$project-outside" "$project-hoarder"
  docker stop -t 10 "$project-hoarder" "$project-intruder" || true # fecham as próprias conexões
  docker rm -fv "$project-intruder" "$project-outside" "$project-hoarder" || true
  docker network rm "$project-outside" || true
  docker compose down -v --rmi local --remove-orphans
}
leftovers() {
  local volume
  while read -r volume; do docker volume ls --filter "name=^$volume\$" --format 'volume {{.Name}}' || return; done < "$work/volumes"
  docker ps -a --filter "name=^/$project-" --format 'container {{.Names}}' || return
  docker volume ls --filter "name=^${project}_" --format 'volume {{.Name}}' || return
  docker network ls --filter "name=^$project[-_]" --format 'rede {{.Name}}' || return
  docker images --filter "reference=$project-*" --format 'imagem {{.Repository}}'
}
finish() {
  local code=$? name since patience=${SMOKE_PATIENCE:-120} new=0 # se o Docker travar, a limpeza desiste em vez de esperar
  trap - EXIT
  trap '' INT TERM
  if ((code)); then within $((patience / 6)) diagnose >&2 || true; fi
  step "Fim: apaga só o projeto $project"
  within "$patience" clean >/dev/null 2>&1 || {
    if (($? == 124)); then echo "FALHOU: a limpeza passou de $patience s, e o Docker pode estar travado" >&2; else echo "FALHOU: a limpeza deu erro" >&2; fi
    code=1
  }
  if within $((patience / 6)) leftovers > "$work/left" 2>/dev/null; then
    if [[ -s $work/left ]]; then echo "FALHOU: sobraram, e são desta prova:" >&2; sed 's/^/  /' "$work/left" >&2; code=1; fi
  else
    echo "FALHOU: não deu para conferir o que sobrou. Quando o Docker responder, procure por $project em docker ps -a, volume ls, network ls e images" >&2; code=1
  fi
  if within $((patience / 6)) foreign > "$work/after"; then
    while read -r name since; do
      if [[ ! $since < $hour_ago ]]; then new=$((new + 1)); fi
      if grep -qxF "$name $since" "$work/after"; then continue; fi
      if [[ $since < $hour_ago ]]; then
        echo "FALHOU: container de fora parou ou reiniciou durante a prova: $name $since" >&2; code=1
      else
        echo "  aviso: container de fora, iniciado há pouco, parou ou reiniciou durante a prova: $name $since"
      fi
    done < "$work/before"
    echo "  containers de fora conferidos: $(($(grep -c . "$work/before" || true) - new))"
    if ((new)); then printf '\n  ATENÇÃO: %s containers de fora tinham menos de uma hora e NÃO contaram. Leia os avisos acima, se houver.\n\n' "$new"; fi
  else
    echo "FALHOU: não deu para conferir os containers de fora" >&2; code=1
  fi
  rm -rf "$work"
  if ((code)); then echo "make smoke: FALHOU" >&2; else echo "make smoke: tudo certo em ${SECONDS}s"; fi
  exit "$code"
}
trap finish EXIT
trap 'exit 130' INT TERM

step "Construir e subir"
docker compose build -q
docker compose up -d --wait --quiet-pull 2> "$work/up" || { cat "$work/up" >&2; fail "docker compose up"; }
same "containers em execução" "$(printf '%s\n' $services | sort | xargs)" "$(docker compose ps --services | sort | xargs)"
for s in $once; do same "$s terminou" "exited 0" "$(each $s '{{.State.Status}} {{.State.ExitCode}}')"; done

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
# Sem isolated, uma rede interna ainda alcança a máquina do Docker, e nenhum alvo da prova escuta lá.
same "quatro redes internas e isoladas, e só publish com saída" "audit-db true isolated|bus true isolated|core-db true isolated|partner true isolated|publish false" "$(
  docker network inspect -f '{{index .Labels "com.docker.compose.network"}} {{.Internal}} {{index .Options "com.docker.network.bridge.gateway_mode_ipv4"}}' \
    $(docker network ls -q --filter "label=com.docker.compose.project=$project") | sed 's/ *$//' | LC_ALL=C sort | paste -sd '|' -)"
# Um alvo só da prova, em outra rede e com a porta publicada no computador, para tentar sair sem tocar no que é dos outros.
docker network create "$project-outside" >/dev/null
docker run -d --rm --name "$project-outside" --network "$project-outside" --user "$uid:$uid" --cap-drop ALL -p 127.0.0.1::18999 "$probe_image" \
  perl -MIO::Socket::INET -e '$s = IO::Socket::INET->new(LocalPort => 18999, Listen => 64) or die; while (1) { $s->accept }' >/dev/null
# O nome do computador só existe no Docker Desktop. Fora dele, uma porta aberta só em 127.0.0.1 não é alcançada por container nenhum.
desktop=$(docker info -f '{{.OperatingSystem}}' | grep 'Docker Desktop' || true)
# Rede, endereço e porta de quem escuta, para tentar a partir de cada um.
listens() { docker inspect -f '{{range $n, $v := .NetworkSettings.Networks}}{{$n}} {{$v.IPAddress}}{{println}}{{end}}' "$1" | grep . | sed "s/^${project}_//; s/\$/ $2/"; }
{
  for pair in postgres-core:5432 postgres-audit:5432 nats:4222 core-worker:8443 provider:8443 core-api:18080 core-admin:18081 provider:18090; do
    listens "$(id "${pair%:*}")" "${pair#*:}"
  done
  for target in 18080 18081 18090; do listens "$(id gate)" $target | sed 's/^[^ ]*/gate/'; done
  listens "$project-outside" 18999 | sed 's/^[^ ]*/alheio/'
  if [[ -n $desktop ]]; then echo "computador host.docker.internal $(docker port "$project-outside" 18999 | sed 's/.*://')"; fi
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
    gate) want="alheio ${desktop:+computador }core-db gate partner saída" ;; # prova também que cada alvo de fora responde
    *) want=$(field "$s" 1) ;;
  esac
  same "$s: usuário, capacidades, sem novos privilégios e redes que alcança" "$uid 0000000000000000 1 $want" "$(head -1 "$work/seen-$s")$reach"
done
for s in $services $once; do
  case " $once " in *" $s "*) restart=no ;; *) restart=unless-stopped ;; esac
  case $s in *-migrate) grace=300 ;; *) grace=20 ;; esac
  same "$s: redes, limites, só leitura, reinício e prazo para parar" \
    "$(field "$s" 1)|$(($(field "$s" 3) * 1048576)) 256 json-file map[max-file:3 max-size:10m]|true [ALL] [no-new-privileges:true] $uid:$uid|$restart $grace" \
    "$(each "$s" '{{range $n, $v := .NetworkSettings.Networks}}{{println $n}}{{end}}' | grep . | sed "s/^${project}_//" | sort | xargs)|$(
      each "$s" '{{.HostConfig.Memory}} {{.HostConfig.PidsLimit}} {{.HostConfig.LogConfig.Type}} {{.HostConfig.LogConfig.Config}}|{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}} {{.HostConfig.SecurityOpt}} {{.Config.User}}|{{.HostConfig.RestartPolicy.Name}} {{json .Config.StopTimeout}}')"
  same "$s: nada montado além do previsto" "$(mounts "$s" | LC_ALL=C sort)" "$(
    each "$s" '{{range .Mounts}}{{or .Name .Source}} {{.Destination}} {{.RW}}{{println}}{{end}}{{range $path, $o := .HostConfig.Tmpfs}}tmpfs {{$path}}{{println}}{{end}}' |
      grep . | sed "s|^/host_mnt/|/|; s|^$PWD/||; s|^$(pwd -P)/||; s|^${project}_||" | LC_ALL=C sort)"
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
  same "$s: só o próprio código, sem faultinject" " $own" "$carries"
done
patterns() {
  local f # as chaves binárias, como apareceriam em um texto
  for f in secrets/db_* secrets/nkey_*; do case $f in *.pub) ;; *) cat "$f"; echo ;; esac; done
  for f in secrets/*.key secrets/ca/ca.key; do sed -n 2p "$f"; done
  for f in secrets/mfa_key secrets/browser_key_*; do base64 < "$f" | tr -d '='; od -An -v -tx1 "$f" | tr -d ' \n'; echo; done
}
count=$(patterns | grep -c .)
((count == 29)) || fail "$count segredos para procurar, e são 29"
hide() { LC_ALL=C grep -acFf <(patterns | grep .) || true; }
same "a busca por segredos encontra um que está lá" 1 "$(cat secrets/db_core_api | hide)"
# Cada saída do Docker passa por um arquivo: em um pipe, um comando que falha daria texto vazio, e nada seria encontrado nele.
all=$(docker compose ps -aq)
# shellcheck disable=SC2086
docker inspect $all > "$work/described"
# shellcheck disable=SC2086
docker inspect -f '{{.Image}}' $all | sort -u > "$work/images"
while read -r image; do docker history --no-trunc "$image" >> "$work/described"; done < "$work/images"
same "nenhum dos $count segredos em docker inspect nem nos comandos que fizeram as imagens" 0 \
  "$(hide < "$work/described")"
for s in $services $once; do
  case $s in postgres-*) continue ;; esac # imagem oficial, fixada pelo resumo
  docker export -o "$work/export" "$(id "$s")" # sem o conteúdo do que é montado
  same "$s: só os arquivos previstos na imagem, sem shell, e nenhum segredo neles" "$(files "$s" | LC_ALL=C sort | xargs) 0" "$(
    tar tf "$work/export" | grep -vE '/$|^(\.dockerenv|dev/console|etc/(hostname|hosts|mtab|resolv\.conf))$' |
      sed -E 's:^(web/assets/.*)-[A-Za-z0-9_-]{8}\.(js|css|svg)$:\1.\2:' | LC_ALL=C sort | xargs) $(hide < "$work/export")"
done
clean_log() { # um por um, com docker logs: docker compose logs omite a última linha se ela não termina
  local s
  : > "$work/logs"
  for s in $services $once; do
    docker logs "$(id "$s")" > "$work/log" 2>&1 || fail "não consegui ler o log de $s"
    [[ -s $work/log || $s == *-migrate ]] || fail "o log de $s está vazio" # as migrações só escrevem se falham
    cat "$work/log" >> "$work/logs"
  done
  same "nenhum dos $count segredos no log $1" 0 "$(hide < "$work/logs")"
  same "nem senha, e-mail, cookie ou endereço de pagamento dos clientes" "6 0" \
    "$(grep -c . "$work/private") $(LC_ALL=C grep -acFf "$work/private" "$work/logs" || true)"
}

used() { docker stats --no-stream --format '{{.MemUsage}}' "$(id "$1")" | awk '{ n = $1 + 0; if ($1 ~ /GiB/) n *= 1024; if ($1 ~ /KiB/) n /= 1024; printf "%d", n + 0.5 }'; }
memory() {
  local s used total=0
  printf '  %-15s %9s %9s %9s\n' "$1" medida esperada limite
  for s in $services; do
    used=$(used "$s")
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

step "Dois clientes, pelas portas publicadas"
password="uma senha só do smoke"
call() { # pessoa, resposta esperada, método, rota e corpo: mostra o corpo da resposta
  local got
  got=$(curl -s --max-time 10 -b "$work/$1" -c "$work/$1" -X "$3" -H 'Content-Type: application/json' -H "Idempotency-Key: $(uuidgen)" \
    ${5:+-d "$5"} -o "$work/answer" -w '%{http_code}' "$app/v1$4") || true
  [[ $got == "$2" ]] || fail "$1: $3 $4: esperado $2, veio $got: $(cat "$work/answer")"
  cat "$work/answer"
}
value() { grep -o "\"$1\":[^,}]*" | head -1 | cut -d: -f2- | tr -d '"'; }
for who in ana bia; do
  call $who 201 POST /users "{\"email\":\"$who@exemplo.test\",\"display_name\":\"$who\",\"password\":\"$password\"}" > /dev/null
done
wallet_ana=$(call ana 201 POST /wallets '{"name":"Dia a dia"}' | value id)
wallet_bia=$(call bia 201 POST /wallets '{"name":"Dia a dia"}' | value id)
deposit=$(call ana 202 POST /deposits "{\"wallet_id\":\"$wallet_ana\",\"amount_cents\":10000}" | value id)
deposit_is() { call ana 200 GET "/deposits/$deposit" | value status; }
until_is "o provedor criou a cobrança" awaiting_payment 20 deposit_is
payment=$(call ana 200 GET "/deposits/$deposit" | value payment_url)
own="http://provider.localhost:$(port 18090)/"
same "a página de pagamento é a do provedor" "$own" "${payment%"${payment#"$own"}"}"
payment=${payment#"$own"} # daqui em diante pelo 127.0.0.1, porque nem todo computador resolve provider.localhost no curl
account=$(curl -s --max-time 5 "$provider/$payment" | sed -n 's/.*<option value="\([^"]*\)">.*/\1/p' | head -1)
same "a página do provedor diz que foi pago" 1 "$(curl -sL --max-time 10 -d action=pay --data-urlencode "account=$account" "$provider/$payment" | grep -c '<p class="status">Pago</p>')"
until_is "o depósito foi creditado" credited 20 deposit_is
call ana 201 POST /transfers "{\"source_wallet_id\":\"$wallet_ana\",\"destination_wallet_id\":\"$wallet_bia\",\"amount_cents\":2500}" > /dev/null
statement() { call "$1" 200 GET "/wallets/$2/statement" | grep -oE '"(amount|balance_after)_cents":-?[0-9]+' | cut -d: -f2 | xargs; }
statements() { echo "$(statement ana "$wallet_ana") | $(statement bia "$wallet_bia")"; }
money="-2500 7500 10000 10000 | 2500 2500" # valor e saldo depois dele, do mais novo para o mais antigo
same "extrato e saldo dos dois" "$money" "$(statements)"
notified() { call bia 200 GET /notifications | value kind; }
until_is "quem recebeu foi avisado" transfer_received 20 notified
none_waiting() { core_sql "SELECT count(*) FROM outbox_events WHERE published_at IS NULL"; }
until_is "todos os eventos saíram para o NATS" 0 30 none_waiting
{ printf '%s\n' "$password" ana@exemplo.test bia@exemplo.test "${payment##*/}"; awk '$6 == "flowbank_app" { print $7 }' "$work/ana" "$work/bia"; } > "$work/private"

step "Conjuntos de conexões"
# Com a tabela de sessões travada, cada pedido segura uma conexão até o prazo, e o conjunto enche. O ping é do /readyz, que tem uma
# conexão só dele.
core_sql "BEGIN; LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(60)" >/dev/null 2>&1 & lock=$!
holder="FROM pg_locks WHERE relation = 'sessions'::regclass AND mode = 'AccessExclusiveLock' AND granted"
locked() { core_sql "SELECT count(*) $holder"; }
until_is "a tabela de sessões está travada" 1 20 locked
for i in $(seq 40); do
  status -b "flowbank_app=$(printf '%043d' "$i")" "$app/v1/me" >/dev/null &
  status -b "flowbank_admin=$(printf '%043d' "$i")" "$admin/v1/me" >/dev/null &
done
pools() { core_sql "SELECT string_agg(usename || ' ' || n, ', ' ORDER BY usename) FROM (SELECT usename, count(*) n FROM pg_stat_activity WHERE usename IN ('core_api', 'core_admin') AND query <> '-- ping' GROUP BY 1) p"; }
until_is "20 no core-api e 10 no core-admin, e não mais" "core_admin 10, core_api 20" 5 pools
core_sql "SELECT pg_terminate_backend(pid) $holder" >/dev/null
wait "$lock" || true
until_is "o core volta depois do aperto" "200 200 200 200" 15 ready

step "Conexões que pedem muito e não leem"
# Dentro da regra de carga de etapas.md: 70 por porta, até 256 KB enviados em cada uma, menos de 20 s, e fecha tudo antes de sair.
script() { curl -s --max-time 5 "$1/" | grep -o '/assets/[^"]*\.js'; }
answers() { within 5 docker ps >/dev/null || fail "docker ps deu erro ou passou de 5 s: pare a carga nesta máquina e não repita a prova"; }
answers
docker run -d --name "$project-hoarder" --network "${project}_publish" --user "$uid:$uid" --cap-drop ALL "$probe_image" perl -MSocket -MIO::Socket::INET -MIO::Select -e '
  $SIG{TERM} = sub { exit 1 }; $SIG{PIPE} = "IGNORE"; $| = 1;
  my (@open, %sent, %all, %port, %full);
  for my $port (18080, 18081, 18090) { my $all = substr("GET @{[shift]} HTTP/1.1\r\nHost: x\r\n\r\n" x 9000, 0, 256 << 10); for (1 .. 70) {
    my $s = IO::Socket::INET->new(PeerAddr => "gate.publish", PeerPort => $port, Timeout => 3) or next;
    setsockopt($s, SOL_SOCKET, $_, 16 << 10) for SO_SNDBUF, SO_RCVBUF;
    $s->blocking(0); push @open, $s; $sent{$s} = 0; $all{$s} = $all; $port{$s} = $port } }
  my $writing = IO::Select->new(@open);
  for (my $end = time + 5; time < $end && $writing->count;) { for my $s ($writing->can_write(1)) {
    my $n = syswrite($s, $all{$s}, 8192, $sent{$s}); $sent{$s} += $n // 0;
    $writing->remove($s) if $sent{$s} >= length $all{$s} || (!defined $n && !$!{EAGAIN}) } } # enviou tudo, ou caiu
  $full{$port{$_}}++ for $writing->handles;
  print STDERR "sem espaço para enviar no provider: ", $full{18090} // 0, "\n";
  print scalar(@open), " abertas; sem espaço para enviar: $full{18080} no cliente, $full{18081} no administrador\n";
  sleep 6; close $_ for @open' "$(script "$app")" "$(script "$admin")" / >/dev/null
opened() { docker logs "$project-hoarder"; } # só a saída normal
# As respostas do provedor são curtas demais para encher também a ida dele.
until_is "70 conexões por porta, nas aplicações cheias também na ida" "210 abertas; sem espaço para enviar: 70 no cliente, 70 no administrador" 25 opened
opened 2>&1 >/dev/null | sed 's/^/  /'
answers
echo "  gate com elas abertas: $(used gate) MB de 64"
same "o gate não reiniciou nem foi morto" "0 true" "$(each gate '{{.RestartCount}} {{.State.Running}}')"
same "quem abriu as conexões fechou todas e terminou" 0 "$(docker wait "$project-hoarder")"
remember "$project-hoarder"
docker rm -v "$project-hoarder" >/dev/null
answers
until_is "tudo atende depois" "200 200 200 200" 25 ready

step "Conexões esgotadas, como em operacao.md"
# Os mesmos dois comandos de lá, sem exec no banco.
docker run -d --rm --name "$project-intruder" --network "${project}_core-db" --user "$uid:$uid" --cap-drop ALL "$probe_image" bash -c '
  for n in 11 12 13 14 15; do
    eval "exec $n<>/dev/tcp/postgres-core/5432"
    printf "\0\0\0\051\0\003\0\0user\0core_api\0database\0flowbank\0\0" >&$n
  done
  trap exit TERM; sleep 20 & wait' >/dev/null
stuck() { docker compose top postgres-core | grep -oE '[0-9.]+\([0-9]+\) authentication' | cut -d'(' -f1 | sort | uniq -c | xargs; }
intruder=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$project-intruder")
until_is "o primeiro comando conta as conexões paradas e diz o endereço" "5 $intruder" 8 stuck
same "o segundo comando diz de que container é o endereço" "$project-intruder" \
  "$(docker network inspect "${project}_core-db" --format '{{range .Containers}}{{.IPv4Address}} {{.Name}}{{println}}{{end}}' | sed -n "s:^$intruder/[0-9]* ::p")"
docker stop -t 5 "$project-intruder" >/dev/null
until_is "parar o container solta as conexões na hora" "" 5 stuck
same "o core continuou atendendo" "200 200 200 200" "$(ready)"

step "Memória"
memory "depois do uso"

step "Nada escrito fora dos volumes"
for s in $services; do
  docker diff "$(id "$s")" > "$work/diff"
  same "$s" "" "$(grep -vE ' /(run|run/secrets.*|data|etc|etc/nats.*|docker-entrypoint-initdb.d.*|tmp|var|var/run.*|run/postgresql|var/lib|var/lib/postgresql)$' "$work/diff" || true)"
done

step "Parar, apagar os containers e subir de novo"
docker compose stop 2>/dev/null
clean_log "depois do uso"
for s in $services; do same "$s terminou sozinho" "0 false" "$(each "$s" '{{.State.ExitCode}} {{.State.OOMKilled}}')"; done
docker compose down 2>/dev/null
docker compose up -d --wait 2> "$work/up" || { cat "$work/up" >&2; fail "o segundo docker compose up"; }
until_is "o core atende de novo" "200 200 200 200" 15 ready
same "os administradores continuam lá" 2 "$(admins)"
same "a sessão, o extrato e o saldo dos clientes também" "$money" "$(statements)"
clean_log "da segunda subida"
