# ADR 022: O endereço de pagamento é calculado, não sorteado

**Situação:** decisão de arquitetura de 25/12/2026, a pedido do Tech Lead. Complementa a [ADR 017](017-provedor-e-webhook.md)

**Motivo:** requisito de segurança e de repetição

**Contexto.** Repetir o pedido de uma cobrança tem de devolver a mesma, com o endereço de pagamento. É o que salva o depósito quando a primeira resposta se perde. Mas o provedor guarda só o SHA-256 do token desse endereço, para que uma cópia do arquivo dele não abra a página de ninguém. Com um token sorteado, a repetição não teria o que devolver.

**Decisão.** O token é calculado, por HKDF, da chave privada de webhook e da referência da cobrança. A conta exata está em [contratos dos eventos](../contratos-eventos.md#endereço-de-pagamento). A repetição refaz a conta e devolve o mesmo endereço. O arquivo continua só com o hash, que é por onde a página acha a cobrança. Nem contrato, nem esquema, nem segredos mudam.

**Alternativas.**

| Opção | Por que não |
|---|---|
| Sortear outro token a cada repetição e invalidar o anterior | Dois pedidos simultâneos podem deixar guardado no core o endereço que o outro invalidou. A pessoa não consegue pagar, e aquele valor do teto do dia se perde |
| Guardar o token, ou guardá-lo cifrado | O primeiro abre todas as páginas a quem copiar o arquivo. O segundo muda o esquema e também pede uma chave |
| Um segredo só para isto | Separa melhor os usos, mas é mais um arquivo para criar, montar e trocar. Não protege mais: quem tem a chave de webhook já pode dizer que qualquer cobrança foi paga, o que é pior do que abrir a página dela |
| A chave do certificado TLS | Certificados são trocados com mais frequência, e o endereço mudaria junto |

**Consequências.** A chave de webhook passa a ter dois usos. O texto fixo que entra na conta os separa, e o token não revela a chave. Trocar a chave não invalida os endereços já entregues, porque a página procura pelo hash gravado. Se um pedido se repetir depois da troca, o endereço é refeito com a chave nova e o anterior deixa de abrir. O core só repete enquanto não guardou nenhum, então quase nunca alguém tem o anterior. A exceção pede três coisas juntas: dois `core-worker` pedindo a mesma cobrança e a troca da chave entre um pedido e o outro. Nesse caso a pessoa pode ficar com um endereço que não abre, a cobrança vence em 24 horas e nenhum dinheiro se move.
