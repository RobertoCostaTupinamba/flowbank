package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const wait = 3 * time.Second // só para um teste travado terminar

// behind é o serviço atrás do gate: entrega ao teste cada conexão que recebe.
func behind(t *testing.T) (string, <-chan *net.TCPConn) {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	conns := make(chan *net.TCPConn, 16)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conns <- conn.(*net.TCPConn) //nolint:errcheck // escuta TCP
		}
	}()
	return listener.Addr().String(), conns
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

type gate struct {
	address string
	stop    context.CancelFunc
	ended   chan error
}

func start(t *testing.T, to string, limit int, grace time.Duration) gate {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	g := gate{freeAddress(t), cancel, make(chan error, 1)}
	go func() { g.ended <- run(ctx, []string{g.address + "=" + to}, limit, grace) }()
	return g
}

// dial espera o gate começar a escutar.
func (g gate) dial(t *testing.T) *net.TCPConn {
	t.Helper()
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		conn, err := new(net.Dialer).DialContext(t.Context(), "tcp", g.address)
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
			_ = conn.SetDeadline(time.Now().Add(wait))
			return conn.(*net.TCPConn) //nolint:errcheck // disca TCP
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

func next(t *testing.T, conns <-chan *net.TCPConn) *net.TCPConn {
	t.Helper()
	select {
	case conn := <-conns:
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(time.Now().Add(wait))
		return conn
	case <-time.After(wait):
		t.Fatal("a conexão não chegou ao destino")
		return nil
	}
}

func (g gate) wantEnd(t *testing.T) {
	t.Helper()
	select {
	case err := <-g.ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("o gate não encerrou")
	}
}

func send(t *testing.T, conn net.Conn, text string) {
	t.Helper()
	if _, err := io.WriteString(conn, text); err != nil {
		t.Fatal(err)
	}
}

func wantRead(t *testing.T, conn net.Conn, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != want {
		t.Fatalf("lido %q, %v; esperado %q", got, err, want)
	}
}

func wantClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	_, err := io.Copy(io.Discard, conn)
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() { //nolint:errorlint // vem direto da conexão
		t.Fatal("a conexão continuou aberta")
	}
}

func TestForwardsBothWays(t *testing.T) {
	to, conns := behind(t)
	client := start(t, to, 1, wait).dial(t)
	server := next(t, conns)
	big := make([]byte, 1<<20)
	_, _ = rand.Read(big)
	for _, way := range []struct{ from, to net.Conn }{{client, server}, {server, client}} {
		go func() { _, _ = way.from.Write(big) }()
		got := make([]byte, len(big))
		if _, err := io.ReadFull(way.to, got); err != nil || !bytes.Equal(got, big) {
			t.Fatalf("os bytes não chegaram iguais: %v", err)
		}
	}
}

// Quem termina de enviar ainda recebe a resposta.
func TestOneSideClosing(t *testing.T) {
	to, conns := behind(t)
	client := start(t, to, 1, wait).dial(t)
	server := next(t, conns)
	send(t, client, "pedido")
	_ = client.CloseWrite()
	if got, err := io.ReadAll(server); err != nil || string(got) != "pedido" {
		t.Fatalf("%q, %v", got, err)
	}
	send(t, server, "resposta")
	_ = server.Close()
	if got, err := io.ReadAll(client); err != nil || string(got) != "resposta" {
		t.Fatalf("%q, %v", got, err)
	}
}

// Sem prazo, quem não fecha o seu lado, ou não lê, ocuparia um lugar para sempre.
func TestStuckClientIsReleased(t *testing.T) {
	t.Run("não fecha", func(t *testing.T) {
		to, conns := behind(t)
		g := start(t, to, 1, 100*time.Millisecond)
		g.dial(t)
		_ = next(t, conns).Close()
		g.dial(t)
		next(t, conns)
	})
	t.Run("não lê", func(t *testing.T) {
		to, conns := behind(t)
		g := start(t, to, 1, 100*time.Millisecond)
		g.dial(t)
		server := next(t, conns)
		go func() { _, _ = io.Copy(server, rand.Reader) }()
		g.dial(t)
		next(t, conns)
	})
}

func TestDestinationDown(t *testing.T) {
	g := start(t, freeAddress(t), 1, wait)
	wantClosed(t, g.dial(t))
	wantClosed(t, g.dial(t)) // a falha devolveu o lugar
}

