// Package db abre o PostgreSQL com o papel do processo e executa transações com novas tentativas e prazos.
package db

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/tlsconf"
)

const (
	openTimeout      = 30 * time.Second
	openRetry        = 250 * time.Millisecond
	connectTimeout   = 5 * time.Second
	idleInTxTimeout  = 2 * time.Second // menor que o statementTimeout: quem espera por um processo congelado conclui
	statementTimeout = 3 * time.Second
	acquireTimeout   = 2 * time.Second
	txTimeout        = 8 * time.Second
	txAttempts       = 3
)

// Config diz onde entrar e com que papel. A senha vem do segredo db_<Role>, e a conexão é sempre com TLS.
type Config struct {
	Host             string // nome no certificado do servidor, com ":porta" se não for a 5432
	Database, Role   string
	MaxConns         int32         // 0 = o padrão do pgx
	StatementTimeout time.Duration // 0 = 3 s; no mínimo 1 ms
}

var (
	// ErrWrongRole: a conexão abriu, mas com outro papel. O processo deve terminar.
	ErrWrongRole = errors.New("papel de banco errado")
	// ErrUnavailable: banco fora, ou tentativas ou prazo esgotados. Se veio de um COMMIT, o resultado é desconhecido.
	ErrUnavailable = errors.New("banco indisponível")
)

// Open espera o banco responder por até 30 s e confere se current_user é c.Role. Uma recusa definitiva, como
// senha errada ou certificado de outra autoridade, volta na hora.
func Open(ctx context.Context, c Config) (*pgxpool.Pool, error) {
	config, err := poolConfig(c)
	if err != nil {
		return nil, err
	}
	waiting, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(waiting, config)
	if err != nil {
		return nil, err
	}
	role, err := waitForRole(waiting, pool)
	switch {
	case err == nil && role == c.Role:
		return pool, nil
	case err == nil:
		err = fmt.Errorf("%w: entrou como %s em vez de %s", ErrWrongRole, role, c.Role)
	case ctx.Err() == nil && waiting.Err() != nil:
		err = fmt.Errorf("%w: %s em %s não respondeu em %v: %w", ErrUnavailable, c.Database, c.Host, openTimeout, err)
	default:
		err = fmt.Errorf("abrir %s em %s como %s: %w", c.Database, c.Host, c.Role, err)
	}
	pool.Close()
	return nil, err
}

func poolConfig(c Config) (*pgxpool.Config, error) {
	password, err := secrets.Read("db_" + c.Role)
	if err != nil {
		return nil, err
	}
	host, port := c.Host, uint64(5432)
	if h, p, err := net.SplitHostPort(c.Host); err == nil {
		if port, err = strconv.ParseUint(p, 10, 16); err != nil {
			return nil, fmt.Errorf("porta do banco em %q: %w", c.Host, err)
		}
		host = h
	}
	tlsConfig, err := tlsconf.Client("")
	if err != nil {
		return nil, err
	}
	tlsConfig.ServerName = host

	// O pgx só aceita configuração criada por ParseConfig, que também lê as variáveis PG* do ambiente.
	// Tudo que importa é escrito por cima: nem o ambiente desliga o TLS ou muda os limites.
	address := url.URL{Scheme: "postgres", Host: "localhost", RawQuery: "sslmode=disable"}
	config, err := pgxpool.ParseConfig(address.String())
	if err != nil {
		return nil, err
	}
	conn := config.ConnConfig
	conn.Host, conn.Port, conn.Fallbacks = host, uint16(port), nil
	conn.Database, conn.User = c.Database, c.Role
	conn.Password = string(bytes.TrimRight(password, "\n")) // o init.sh também ignora a quebra de linha final
	conn.TLSConfig = tlsConfig
	conn.ConnectTimeout = connectTimeout
	conn.Tracer = otelpgx.NewTracer(otelpgx.WithSpanErrorFilter(traceable)) // grava o texto do comando, sem os parâmetros
	limit := c.StatementTimeout
	if limit == 0 {
		limit = statementTimeout
	}
	if limit < time.Millisecond { // iria como 0, que para o PostgreSQL é não ter limite
		return nil, fmt.Errorf("limite por comando de %v: o mínimo é 1 ms", limit)
	}
	conn.RuntimeParams = map[string]string{
		"idle_in_transaction_session_timeout": strconv.FormatInt(idleInTxTimeout.Milliseconds(), 10),
		"statement_timeout":                   strconv.FormatInt(limit.Milliseconds(), 10),
	}
	if c.MaxConns > 0 {
		config.MaxConns = c.MaxConns
	}
	return config, nil
}

// SafeText é o texto de err para o log, para o trace ou para guardar. Troca por outro o dos erros que repetem o valor de
// um parâmetro, que pode ser dado de uma pessoa: a classe 22 do PostgreSQL e o que o pgx não consegue codificar.
// Procura no texto porque o pgx não dá um tipo a estes, e ErrUnavailable não guarda a causa.
func SafeText(err error) string {
	text := err.Error()
	if _, after, found := strings.Cut(text, "(SQLSTATE 22"); found {
		return "o banco recusou um valor (SQLSTATE 22" + after[:min(3, len(after))] + ")"
	}
	// O segundo também vem do COPY, em que o servidor o devolve com código próprio.
	if strings.Contains(text, "failed to encode args[") || strings.Contains(text, "unable to encode") {
		return "um parâmetro não pôde ser codificado para o banco"
	}
	return text
}

