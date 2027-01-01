// Package testkit dá aos testes bancos de verdade, falhas de rede e controle do tempo. Só testes o usam.
package testkit

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // o esquema pgx5:// da migração
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"

	auditmigrations "flowbank/audit/migrations"
	coremigrations "flowbank/core/migrations"
	"flowbank/internal/pgtest"
	"flowbank/pkg/platform/db"
)

// O primeiro papel é o dono, que aplica as migrações.
var databases = map[string]struct {
	name       string
	roles      []string
	migrations fs.FS
}{
	"core":  {"flowbank", []string{"core_owner", "core_api", "core_admin", "core_worker", "core_auditor"}, coremigrations.FS},
	"audit": {"audit", []string{"audit_owner", "audit_app"}, auditmigrations.FS},
}

// PG é o banco de um serviço, com o esquema aplicado e os papéis de produção. De pgtest.Server vêm Addr, para pôr
// um Proxy na frente, e Connect, que aceita também o superusuário postgres.
type PG struct {
	*pgtest.Server
	Owner    *pgxpool.Pool // dono das tabelas, sem limites de tempo: prepara e confere, nunca faz o papel do produto
	Midnight time.Time     // só em PostgresNearMidnight: quando o dia vira, pelo relógio do banco

	database string
}

// Postgres sobe o banco de "core" ou "audit" em um container só deste teste e o remove no fim.
func Postgres(t *testing.T, service string) *PG {
	t.Helper()
	pg := start(t, service)
	pg.migrate(t, service, databases[service].migrations)
	return pg
}

// PostgresNearMidnight aplica o esquema com um fuso em que o dia vira daqui a until, contado depois de o container
// subir. Deixe tempo para criar as pessoas. Só muda o que está no esquema: um SQL do produto que escreva
// America/Sao_Paulo por conta própria continua no dia real.
func PostgresNearMidnight(t *testing.T, service string, until time.Duration) *PG {
	t.Helper()
	pg := start(t, service)
	var now time.Time
	if err := pg.Owner.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	pg.Midnight = now.Add(until).Truncate(time.Second)
	// No formato POSIX, o número é o que falta à hora local para chegar à de Greenwich.
	zone := pg.Midnight.UTC().Format("<test>+15:04:05")

	const realZone = "'America/Sao_Paulo'"
	replaced, files := 0, fstest.MapFS{}
	names, err := fs.Glob(databases[service].migrations, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		content, err := fs.ReadFile(databases[service].migrations, name)
		if err != nil {
			t.Fatal(err)
		}
		replaced += strings.Count(string(content), realZone)
		files[name] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(string(content), realZone, "'"+zone+"'"))}
	}
	if replaced == 0 {
		t.Fatalf("testkit: o esquema de %s não usa %s", service, realZone)
	}
	pg.migrate(t, service, files)
	return pg
}

func start(t *testing.T, service string) *PG {
	t.Helper()
	d, ok := databases[service]
	if !ok {
		t.Fatalf("testkit: serviço %q sem PostgreSQL", service)
	}
	script := filepath.Join(root(t), "deploy", "postgres-"+service, "init.sh")
	pg := &PG{Server: pgtest.Start(t, script, d.name, d.roles...), database: d.name}
	var err error
	// Fixo: o padrão do pgx segue o número de CPUs, e com 4 os cruzamentos, que seguram conexões, travam.
	if pg.Owner, err = pgxpool.New(t.Context(), pg.URL("postgres", d.roles[0])+"&pool_max_conns=16"); err != nil {
		t.Fatal(err)
	}
	closeAtEnd(t, pg.Owner)
	return pg
}

func (pg *PG) migrate(t *testing.T, service string, files fs.FS) {
	t.Helper()
	source, err := iofs.New(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, pg.URL("pgx5", databases[service].roles[0]))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("migrar %s: %v", service, err)
	}
	if sourceErr, dbErr := m.Close(); sourceErr != nil || dbErr != nil {
		t.Fatal(sourceErr, dbErr)
	}
}

