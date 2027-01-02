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

## Usar, com contas fictícias

Tudo é inventado: use e-mails como `ana@exemplo.test`, que nenhuma mensagem é enviada. Para ver os dois lados, abra a segunda pessoa em outro perfil do navegador.

1. **Crie as duas contas** em http://flowbank.localhost:18080, em **Criar conta**. A senha tem no mínimo 12 caracteres e não há como recuperá-la.
2. **Crie uma carteira** para cada uma, em **Carteiras**.
3. **Deposite:** **Depósitos**, **Novo depósito**, valor, **Pedir depósito**, **Acompanhar o depósito**, **Pagar na página do provedor**. A página abre em outra aba, no endereço do provedor. Escolha uma conta fictícia e **Pagar**: o depósito passa sozinho a **Creditado**. As contas A e B começam com R$ 100.000,00, e a C com R$ 50,00.
4. **Transfira:** a segunda pessoa abre a carteira dela e copia o **Código para receber**. A primeira o cola em **Transferir**. O saldo e o **Extrato** mudam dos dois lados, e quem recebeu ganha um aviso.

A página do provedor não tem uma lista: chega-se a cada cobrança pelo botão do depósito. Para repor uma conta fictícia, com o valor em centavos: `docker compose exec provider flowbank provider account fund c 10000`.

**Segundo fator:** em **Segurança**, **Ligar o segundo fator**. Confirme a senha, leia o QR code com um aplicativo autenticador, digite o código e guarde os dez códigos de recuperação. Daí em diante, a entrada pede também um código. Sem o segundo fator, cada pessoa envia até R$ 1.000,00 por dia a outras. Acima disso, só com ele ligado **há 24 horas**, e a tela pede um código de novo quando o último tem mais de 5 minutos.

**Limites por dia, para cada pessoa:** R$ 5.000,00 em envios a outras pessoas e R$ 10.000,00 em depósitos pedidos, mesmo os que não forem pagos.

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
| Conferir o código | `make check`; em cada PR e push na `main`, o GitHub roda as partes dele que a mudança afeta |
| Provar que o sistema sobe certo | `docker compose down`, depois `make smoke` |

`make smoke` usa um projeto separado, `flowbank-smoke`, com dados próprios que apaga no fim. Os seus não são tocados.

**Apagar tudo, sem volta:** `docker compose down -v` apaga os dados, inclusive a auditoria. Não há cópia de segurança. Para trocar também os segredos, apague depois `secrets/` e rode `make secrets`. Nunca troque a pasta sem apagar os dados: os bancos guardam as senhas antigas.

## Se algo falhar

- **Um banco não sobe na primeira vez**, e o log diz `init.sh: criação incompleta`: corrija a causa e apague o volume só daquele banco. Para o do core, `docker compose down` e `docker volume rm flowbank_core-data`; para o da auditoria, `flowbank_audit-data`. Ele não se conserta sozinho, para nunca passar por pronto pela metade.
- **`Permission denied` em `/run/secrets`:** o `.env` precisa ter `FLOWBANK_UID` com o número do dono de `secrets/`, que `id -u` mostra. Nunca 0, que é o root.
- **Nenhum dos três endereços abre:** veja `docker compose logs gate` e rode `docker compose restart gate`. É ele que liga o navegador ao resto.
- **Outros casos:** [Quando algo dá errado](docs/architecture/operacao.md#quando-algo-dá-errado).

## O que ainda não funciona

A conta e o dinheiro do cliente estão prontos. Ainda faltam:

- **o administrador:** já entra, busca um cliente, vê a página dele, bloqueia e desbloqueia carteiras (o desbloqueio, só com a confirmação de um segundo administrador) e acompanha a fila de pedidos; os outros atos e as outras telas ainda não existem;
- **o estorno e a redução do próprio limite:** respondem "ainda não está disponível" (501);
- **a auditoria e o risco:** ficam ligados, mas ainda não leem os eventos;
- **`make verify`, `make demo` e os comandos de conferência da documentação:** ainda não existem;
- **a observabilidade:** recebe os dados, mas não tem painéis nem alertas.
