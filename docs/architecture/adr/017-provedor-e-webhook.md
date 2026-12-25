# ADR 017: Provedor com origem finita e webhook com assinatura assimétrica

**Situação:** aprovada pelo dono em 24/12/2026

**Motivo:** requisito

**Contexto.** Depósitos devem ter origem controlada e chegar por webhook de um provedor fictício. Na proposta anterior, qualquer pessoa criava o próprio saldo.

**Decisão.** O provedor tem contas fictícias com saldo finito. Uma cobrança vence em 24 horas, e paga, recusada e vencida são finais. O core pede uma cobrança, e só o provedor pode dizer que foi paga, por webhook assinado com Ed25519 no formato Standard Webhooks. O core credita apenas pedido existente, uma vez, no valor pedido, até R$ 10.000,00 por pessoa por dia. Se o aviso não chegar, o core consulta. Valor diferente vai para análise e nunca é creditado por administrador.

**Alternativas.** HMAC, mais comum: quem confere também consegue assinar, então invadir o core permitiria forjar pagamentos. Só TLS mútuo: prova a conexão, não a mensagem guardada. Processar antes de responder: um processamento lento viraria repetição. Usar o ambiente de testes de um provedor real: sai da máquina.

**Consequências.** Nem todo aplicativo de webhook suporta a assinatura assimétrica; aqui escrevemos os dois lados. Um provedor invadido ainda pode dizer que recebeu o que não recebeu; os tetos limitam o dano. O teto de depósito conta pedidos, pagos ou não: devolvê-lo permitiria furá-lo, porque um pagamento pode ser avisado depois da recusa. O dinheiro total do sistema é limitado pelas contas do provedor.
