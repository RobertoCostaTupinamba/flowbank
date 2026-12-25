package process

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAddresses(t *testing.T) {
	for name, tc := range map[string]struct {
		read      func(name, fallback string) (string, error)
		value     string
		want, bad string
	}{
		"listen: default":        {ListenAddr, "", "x:1", ""},
		"listen: any interface":  {ListenAddr, ":18080", ":18080", ""},
		"listen: free port":      {ListenAddr, "127.0.0.1:0", "127.0.0.1:0", ""},
		"listen: no port":        {ListenAddr, "18080", "", "18080"},
		"listen: port name":      {ListenAddr, ":http", "", ":http"},
		"listen: port too large": {ListenAddr, ":65536", "", ":65536"},
		"host: default":          {HostAddr, "", "x:1", ""},
		"host: name only":        {HostAddr, "postgres-core", "postgres-core", ""},
		"host: with port":        {HostAddr, "localhost:5433", "localhost:5433", ""},
		"host: empty name":       {HostAddr, ":5432", "", ":5432"},
		"host: bad port":         {HostAddr, "localhost:pg", "", "localhost:pg"},
		"host: port zero":        {HostAddr, "localhost:0", "", "localhost:0"},
		"host: an address":       {HostAddr, "postgres://localhost/x", "", "postgres://localhost/x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SOME_ADDR", tc.value)
			got, err := tc.read("SOME_ADDR", "x:1")
			if tc.bad == "" {
				if err != nil || got != tc.want {
					t.Errorf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "SOME_ADDR") || !strings.Contains(err.Error(), tc.bad) {
				t.Errorf("got %q, %v; want an error with the variable and its value", got, err)
			}
		})
	}
}

func TestWebhookDestination(t *testing.T) {
	t.Setenv("WEBHOOK_DESTINATION", "") // devolve o valor original no fim
	for value, ok := range map[string]bool{"flowbank-test": true, "": false, "flowbank.local": false} {
		t.Setenv("WEBHOOK_DESTINATION", value)
		got, err := WebhookDestination()
		if ok && (err != nil || got != value) || !ok && (err == nil || !strings.Contains(err.Error(), "WEBHOOK_DESTINATION")) {
			t.Errorf("%q gives %q, %v", value, got, err)
		}
	}
	if err := os.Unsetenv("WEBHOOK_DESTINATION"); err != nil {
		t.Fatal(err)
	}
	if got, err := WebhookDestination(); err != nil || got != "flowbank-local" {
		t.Errorf("without the variable: %q, %v; want the default", got, err)
	}
}

func TestExitCode(t *testing.T) {
	failure := errors.New("some failure")
	interrupted := func(ctx context.Context) error {
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("the signal did not reach the context")
		}
		return failure
	}
	for name, tc := range map[string]struct {
		run  func(context.Context, string, func(context.Context) error) int
		body func(context.Context) error
		want int
	}{
		"task done":                {Run, func(context.Context) error { return nil }, 0},
		"task failed":              {Run, func(context.Context) error { return failure }, 1},
		"task interrupted":         {Run, interrupted, 1}, // quem espera por ela não pode seguir como se tivesse terminado
		"daemon failed":            {Daemon, func(context.Context) error { return failure }, 1},
		"daemon asked to stop":     {Daemon, interrupted, 0},
		"daemon stopped by itself": {Daemon, func(context.Context) error { return nil }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.run(t.Context(), "test", tc.body); got != tc.want {
				t.Errorf("exit code %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCloseDoesNotWaitForever(t *testing.T) {
	closed := false
	Close("quick", func() { closed = true })
	if !closed {
		t.Error("returned before the release")
	}
	stuck := make(chan struct{})
	defer close(stuck)
	start := time.Now()
	Close("stuck", func() { <-stuck })
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("waited %v", took)
	}
}
