package web

import "github.com/google/uuid"

// Page lê cursor e limit de uma lista em ordem decrescente de id. A consulta busca limit+1 linhas com id < before, que
// na primeira página é o maior UUID que existe.
func Page(cursor *string, limit *int) (before uuid.UUID, size int, err error) {
	before, size = uuid.Max, 20
	if limit != nil {
		size = *limit
	}
	if size < 1 || size > 100 {
		return before, 0, Invalid(Field{"limit", "Use um número de 1 a 100."})
	}
	if cursor != nil {
		if before, err = uuid.Parse(*cursor); err != nil || before.String() != *cursor {
			return before, 0, Invalid(Field{"cursor", "Página inválida. Volte ao começo da lista."})
		}
	}
	return before, size, nil
}

// Cut tira a linha a mais e devolve o next_cursor: o id da última linha da página, ou nil se ela é a última.
func Cut[T any](rows []T, size int, id func(T) uuid.UUID) (items []T, next *string) {
	if len(rows) <= size {
		return rows, nil
	}
	return rows[:size], new(id(rows[size-1]).String())
}
