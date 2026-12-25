# FlowBank

Uma plataforma de transações financeiras **simuladas**: carteiras, transferências, depósitos por um provedor fictício, estornos com aprovação, auditoria independente e alertas de risco. Projeto pessoal; nenhum dinheiro é de verdade.

Como e por que ele é assim: [documentação de arquitetura](docs/architecture/index.md).

## Instalar

Precisa de Docker 28 ou mais novo com Compose 5, Go 1.21 ou mais novo (ele baixa sozinho a versão do projeto) e `make`. Para `make check`, também Node 24 ou mais novo.

```sh
make secrets             # cria secrets/ e o .env, com valores novos desta máquina
docker compose up -d     # na primeira vez, baixa e constrói tudo: alguns minutos
docker compose run --rm core-migrate admin create
docker compose run --rm core-migrate admin create
```

São dois administradores porque certos atos, como um estorno acima de R$ 1.000,00, só valem quando uma segunda pessoa confirma. O comando pergunta e-mail, nome e senha, mostra um QR code para o aplicativo de autenticação e dez códigos de recuperação. **Guarde os códigos: eles não aparecem de novo.**

Rode `make secrets` com o seu usuário, sem `sudo`. Os containers usam o mesmo usuário, e só ele lê os segredos.

## Endereços

Só respondem nesta máquina.

| Endereço | O que é |
|---|---|
| http://flowbank.localhost:18080 | Aplicação do cliente |
| http://admin.localhost:18081 | Aplicação do administrador |
| http://provider.localhost:18090 | Página do provedor de pagamentos fictício |
| http://127.0.0.1:18300 | Grafana, só com a observabilidade ligada |

Uma porta já está em uso? Troque-a no `.env`. O [.env.example](.env.example) mostra as opções e como ligar a observabilidade. Os dados dela duram só até o `docker compose down`, e ela atende sem senha todos os serviços: deixe-a desligada em testes de segurança.

## Dia a dia

| Para | Comando |
|---|---|
| Ver se está tudo de pé | `docker compose ps` |
| Ver o que um serviço diz | `docker compose logs core-api` |
| Parar, sem perder os dados do FlowBank | `docker compose down` |
| Subir de novo | `docker compose up -d` |
| Atualizar depois de mudar o código | `docker compose up -d --build` |
| Conferir o código | `make check` |
| Provar que o sistema sobe certo | `docker compose down`, depois `make smoke` |

`make smoke` usa um projeto separado, `flowbank-smoke`, com dados próprios que apaga no fim. Os seus não são tocados.

**Apagar tudo, sem volta:** `docker compose down -v` apaga os dados, inclusive a auditoria. Não há cópia de segurança. Para trocar também os segredos, apague depois `secrets/` e rode `make secrets`. Nunca troque a pasta sem apagar os dados: os bancos guardam as senhas antigas.

## Se algo falhar

- **Um banco não sobe na primeira vez**, e o log diz `init.sh: criação incompleta`: corrija a causa e apague o volume só daquele banco. Para o do core, `docker compose down` e `docker volume rm flowbank_core-data`; para o da auditoria, `flowbank_audit-data`. Ele não se conserta sozinho, para nunca passar por pronto pela metade.
- **`Permission denied` em `/run/secrets`:** o `.env` precisa ter `FLOWBANK_UID` com o número do dono de `secrets/`, que `id -u` mostra. Nunca 0, que é o root.
- **Nenhum dos três endereços abre:** veja `docker compose logs gate` e rode `docker compose restart gate`. É ele que liga o navegador ao resto.
- **Outros casos:** [Quando algo dá errado](docs/architecture/operacao.md#quando-algo-dá-errado).

## O que ainda não funciona

Esta é só a fundação. O sistema sobe, guarda os administradores e protege as rotas, mas:

- as telas abrem vazias. Cadastro e login respondem "ainda não disponível" (501), e o resto pede uma sessão (401), que ainda não há como abrir;
- a auditoria e o risco ficam ligados, mas ainda não leem os eventos;
- a página de pagamento do provedor é só um aviso;
- `make verify`, `make demo` e os comandos de conferência da documentação ainda não existem;
- a observabilidade recebe os dados, mas não tem painéis nem alertas.
