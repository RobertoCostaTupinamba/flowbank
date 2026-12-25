package testkit_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"flowbank/pkg/testkit"
)

// O programa ignora os sinais que pode ignorar, e deixa um filho: nada disso pode sobreviver ao teste.
const program = `package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	fmt.Printf("args=%v copy=%s group=%d. pid=%d.\n", os.Args[1:], os.Getenv("COPY"), syscall.Getpgrp(), os.Getpid())
	if os.Getenv("MODE") == "exit" {
		fmt.Fprintln(os.Stderr, "giving up")
		os.Exit(3)
	}
	child := exec.Command("sleep", "600")
	if os.Getenv("MODE") == "leave" {
		child.Stdout = os.Stdout // com a saída presa pelo filho, o teste demora 1 s para saber do fim
	}
	if err := child.Start(); err != nil {
		panic(err)
	}
	time.Sleep(50 * time.Millisecond)
	fmt.Println("ready")
	if os.Getenv("MODE") == "leave" {
		os.Exit(3)
	}
	time.Sleep(10 * time.Minute)
}
`

func compile(t *testing.T) (binary string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(dir, "program")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, filepath.Join(dir, "main.go")).CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	return binary
}

func ready(p *testkit.Process) func() bool {
	return func() bool { return strings.Contains(p.Output(), "ready\n") }
}

var pidLine = regexp.MustCompile(`pid=(\d+)\.`)

// waitLeft espera o programa em MODE=leave sair, sem passar por WaitExit: para Process, ele ainda está rodando.
func waitLeft(t *testing.T, p *testkit.Process) {
	t.Helper()
	p.WaitReady(t, ready(p))
	pid := number(t, pidLine, p.Output())
	eventually(t, "program gone", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func number(t *testing.T, line *regexp.Regexp, output string) int {
	t.Helper()
	m := line.FindStringSubmatch(output)
	if m == nil {
		t.Fatalf("no %v in %q", line, output)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

var groupLine = regexp.MustCompile(`group=(\d+)\.`)

// wantGone confere que não sobrou ninguém do grupo escrito em output: nem o programa, nem o filho, nem o vigia.
func wantGone(t *testing.T, output string) {
	t.Helper()
	group := number(t, groupLine, output)
	if group == syscall.Getpgrp() {
		t.Fatal("the process is in the group of the test")
	}
	eventually(t, "group gone", func() bool { return errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) })
}

func TestTwoCopiesKillAndRestart(t *testing.T) {
	binary := compile(t)
	var outputs []string
	t.Run("processes", func(t *testing.T) {
		one := testkit.Start(t, binary, []string{"worker", "-x"}, []string{"COPY=one"})
		two := testkit.Start(t, binary, nil, []string{"COPY=two"})
		one.WaitReady(t, ready(one))
		two.WaitReady(t, ready(two))
		if out := one.Output(); !strings.Contains(out, "args=[worker -x] copy=one") {
			t.Errorf("one wrote %q", out)
		}
		if out := two.Output(); !strings.Contains(out, "args=[] copy=two") {
			t.Errorf("two wrote %q", out)
		}
		outputs = append(outputs, one.Output(), two.Output())

		one.Kill(t)
		if s := one.WaitExit(t).Sys().(syscall.WaitStatus); s.Signal() != syscall.SIGKILL { //nolint:errcheck // o tipo é fixo no Unix
			t.Errorf("one ended with %v, want SIGKILL", s)
		}
		one.Restart(t) // a saída anterior não pode passar por pronta
		if strings.Contains(one.Output(), "ready") {
			t.Error("the output still has the previous run")
		}
		one.WaitReady(t, ready(one))
		if out := one.Output(); !strings.Contains(out, "args=[worker -x] copy=one") {
			t.Errorf("one wrote %q after a restart", out)
		}

		two.Restart(t, "MODE=exit") // vivo: Restart mata antes
		if s := two.WaitExit(t); s.ExitCode() != 3 {
			t.Errorf("two ended with %v, want 3", s)
		}
		two.Restart(t, "MODE=leave")
		waitLeft(t, two)
		two.Restart(t, "MODE=") // Restart não promete uma queda: ter saído sozinho nesse meio-tempo não é erro
		two.WaitReady(t, ready(two))
	})
	for _, out := range outputs {
		wantGone(t, out)
	}
}

// TestChild só roda dentro de TestNothingIsLeftBehind, em outro processo, porque termina mal de propósito.
func TestChild(t *testing.T) {
	ending := os.Getenv("TESTKIT_ENDING")
	if os.Getenv("TESTKIT_PROGRAM") == "" {
		t.Skip("roda em outro processo, por TestNothingIsLeftBehind")
	}
	p := testkit.Start(t, os.Getenv("TESTKIT_PROGRAM"), nil, nil)
	if ending == "died" {
		p.Restart(t, "MODE=exit")
	}
	p.WaitReady(t, ready(p))
	fmt.Print(p.Output()) // direto, porque nem todo fim passa pelo log do teste
	switch ending {
	case "failure":
		t.Error("broken on purpose")
	case "fatal":
		t.Fatal("broken on purpose")
	case "panic":
		panic("broken on purpose")
	case "goroutine":
		go panic("broken on purpose")
		time.Sleep(time.Minute)
	case "exit":
		os.Exit(7)
	case "killed":
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	case "timeout":
		time.Sleep(time.Minute)
	case "dead":
		_ = syscall.Kill(-number(t, groupLine, p.Output()), syscall.SIGKILL)
		p.WaitExit(t)
		p.Kill(t)
	case "left":
		p.Restart(t, "MODE=leave")
		waitLeft(t, p)
		p.Kill(t)
	}
}

// child roda um teste deste pacote em outro processo.
func child(t *testing.T, name, timeout string, env ...string) (output string, err error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.timeout="+timeout) //nolint:gosec // o próprio teste
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = 10 * time.Second // um processo esquecido seguraria a saída
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestNothingIsLeftBehind(t *testing.T) {
	binary := compile(t)
	for _, tc := range []struct {
		ending string
		ok     bool
		logged string // o que o teste mostra; vazio: nada do programa
	}{
		{"success", true, ""},
		{"failure", false, "ready"},
		{"fatal", false, "ready"},
		{"panic", false, "ready"},
		{"died", false, "giving up"},
		{"dead", false, "já tinha terminado"},
		{"left", false, "terminou sozinho: exit status 3"},
		{"goroutine", false, ""},
		{"exit", false, ""},
		{"killed", false, ""},
		{"timeout", false, ""},
	} {
		t.Run(tc.ending, func(t *testing.T) {
			t.Parallel()
			limit := "30s"
			if tc.ending == "timeout" {
				limit = "5s"
			}
			out, err := child(t, "TestChild", limit, "TESTKIT_ENDING="+tc.ending, "TESTKIT_PROGRAM="+binary)
			if errors.Is(err, exec.ErrWaitDelay) || (err == nil) != tc.ok {
				t.Errorf("ended with %v", err)
			}
			_, log, _ := strings.Cut(out, "saída de program")
			if tc.logged == "" && log != "" || !strings.Contains(out, tc.logged) || tc.logged == "ready" && !strings.Contains(log, "ready") {
				t.Errorf("the output is\n%s", out)
			}
			wantGone(t, out)
		})
	}
}
