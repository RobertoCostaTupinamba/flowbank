package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
)

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

// start liga a telemetria e devolve o que o processo escreveu na saída padrão desde então.
func start(t *testing.T) (shutdown func(), output func() string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, logger := os.Stdout, slog.Default()
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = stdout; slog.SetDefault(logger) })
	stop, err := Start(t.Context(), "core-api")
	if err != nil {
		t.Fatal(err)
	}
	return func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := stop(ctx); err != nil {
				t.Errorf("shutdown: %v", err)
			}
		}, func() string {
			_ = w.Close()
			b, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
}

func TestTraceIDWithoutCollector(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	shutdown, output := start(t)
	defer shutdown()

	ctx, span := otel.Tracer("test").Start(t.Context(), "operation")
	id := TraceID(ctx)
	if !hex32.MatchString(id) || id == strings.Repeat("0", 32) {
		t.Fatalf("TraceID = %q", id)
	}
	inner, innerSpan := otel.Tracer("test").Start(ctx, "step")
	if got := TraceID(inner); got != id {
		t.Errorf("inner span has trace %s, want %s", got, id)
	}
	slog.InfoContext(ctx, "first", "count", 1)
	slog.With("count", 2).InfoContext(ctx, "second")
	slog.Default().WithGroup("request").With("count", 3).InfoContext(ctx, "third", "path", "/")
	slog.Info("without a trace")
	innerSpan.End()
	span.End()

	lines := strings.Split(strings.TrimSpace(output()), "\n")
	if len(lines) != 4 {
		t.Fatalf("%d lines in the log, want 4: %q", len(lines), lines)
	}
	for i, want := range []string{id, id, id, ""} {
		var entry struct {
			TraceID string `json:"trace_id"`
			Service string `json:"service"`
			Count   int    `json:"count"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &entry); err != nil {
			t.Fatalf("line %d is not JSON: %v", i, err)
		}
		if entry.TraceID != want || entry.Service != "core-api" {
			t.Errorf("line %d: %+v; want trace_id %q and service core-api", i, entry, want)
		}
	}
	if want := `"request":{"count":3,"path":"/"}`; !strings.Contains(lines[2], want) {
		t.Errorf("group changed: %s; want %s", lines[2], want)
	}
}

// Fora de um trace ainda há um identificador, e nunca o mesmo para operações diferentes.
func TestTraceIDOutsideATrace(t *testing.T) {
	a, b := TraceID(t.Context()), TraceID(t.Context())
	if !hex32.MatchString(a) || !hex32.MatchString(b) || a == b || a == strings.Repeat("0", 32) {
		t.Fatalf("got %q and %q", a, b)
	}
}

func TestReceivedTraceparentIsKept(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	shutdown, _ := start(t)
	defer shutdown()
	const id = "4bf92f3577b34da6a3ce929d0e0e4736"
	for name, tc := range map[string]struct {
		header string
		same   bool
	}{
		"valid":       {"00-" + id + "-00f067aa0ba902b7-01", true},
		"not sampled": {"00-" + id + "-00f067aa0ba902b7-00", true},
		"malformed":   {"00-" + id + "-xyz", false},
	} {
		var got string
		h := otelhttp.NewHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = TraceID(r.Context()) }), "request")
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.Header.Set("traceparent", tc.header)
		h.ServeHTTP(httptest.NewRecorder(), r)
		if !hex32.MatchString(got) || (got == id) != tc.same {
			t.Errorf("%s: TraceID = %q, want the received one: %v", name, got, tc.same)
		}
	}
}

func TestCollectorReceivesTracesAndMetrics(t *testing.T) {
	var mu sync.Mutex
	received := map[string][]byte{}
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		received[r.URL.Path] = append(received[r.URL.Path], body...)
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	shutdown, _ := start(t)

	_, span := otel.Tracer("test").Start(t.Context(), "operation")
	span.End()
	counter, err := otel.Meter("test").Int64Counter("transactions")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(t.Context(), 1)
	shutdown() // o que ainda não foi enviado sai aqui

	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]string{"/v1/traces": "operation", "/v1/metrics": "transactions"} {
		if !bytes.Contains(received[path], []byte(want)) || !bytes.Contains(received[path], []byte("core-api")) {
			t.Errorf("%s did not receive %q from core-api (%d bytes)", path, want, len(received[path]))
		}
	}
}

// Um coletor que se cala nos traces não pode gastar o prazo das métricas.
func TestHangingTracesDoNotLoseMetrics(t *testing.T) {
	metrics, release := make(chan struct{}, 1), make(chan struct{})
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/v1/traces" {
			<-release
			return
		}
		metrics <- struct{}{}
	}))
	defer collector.Close()
	defer close(release)
	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	stop, err := Start(t.Context(), "core-api")
	if err != nil {
		t.Fatal(err)
	}
	_, span := otel.Tracer("test").Start(t.Context(), "operation")
	span.End()
	counter, err := otel.Meter("test").Int64Counter("transactions")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(t.Context(), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := stop(ctx); err == nil {
		t.Error("shutdown did not report the lost traces")
	}
	if len(metrics) == 0 {
		t.Error("the metrics were lost with the traces")
	}
}

// O coletor é opcional: fora do ar, não impede o processo de iniciar nem prende a saída.
func TestCollectorDown(t *testing.T) {
	collector := httptest.NewServer(nil)
	collector.Close()
	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	stop, err := Start(t.Context(), "core-api")
	if err != nil {
		t.Fatal(err)
	}
	ctx, span := otel.Tracer("test").Start(t.Context(), "operation")
	span.End()
	if !hex32.MatchString(TraceID(ctx)) {
		t.Error("no trace id with the collector down")
	}
	limited, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	begin := time.Now()
	_ = stop(limited)
	if took := time.Since(begin); took > 8*time.Second {
		t.Errorf("shutdown took %v", took)
	}
}

func TestWithTraceID(t *testing.T) {
	const id = "4bf92f3577b34da6a3ce929d0e0e4736"
	start(t)
	ctx, parent := otel.Tracer("test").Start(t.Context(), "loop")
	defer parent.End()

	continued, span := otel.Tracer("test").Start(WithTraceID(ctx, id), "event")
	defer span.End()
	if got := TraceID(continued); got != id {
		t.Errorf("TraceID = %s, want %s", got, id)
	}
	if !span.IsRecording() || !span.SpanContext().IsValid() {
		t.Error("the span of the event is not recorded")
	}
	for _, invalid := range []string{"", "xyz", "00000000000000000000000000000000", id[:31]} {
		if got := TraceID(WithTraceID(ctx, invalid)); got != TraceID(ctx) {
			t.Errorf("WithTraceID(%q) changed the trace to %s", invalid, got)
		}
	}
}
