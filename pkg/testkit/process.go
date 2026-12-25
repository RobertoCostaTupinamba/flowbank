package testkit

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

const processTimeout = 30 * time.Second

// Process é um programa de verdade, rodando fora do processo do teste. Os métodos são chamados pelo teste, um por
// vez; Output, de qualquer lugar.
type Process struct {
	name, binary string
	args, env    []string
	group        int
	exited       chan struct{} // fecha quando a execução atual termina; cmd.ProcessState só vale depois
	cmd          *exec.Cmd

	mu      sync.Mutex
	log     bytes.Buffer
	current int // onde começa, em log, a saída da execução atual
}

// Start inicia o binário com o ambiente do teste, inclusive o que veio de t.Setenv, mais env. Para duas cópias,
// chame duas vezes. Se o teste falhar, a saída de todas as execuções aparece no log dele.
//
// O processo e os filhos dele terminam com o teste, mesmo que este entre em pânico, estoure o prazo ou seja morto.
// Quem cuida disso é um vigia de fora: ele espera a ponta de um pipe que o sistema fecha quando o teste morre, e
// então mata o grupo inteiro, do qual é o líder.
func Start(t *testing.T, binary string, args, env []string) *Process {
	t.Helper()
	p := &Process{name: filepath.Base(binary), binary: binary, args: args, env: append(os.Environ(), env...)}
	guard := exec.Command("/bin/sh", "-c", "read line; kill -KILL 0") //nolint:noctx // termina com o pipe
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	alive, err := guard.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := guard.Start(); err != nil {
		t.Fatal(err)
	}
	p.group = guard.Process.Pid
	t.Cleanup(func() {
		_ = alive.Close()
		_ = guard.Wait()
		if p.exited != nil {
			<-p.exited
		}
		if t.Failed() || panicking() {
			p.mu.Lock()
			defer p.mu.Unlock()
			t.Logf("testkit: saída de %s:\n%s", p.name, p.log.Bytes())
		}
	})
	p.start(t)
	return p
}

// panicking diz se este Cleanup roda por causa de um pânico: o Go só marca o teste como falho depois dele.
func panicking() bool {
	callers := make([]uintptr, 64)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	for {
		frame, more := frames.Next()
		if frame.Function == "runtime.gopanic" {
			return true
		}
		if !more {
			return false
		}
	}
}

func (p *Process) start(t *testing.T) {
	t.Helper()
	p.mu.Lock()
	p.current = p.log.Len()
	p.mu.Unlock()
	cmd := exec.Command(p.binary, p.args...) //nolint:gosec,noctx // binário dado pelo próprio teste; termina com o vigia
	cmd.Env = p.env
	cmd.Stdout = (*output)(p)
	cmd.Stderr = cmd.Stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: p.group}
	cmd.WaitDelay = time.Second // um filho que ficou não segura a saída
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	p.cmd, p.exited = cmd, exited
	go func() {
		_ = cmd.Wait() // como terminou está em ProcessState
		_, _ = fmt.Fprintf(cmd.Stdout, "[testkit: %s terminou: %v]\n", p.name, cmd.ProcessState)
		close(exited)
	}()
}

// output recebe o que o programa escreve, sem dar um Write público a Process.
type output Process

func (o *output) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.log.Write(b)
}

// Output devolve o que a execução atual escreveu nas duas saídas.
func (p *Process) Output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.log.Bytes()[p.current:])
}

// WaitReady espera ready, por até 30 s, e falha logo se o programa terminar antes.
func (p *Process) WaitReady(t *testing.T, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(processTimeout); !ready(); time.Sleep(10 * time.Millisecond) {
		if p.ended() {
			t.Fatalf("testkit: %s terminou antes de ficar pronto: %v", p.name, p.cmd.ProcessState)
		}
		if time.Now().After(deadline) {
			t.Fatalf("testkit: %s não ficou pronto em %v", p.name, processTimeout)
		}
	}
}

func (p *Process) ended() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// Kill mata o programa com SIGKILL, que ele não tem como tratar, e espera o fim. Falha se ele terminou
// sozinho, antes ou nesse instante: o teste não provaria a queda que queria.
func (p *Process) Kill(t *testing.T) {
	t.Helper()
	if p.ended() {
		t.Fatalf("testkit: %s já tinha terminado: %v", p.name, p.cmd.ProcessState)
	}
	// Entre a morte do programa e ended há um intervalo: só o modo como ele terminou diz quem o matou.
	_ = p.cmd.Process.Kill()
	if state := p.WaitExit(t); state.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL { //nolint:errcheck // o tipo é fixo no Unix
		t.Fatalf("testkit: %s terminou sozinho: %v", p.name, state)
	}
}

// WaitExit espera, por até 30 s, o programa terminar sozinho, como em um ponto de parada, e devolve como foi.
func (p *Process) WaitExit(t *testing.T) *os.ProcessState {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(processTimeout):
		t.Fatalf("testkit: %s não terminou em %v", p.name, processTimeout)
	}
	return p.cmd.ProcessState
}

// Restart inicia de novo com os mesmos argumentos, matando antes se ainda estiver rodando. env muda o ambiente
// daqui em diante: Restart(t, "FAULT=") tira o ponto de parada que o derrubou.
func (p *Process) Restart(t *testing.T, env ...string) {
	t.Helper()
	_ = p.cmd.Process.Kill() // e não Kill: aqui tanto faz como terminou
	p.WaitExit(t)
	p.env = append(p.env, env...) // na repetição, vale o último
	p.start(t)
}
