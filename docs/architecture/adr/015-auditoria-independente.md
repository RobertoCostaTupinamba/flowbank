# ADR 015: Auditoria em outro serviço, com diário encadeado e provas cruzadas

**Situação:** aprovada pelo dono em 24/12/2026

**Motivo:** requisito

**Contexto.** O dono do banco do core pode desligar gatilhos e apagar uma transferência inteira de forma coerente. A reconciliação interna não percebe, porque lê o que foi adulterado.

**Decisão.** `audit` tem processo, banco e senha próprios. Guarda o texto exato de cada evento em um diário só de acréscimo, em que cada linha inclui o hash da anterior. Assina a cada minuto uma prova do ponto atual e da hora, que fica guardada **no core**; sem eventos novos ela continua saindo, para que silêncio signifique parada. A cada 5 minutos compara o banco do core, em leitura, com o diário, e as cobranças do provedor com os depósitos.

**Alternativas.** Tabela de auditoria no core: quem adultera o fato adultera o registro. Só exportar logs: não detecta omissão. Serviço externo de carimbo de tempo: envia dados para fora. Blockchain: resolve desconfiança entre muitas partes; aqui são duas.

**Consequências.** Adulterar um lado aparece no outro, **depois que o evento é publicado**: com a publicação parada há uma [janela sem auditoria](../auditoria-e-risco.md#a-janela-sem-auditoria). A comparação cobre transações, saldos e provas, não limites nem atos. Atraso é separado de divergência, e nenhum achado para o `core-api` sozinho. Quem controlar os **dois** bancos e a chave das provas ainda consegue enganar, e nada feito em uma máquina só impede isso. A auditoria detecta, não impede, e sua parada não para o dinheiro. O `audit` ganha leitura de transações e saldos, sem nomes nem e-mails.
