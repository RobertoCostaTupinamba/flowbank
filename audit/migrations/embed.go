// Package migrations guarda as migrações do banco da auditoria.
package migrations

import "embed"

// FS tem os arquivos NNNN_nome.up.sql, aplicados por audit_owner.
//
//go:embed *.up.sql
var FS embed.FS
