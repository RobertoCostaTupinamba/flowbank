# ADR 018: Administradores separados, segundo fator e segunda pessoa

**Situação:** proposta, aguarda o dono. A obrigatoriedade para clientes é a pergunta 3 de [perguntas](../suposicoes-riscos-perguntas.md)

**Motivo:** requisito

**Contexto.** Administradores decidem sobre o dinheiro dos outros. Se houver um só, ou se ele puder criar colegas, a segunda aprovação não protege nada.

**Decisão.** Conta de administrador é outro tipo de conta, sem carteira, em outro processo e endereço. Só nasce pelo terminal. O segundo fator (TOTP) é obrigatório para ela e pedido de novo em cada ação sensível. Desbloquear, subir limite, apagar segundo fator e aprovar estorno alto exigem duas pessoas. Para clientes o segundo fator é opcional, com teto de R$ 1.000,00 por dia sem ele.

**Alternativas.** Um campo de papel na mesma conta e aplicação: uma falha na página do cliente alcançaria o administrador. Chaves de acesso (passkeys): mais fortes contra página falsa, mas pedem HTTPS ou `localhost` e um segundo caminho para quem não as tem; é o próximo passo natural. Código por SMS ou e-mail: não há canal, e são mais fracos. Tela para criar administradores: uma sessão roubada criaria o cúmplice.

**Consequências.** São necessários pelo menos dois administradores, e quem tem acesso ao terminal da máquina manda no sistema. TOTP não protege de quem engana a pessoa e usa o código na hora. Um cliente que perde aparelho e códigos depende de dois administradores.
