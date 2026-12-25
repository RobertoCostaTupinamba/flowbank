package process

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// freeAddr devolve um endereço que ninguém usa agora.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// dial espera o servidor aceitar conexões.
func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if err == nil {
			t.Cleanup(func() { _ = c.Close() })
			return c
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

func send(t *testing.T, c net.Conn, text string) {
	t.Helper()
	if _, err := io.WriteString(c, text); err != nil {
		t.Fatal(err)
	}
}

// start roda Serve e devolve como pedir o fim e o canal com o resultado.
func start(t *testing.T, servers []Server, loops ...Loop) (stop context.CancelFunc, done chan error) {
	t.Helper()
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	t.Cleanup(stop)
	done = make(chan error, 1)
	go func() { done <- Serve(ctx, servers, loops...) }()
	return stop, done
}

func wait(t *testing.T, done chan error, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("still running after %v", limit)
		return nil
	}
}

func untilCanceled(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

func TestStopFinishesWhatIsRunning(t *testing.T) {
	addr := freeAddr(t)
	entered, finish := make(chan struct{}), make(chan struct{})
	loopStopped := make(chan struct{})
	stop, done := start(t, []Server{{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-finish
		select {
		case <-loopStopped:
			http.Error(w, "the loop ended before the request", http.StatusInternalServerError)
		default:
			_, _ = fmt.Fprint(w, "finished ", r.Context().Err())
		}
	})}}, Loop{"loop", func(ctx context.Context) error {
		defer close(loopStopped)
		return untilCanceled(ctx)
	}})
	c := dial(t, addr)
	send(t, c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	<-entered
	stop()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		other, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if errors.Is(err, syscall.ECONNREFUSED) {
			break
		}
		if err == nil {
			_ = other.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("a new connection gets %v, want refused", err)
		}
	}
	close(finish)
	response, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if body, _ := io.ReadAll(response.Body); string(body) != "finished <nil>" {
		t.Errorf("got %q", body)
	}
	if err := wait(t, done, 5*time.Second); err != nil {
		t.Errorf("stopping on request gives %v", err)
	}
	<-loopStopped
}

func TestStopGivesUpOnAStuckRequest(t *testing.T) {
	t.Parallel()
	addr := freeAddr(t)
	entered, never := make(chan struct{}), make(chan struct{})
	defer close(never)
	canceled := make(chan struct{})
	stop, done := start(t, []Server{{Addr: addr, Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(canceled)
		<-never
	})}}, Loop{"stuck loop", func(context.Context) error { <-never; return nil }})
	c := dial(t, addr)
	send(t, c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	<-entered
	asked := time.Now()
	stop()
	if err := wait(t, done, 15*time.Second); err != nil {
		t.Errorf("got %v", err)
	}
	if took := time.Since(asked); took < 9*time.Second || took > 12*time.Second {
		t.Errorf("took %v, want about 10 s", took)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Error("the stuck request was not told to stop")
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("the connection of the stuck request gives %v, want it closed", err)
	}
}

func TestALoopThatEndsBringsTheProcessDown(t *testing.T) {
	broken := errors.New("broken")
	for name, result := range map[string]error{"with an error": broken, "without one": nil} {
		t.Run(name, func(t *testing.T) {
			addr := freeAddr(t)
			otherStopped := make(chan struct{})
			_, done := start(t, []Server{{Addr: addr, Handler: http.NotFoundHandler()}},
				Loop{"publisher", func(context.Context) error { return result }},
				Loop{"other", func(ctx context.Context) error { defer close(otherStopped); return untilCanceled(ctx) }})
			err := wait(t, done, 5*time.Second)
			if err == nil || !strings.Contains(err.Error(), "publisher") || result != nil && !errors.Is(err, result) {
				t.Errorf("got %v, want an error that names the loop", err)
			}
			<-otherStopped
			if c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr); err == nil {
				_ = c.Close()
				t.Error("still listening")
			}
		})
	}
}

func TestAddressInUse(t *testing.T) {
	first := freeAddr(t)
	busy, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	_, done := start(t, []Server{{Addr: first, Handler: http.NotFoundHandler()}, {Addr: busy.Addr().String(), Handler: http.NotFoundHandler()}})
	if err := wait(t, done, 5*time.Second); !errors.Is(err, syscall.EADDRINUSE) || !strings.Contains(err.Error(), busy.Addr().String()) {
		t.Errorf("got %v", err)
	}
	if c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", first); err == nil {
		_ = c.Close()
		t.Error("the first address was left open")
	}
}