// Pool abre o banco com db.Open, como os processos: TLS, limites de tempo e conferência do papel. Basta c.Role;
// Host e Database vazios são os deste banco, e um Host de Proxy passa por ele. Muda SECRETS_DIR, então não serve
// dentro de um teste paralelo: abra no teste de fora.
func (pg *PG) Pool(t *testing.T, c db.Config) *pgxpool.Pool {
	t.Helper()
	pg.Secrets(t)
	c.Host, c.Database = cmp.Or(c.Host, pg.Addr()), cmp.Or(c.Database, pg.database)
	pool, err := db.Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	closeAtEnd(t, pool)
	return pool
}

// Secrets junta ca.crt e as senhas deste banco à pasta de SECRETS_DIR, para processos de verdade. Veja AddSecrets.
func (pg *PG) Secrets(t *testing.T) (dir string) {
	t.Helper()
	before, had := os.LookupEnv("SECRETS_DIR")
	own := pg.Server.Secrets(t)
	files := map[string][]byte{}
	entries, err := os.ReadDir(own)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if files[e.Name()], err = os.ReadFile(filepath.Join(own, e.Name())); err != nil { //nolint:gosec // pasta criada acima
			t.Fatal(err)
		}
	}
	if !had {
		return own
	}
	t.Setenv("SECRETS_DIR", before)
	return AddSecrets(t, files)
}

// closeAtEnd não deixa uma conexão esquecida prender o teste: pgxpool.Close espera por ela para sempre.
func closeAtEnd(t *testing.T, pool *pgxpool.Pool) {
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() { pool.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("testkit: o teste não devolveu uma conexão, ou não terminou uma transação")
		}
	})
}

// SwallowCommit faz sumir a resposta do próximo COMMIT que gravar em table: o banco grava, e quem pediu perde a
// conexão. O canal fecha quando acontece. Funciona com qualquer código que passe pelo proxy, sem ajuda dele. Chame
// logo antes do pedido e com o proxy sem outro uso, porque é a primeira resposta a passar que some.
//
// Falha em 5 s se outra transação estiver aberta com uma escrita em table.
//
// Com TLS, o proxy não reconhece o COMMIT. Um gatilho adiado o segura até o proxy estar pronto.
func (pg *PG) SwallowCommit(t *testing.T, proxy *Relay, table string) (swallowed <-chan struct{}) {
	t.Helper()
	ctx := t.Context()
	_, err := pg.Owner.Exec(ctx, fmt.Sprintf(`
		SET LOCAL lock_timeout = '5s';
		CREATE OR REPLACE FUNCTION testkit_hold_commit() RETURNS trigger
			LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS
			$$ BEGIN PERFORM pg_advisory_xact_lock_shared(%[2]d, 0); RETURN NULL; END $$;
		DROP TRIGGER IF EXISTS testkit_hold_commit ON %[1]s;
		CREATE CONSTRAINT TRIGGER testkit_hold_commit AFTER INSERT OR UPDATE ON %[1]s
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION testkit_hold_commit()`, table, holdCommit))
	if err != nil {
		t.Fatalf("SwallowCommit: %v", err)
	}
	gate, err := pg.Owner.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Exec(ctx, "SELECT pg_advisory_lock($1, 0)", holdCommit); err != nil {
		gate.Release()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer gate.Release()
		for waiting := false; !waiting; time.Sleep(2 * time.Millisecond) {
			err := gate.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks
				WHERE locktype = 'advisory' AND classid = $1 AND NOT granted)`, holdCommit).Scan(&waiting)
			if err != nil { // o teste acabou sem o COMMIT, e o canal aberto diz isso
				return
			}
		}
		lost := proxy.SwallowResponse()
		if _, err := gate.Exec(ctx, "SELECT pg_advisory_unlock($1, 0)", holdCommit); err != nil {
			return
		}
		select {
		case <-lost:
			close(done)
		case <-ctx.Done():
		}
	}()
	return done
}

const holdCommit = 7_283_914 // a trava de SwallowCommit; as do produto usam outro primeiro número

// root acha a raiz do módulo a partir da pasta do pacote testado.
func root(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			t.Fatal("testkit: go.mod não encontrado acima da pasta do teste")
		}
		dir = filepath.Dir(dir)
	}
}
