// Package pgtest sobe um PostgreSQL descartável com os papéis reais de deploy/. Só testes o usam.
package pgtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const image = "postgres:18.7"

// Server é o banco no ar, com uma senha sorteada para cada papel.
type Server struct {
	addr, database string
	passwords      map[string]string
}

// Start monta initScript e os segredos db_<papel> como em produção e espera o banco aceitar conexões.
func Start(t *testing.T, initScript, database string, roles ...string) *Server {
	t.Helper()
	script, err := os.ReadFile(initScript)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{database: database, passwords: map[string]string{}}
	files := []testcontainers.ContainerFile{{
		Reader:            strings.NewReader(string(script)),
		ContainerFilePath: "/docker-entrypoint-initdb.d/init.sh",
		FileMode:          0o755,
	}}
	for _, role := range append([]string{"postgres"}, roles...) {
		s.passwords[role] = rand.Text()
		files = append(files, testcontainers.ContainerFile{
			Reader:            strings.NewReader(s.passwords[role]),
			ContainerFilePath: "/run/secrets/db_" + role,
			FileMode:          0o444,
		})
	}

	c, err := testcontainers.Run(t.Context(), image,
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD_FILE": "/run/secrets/db_postgres"}), //nolint:gosec // é o caminho do arquivo, não a senha
		testcontainers.WithFiles(files...),
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithWaitStrategyAndDeadline(2*time.Minute,
			// A imagem sobe um servidor temporário para o init.sh; o segundo aviso é o do definitivo.
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
			wait.ForListeningPort("5432/tcp")))
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if s.addr, err = c.PortEndpoint(t.Context(), "5432/tcp", ""); err != nil {
		t.Fatal(err)
	}
	return s
}

// URL devolve o endereço de conexão do papel, com o esquema pedido ("postgres" ou "pgx5").
func (s *Server) URL(scheme, role string) string {
	u := url.URL{Scheme: scheme, User: url.UserPassword(role, s.passwords[role]),
		Host: s.addr, Path: s.database, RawQuery: "sslmode=disable"}
	return u.String()
}

// Connect abre uma conexão como o papel e a fecha no fim do teste.
func (s *Server) Connect(t *testing.T, role string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.URL("postgres", role))
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}
