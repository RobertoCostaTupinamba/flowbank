package testkit

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

// Relay fica entre um cliente e um servidor TCP e estraga a conversa quando o teste manda. Não interpreta o que
// passa, que normalmente está cifrado.
type Relay struct {
	addr, target string

	mu      sync.Mutex
	links   map[*link]struct{}
	cut     bool
	delay   time.Duration
	held    chan struct{} // nil: nada está preso; fecha em Release
	swallow chan struct{} // nil: as respostas passam
}

// link é uma conexão de cliente e a que ela abriu até o servidor.
type link struct {
	in, out net.Conn
	ctx     context.Context
	cancel  context.CancelFunc
}

func (l *link) close() {
	l.cancel()
	_ = l.in.Close()
	_ = l.out.Close()
}

// Proxy repassa conexões a target ("host:porta") até o fim do teste.
func Proxy(t *testing.T, target string) *Relay {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	// Por nome, que é o que está no certificado do servidor de teste.
	r := &Relay{addr: net.JoinHostPort("localhost", port), target: target, links: map[*link]struct{}{}}
	var running sync.WaitGroup
	running.Go(func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			running.Go(func() { r.serve(t.Context(), in) })
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		r.Cut()
		running.Wait()
	})
	return r
}

// Addr devolve o endereço a dar ao cliente, "localhost:porta".
func (r *Relay) Addr() string { return r.addr }

// Cut derruba as conexões abertas e as que vierem, até Restore.
func (r *Relay) Cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cut = true
	for l := range r.links {
		l.close()
	}
}

// Restore volta a aceitar conexões depois de Cut.
func (r *Relay) Restore() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cut = false
}

// Delay segura por d cada trecho lido daqui em diante, na ida e na volta. Zero desliga.
func (r *Relay) Delay(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.delay = d
}

// Hold prende o que passar daqui em diante, na ida e na volta, sem derrubar as conexões, até Release.
func (r *Relay) Hold() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held == nil {
		r.held = make(chan struct{})
	}
}

// Release solta, na ordem, o que Hold prendeu.
func (r *Relay) Release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held != nil {
		close(r.held)
		r.held = nil
	}
}

// SwallowResponse joga fora a próxima resposta do servidor e derruba a conexão dela: o servidor fez o que foi pedido
// e o cliente não fica sabendo. O canal fecha quando acontece. Para a resposta de um COMMIT, veja PG.SwallowCommit.
func (r *Relay) SwallowResponse() (swallowed <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.swallow == nil {
		r.swallow = make(chan struct{})
	}
	return r.swallow
}

func (r *Relay) serve(ctx context.Context, in net.Conn) {
	out, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.target)
	if err != nil {
		_ = in.Close()
		return
	}
	l := &link{in: in, out: out}
	l.ctx, l.cancel = context.WithCancel(ctx)
	defer l.close()
	r.mu.Lock()
	if r.cut {
		r.mu.Unlock()
		return
	}
	r.links[l] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.links, l)
	}()

	var ways sync.WaitGroup
	ways.Go(func() { r.copy(l, out, in, false) })
	ways.Go(func() { r.copy(l, in, out, true) })
	ways.Wait()
}

// copy leva os bytes de from a to até um dos lados fechar, e então fecha os dois.
func (r *Relay) copy(l *link, to, from net.Conn, response bool) {
	defer l.close()
	buffer := make([]byte, 32*1024)
	for {
		n, err := from.Read(buffer)
		if n > 0 {
			r.mu.Lock()
			delay, held := r.delay, r.held
			r.mu.Unlock()
			if held != nil {
				select {
				case <-held:
				case <-l.ctx.Done():
					return
				}
			}
			if delay > 0 {
				select {
				case <-time.After(delay):
				case <-l.ctx.Done():
					return
				}
			}
			if response && r.swallowNow() {
				return
			}
			if _, err := to.Write(buffer[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *Relay) swallowNow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.swallow == nil {
		return false
	}
	close(r.swallow)
	r.swallow = nil
	return true
}
