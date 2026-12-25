// Package schema guarda o esquema SQLite do serviço provider.
package schema

import _ "embed"

// SQL cria todas as tabelas em um arquivo novo.
//
//go:embed schema.sql
var SQL string
