// O gate é o único container com saída. Repassa bytes das portas publicadas para endereços fixos, sem ler nada.
// Só usa a biblioteca padrão. O motivo está em docs/architecture/adr/021-saida-de-rede.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// A conta, com as três portas cheias de quem envia e não lê: 192 conexões, cada uma com 4 buffers de socket, que o Linux
	// dobra, e 2 de cópia. São 192 × (4 × 16 + 2 × 8) KB = 15 MB. Com o que o kernel e o programa gastam em volta deles,
	// medi 42 dos 64 MB do container, também na segunda vez seguida. Com 16 KB, foram 54.
	perRoute = 64       // conexões ao mesmo tempo em cada porta; a próxima espera na fila do sistema
	buffer   = 8 << 10 // sem isto, o kernel guardaria megabytes por conexão

	patience = 15 * time.Second // mais que os 13 s que o processo atrás dele leva para encerrar
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "gate"))
	if err := run(ctx, os.Args[1:], perRoute, patience); err != nil {
		slog.Error("o gate não subiu", "error", err)
		os.Exit(1)
	}
}

// run recebe rotas escuta=destino, como gate.publish:18080=core-api:18080.
func run(ctx context.Context, routes []string, limit int, grace time.Duration) error {
	if len(routes) == 0 {
		return errors.New("faltam as rotas, no formato escuta=destino")
	}
	var conns sync.WaitGroup
	for _, route := range routes {
		from, to, _ := strings.Cut(route, "=")
		for _, address := range []string{from, to} {
			// Sem o endereço, escutaria em todas as redes, e uma alcançaria a outra por ele.
			if host, _, err := net.SplitHostPort(address); err != nil || host == "" {
				return fmt.Errorf("rota inválida: %q", route)
			}
		}
		listener, err := (&net.ListenConfig{Control: small}).Listen(ctx, "tcp", from)
		if err != nil {
			return err
		}
		context.AfterFunc(ctx, func() { _ = listener.Close() })
		conns.Go(func() { serve(ctx, &conns, listener, to, limit, grace) })
	}
	slog.Info("pronto")
	<-ctx.Done()
	done := make(chan struct{})
	go func() { conns.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(grace):
		slog.Warn("uma conexão não terminou a tempo e foi cortada")
	}
	return nil
}

func serve(ctx context.Context, conns *sync.WaitGroup, listener net.Listener, to string, limit int, grace time.Duration) {
	places := make(chan struct{}, limit)
	for {
		select {
		case places <- struct{}{}:
		case <-ctx.Done():
			return
		}
		client, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			<-places
			slog.Warn("não aceitou uma conexão", "error", err)
			time.Sleep(100 * time.Millisecond) // sem descritores, por exemplo: espera alguém sair
			continue
		}
		conns.Go(func() {
			defer func() { <-places }()
			forward(client, to, grace)
		})
	}
}

func forward(client net.Conn, to string, grace time.Duration) {
	defer func() { _ = client.Close() }()
	server, err := (&net.Dialer{Timeout: 2 * time.Second, Control: small}).DialContext(context.Background(), "tcp", to)
	if err != nil {
		slog.Warn("o destino não atende", "error", err)
		return
	}
	defer func() { _ = server.Close() }()
	pass := func(dst, src net.Conn) {
		_, _ = io.CopyBuffer(steady{dst, grace}, struct{ io.Reader }{src}, make([]byte, buffer))
		if tcp, ok := dst.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		// Um lado acabou: o outro tem prazo para terminar, e não segura o lugar para sempre.
		_ = src.SetReadDeadline(time.Now().Add(grace))
		_ = dst.SetReadDeadline(time.Now().Add(grace))
	}
	var both sync.WaitGroup
	both.Go(func() { pass(server, client) })
	both.Go(func() { pass(client, server) })
	both.Wait()
}

// small limita os buffers antes de a conexão existir. Quem é aceito herda os de quem escuta, até enquanto espera a vez.
func small(_, _ string, raw syscall.RawConn) error {
	var failed error
	err := raw.Control(func(fd uintptr) {
		failed = errors.Join(
			syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, buffer), //nolint:gosec // descritor cabe em int
			syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, buffer)) //nolint:gosec // descritor cabe em int
	})
	return errors.Join(err, failed)
}

// steady desiste de quem para de ler. Esconde também o splice, que guardaria até 1 MB por sentido
// no kernel; o io.Reader sem mais nada, em pass, faz valer o tamanho do buffer de cópia.
type steady struct {
	conn  net.Conn
	grace time.Duration
}

func (s steady) Write(p []byte) (int, error) {
	_ = s.conn.SetWriteDeadline(time.Now().Add(s.grace))
	return s.conn.Write(p)
}
