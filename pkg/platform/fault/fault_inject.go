//go:build faultinject

// Package fault tem os pontos de parada dos testes de queda. Só a compilação com -tags faultinject os liga.
package fault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

var point, action, subject = parse(os.Getenv("FAULT"))

// parse lê <ponto>:<ação>[:<assunto>]. Um valor errado encerra o processo: o teste de queda não pode passar sem queda.
func parse(value string) (point, action, subject string) {
	if value == "" {
		return "", "", ""
	}
	point, rest, _ := strings.Cut(value, ":")
	action, subject, _ = strings.Cut(rest, ":")
	if point == "" || (action != "kill" && action != "pause" && action != "error") {
		fmt.Fprintf(os.Stderr, "FAULT=%s inválido: use <ponto>:<kill|pause|error>[:<assunto>]\n", value)
		os.Exit(2)
	}
	return point, action, subject
}

// Point age quando FAULT escolhe este ponto e, se disser um assunto, este assunto. kill mata o processo sem
// aviso; pause fica parado até ctx terminar; error devolve um erro.
func Point(ctx context.Context, name, about string) error {
	if name != point || (subject != "" && about != subject) {
		return nil
	}
	switch action {
	case "kill":
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGKILL)
		select {} // o sinal pode demorar um instante, e nada mais pode acontecer até lá
	case "pause":
		<-ctx.Done()
		return ctx.Err()
	default:
		return errors.New("fault: " + name)
	}
}
