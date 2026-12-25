# O que foi testado no desenho

Em 24/12/2026, os esquemas e os mecanismos foram postos à prova com PostgreSQL 18.7, NATS 2.15.4 e SQLite temporários, fora do repositório e do Docker. Os roteiros eram descartáveis, em JavaScript, e não fazem parte da entrega. **Isto prova o desenho, não a implementação:** o QA deve refazer tudo contra o código em Go.

Os resultados são do esquema atual, salvo os marcados com **¹**, que vêm da primeira proposta, e os marcados com **²**, da segunda. O mecanismo deles não mudou e eles não foram repetidos. A [fila de eventos](#fila-de-eventos) mudou por último, e só essa seção foi feita com o esquema de agora; o que mudou nele são recusas novas, um índice e menos permissões. Os da seção [Entre serviços](#entre-serviços) são da versão que o dono aprovou, commit fc2444b: o ajuste seguinte não tocou na publicação de eventos.

Cada processo usou a sua própria credencial (`core_api`, `core_admin`, `core_worker`), inclusive na reconciliação. O dono das tabelas só aparece para montar cenários e para fazer o papel de quem tomou o banco.

## O que as duas revisões encontraram

O mesmo roteiro, com 36 conferências, rodou na versão revisada (commit 35aba44) e na atual. **Antes, 28 falhavam. Agora, nenhuma.**

| Tentativa | Antes | Agora |
|---|---|---|
| Transferência com a chave igual ao id de um depósito ou de um estorno | Impedia o crédito ou o estorno | Creditado; estornado |
| Reconciliar e registrar reprocessamento com `core_worker`; contar mensagens mortas com `core_admin` | Sem permissão | Funcionam; o conteúdo das mensagens continua fechado |
| Marcar estorno como aprovado sem aprovação ou sem movimento; negar em nome de cliente | Aceito | Recusado |
| Aprovar estorno pedido há 8 dias | Aceito | Recusado |
| `core_admin` lendo a senha de clientes | Lia | Recusado; só confere a de administradores |
| `core_api` zerando ou inflando o contador de tentativas de administradores | Conseguia | Não enxerga e não grava |
| Segunda prova da auditoria na mesma posição | Recusada | Guardada |
| Administrador vendo se um cliente tem segundo fator | Sempre "desligado" | Correto |
| Administrador concluindo alerta sobre si, ou trocando conclusão já dada | Aceito | Recusado |
| Dois pedidos iguais pendentes; pedido antigo desfazendo bloqueio ou redução mais novos; `raise_limit` para baixo | Aceito | Recusado |
| Estorno entre carteiras da mesma pessoa | Aceito | Recusado |
| Aprovação, ato ou pedido pendente de administrador removido | Valiam | Não contam; pedido cancelado |
| Uso diário de depósitos adulterado | Passava na conferência | Acusado |

## Pedido e proteção ao mesmo tempo

A última revisão achou uma brecha que o roteiro acima não via: um pedido **ainda não gravado** quando a proteção roda. Cada linha abre a transação do pedido, roda a proteção, grava o pedido e tenta confirmá-lo com outra pessoa.

| Corrida | Em fc2444b | Agora |
|---|---|---|
| Desbloqueio pedido, carteira bloqueada de novo | Confirmado: a carteira ficou desbloqueada | A proteção espera, cancela o pedido, e a confirmação é recusada |
| Pedido de um administrador que está sendo removido | Confirmado | Cancelado e recusado |
| Aumento pedido, a própria pessoa baixa o limite | Confirmado: limite de R$ 90.000,00 | Cancelado e recusado; vale o limite baixado |
| O mesmo, com a redução feita por um administrador | Confirmado: limite de R$ 90.000,00 | Cancelado e recusado |
| A remoção começou antes, e o removido pede algo | Aceito | Recusado |
| 12 conexões misturando todos esses atos por 8 segundos, sobre 4 pessoas | Pedidos antigos confirmados depois de uma proteção mais nova: 4 | **Nenhum**; nenhum deadlock, em três rodadas |

Tirando só as duas travas do esquema atual, as cinco primeiras voltam a falhar. Uma proteção espera no máximo os 2 segundos em que o banco encerra uma transação parada.

## Dinheiro, limite e bloqueio

| Cenário | Resultado |
|---|---|
| 1000 transferências cruzadas entre duas carteiras | 0,9 s, nenhum deadlock, saldos exatos |
| 50 requisições simultâneas com a mesma chave | 1 transação, 49 repetições, 1 débito |
| 50 transferências de R$ 3,00 com saldo de R$ 10,00, uma para cada destino | 3 concluídas, 47 rejeitadas |
| 50 transferências simultâneas de R$ 300,00, saindo de três carteiras da mesma pessoa, limite de R$ 5.000,00 | 16 concluídas, 34 recusadas |
| O mesmo, **sem** a conferência no código | Ainda 16; o banco recusa as outras 34 |
| Controle: conferir o limite sem travar | Passaram R$ 9.000,00. A trava é o que resolve |
| 50 de R$ 300,00 sem código recente, sem segundo fator ou com fator ligado há menos de 24 horas | 3 concluídas em cada caso (R$ 900,00); as outras pedem o código ou explicam a espera |
| Ordem das recusas | Bloqueio, saldo, limite e, por último, código recente. Pedir o código não grava nada |
| Limite reduzido entre a conferência e a gravação | O banco recusa, a segunda tentativa grava a recusa, e repetir a chave devolve a mesma resposta |
| O banco recusa sempre | Desiste depois de 3 tentativas |
| Transferência aberta às 23h59 e gravada depois da meia-noite, concluída e recusada | Vale o dia em que começou; a seguinte usa o dia novo; 0 divergências |
| Bloqueio ou redução ao mesmo tempo que a confirmação do contrário, 60 vezes | A proteção vence sempre; nenhum deadlock |
| Bloqueio no meio de 40 transferências | Nenhuma concluída depois dele; sem a conferência no código, o banco recusa |
| Mesma pessoa pede e confirma o desbloqueio | Recusado; outra pessoa consegue |

## Depósito e estorno

| Cenário | Resultado |
|---|---|
| O mesmo pagamento avisado 20 vezes ao mesmo tempo | 1 crédito |
| Valor diferente do pedido | Em análise, sem crédito |
| "Pago" depois de "vencido"; "recusado" depois de "pago" | Creditado; ignorado |
| 15 pedidos de R$ 1.000,00 no mesmo dia | 10 aceitos, o teto |
| Webhook e consulta ao provedor ao mesmo tempo, 30 vezes | Sempre 1 crédito |
| 10 aprovações simultâneas do mesmo estorno | 1 aprovada, 9 já decididas, 1 movimento |
| Dois administradores aprovando ao mesmo tempo um estorno que exige dois, 30 vezes | Sempre 1 movimento |
| Pedido vencido pelo `core-worker` | Pode ser pedido de novo |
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
| Publicador parado | Aparece como atraso, não como divergência |
| Três provas sem evento novo, cada uma entregue duas vezes | 3 guardadas, nenhum alerta falso |
| `risk` perde o arquivo | Recusa iniciar; com o leitor refeito, relê 452 de 452 |
| Dono do banco do core apaga uma transferência inteira, já publicada | Reconciliação do core: 0 diferenças. **Auditoria: acusa** |
| O mesmo, **antes** da publicação | **Ninguém acusa.** É o [limite declarado](auditoria-e-risco.md) |
| Autor trocado em uma transação; transação sem evento | A auditoria acusa as duas |
| Diário reescrito, com todos os hashes refeitos | Acusado pelas provas guardadas no core |

## Fila de eventos

A revisão do publicador achou dois modos de um processo parar a fila. Estes testes usaram o código em Go da etapa 0, com PostgreSQL 18.7 e NATS 2.15.4 em containers de teste e o `init.sh` e o `nats.conf` reais. "Parou" é: o evento e os cinco seguintes ainda na fila depois de 6 segundos.

| Cenário, com `core_api` | Antes | Agora |
|---|---|---|
| 1,1 MB em `details`, ou em `trace` | Parou | O banco recusa |
| 20 KB: 10.050 listas uma dentro da outra | Parou, com menos de 64 KiB: é o Go que não consegue escrevê-las | O banco recusa |
| Nove números `1e131000`, que ocupam 262 bytes no banco | Parou: viram 1,2 MB de texto | O banco recusa |
| 16 KB de listas aninhadas, ou de `<`, que cresce seis vezes no JSON | Sai | Sai |
| Segurar as travas que alcança | Parou, na revisão | A fila anda. Das 21 funções de trava, `core_api` e `core_worker` têm uma cada; `core_admin` e `core_auditor`, nenhuma |

Com o esquema novo:

| Outros cenários | Resultado |
|---|---|
| Maior evento legítimo: alerta com 100 transações e 500 caracteres de controle no texto | 7.386 bytes. O maior ato de administrador, 3.417 |
| Alerta com 101 transações; cobrança com id de 20 KB | Recusados, sem afetar a fila |
| Numerar 500 eventos com 6 milhões na fila | 6 ms; sem o índice novo, 1,6 s. Logo depois de uma rajada, até o banco atualizar as estatísticas, ainda pode levar 1 s |
| Evento de 1,1 MB com a regra tirada pelo dono, seguindo [o procedimento](operacao.md#fila-de-eventos-parada) | Saiu 2 segundos depois de reiniciar o broker; nenhuma lacuna |
| Migração sem devolver as travas a `core_owner` | Falha: a ferramenta de migração usa uma |
| `core_auditor` abrindo conexões, antes do limite por papel | Abriu 95, e o `core_worker` não conseguiu mais entrar |
| Com o limite, os quatro papéis no máximo | `core_owner` ainda abre 5 e o superusuário, 3. Nem o papel nem `core_owner` conseguem aumentar o limite |
| Duas cópias do `core-admin` com tudo ocupado | Limite 20: `/readyz` responde 503 nas duas. Limite 22: 200 |
| 100 conexões paradas no pedido de senha, sem credencial | Ninguém entra por 59 s, nem o superusuário. **Risco aceito** |
| [Procedimento](operacao.md#conexões-esgotadas) nesse caso | Mostra o container de origem. Pará-lo libera o banco em menos de 1 s |
| O mesmo com o container do banco sem poder criar processos, com limite reduzido a 30 | `docker compose top` e `docker network inspect` ainda mostram a origem; pará-la libera o banco |
| Cópia do banco [restaurada](operacao.md#restaurar-uma-cópia-do-banco-do-core) em outro criado pelo `init.sh`, com 20 depósitos | Dados, gatilhos e permissões iguais aos do original |
| A mesma cópia em um banco sem o `init.sh` | Todos os papéis voltam a usar todas as travas, sem limite de conexões, e os avisos são os mesmos 44 |
| Migração com a conexão derrubada pelo servidor, no core e na auditoria | Nada é criado, e a versão fica `dirty` |
| Migração cujo programa perde a conexão | O PostgreSQL termina o arquivo: tudo criado, e a versão também fica `dirty` |
| [Procedimento](operacao.md#migração-interrompida) nos dois casos, com as versões 1 e 2 | A migração volta a sair sem erro, com todas as tabelas |
| Mensagem reprocessada que morre de novo, com `core_worker` | Volta a ficar em aberto, com a causa nova. Conteúdo e data não podem ser alterados |
| Cobrança recusada ou vencida com data de pagamento; paga sem ela; devolvida com outra | O banco do provedor recusa |
| Testes da etapa 0: migrações, publicador, leitores, papéis, `ledger` e `testkit` | Passam, com dois ajustes: um teste e uma função de apoio usavam travas que agora são negadas |

## Senha, código e webhook

| Cenário | Resultado |
|---|---|
| Exemplos oficiais da RFC 6238 | Conferem |
| O mesmo código 20 vezes ao mesmo tempo | 1 aceito |
| O mesmo código de recuperação 20 vezes ao mesmo tempo | 1 aceito |
| Troca de segundo fator abandonada no meio | O antigo continua valendo |
| Código do aparelho antigo e, no mesmo intervalo de 30 segundos, o do novo | Os dois aceitos; 20 confirmações ao mesmo tempo valem uma; o código do novo não serve de novo. Antes, o segundo era recusado |
| Confirmar um segredo pedido há mais de 10 minutos, ou já substituído por outro pedido | Recusado; o que valia continua |
| Baixar o próprio limite | Um evento, gravado pelo banco. Antes, nenhum |
| Segredo cifrado copiado para outra pessoa | Não abre |
| 50 palpites simultâneos, limite 5 | 5 conferidos |
| Webhook com corpo, id, chave ou destino trocado, ou com 6 minutos ² | Recusado |
| Exemplo oficial da assinatura `v2a` do Standard Webhooks ² | Confere |
| Troca de chave com duas assinaturas ² | Aceita, sem perder avisos |

## Login sob ataque

O [navegador conhecido](seguranca.md#navegador-conhecido) e os dois contadores, com o SQL executado pelos papéis reais.

| Cenário | Resultado |
|---|---|
| Uma senha tentada em 297 contas ao mesmo tempo, do mesmo endereço | 30 conferidas, 267 recebem 429 |
| Durante o ataque: a pessoa, no navegador em que já entrou | Entra |
| Durante o ataque: a mesma pessoa, com a senha certa, em navegador novo | 429 |
| Durante o ataque: entrar como A com o cookie de B | 429 |
| Cookie com id, contador, data ou assinatura trocados; de outra chave; de outro público; com data futura; de 30 dias; ilegível | 429 em todos, como se não houvesse cookie |
| 200 palpites simultâneos no navegador conhecido da própria conta | 5 conferidos |
| Trocar a senha, encerrar as outras sessões, administrador encerrar as sessões, dois administradores apagarem o segundo fator | O cookie antigo deixa de valer; o novo vale |
| Sair | O cookie continua valendo |
| 100 pessoas com a senha certa entrando juntas, de navegadores novos | 100 entram. Contando quem ainda está na fila do cálculo, 59 seriam recusadas |
| Administrador | O mesmo comportamento, com chave e contadores próprios |

## Login que cruza com uma troca de credencial

As [regras de gravação da sessão](seguranca.md#login-que-cruza-com-uma-troca-de-credencial), só em SQL, com `core_api` e `core_admin`. O esquema não mudou.

| Cenário | Sem a regra | Com a regra |
|---|---|---|
| Contador que mudou depois de lido | Sessão gravada | Nenhuma sessão gravada |
| Sessão gravada logo antes da troca | Não se aplica | A troca espera e a apaga |
| Administrador removido entre a leitura da senha e a gravação | Sessão incompleta gravada, porque a remoção não soma ao contador | Nenhuma, com `disabled_at IS NULL`, também quando a remoção ainda não terminou |
| Duas sessões encerram as outras ao mesmo tempo | As duas são aceitas e nenhuma sobra | Uma é aceita e fica; a outra, já encerrada, é recusada |
| Duas transações que somam ao contador | Com `FOR SHARE` antes do `UPDATE`: deadlock | Com o `UPDATE` primeiro: nenhum |

## Os testes falham quando a regra é quebrada?

Quebrei o algoritmo de propósito.

| Regra quebrada | O teste |
|---|---|
| 3, sem travar a carteira de origem ¹ | Falha: 19 erros do banco. Com um só destino, passaria |
| 5, sem ordem nas travas ¹ | Falha: contador de deadlocks sobe 40. Só pelo resultado, passaria |
| 7 e 15, transação sem evento | Falha: a auditoria acusa |
| 11, limite sem trava | Falha: R$ 9.000,00 passam |
| 12, bloqueio sem conferência no código | O banco recusa, como deve |
| 14, sem as travas entre pedido e proteção | Falha: as corridas acima voltam a acontecer |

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

## Provedor

| Cenário | Resultado |
|---|---|
| Saldo negativo, centavo fracionado, segunda cobrança do mesmo depósito, pagar cobrança vencida, recusar cobrança paga | O arquivo do provedor recusa todos |
| Comparação entre o core e o provedor | Separa o que confere, o que está a caminho, atraso, em análise e divergência |
| [Endereço de pagamento](contratos-eventos.md#endereço-de-pagamento) calculado, em um protótipo em Go com o esquema e o driver de verdade: 20 criações simultâneas da mesma referência | Uma cobrança; o endereço abre |
| Repetição com outro valor | Recusada; o endereço continua abrindo |
| Troca da chave, sem repetição | O endereço antigo continua abrindo |
| Troca da chave e repetição, com a cobrança pendente e com ela paga | Mesma cobrança; só o endereço novo abre |
| O exemplo da conta, em Go e em Node | Iguais |

## Contratos

- Os três OpenAPI passaram no lint do Redocly, com avisos de licença, descrição de grupos e um componente sem uso; geram Go que compila e TypeScript que passa em modo estrito.
- Nenhum valor em `float` no Go gerado.
- O login gerado em Go recebe o cookie de navegador conhecido e responde com dois `Set-Cookie`, por um `StrictMiddleware`. O teste compilou e passou.
- 1.247 eventos reais, dos sete tipos do core, criados pelos gatilhos durante os testes de dinheiro, são válidos em `events.schema.json`. Os 5.495 das corridas, com limite baixado e administrador removido, também. A prova e o alerta foram conferidos com exemplos.
- O exemplo de assinatura em [auditoria e risco](auditoria-e-risco.md) foi gerado e conferido por código.
- Situações, tipos e motivos de recusa que a API mostra são os mesmos do banco, comparados por programa.

## Saída de rede

No Docker Desktop, com alvos criados para o teste no lugar dos containers do dono: um publicado em `0.0.0.0`, um só em 127.0.0.1, um programa no computador e um serviço na máquina do Docker. Nada foi enviado aos do dono. O quarto alvo só foi tentado das redes internas e, depois, com o `gate`.

| De um container em | Alcança |
|---|---|
| Rede comum | Os três primeiros alvos, a internet e nomes de fora |
| Rede comum sem mascaramento de endereços | O mesmo |
| Rede `internal` e outra para publicar porta | O mesmo |
| Rede só `internal` | Só o quarto alvo, pelo endereço do gateway |
| Rede `internal` e `isolated` | Nada |

Depois, o Compose da etapa 0 com as quatro redes isoladas e o `gate`:

| Cenário | Resultado |
|---|---|
| Cada um dos nove containers tentando os alvos, a internet e um nome de fora | Nada. Só o `gate` alcança |
| De `core-api`, as três portas do `gate` em cada endereço dele, e o `provider` | Nada responde |
| `make smoke`, com as expectativas de rede trocadas | Todas as conferências do projeto passam |
| Parar `core-api` e `gate` com um pedido em andamento | A resposta chega, e os dois saem com 0 |
| `core-api` apagado e criado de novo, sem mexer no `gate` | Volta a atender |
| 200 conexões paradas no `gate` do **protótipo**, que não tinha limite | O site respondia. **Não vale para a versão entregue**, com 64 por porta: veja abaixo |
| Observabilidade ligada | O painel abre, e o `risk` a alcança e continua sem internet |

### O `gate` entregue, com 64 conexões por porta

Medido na versão `20176f3`, do computador, na página do cliente:

| Conexões abertas por um só programa | Resposta para os outros |
|---|---|
| 63 paradas | 3 a 5 ms |
| 64 sem enviar nada | 19 s |
| 64 ociosas depois de um pedido | 74 s |
| 200, reabertas quando caem | 14 a 15 s em cada pedido, enquanto durar |

A página do administrador continuou em 3 ms. Com 600 conexões enviando pedidos sem parar e sem ler, de dentro do Docker, o `gate` chegou ao limite de 64 MB, sem cair.

Por isso, a versão `7eaa48a` usa 8 KB por buffer, e não 32. Com 210 conexões, 70 por porta, que enviam até 256 KB e não leem, ele ocupou 42 MB, também na segunda vez seguida; com 16 KB, 54 MB. Envio sem fim, uso prolongado e reabertura em massa não foram testados nela, pela regra de carga.

### Travamento do Docker em 25/12/2026

**Às 02:23, a máquina virtual do Docker Desktop parou de responder, com os containers do dono dentro.** Eles voltaram a rodar quando o Docker foi religado, mais de 10 minutos depois.

- **O que rodava:** a carga de um revisor contra o `gate`, muito acima da do `make smoke`. Primeiro, 600 conexões com pedidos sem fim, de dentro do Docker, encerradas com `docker rm -f`. Depois, 450 conexões do computador, com blocos de 256 KB.
- **Causa provável, não provada: essa carga.** A rede da máquina virtual parou cerca de 3 s depois do começo da segunda parte. Um processador aparece preso no aviso periódico de conexão (keepalive) do TCP, e havia conexões recentes cujo outro lado tinha sido morto.
- **O que enfraquece essa explicação:** uma carga anterior, com 4.800 conexões, não travou nada; outros containers subiam e desciam na mesma hora; e o registro do Docker já estava quase mudo antes da segunda parte.
- **O que mudou:** a [regra de carga](etapas.md#carga-e-ataque-em-máquina-separada). A trava não deve ser provocada de novo para investigar.

## Peças da etapa 1

Protótipo em Go sobre o código da etapa 0, com PostgreSQL 18.7 e o papel `core_api`:

| Cenário | Resultado |
|---|---|
| `reversal_requestable`, comparado com o banco aceitar ou recusar o pedido: depósito, 90 dias vencidos, recente, entre carteiras próprias, rejeitada, com pedido aberto, vencido e negado, vistos por quem enviou, quem recebeu e um terceiro | Igual em todos |
| Transação rejeitada vista por quem receberia; qualquer uma vista por um terceiro | Fica de fora, como a que não existe |
| 40 logins somando os dois contadores, com a limpeza de **todas as linhas de uma vez** rodando junto | 10 impasses em 6 s |
| O mesmo, com uma linha por transação | Nenhum impasse, em 51 mil tentativas |
| `FOR UPDATE SKIP LOCKED` em `auth_counters` e em `sessions`, com `core_worker` | Recusado pelo banco, por falta de permissão |
| `Load` dentro da transação que grava, antes do `COMMIT` | Devolve a transação nova |
| Páginas do histórico, com uma transferência nova no meio, e do extrato | Nada se repete nem falta |
| 200 mil transações: página de 20; `Load` de 100 | Lê 4 blocos; 3 ms |

## Memória e portas

- Fora do Docker, parados: PostgreSQL 59 MB, NATS 27 MB. O resto da [tabela](operacao.md#containers) é estimativa.
- Com o `gate`: 3 MB parado e 12 MB com 200 conexões abertas, no protótipo; 7 MB e 18 MB na versão `7eaa48a`, antes e depois do `make smoke`. Os dez containers: 154 MB e 265 MB.
- As portas 18080, 18081, 18090 e 18300 estavam livres. Nomes `*.localhost` apontam para esta máquina.

## O que não foi testado

- **Docker fora do Docker Desktop:** Linux nativo, `amd64` e Docker sem root. As redes foram provadas só no Docker Desktop 29.5.3, em arm64.
- **Nada em Go** além do código gerado. As regras do `risk` são só texto; o arquivo de esquema executa.
- TLS, TLS mútuo e a troca de cada segredo. O NATS foi testado com NKey, sem TLS.
- O login no Go e no navegador: a fila de cálculo da senha, a leitura do cookie e o encerramento de sessões junto com a troca do contador foram provados em roteiro, com um atraso no lugar do Argon2id.
- A leitura antes da fila, o desconto só na mesma janela e a ordem completa das travas de credencial. São regras para o Go, com testes pedidos em [B1](etapas.md#etapa-1-conta-e-dinheiro).
- O teto de 24 horas depois de ligar o segundo fator, a ordem das recusas e as três tentativas são do código, não do banco. Foram provados só no roteiro; os testes de cada [etapa](etapas.md) devem repeti-los no Go.
- `make verify` com os seus códigos de saída, a separação do pacote do avaliador e o ensaio de restaurar a versão de referência. Só existem quando houver código.
- O processo do provedor, inclusive a consulta quando o webhook não chega.
- NATS que perde os dados e recebe tudo de novo.
- Disco cheio e queda de energia.
- Meta de carga, alertas e comportamento do navegador, que dependem do produto pronto.
- As versões do frontend instaladas todas juntas.