// traceable: sem ele, o span leva o texto inteiro do erro. Com um valor nele, o span fica sem o erro.
func traceable(err error) bool { return SafeText(err) == err.Error() }

// waitForRole repete até o banco responder, uma recusa definitiva ou o fim de ctx.
func waitForRole(ctx context.Context, pool *pgxpool.Pool) (role string, err error) {
	var last error
	for {
		err := pool.QueryRow(ctx, "SELECT current_user").Scan(&role)
		if err == nil || permanent(err) {
			return role, err
		}
		if last == nil || ctx.Err() == nil { // o erro do próprio prazo esconderia a causa
			last = err
		}
		if !sleep(ctx, openRetry) {
			return "", last
		}
	}
}

// permanent diz se esperar não resolve: o servidor respondeu e recusou, ou não é o servidor certo.
func permanent(err error) bool {
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return true
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return false
	}
	switch pg.Code {
	case "57P01", "57P02", "57P03", "53300": // encerrando, caiu, subindo; conexões demais
		return false
	}
	return true
}

// sleep espera d e devolve false se ctx terminar antes.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// Acquire2s pega uma conexão do conjunto. Sem conseguir em 2 s, ou com o banco fora, devolve ErrUnavailable.
func Acquire2s(ctx context.Context, p *pgxpool.Pool) (*pgxpool.Conn, error) {
	waiting, cancel := context.WithTimeout(ctx, acquireTimeout)
	defer cancel()
	conn, err := p.Acquire(waiting)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, unavailable("sem conexão", err)
	}
	return conn, nil
}

// InTx executa fn em uma transação e faz o COMMIT. Refaz tudo, até 3 vezes ao todo e com espera de 10 a 50 ms, em
// 40P01, 40001 e nos códigos de retryOn; por isso fn só pode ter efeitos na própria transação, e só usa
// SET LOCAL: um SET ficaria na conexão e mudaria os limites de quem a usar depois. Devolve
// ErrUnavailable se as tentativas acabarem, se um limite de tempo estourar ou se a conexão cair, e então o
// resultado pode ser desconhecido. Também é, com context.Canceled, se quem chamou cancelar durante o COMMIT: a
// transação pode ter sido gravada. Passados 8 s, a conexão é fechada mesmo que fn use outro contexto. Os outros
// erros, inclusive os de fn, voltam como vieram.
func InTx(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error, retryOn ...string) error {
	limited, cancel := context.WithTimeout(ctx, txTimeout)
	defer cancel()
	for attempt := 1; ; attempt++ {
		lost, err := try(limited, p, fn)
		if err == nil || errors.Is(err, ErrUnavailable) {
			return err
		}
		if errors.Is(ctx.Err(), context.Canceled) { // quem chamou desistiu; não é falha do banco
			return errors.Join(ctx.Err(), err)
		}
		if limited.Err() != nil {
			return unavailable("prazo da transação esgotado", err)
		}
		code := ""
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			code = pg.Code
		}
		switch {
		case code == "40P01" || code == "40001" || slices.Contains(retryOn, code):
			if attempt == txAttempts {
				return unavailable("tentativas esgotadas", err)
			}
			pause := 10*time.Millisecond + rand.N(40*time.Millisecond) //nolint:gosec // só espalha as tentativas
			if !sleep(limited, pause) {
				return unavailable("prazo da transação esgotado", err)
			}
		case lost || code == "57014":
			return unavailable("transação interrompida", err)
		default:
			return err
		}
	}
}

// try faz uma tentativa. lost diz se a conexão já tinha caído quando o erro apareceu.
func try(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error) (lost bool, err error) {
	conn, err := Acquire2s(ctx, p)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	// fn não recebe ctx. Fechar a conexão é o que garante o prazo dentro dela.
	socket := conn.Conn().PgConn()
	stop := context.AfterFunc(ctx, func() { _ = socket.Conn().Close() })
	defer func() {
		if !stop() { // pode ter fechado depois do COMMIT: o conjunto não deve reaproveitá-la
			_ = conn.Conn().Close(ctx)
		}
	}()

	tx, err := conn.Begin(ctx)
	if err != nil {
		return socket.IsClosed(), err
	}
	defer func() { _ = tx.Rollback(ctx) }() // sem efeito depois do COMMIT
	if err := fn(tx); err != nil {
		return socket.IsClosed(), err
	}
	err = tx.Commit(ctx)
	return socket.IsClosed(), err
}

// unavailable guarda só o texto da causa: com ela na cadeia, quem procurasse um código do banco o acharia aqui.
func unavailable(what string, cause error) error {
	return fmt.Errorf("%w: %s: %v", ErrUnavailable, what, cause) //nolint:errorlint // de propósito, como dito acima
}
