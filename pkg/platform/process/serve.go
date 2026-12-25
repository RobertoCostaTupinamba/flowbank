package process

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	drainTimeout   = 10 * time.Second
	headerTimeout  = 5 * time.Second
	// O prazo de leitura não acaba quando o corpo termina: vencido, o net/http cancela a requisição em andamento. Os
	// dois passam dos 10 s dela, contados depois dos cabeçalhos, para que o 503 saia inteiro.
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
	case cause = <-ended:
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

// TimeLimit responde 503 em problem+json ao que passar de 10 s, inclusive a um corpo que não chega.
func TimeLimit(next http.Handler) http.Handler {
	limited := http.TimeoutHandler(next, requestTimeout,
		`{"title":"Serviço indisponível no momento.","status":503,"code":"temporarily_unavailable"}`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Antes de responder, o net/http ainda espera o resto do corpo. Vencer junto com o limite cancelaria a requisição
		// e tiraria o texto do 503.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(requestTimeout + time.Second))
		w.Header().Set("Content-Type", "application/problem+json") // o de next, quando ele responde, fica no lugar deste
		limited.ServeHTTP(w, r)
	})
}
