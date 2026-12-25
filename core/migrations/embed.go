// Package migrations guarda as migrações do banco do core.
package migrations

import "embed"

// FS tem os arquivos NNNN_nome.up.sql, aplicados por core_owner, e reconciliation.sql,
// que o golang-migrate ignora e o core-worker executa.
//
//go:embed *.sql
var FS embed.FS