type syncBuffer struct {
	sync.Mutex
	content bytes.Buffer // sem embutir: o ReadFrom dele escaparia da trava
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	return b.content.Write(p)
}
func (b *syncBuffer) String() string { b.Lock(); defer b.Unlock(); return b.content.String() }

func TestServerLimits(t *testing.T) {
	t.Parallel()
	addr := freeAddr(t)
	start(t, []Server{{Addr: addr, Handler: TimeLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/panic" {
			w.Header().Set("Content-Type", "text/x-own")
			_, _ = io.WriteString(w, "half")
			panic(errors.New("hunter2"))
		}
		if r.URL.Path == "/empty" {
			return
		}
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/x-own")
		w.WriteHeader(http.StatusTeapot)
	}))}})
	exchange := func(t *testing.T, text string, limit time.Duration) (status int, header http.Header, body string, took time.Duration) {
		t.Helper()
		c := dial(t, addr)
		began := time.Now()
		_ = c.SetDeadline(began.Add(limit))
		send(t, c, text)
		response, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			return 0, nil, err.Error(), time.Since(began)
		}
		defer func() { _ = response.Body.Close() }()
		content, _ := io.ReadAll(response.Body)
		return response.StatusCode, response.Header, string(content), time.Since(began)
	}
	t.Run("the answer passes unchanged", func(t *testing.T) {
		if status, header, _, _ := exchange(t, "GET / HTTP/1.1\r\nHost: x\r\n\r\n", 5*time.Second); status != http.StatusTeapot || header.Get("Content-Type") != "text/x-own" {
			t.Errorf("got %d, %v", status, header)
		}
	})
	t.Run("an empty answer has no type", func(t *testing.T) {
		if status, header, body, _ := exchange(t, "GET /empty HTTP/1.1\r\nHost: x\r\n\r\n", 5*time.Second); status != http.StatusOK || header["Content-Type"] != nil || body != "" {
			t.Errorf("got %d, %v, %q", status, header, body)
		}
	})
	t.Run("a panic gives a 500 and stays private", func(t *testing.T) {
		var log syncBuffer // TestStopGivesUpOnAStuckRequest roda junto e também escreve
		before := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		status, header, body, _ := exchange(t, "GET /panic HTTP/1.1\r\nHost: x\r\n\r\n", 5*time.Second)
		slog.SetDefault(before)
		if status != http.StatusInternalServerError || header.Get("Content-Type") != "application/problem+json" || !strings.Contains(body, `"code":"internal_error"`) || strings.Contains(body, "half") {
			t.Errorf("got %d, %v, %q", status, header, body)
		}
		if text := log.String(); strings.Contains(text+body, "hunter2") || !strings.Contains(text, "*errors.errorString") || !strings.Contains(text, "serve_test.go:") {
			t.Errorf("the log has %q, want the type and the place, without the value", text)
		}
	})
	t.Run("large headers", func(t *testing.T) {
		if status, _, _, _ := exchange(t, "GET / HTTP/1.1\r\nHost: x\r\nX-Big: "+strings.Repeat("a", 32<<10)+"\r\n\r\n", 5*time.Second); status != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("got %d, want 431", status)
		}
	})
	t.Run("unfinished headers", func(t *testing.T) {
		t.Parallel()
		if _, _, _, took := exchange(t, "GET / HTTP/1.1\r\nHost: x\r\n", 9*time.Second); took > 8*time.Second {
			t.Errorf("held for %v", took)
		}
	})
	t.Run("a slow handler gets a whole 503", func(t *testing.T) {
		t.Parallel()
		status, header, body, took := exchange(t, "GET /slow HTTP/1.1\r\nHost: x\r\n\r\n", 14*time.Second)
		if status != http.StatusServiceUnavailable || header.Get("Content-Type") != "application/problem+json" ||
			!strings.Contains(body, `"code":"temporarily_unavailable"`) || took < 9*time.Second {
			t.Errorf("got %d, %v, %q after %v", status, header, body, took)
		}
	})
	t.Run("an unfinished body gets the same 503", func(t *testing.T) {
		t.Parallel()
		if status, _, body, _ := exchange(t, "POST /slow HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\nabc", 14*time.Second); status != http.StatusServiceUnavailable {
			t.Errorf("got %d, %q", status, body)
		}
	})
}
