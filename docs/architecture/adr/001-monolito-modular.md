# ADR 001: Monólito modular com api e worker

**Situação:** substituída pelo [ADR 012](012-nucleo-e-servicos.md), porque praticar sistemas distribuídos passou a ser um objetivo, e a auditoria independente não cabe em um processo e um banco só. O texto abaixo é o original.

**Contexto.** Uma transferência altera duas carteiras, o histórico e o evento ao mesmo tempo. O sistema roda em uma máquina, para poucos usuários, e será construído por vários workers em paralelo.

**Decisão.** Um repositório, uma imagem e dois processos: `api` atende o usuário; `worker` entrega eventos e reconcilia. Módulos são pacotes Go. Cada um escreve só nas próprias tabelas.

**Alternativas.** Um processo só: um defeito no aviso atingiria a transferência. Microsserviços: trocariam uma transação do banco por coordenação entre serviços e exigiriam 10 ou mais containers. Comparação completa em [alternativas](../alternativas.md).

**Consequências.** A garantia financeira é do PostgreSQL. As fronteiras dependem de revisão, não de rede. `api` e `worker` são publicados juntos. Extrair um módulo depois é possível, porque os eventos já têm contrato.
