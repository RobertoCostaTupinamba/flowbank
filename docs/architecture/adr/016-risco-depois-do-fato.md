# ADR 016: Detecção de suspeitas depois do fato, sem bloquear

**Situação:** aprovada pelo dono em 24/12/2026. É a resposta à pergunta 1 de [perguntas](../suposicoes-riscos-perguntas.md)

**Motivo:** a detecção é requisito; o serviço separado é prática

**Contexto.** O adendo pede detecção de operações suspeitas. Ela pode agir antes, impedindo a operação, ou depois, avisando alguém.

**Decisão.** `risk` lê os eventos, mantém seus próprios contadores em SQLite e cria alertas com regras fixas e explicáveis, no máximo um por regra, pessoa e dia. Um administrador decide o que fazer. Os limites rígidos (saldo, limite diário, código, bloqueio) continuam no core, na transação.

**Alternativas.** Consultar o `risk` antes de cada transferência: um serviço parado pararia o dinheiro ou teria de ser ignorado, e aí não protege. Bloquear a carteira sozinho: um falso alarme prende o dinheiro de alguém. Aprendizado de máquina: sem dados reais, não há o que aprender. Módulo no `core-worker`: mais barato, é o plano se o dono preferir menos peças.

**Consequências.** Um golpe rápido, dentro dos limites, termina antes do alerta. O dano máximo é o limite diário. O `risk` pode ser apagado e refeito relendo os eventos, por um [procedimento do operador](../operacao.md#refazer-o-risk): ele não tem permissão para voltar o próprio leitor, e recusa-se a iniciar com o arquivo vazio.
