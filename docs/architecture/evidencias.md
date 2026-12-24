# O que foi testado nesta proposta

Em 24/12/2026, antes de escrever os documentos, o esquema e o algoritmo foram postos à prova em um PostgreSQL 18.7 temporário, fora do repositório e sem Docker. Os roteiros eram descartáveis, em JavaScript, e não fazem parte da entrega. **Isto prova o desenho, não a implementação:** o QA deve refazer tudo contra o código em Go.

## Dinheiro e concorrência

| Cenário | Resultado |
|---|---|
| 1000 transferências cruzadas entre as mesmas duas carteiras, 60 conexões | Nenhum deadlock; saldos exatos |
| Controle: 200 iguais, **sem** ordenar as travas | Em duas execuções, 71 e 113 deadlocks, e quase todas as demais esgotaram a espera. A ordenação é o que resolve |
| 50 requisições simultâneas com a mesma chave | 1 transação, 49 repetições, 1 débito |
| Mesma chave com outro valor | Recusada |
| 50 transferências de R$ 3,00 com saldo de R$ 10,00 | 3 concluídas, 47 rejeitadas, saldo R$ 1,00 |
| 20 estornos simultâneos da mesma transferência | 1 concluído, 19 recusados |
| Estorno com o valor já gasto | Rejeitado, saldo intacto; após depósito e com chave nova, concluído |

## Ataques diretos ao banco

As 20 tentativas foram recusadas: alterar saldo, criar carteira com saldo, alterar ou apagar histórico (inclusive como dono das tabelas), transação sem lançamentos, com um lado só, com valores diferentes ou com terceiro lançamento, rejeitada com lançamento, depósito saindo de carteira, transferência saindo da conta do sistema, saldo negativo, valor zero, valor acima do limite, mesma conta nos dois lados, estorno de outro valor, segundo estorno e estorno de estorno.

## Quedas

O processo foi morto com `SIGKILL` em quatro pontos: com as contas travadas, depois dos lançamentos, antes do COMMIT e depois dele. Nos três primeiros nada ficou gravado. No último, a transação ficou. Repetir com a mesma chave resultou em exatamente um débito nos quatro casos.

## Eventos

| Cenário | Resultado |
|---|---|
| 2000 eventos, 4 workers, 10% das entregas desfeitas antes do COMMIT | 1999 avisos, nenhum repetido |
| Evento que sempre falha | Morto após 8 tentativas, sem segurar os outros |
| 100 eventos entregues de novo | Nenhum aviso repetido |

## Reconciliação

| Cenário | Resultado |
|---|---|
| Depois de todos os testes acima | 0 divergências |
| 20 execuções com transferências em andamento | 0 falsos alarmes |
| Saldo alterado, lançamentos e evento apagados por superusuário | As cinco verificações acusaram |

## Tempos

Servem para ordem de grandeza. Um Mac rápido, sem Docker, com a configuração padrão de gravação do PostgreSQL no macOS, que confirma antes de o disco garantir. No Docker será mais lento.

| Medida | Tempo |
|---|---|
| 1000 depósitos, 60 conexões | 0,97 s |
| 2000 transferências entre 20 carteiras, 60 conexões | 0,37 s |
| Reconciliação com 200 mil transações | 0,61 s |
| 50 linhas de extrato | menos de 1 ms |
| 30 dias de movimento de uma carteira com cerca de 20 mil lançamentos | 57 ms |

## Contratos

- O OpenAPI passou no lint do Redocly, sem contar os avisos de licença e de descrição de grupos.
- O código Go gerado compila, e o TypeScript gerado passa em modo estrito com uma chamada de exemplo.
- Os exemplos dos dois eventos são válidos nos seus esquemas.

## O que não foi testado

- Nada em Docker, que permaneceu parado: imagens, Compose e otel-lgtm.
- Nada em Go além da compilação do código gerado: `pgx`, sessão, limites, telemetria.
- As versões do frontend instaladas todas juntas.
- Queda do próprio PostgreSQL e disco cheio.
