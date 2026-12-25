# ADR 011: OpenTelemetry com um container de observabilidade

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** um trace passa a atravessar os serviços, e quem mede o atraso de um processo é sempre outro.

**Contexto.** O pedido cita OpenTelemetry, Grafana e Prometheus. O ambiente é uma máquina de desenvolvimento.

**Decisão.** A aplicação envia traces e métricas por OTLP. `grafana/otel-lgtm` reúne coletor, Prometheus, Tempo e Grafana em um container opcional. Logs ficam na saída padrão, com `trace_id`.

As métricas de atraso, mensagens mortas do core e reconciliação saem do `core-admin`, que as lê do banco; o `risk` emite as dele. O core vigia a auditoria, e a auditoria vigia o core. Os alertas disparam também sem dados.

**Alternativas.** Um container para cada ferramenta: quatro configurações para o mesmo resultado local. Só logs: não ligaria a transferência ao aviso que ela gerou.

**Consequências.** O FlowBank funciona sem observabilidade ligada, mas então **ninguém é avisado sozinho**: o substituto é `make verify`, um comando com código de saída, que separa atraso de divergência. A imagem é indicada pelos autores para desenvolvimento e teste; produção pediria outra, sem mudar o código, porque o protocolo é o mesmo.
