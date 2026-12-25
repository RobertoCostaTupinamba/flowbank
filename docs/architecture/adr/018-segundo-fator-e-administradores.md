# ADR 018: Administradores separados, segundo fator e segunda pessoa

**Situação:** aprovada pelo dono em 24/12/2026. Ser opcional para clientes é a resposta à pergunta 3 de [perguntas](../suposicoes-riscos-perguntas.md)

**Motivo:** requisito

**Contexto.** Administradores decidem sobre o dinheiro dos outros. Se houver um só, ou se ele puder criar colegas, a segunda aprovação não protege nada.

**Decisão.** Conta de administrador é outro tipo de conta, sem carteira, em outro processo e endereço. Só nasce pelo terminal. O segundo fator (TOTP) é obrigatório para ela, e cada ação sensível exige um código do aplicativo digitado nos últimos 5 minutos. Desbloquear, subir limite, apagar segundo fator e aprovar estorno alto exigem duas pessoas. Para clientes o segundo fator é opcional, com teto de R$ 1.000,00 por dia sem ele e nas 24 horas depois de ligar, religar ou trocar. Trocar exige senha e um código, do aplicativo ou de recuperação. Só o código do aplicativo confirma ações. Cada pedido que espera outra pessoa é um só por alvo e tipo, vence em 24 horas e é cancelado por proteção mais nova ou pela saída de quem pediu.

**Alternativas.** Liberar o limite inteiro assim que o segundo fator é ligado: quem roubou a senha ligaria o dele e movimentaria mais na hora. Um campo de papel na mesma conta e aplicação: uma falha na página do cliente alcançaria o administrador. Chaves de acesso (passkeys): mais fortes contra página falsa, mas pedem HTTPS ou `localhost` e um segundo caminho para quem não as tem; é o próximo passo natural. Código por SMS ou e-mail: não há canal, e são mais fracos. Tela para criar administradores: uma sessão roubada criaria o cúmplice.

**Consequências.** São necessários pelo menos dois administradores, e quem tem acesso ao terminal da máquina manda no sistema. TOTP não protege de quem engana a pessoa e usa o código na hora. Um cliente que perde aparelho e códigos depende de dois administradores. Quem descobre só a senha de um cliente sem segundo fator movimenta até R$ 1.000,00 por dia e pode [deixar o dono para fora](../seguranca.md#o-que-consegue-quem-descobriu-só-a-senha). Quem liga o segundo fator para uma compra grande espera um dia.
