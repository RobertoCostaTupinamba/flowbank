# ADR 020: Cada serviço com identidade própria, sem confiar na rede

**Situação:** aprovada pelo dono em 24/12/2026

**Motivo:** requisito de segurança, e também prática

**Contexto.** Com vários serviços, invadir um não pode dar acesso aos outros. Estar na mesma rede do Docker não prova nada.

**Decisão.** Cada processo tem papel próprio no banco, chave NKey no broker e certificado de cliente no provedor, conforme precise. Tudo entre containers usa TLS com uma autoridade certificadora local. `make secrets` cria os valores em arquivos fora do git, e cada container recebe só os seus. Banco, broker e provedor recusam o que não está na lista de cada um.

**Alternativas.** Um segredo comum entre serviços: um vazamento abre tudo. Service mesh ou SPIFFE: automatizam certificados para centenas de serviços. Vault: um serviço a mais, cuja própria chave ficaria em um arquivo. Segredos em variáveis de ambiente: aparecem em `docker inspect`, em erros e em processos filhos.

**Consequências.** A primeira instalação ganha um passo, e certificados vencem. A troca de cada segredo está descrita em [operação](../operacao.md#trocar-um-segredo). Quem lê a pasta `secrets/` tem tudo; está fora do [modelo de ameaças](../modelo-de-ameacas.md#quem-ataca).
