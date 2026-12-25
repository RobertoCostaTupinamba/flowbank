# ADR 021: Só um container tem saída de rede

**Situação:** decisão de arquitetura de 25/12/2026, a pedido do Tech Lead. Complementa a [ADR 020](020-identidade-dos-servicos.md)

**Motivo:** requisito de segurança

**Contexto.** Em uma rede comum do Docker, todo container alcança a internet, as portas publicadas por outros containers e, no Docker Desktop, as do próprio computador, mesmo as abertas só em 127.0.0.1. Com isso, um processo invadido do FlowBank chegaria aos bancos que o dono usa em outros projetos. Uma rede `internal` tira a saída, mas não publica porta, e ainda deixa o container alcançar o que escuta em `0.0.0.0` na máquina do Docker.

**Decisão.** `core-db`, `audit-db`, `bus` e `partner` são internas e isoladas (`internal: true` com `gateway_mode_ipv4: isolated`). Um container novo, `gate`, publica as portas de `core-api`, `core-admin` e `provider` e repassa os bytes para esses três endereços fixos. É o único do sistema com saída. Não tem segredo, não interpreta o que passa e só escuta na rede `publish`, então quem está nas outras não consegue usá-lo.

**Alternativas.**

| Opção | Por que não |
|---|---|
| Aceitar e documentar | Seis containers invadidos alcançariam os bancos do dono, o pior efeito possível deste ambiente |
| Uma rede de publicação para cada um dos três que publicam | Fecha os outros seis, mas os três que recebem dados de fora são os mais expostos e continuariam com saída |
| Uma rede de publicação comum aos três | O mesmo, e ainda ligaria `core-api` e `core-admin` à API interna do `provider`, na porta 8443 |
| Desligar o mascaramento de endereços da rede | Testado: no Docker Desktop, não fecha nada |
| Regras de firewall na máquina do Docker | Ficam fora do projeto: cada máquina teria de repeti-las, e o Compose não as confere |
| nginx ou HAProxy no lugar do `gate` | Fariam o mesmo, com uma imagem a mais para vigiar, sistema e shell |

**Consequências.** São dez containers. Com o `gate` parado, nada abre no navegador, embora o dinheiro continue certo. Como o navegador usa HTTP, um `gate` invadido leria senhas e cookies que passam por ele; por isso ele não tem lógica nenhuma além de copiar. A observabilidade, opcional, também publica porta e tem saída: fica desligada durante a avaliação de segurança. É preciso Docker 28 ou mais novo.
