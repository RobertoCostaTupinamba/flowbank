package testkit_test

import (
	"bufio"
	"io"
	"net"
	"testing"
	"time"

	"flowbank/pkg/testkit"
)

// echo devolve cada linha recebida e conta as que chegaram.
func echo(t *testing.T) (addr string, received <-chan string) {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	lines := make(chan string, 100)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				for s := bufio.NewScanner(c); s.Scan(); {
					lines <- s.Text()
					if _, err := io.WriteString(c, s.Text()+"\n"); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String(), lines
}

type client struct {
	net.Conn
	r *bufio.Reader
}

func dial(t *testing.T, addr string) client {
	t.Helper()
	c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(10 * time.Second)) // um erro no proxy não pode prender o teste
	return client{c, bufio.NewReader(c)}
}

func (c client) say(line string) (answer string, err error) {
	if _, err := io.WriteString(c, line+"\n"); err != nil {
		return "", err
	}
	return c.r.ReadString('\n')
}

func (c client) want(t *testing.T, line string) {
	t.Helper()
	if got, err := c.say(line); err != nil || got != line+"\n" {
		t.Errorf("said %q, heard %q, %v", line, got, err)
	}
}

// wantDropped confere que a conexão caiu, e não que só ficou muda até o prazo.
func (c client) wantDropped(t *testing.T, line string) {
	t.Helper()
	got, err := c.say(line)
	if timeout, ok := err.(net.Error); err == nil || (ok && timeout.Timeout()) { //nolint:errorlint // vem direto da conexão
		t.Errorf("said %q, heard %q, %v; want a dropped connection", line, got, err)
	}
}

func TestProxyCutsAndRestores(t *testing.T) {
	addr, _ := echo(t)
	p := testkit.Proxy(t, addr)
	c := dial(t, p.Addr())
	c.want(t, "one")
	p.Cut()
	c.wantDropped(t, "two")
	dial(t, p.Addr()).wantDropped(t, "three")
	p.Restore()
	dial(t, p.Addr()).want(t, "four")
}

func TestProxyDelays(t *testing.T) {
	addr, _ := echo(t)
	p := testkit.Proxy(t, addr)
	c := dial(t, p.Addr())
	c.want(t, "one")
	p.Delay(300 * time.Millisecond)
	start := time.Now()
	c.want(t, "two") // na conexão que já existia, na ida e na volta
	if took := time.Since(start); took < 600*time.Millisecond {
		t.Errorf("took %v, want at least 600ms", took)
	}
	p.Delay(0)
	start = time.Now()
	c.want(t, "three")
	if took := time.Since(start); took > 250*time.Millisecond {
		t.Errorf("took %v without a delay", took)
	}
}

func TestProxySwallowsOneResponse(t *testing.T) {
	addr, received := echo(t)
	p := testkit.Proxy(t, addr)
	c := dial(t, p.Addr())
	c.want(t, "one")
	<-received
	swallowed := p.SwallowResponse()
	select {
	case <-swallowed:
		t.Error("swallowed before there was a response")
	default:
	}
	c.wantDropped(t, "two")
	select {
	case got := <-received: // o servidor fez a sua parte
		if got != "two" {
			t.Errorf("the server received %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request did not reach the server")
	}
	<-swallowed
	dial(t, p.Addr()).want(t, "three") // só uma
}

func TestProxyHoldsAndReleases(t *testing.T) {
	addr, received := echo(t)
	p := testkit.Proxy(t, addr)
	c := dial(t, p.Addr())
	c.want(t, "one")
	<-received
	p.Hold()
	answered := make(chan string, 1)
	go func() { answer, _ := c.say("two"); answered <- answer }()
	select {
	case <-received:
		t.Error("the server received what was held")
	case <-time.After(200 * time.Millisecond):
	}
	p.Release()
	select {
	case answer := <-answered:
		if answer != "two\n" {
			t.Errorf("heard %q after the release", answer)
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing came after the release")
	}
	p.Hold()
	go func() { answer, _ := c.say("three"); answered <- answer }()
	time.Sleep(50 * time.Millisecond) // já preso no proxy
	p.Cut()                           // segurar não pode prender o corte nem o fim do teste
	select {
	case answer := <-answered:
		if answer != "" {
			t.Errorf("heard %q after the cut", answer)
		}
	case <-time.After(5 * time.Second):
		t.Error("the cut did not drop a held connection")
	}
}
