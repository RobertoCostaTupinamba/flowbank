// Command admin responde às perguntas de "admin create" no lugar de uma pessoa: go run ./tests/smoke/admin <e-mail>
// <comando...>. Calcula o código do segundo fator pela chave que aparece na tela. A senha é sorteada e não é mostrada.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"time"

	"flowbank/pkg/platform/totp"
)

var key = regexp.MustCompile(`\b[A-Z2-7]{32}\b`)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "uso: admin <e-mail> <comando...>")
		os.Exit(2)
	}
	if err := create(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "criar", os.Args[1]+":", err)
		os.Exit(1)
	}
}

func create(email string, command []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // comando dado pelo smoke.sh
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	password := rand.Text()
	_, err = fmt.Fprintf(in, "%s\nTeste do smoke\n%s\n%s\n", email, password, password)
	var screen []byte
	answered := false
	for buffer := make([]byte, 4096); err == nil; {
		var n int
		n, err = out.Read(buffer)
		screen = append(screen, buffer[:n]...)
		// A quebra de linha garante que a chave chegou inteira.
		if found := key.FindIndex(screen); !answered && found != nil && bytes.IndexByte(screen[found[1]:], '\n') >= 0 {
			secret, bad := base32.StdEncoding.DecodeString(string(screen[found[0]:found[1]]))
			if bad != nil {
				return bad
			}
			answered = true
			_, err = fmt.Fprintln(in, totp.Code(secret, time.Now().Unix()/30))
		}
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return errors.Join(err, cmd.Wait())
}
