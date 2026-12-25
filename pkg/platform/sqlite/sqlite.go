// Package sqlite abre o arquivo de dados de um serviço que grava sozinho nele.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite"

	"flowbank/pkg/platform/process"
)

// O que toda conexão recebe ao abrir. As transações pedem a escrita já no BEGIN: só uma grava por vez, e as outras
// esperam até 5 s em vez de falhar no meio.
const options = "?_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL&_synchronous=FULL&_txlock=immediate"

// schemaVersion vai em user_version, que em um arquivo novo é 0.
// shortcut: há um só esquema; o segundo pede a lista das migrações que faltam.
const schemaVersion = 1

// Open abre o arquivo, ou o cria, e aplica schema se ele for novo. Repetir não muda nada.
// Dois processos não devem criar o mesmo arquivo ao mesmo tempo: a passagem para WAL não espera pela trava, e um deles
// falharia. Com o arquivo pronto, podem abri-lo juntos.
func Open(ctx context.Context, path, schema string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+options)
	if err != nil {
		return nil, fmt.Errorf("abrir %s: %w", process.Quote(path), err)
	}
	if err := apply(ctx, db, schema); err != nil {
		return nil, fmt.Errorf("abrir %s: %w", process.Quote(path), errors.Join(err, db.Close()))
	}
	return db, nil
}

func apply(ctx context.Context, db *sql.DB, schema string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // sem efeito depois do COMMIT
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case schemaVersion:
		return nil
	case 0:
	default:
		return fmt.Errorf("o arquivo é da versão %d, e este programa só conhece a %d", version, schemaVersion)
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}
