# ADR 011: OpenTelemetry com um container de observabilidade

**Situação:** proposta, aguarda o dono

**Contexto.** O pedido cita OpenTelemetry, Grafana e Prometheus. O ambiente é uma máquina de desenvolvimento.

**Decisão.** A aplicação envia traces e métricas por OTLP. `grafana/otel-lgtm` reúne coletor, Prometheus, Tempo e Grafana em um container opcional. Logs ficam na saída padrão, com `trace_id`.

As métricas de atraso, eventos mortos e reconciliação saem da `api`, que as lê do banco, e os alertas disparam também sem dados: assim a parada do `worker` aparece.

**Alternativas.** Um container para cada ferramenta: quatro configurações para o mesmo resultado local. Só logs: não ligaria a transferência ao aviso que ela gerou.

**Consequências.** O FlowBank funciona sem observabilidade ligada. A imagem é indicada pelos autores para desenvolvimento e teste; produção pediria outra, sem mudar o código, porque o protocolo é o mesmo.
