// Package pgtest sobe um PostgreSQL descartável com os papéis reais de deploy/. Só testes o usam.
package pgtest

import (
	"bytes"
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
	container      *testcontainers.DockerContainer
}

// Start monta initScript e os segredos db_<papel> como em produção e espera o banco aceitar conexões.
func Start(t *testing.T, initScript, database string, roles ...string) *Server {
	t.Helper()
	s := &Server{database: database, passwords: map[string]string{}}
	var secrets []testcontainers.ContainerFile
	for _, role := range append([]string{"postgres"}, roles...) {
		s.passwords[role] = rand.Text()
		secrets = append(secrets, secret(role, s.passwords[role], 0o444))
	}
	c, err := run(t, initScript, secrets,
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithWaitStrategyAndDeadline(2*time.Minute,
			// A imagem sobe um servidor temporário para o init.sh; o segundo aviso é o do definitivo.
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
			wait.ForListeningPort("5432/tcp")))
	if err != nil {
		t.Fatal(err)
	}
	s.container = c
	if s.addr, err = c.PortEndpoint(t.Context(), "5432/tcp", ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func secret(role, content string, mode int64) testcontainers.ContainerFile {
	return testcontainers.ContainerFile{Reader: strings.NewReader(content), ContainerFilePath: "/run/secrets/db_" + role, FileMode: mode}
}

// run cria o container com o init.sh e os segredos dados, e o remove no fim do teste.
func run(t *testing.T, initScript string, secrets []testcontainers.ContainerFile, opts ...testcontainers.ContainerCustomizer) (*testcontainers.DockerContainer, error) {
	t.Helper()
	script, err := os.ReadFile(initScript)
	if err != nil {
		t.Fatal(err)
	}
	c, err := testcontainers.Run(t.Context(), image, append([]testcontainers.ContainerCustomizer{
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD_FILE": "/run/secrets/db_postgres"}), //nolint:gosec // é o caminho do arquivo, não a senha
		testcontainers.WithFiles(append(secrets, testcontainers.ContainerFile{
			Reader:            bytes.NewReader(script),
			ContainerFilePath: "/docker-entrypoint-initdb.d/init.sh",
			FileMode:          0o755,
		})...),
	}, opts...)...)
	testcontainers.CleanupContainer(t, c)
	return c, err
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
