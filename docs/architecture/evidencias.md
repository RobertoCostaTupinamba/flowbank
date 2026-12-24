# O que foi testado nesta proposta

Em 24/12/2026, antes de escrever os documentos, o esquema e o algoritmo foram postos à prova em um PostgreSQL 18.7 temporário, fora do repositório e sem Docker. Os roteiros eram descartáveis, em JavaScript, e não fazem parte da entrega. Depois da avaliação do QA, os roteiros foram refeitos com o esquema e os mecanismos novos; os números abaixo são dessa segunda rodada, salvo onde indicado. **Isto prova o desenho, não a implementação:** o QA deve refazer tudo contra o código em Go.

## Dinheiro e concorrência

| Cenário | Resultado |
|---|---|
| 1000 transferências cruzadas entre as mesmas duas carteiras, 60 conexões | Nenhum deadlock; saldos exatos |
| Controle: 200 iguais, **sem** ordenar as travas | 63 deadlocks, e 134 esgotaram a espera. A ordenação é o que resolve |
| 50 requisições simultâneas com a mesma chave | 1 transação, 49 repetições, 1 débito |
| Mesma chave com outro valor | Recusada |
| 50 transferências de R$ 3,00 com saldo de R$ 10,00, uma para cada destino | 3 concluídas, 47 rejeitadas, nenhum erro do banco, saldo R$ 1,00 |
| 20 estornos simultâneos da mesma transferência | 1 concluído, 19 recusados |
| Estorno com o valor já gasto | Rejeitado, saldo intacto; após depósito e com chave nova, concluído |
| Um estorno competindo com 10 gastos do mesmo saldo | 1 concluído, saldo zero |
| Estorno com exatamente 90 dias, e um microssegundo depois | Aceito; recusado |

### Os testes falham quando a regra é quebrada?

Quebrei o algoritmo de propósito em três regras.

| Regra quebrada | Teste antigo | Teste novo |
|---|---|---|
| 3, sem travar a carteira de origem | Passava: 3 concluídas e 47 rejeitadas | Falha: 19 erros do banco |
| 5, sem ordem nas travas, com novas tentativas | Passava: 80 de 80 concluídas | Falha: contador do PostgreSQL subiu 40 |
| 10, evento gravado fora da transação e queda após o COMMIT | Não havia como provocar | Falha: a reconciliação acusa evento ausente |

Na regra 7, o próprio banco agora recusa a transação sem `trace_id` ou em nome de outra pessoa.

## Tempo e disputa

| Cenário | Resultado |
|---|---|
| `api` congelada com a conta do sistema travada; três outras pessoas depositam | As três concluem em cerca de 2,0 s |
| Pior caso: chave e as duas contas ocupadas, uma após a outra | Termina com erro controlado em 5,8 s, abaixo do prazo de 8 s |
| Uma carteira congelada, 40 pedidos a ela, 20 conexões ocupadas | Os 40 concluem em até 2,1 s; outra pessoa, em 2,0 s |
| 200 pedidos à mesma carteira, sem congelamento | Outra pessoa conclui em cerca de 0,15 s |

## Ataques diretos ao banco

As 28 tentativas foram recusadas: alterar saldo, criar carteira com saldo, alterar ou apagar histórico (inclusive como dono das tabelas), transação sem lançamentos, com um lado só, com valores diferentes ou com terceiro lançamento, rejeitada com lançamento, depósito saindo de carteira, transferência saindo da conta do sistema, saldo negativo, valor zero, valor acima do limite, mesma conta nos dois lados, estorno de outro valor, segundo estorno, estorno de estorno, operação em nome de outra pessoa, `trace_id` nulo ou vazio, aplicação escolhendo a data ou o `id` e aplicação desligando gatilhos.

O dono das tabelas **consegue** apagar uma transferência de forma coerente sem que a reconciliação perceba. Foi demonstrado pelo QA e está nos [limites conhecidos](regras-financeiras.md#as-dez-regras-obrigatórias).

## Quedas

O processo foi morto com `SIGKILL` em quatro pontos: com as contas travadas, depois dos lançamentos, antes do COMMIT e depois dele. Nos três primeiros nada ficou gravado. No último, a transação ficou. Repetir com a mesma chave resultou em exatamente um débito nos quatro casos.

| Cenário | Resultado |
|---|---|
| Resposta do COMMIT engolida por um proxy | A consulta pela chave encontrou a transação concluída; outra pessoa, com a mesma chave, não encontrou nada; repetir não debitou de novo |
| PostgreSQL encerrado à força com carga em andamento | 1061 operações confirmadas, nenhuma perdida; 20 sem resposta, nenhuma gravada; 0 divergências |

## Eventos

| Cenário | Resultado |
|---|---|
| Evento que derruba o worker com `SIGKILL` a cada entrega | Morto após 8 quedas. Os outros 347 já estavam entregues na segunda queda, sem aviso repetido |
| Primeira rodada: 2000 eventos, 4 workers, 10% das entregas desfeitas antes do COMMIT | 1999 avisos, nenhum repetido; o que faltou era o evento preparado para falhar sempre |
| Primeira rodada: 100 eventos entregues de novo | Nenhum aviso repetido |

## Reconciliação

| Cenário | Resultado |
|---|---|
| Depois de todos os testes acima | 0 divergências |
| 20 execuções com transferências em andamento | 0 falsos alarmes |
| Saldo alterado, lançamentos e evento apagados por superusuário | As cinco verificações acusaram |
| Procedimento de correção do saldo derivado | De 3 divergências para 0; o histórico continua protegido depois |
| O mesmo, quando a pessoa já gastou o dinheiro que não existia | O banco recusa e nada muda |

## Tempos

São da primeira rodada e servem para ordem de grandeza. Um Mac rápido, sem Docker, com a configuração padrão de gravação do PostgreSQL no macOS, que confirma antes de o disco garantir. No Docker será mais lento.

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
- No servidor gerado em Go, os casos de 400 e 422 foram enviados um a um e podem ser separados como o contrato promete.
- Os exemplos dos dois eventos são válidos nos seus esquemas.

## O que não foi testado

- Nada em Docker, que permaneceu parado: imagens, Compose e otel-lgtm.
- Nada em Go além do código gerado: `pgx`, sessão, limites, telemetria.
- As versões do frontend instaladas todas juntas.
- Disco cheio e queda de energia.
- A meta de carga, o alerta por ausência de dados e o comportamento do navegador (pendências, duas abas), que dependem do produto pronto.
- A distribuição de eventos entre vários workers com o mecanismo novo de reserva: foi testada com um.
