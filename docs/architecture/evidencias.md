# O que foi testado nesta proposta

Em 24/12/2026, os esquemas e os mecanismos foram postos à prova com PostgreSQL 18.7, NATS 2.15.4 e SQLite temporários, fora do repositório e do Docker. Os roteiros eram descartáveis, em JavaScript, e não fazem parte da entrega. **Isto prova o desenho, não a implementação:** o QA deve refazer tudo contra o código em Go.

Os resultados são do esquema atual, salvo os marcados com **¹**, que vêm da primeira proposta e cujo mecanismo não mudou.

## Dinheiro, limite e bloqueio

| Cenário | Resultado |
|---|---|
| 1000 transferências cruzadas entre duas carteiras | 0,9 s, nenhum deadlock, saldos exatos |
| 50 requisições simultâneas com a mesma chave | 1 transação, 49 repetições, 1 débito |
| 50 transferências de R$ 3,00 com saldo de R$ 10,00, uma para cada destino | 3 concluídas, 47 rejeitadas |
| 50 transferências simultâneas de R$ 300,00, saindo de três carteiras da mesma pessoa, limite de R$ 5.000,00 | 16 concluídas, 34 recusadas |
| O mesmo, **sem** a conferência no código | Ainda 16; o banco recusa as outras 34 |
| Controle: conferir o limite sem travar | Passaram R$ 7.500,00. A trava é o que resolve |
| Bloqueio no meio de 40 transferências | Nenhuma concluída depois dele; sem a conferência no código, o banco recusa |
| Mesma pessoa pede e confirma o desbloqueio | Recusado; outra pessoa consegue |

## Depósito e estorno

| Cenário | Resultado |
|---|---|
| O mesmo pagamento avisado 20 vezes ao mesmo tempo | 1 crédito |
| Valor diferente do pedido | Em análise, sem crédito |
| "Pago" depois de "vencido"; "recusado" depois de "pago" | Creditado; ignorado |
| 15 pedidos de R$ 1.000,00 no mesmo dia | 10 aceitos, o teto |
| 10 aprovações simultâneas do mesmo estorno | 1 aprovada, 9 já decididas, 1 movimento |
| Estorno acima de R$ 1.000,00 | Exige duas pessoas; a segunda aprovação da mesma é recusada |
| Quem recebeu já gastou | Pedido continua pendente, sem saldo negativo |
| Quem recebeu está com a carteira bloqueada | O estorno acontece |

## Ataques ao banco com a credencial de cada processo

**35 de 35 recusados.** Entre eles: `core-api` criando depósito, estorno ou administrador, desbloqueando carteira ou abrindo sessão de administrador; `core-admin` criando transferência ou depósito, ou estorno sem pedido e aprovação; `core-worker` transferindo ou mudando o valor de um pedido; alteração direta de saldo, limite usado, eventos ou histórico; auditor escrevendo ou lendo e-mail.

## Entre serviços

| Cenário | Resultado |
|---|---|
| Broker morto durante 100 transferências | As 100 concluídas; eventos publicados na volta |
| Dois publicadores, mortos 9 vezes, e o auditor, morto 10 vezes | 430 de 430 eventos no diário, em ordem e sem lacuna |
| Mensagem que derruba o processo a cada entrega | Morta após 8 quedas; as outras 430 entregues sem aviso repetido |
| Um serviço usando assuntos ou leitores de outro no broker | 6 de 6 tentativas recusadas; conexão anônima também |
| Dono do banco do core apaga uma transferência inteira | Reconciliação do core: 0 diferenças. **Auditoria: acusa** |
| Autor trocado em uma transação; transação sem evento | A auditoria acusa as duas |
| Diário reescrito, com todos os hashes refeitos | Acusado pelas provas guardadas no core |

## Senha, código e webhook

| Cenário | Resultado |
|---|---|
| Exemplos oficiais da RFC 6238 | Conferem |
| O mesmo código 20 vezes ao mesmo tempo | 1 aceito |
| Segredo cifrado copiado para outra pessoa | Não abre |
| 50 palpites simultâneos, limite 5 | 5 conferidos |
| Webhook com corpo, id, chave ou destino trocado, ou com 6 minutos | Recusado |
| Exemplo oficial da assinatura `v2a` do Standard Webhooks | Confere |
| Troca de chave com duas assinaturas | Aceita, sem perder avisos |

## Os testes falham quando a regra é quebrada?

Quebrei o algoritmo de propósito.

| Regra quebrada | O teste |
|---|---|
| 3, sem travar a carteira de origem ¹ | Falha: 19 erros do banco. Com um só destino, passaria |
| 5, sem ordem nas travas ¹ | Falha: contador de deadlocks sobe 40. Só pelo resultado, passaria |
| 7 e 15, transação sem evento | Falha: a auditoria acusa |
| 11, limite sem trava | Falha: R$ 7.500,00 passam |
| 12, bloqueio sem conferência no código | O banco recusa, como deve |

## Quedas e espera

| Cenário | Resultado |
|---|---|
| Processo morto antes do COMMIT ou depois dele ¹ | Repetir com a mesma chave: sempre um débito |
| Resposta do COMMIT engolida por um proxy ¹ | A consulta pela chave encontra; repetir não debita de novo |
| PostgreSQL encerrado à força sob carga ¹ | 1061 operações confirmadas, nenhuma perdida |
| Processo congelado com a conta comum dos depósitos travada ¹ | Os outros concluem em cerca de 2,0 s |
| Pior caso: chave e as duas contas ocupadas ¹ | Erro controlado em 5,8 s, abaixo do prazo de 8 s |

## Reconciliação

| Cenário | Resultado |
|---|---|
| Depois de todos os testes de dinheiro | 0 divergências nas oito conferências |
| Saldo e extrato adulterados | Acusados em três conferências |
| [Procedimento de correção](operacao.md#corrigir-um-saldo-derivado), copiado do documento | De 3 divergências para 0; o histórico volta a ficar protegido |
| O mesmo, com o dinheiro inexistente já gasto | O banco recusa e nada muda |

## Contratos

- Os três OpenAPI passaram no lint do Redocly, com avisos de licença, descrição de grupos e um componente sem uso; geram Go que compila e TypeScript que passa em modo estrito.
- Nenhum valor em `float` no Go gerado.
- 1.235 eventos reais, criados pelos gatilhos durante os testes, são válidos em `events.schema.json`.

## Memória e portas

- Fora do Docker, parados: PostgreSQL 59 MB, NATS 27 MB. O resto da [tabela](operacao.md#containers) é estimativa.
- As portas 18080, 18081, 18090 e 18300 estavam livres. Nomes `*.localhost` apontam para esta máquina.

## O que não foi testado

- **Nada em Docker:** imagens, Compose, limites de memória e redes.
- **Nada em Go** além do código gerado. As regras do `risk` são só texto; o arquivo de esquema executa.
- TLS, TLS mútuo e a troca de cada segredo. O NATS foi testado com NKey, sem TLS.
- O processo do provedor, inclusive a consulta quando o webhook não chega.
- NATS que perde os dados e recebe tudo de novo.
- Disco cheio e queda de energia.
- Meta de carga, alertas e comportamento do navegador, que dependem do produto pronto.
- As versões do frontend instaladas todas juntas.