func TestLimitMakesTheNextOneWait(t *testing.T) {
	to, conns := behind(t)
	g := start(t, to, 2, 100*time.Millisecond)
	g.dial(t)
	first := next(t, conns)
	g.dial(t)
	next(t, conns)
	third := g.dial(t)
	select {
	case <-conns:
		t.Fatal("a terceira passou do limite de duas")
	case <-time.After(200 * time.Millisecond):
	}
	_ = first.Close()
	send(t, third, "esperou")
	wantRead(t, next(t, conns), "esperou")
}

func TestStopFinishesWhatIsInProgress(t *testing.T) {
	to, conns := behind(t)
	// Prazo menor que o de wantEnd: uma discagem da volta abaixo, aceita depois do stop, segura o gate por ele inteiro.
	g := start(t, to, 2, wait/2)
	client := g.dial(t)
	server := next(t, conns)
	send(t, client, "pedido")
	wantRead(t, server, "pedido")
	g.stop()
	for refused := false; !refused; {
		conn, err := new(net.Dialer).DialContext(t.Context(), "tcp", g.address)
		if refused = err != nil; !refused {
			_ = conn.Close()
		}
	}
	send(t, server, "resposta")
	_ = server.Close()
	wantRead(t, client, "resposta")
	_ = client.Close()
	g.wantEnd(t)
}

func TestStopDoesNotWaitForever(t *testing.T) {
	to, conns := behind(t)
	g := start(t, to, 1, 100*time.Millisecond) // cheio: a espera por lugar também tem de acabar
	g.dial(t)
	next(t, conns)
	g.stop()
	g.wantEnd(t)
}

func TestInvalidRoutes(t *testing.T) {
	good := freeAddress(t) + "=core-api:18080"
	for _, routes := range [][]string{nil, {""}, {"127.0.0.1:0"}, {"127.0.0.1:0="}, {"=core-api:18080"}, {"127.0.0.1:0=core-api"}, {good, "18080=core-api:18080"}} {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		if err := run(ctx, routes, 1, 0); err == nil {
			t.Errorf("%q foi aceita", routes)
		}
		cancel()
	}
	busy, _ := behind(t)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := run(ctx, []string{busy + "=core-api:18080"}, 1, 0); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("endereço em uso: %v", err)
	}
}

// Com as três portas cheias, os buffers ficam em 16 dos 64 MB do container: o kernel e o programa gastam quase o
// dobro disso em volta deles. O Linux dobra os de socket.
func TestBuffersFitTheMemoryLimit(t *testing.T) {
	if all := 3 * perRoute * (4*2*buffer + 2*buffer); all > 16<<20 {
		t.Errorf("%d MB em buffers", all>>20)
	}

	to, conns := behind(t)
	g := start(t, to, 1, wait)
	client := g.dial(t)
	server := next(t, conns)
	send(t, client, "x")
	wantRead(t, server, "x")

	options, most := []int{syscall.SO_RCVBUF, syscall.SO_SNDBUF}, 2*buffer
	if runtime.GOOS != "linux" { // o macOS aumenta sozinho o de recepção e arredonda o de envio, que sem o limite passa de 128 KB
		options, most = options[1:], 64<<10
	}
	sockets := 0
	for fd := range 1024 { // os do gate são deste processo: um fala com o cliente, o outro com o destino
		local, _ := syscall.Getsockname(fd)
		peer, _ := syscall.Getpeername(fd)
		if port(peer) == 0 || (port(local) != addrPort(t, g.address) && port(peer) != addrPort(t, to)) {
			continue
		}
		sockets++
		for _, option := range options {
			if size, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, option); err != nil || size > most {
				t.Errorf("socket de %d para %d, opção %d: %d bytes, %v; o máximo é %d", port(local), port(peer), option, size, err, most)
			}
		}
	}
	if sockets != 2 {
		t.Fatalf("%d sockets do gate, esperados 2", sockets)
	}
}

func port(address syscall.Sockaddr) int {
	if v4, ok := address.(*syscall.SockaddrInet4); ok {
		return v4.Port
	}
	return 0
}

func addrPort(t *testing.T, address string) int {
	t.Helper()
	parsed, err := netip.ParseAddrPort(address)
	if err != nil {
		t.Fatal(err)
	}
	return int(parsed.Port())
}
