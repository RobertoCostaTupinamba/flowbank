// Package telemetry liga traces, métricas e o log JSON do processo.
package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"
)

// Start prepara a telemetria global e faz do log JSON, na saída padrão, o slog.Default do processo. Sem
// OTEL_EXPORTER_OTLP_ENDPOINT, nada é enviado, mas os traces continuam tendo id. shutdown envia o que resta;
// quem chama dá um prazo ao contexto, senão um coletor calado prende a saída.
func Start(ctx context.Context, service string) (shutdown func(context.Context) error, err error) {
	slog.SetDefault(slog.New(newHandler(slog.NewJSONHandler(os.Stdout, nil))).With("service", service))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { slog.Warn("falha na telemetria", "error", err) }))

	res := resource.NewSchemaless(semconv.ServiceName(service))
	traces := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	metrics := []metric.Option{metric.WithResource(res)}
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		traceExporter, err := otlptracehttp.New(ctx)
		if err != nil {
			return nil, err
		}
		metricExporter, err := otlpmetrichttp.New(ctx)
		if err != nil {
			return nil, errors.Join(err, traceExporter.Shutdown(ctx))
		}
		traces = append(traces, sdktrace.WithBatcher(traceExporter))
		metrics = append(metrics, metric.WithReader(metric.NewPeriodicReader(metricExporter)))
	}
	tracerProvider, meterProvider := sdktrace.NewTracerProvider(traces...), metric.NewMeterProvider(metrics...)
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func(ctx context.Context) error {
		// Juntos, para que um não gaste o prazo do outro.
		var traceErr, metricErr error
		var wg sync.WaitGroup
		wg.Go(func() { traceErr = tracerProvider.Shutdown(ctx) })
		wg.Go(func() { metricErr = meterProvider.Shutdown(ctx) })
		wg.Wait()
		return errors.Join(traceErr, metricErr)
	}, nil
}

// TraceID devolve o id do trace de ctx, em 32 caracteres hexadecimais. Fora de um trace, sorteia um a cada
// chamada, porque o banco exige um: quem precisa do mesmo id em dois lugares abre um span ou guarda o valor.
func TraceID(ctx context.Context) string {
	if span := trace.SpanContextFromContext(ctx); span.HasTraceID() {
		return span.TraceID().String()
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // nunca falha: sem aleatoriedade, o Go encerra o processo
	return hex.EncodeToString(id)
}

// WithTraceID faz o próximo span de ctx continuar o trace id, que veio guardado em um evento. Um id inválido não
// muda nada.
func WithTraceID(ctx context.Context, id string) context.Context {
	traceID, err := trace.TraceIDFromHex(id)
	if err != nil {
		return ctx
	}
	return trace.ContextWithRemoteSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID}))
}

// handler acrescenta o trace_id quando há um trace. Um sorteado no log apontaria para nada.
type handler struct {
	slog.Handler
	// withRoot refaz o mesmo Handler com mais um atributo na raiz, mesmo depois de WithGroup.
	withRoot func(slog.Attr) slog.Handler
}

func newHandler(h slog.Handler) handler {
	return handler{h, func(a slog.Attr) slog.Handler { return h.WithAttrs([]slog.Attr{a}) }}
}

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	if span := trace.SpanContextFromContext(ctx); span.HasTraceID() {
		return h.withRoot(slog.String("trace_id", span.TraceID().String())).Handle(ctx, r)
	}
	return h.Handler.Handle(ctx, r)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs), func(a slog.Attr) slog.Handler { return h.withRoot(a).WithAttrs(attrs) }}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name), func(a slog.Attr) slog.Handler { return h.withRoot(a).WithGroup(name) }}
}
