package process

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	drainTimeout   = 10 * time.Second
	headerTimeout  = 5 * time.Second
	// Os dois passam dos 10 s da requisição, contados depois dos cabeçalhos: quem responde é o limite dela, com um 503
	// que sai inteiro.
	readTimeout  = headerTimeout + requestTimeout + 5*time.Second
	writeTimeout = requestTimeout + 5*time.Second
	idleTimeout  = time.Minute
	maxHeader    = 16 << 10
)

// Server é uma porta. Com TLS, só HTTP/1.1, como sem ele, para que os prazos valham do mesmo jeito.
type Server struct {
	Addr    string
	TLS     *tls.Config // nil: sem TLS
	Handler http.Handler
}

// Loop é um trabalho que só termina quando o ctx dele termina.
type Loop struct {
	Name string
	Run  func(context.Context) error
}

// broken é o motivo de Serve ter terminado sem ninguém pedir.
type broken struct{ error }

func (b broken) Unwrap() error { return b.error }

// Serve atende e trabalha até ctx terminar, e então devolve nil. Se um laço ou um servidor terminar antes, encerra
// todo o resto e devolve o motivo: o processo nunca fica de pé pela metade.
//
// No fim, para de aceitar conexões, espera até 10 s pelas requisições em andamento e só depois encerra os laços.
func Serve(ctx context.Context, servers []Server, loops ...Loop) error {
	listeners := make([]net.Listener, len(servers))
	for i, s := range servers {
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.Addr)
		if err != nil {
			for _, open := range listeners[:i] {
				_ = open.Close()
			}
			return fmt.Errorf("escutar em %s: %w", s.Addr, err)
		}
		listeners[i] = l
	}

	// Sobrevive ao sinal: o que está em andamento ainda precisa dele.
	alive, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	ended := make(chan error, len(servers)+len(loops))
	var running sync.WaitGroup
	for _, loop := range loops {
		running.Go(func() {
			err := loop.Run(alive)
			if err == nil {
				err = errors.New("sem dizer o motivo")
			}
			ended <- fmt.Errorf("%s terminou sem ninguém pedir: %w", loop.Name, err)
		})
	}
	open := make([]*http.Server, len(servers))
	for i, s := range servers {
		open[i] = newServer(alive, s)
		go func() {
			serve := open[i].Serve
			if s.TLS != nil {
				serve = func(l net.Listener) error { return open[i].ServeTLS(l, "", "") }
			}
			ended <- fmt.Errorf("servidor em %s: %w", s.Addr, serve(listeners[i]))
		}()
		slog.InfoContext(ctx, "escutando", "address", listeners[i].Addr().String())
	}

	var cause error
	select {
	case <-ctx.Done():
	case err := <-ended:
		cause = broken{err}
	}
	drain(ctx, open)
	stop()
	if !within(releaseTimeout, running.Wait) {
		slog.WarnContext(ctx, "um laço não parou a tempo")
	}
	return cause
}

func newServer(ctx context.Context, s Server) *http.Server {
	server := &http.Server{
		Handler:           s.Handler,
		TLSConfig:         s.TLS,
		ReadHeaderTimeout: headerTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeader,
		Protocols:         new(http.Protocols),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	server.Protocols.SetHTTP1(true)
	return server
}

func drain(ctx context.Context, servers []*http.Server) {
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()
	var all sync.WaitGroup
	for _, server := range servers {
		all.Go(func() {
			if err := server.Shutdown(limited); err != nil {
				slog.WarnContext(ctx, "uma requisição não terminou a tempo e foi cortada", "error", err)
				_ = server.Close()
			}
		})
	}
	all.Wait()
}

// TimeLimit responde em problem+json quando next não consegue: 503 ao que passar de 10 s, inclusive a um corpo que não
// chega, e 500 a um pânico, que vai para o log sem o valor dele.
func TimeLimit(next http.Handler) http.Handler {
	limited := http.TimeoutHandler(LogPanic(next), requestTimeout,
		`{"title":"Serviço indisponível no momento.","status":503,"code":"temporarily_unavailable"}`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Antes de responder, o net/http ainda espera o resto do corpo. Vencer junto com o limite cancelaria a requisição
		// e tiraria o texto do 503.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(requestTimeout + time.Second))
		defer func() {
			if recover() != nil { // LogPanic já registrou; o TimeoutHandler descartou o que next escreveu
				w.Header().Set("Content-Type", problemType)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"title":"Algo deu errado.","status":500,"code":"internal_error"}`)
			}
		}()
		limited.ServeHTTP(typed{w}, r)
	})
}

const problemType = "application/problem+json"

// typed diz o tipo do 503 do TimeoutHandler, que não o diz.
type typed struct{ http.ResponseWriter }

func (w typed) WriteHeader(status int) {
	if status == http.StatusServiceUnavailable && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", problemType)
	}
	w.ResponseWriter.WriteHeader(status)
}

// LogPanic registra o tipo e o lugar de um pânico de next, que o http.TimeoutHandler perde, e o repassa. O valor não vai
// para o log: pode ter dado de alguém.
func LogPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(r.Context(), "pânico no tratador", "type", fmt.Sprintf("%T", p), "place", panicPlace())
				panic(p)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// panicPlace diz onde começou o pânico que está sendo tratado: a primeira função fora do runtime, abaixo de gopanic.
func panicPlace() string {
	callers := make([]uintptr, 64)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	for panicking := false; ; {
		frame, more := frames.Next()
		if panicking && !strings.HasPrefix(frame.Function, "runtime.") {
			return fmt.Sprintf("%s:%d", frame.File, frame.Line)
		}
		panicking = panicking || frame.Function == "runtime.gopanic"
		if !more {
			return "desconhecido"
		}
	}
}
