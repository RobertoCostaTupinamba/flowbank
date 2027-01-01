GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
GOVULNCHECK   := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
GITLEAKS      := go run github.com/zricethezav/gitleaks/v8@v8.30.1
GOTEST        := go test -race

# Grupos de teste do CI, um job cada. "resto" não lista pacotes: é o que sobra dos outros, então pacote novo cai nele.
SHARDS         := cmd identity fila
shard_cmd      := flowbank/cmd
shard_identity := flowbank/core/internal/identity
shard_fila     := flowbank/core/internal/deposits flowbank/core/internal/messaging flowbank/core/internal/notifications flowbank/pkg/platform/bus

# Imagens que os testes sobem, tiradas do próprio código. Imagem de outro nome só fica fora do cache.
TEST_IMAGES = git grep -hoE '"(postgres|nats|testcontainers/ryuk):[0-9][^"]*"' -- '*.go' | tr -d '"' | sort -u

.PHONY: secrets generate fmt lint test vuln leaks contracts web check smoke \
	test-shard shards images images-key

secrets: ## cria secrets/ com valores novos; recusa se ela já existir
	@test "$$(id -u)" -ne 0 || { echo "make secrets: rode com o seu usuário, não com o root; os containers usam o mesmo" >&2; exit 1; }
	@test -z "$$(tail -c 1 .env 2>/dev/null)" || echo >> .env # sem a quebra de linha, a próxima se juntaria à última
	@grep -qs '^FLOWBANK_UID=' .env || { printf 'FLOWBANK_UID=%s\n' "$$(id -u)" >> .env; echo "make secrets: FLOWBANK_UID gravado no .env"; }
	@! grep '^FLOWBANK_UID=' .env | grep -qvE '^FLOWBANK_UID=[1-9][0-9]*[[:space:]]*$$' || { echo "make secrets: FLOWBANK_UID no .env tem de ser só um número, sem aspas, e nunca 0; ponha $$(id -u)" >&2; exit 1; }
	@go run ./deploy/secrets

generate: ## refaz o código a partir dos contratos
	go generate ./api

fmt: ## formata o código
	$(GOLANGCI_LINT) fmt

lint: ## inclui a conferência de formatação
	$(GOLANGCI_LINT) run

test:
	$(GOTEST) ./...

test-shard: ## os testes de um grupo (SHARD=), para o CI
	@pkgs='$(shard_$(SHARD))'; \
	if [ '$(SHARD)' = resto ]; then \
		all="$$(go list ./...)" || exit 1; \
		pkgs="$$(printf '%s\n' "$$all" | grep -vxF $(addprefix -e ,$(foreach s,$(SHARDS),$(shard_$(s)))))"; \
	fi; \
	test -n "$$pkgs" || { echo "grupo de teste desconhecido ou vazio: $(SHARD)" >&2; exit 1; }; \
	set -x; $(GOTEST) $$pkgs

shards: ## os nomes dos grupos, em JSON, para a matriz do CI
	@printf '["resto"'; printf ',"%s"' $(SHARDS); echo ']'

images-key: ## muda quando muda alguma imagem dos testes
	@images="$$($(TEST_IMAGES))"; test -n "$$images" && echo "$$images" | shasum -a 256 | cut -c1-16

images: ## carrega as imagens dos testes de IMAGES_TAR; sem o arquivo, baixa e grava
	@test -n '$(IMAGES_TAR)' || { echo "make images: falta IMAGES_TAR" >&2; exit 1; }
	@if [ -f '$(IMAGES_TAR)' ]; then docker load -i '$(IMAGES_TAR)'; else \
		images="$$($(TEST_IMAGES))"; test -n "$$images" || exit 1; \
		for image in $$images; do docker pull -q "$$image" || exit 1; done; \
		docker save -o '$(IMAGES_TAR)' $$images; \
	fi

vuln: ## consulta a base pública de vulnerabilidades do Go
	$(GOVULNCHECK) ./...

leaks: ## histórico versionado e o que ainda não foi para um commit
	@git rev-parse --git-dir >/dev/null # fora do git, o gitleaks não examina nada e sai com 0
	$(GITLEAKS) git --no-banner --redact .
	$(GITLEAKS) git --no-banner --redact --pre-commit .
	$(GITLEAKS) git --no-banner --redact --pre-commit --staged .

# Cópias iguais às aprovadas e código gerado em dia, mesmo antes do commit.
contracts:
	go test -count=1 ./api
	@files="$$(sed -n 's/.* -o \([^ ]*\) .*/api\/\1/p' api/generate.go)"; \
	test -n "$$files" || { echo "nenhum arquivo gerado encontrado em api/generate.go" >&2; exit 1; }; \
	before="$$(cat $$files | shasum -a 256)"; \
	go generate ./api || exit 1; \
	test "$$before" = "$$(cat $$files | shasum -a 256)" || { echo "código gerado estava desatualizado; confira e grave o que make generate produziu" >&2; exit 1; }

web: ## tipos, lint, formatação, testes, compilação e vulnerabilidades das duas aplicações
	cd web && npm ci --no-audit && npm run check

# fmt altera arquivos; aqui quem confere a formatação é o lint.
check: contracts lint test web vuln leaks
	@echo "make check: tudo certo"

smoke: ## sobe tudo no Docker, em um projeto só da prova, confere e apaga
	@tests/smoke/smoke.sh
