package telemetry

import "strings"

// SafeText é o texto de err para o log, para o trace ou para guardar. Troca por outro o dos erros que repetem o valor de
// um parâmetro, que pode ser dado de uma pessoa: a classe 22 do PostgreSQL e o que o pgx não consegue codificar.
// Procura no texto porque o pgx não dá um tipo a estes, e db.ErrUnavailable não guarda a causa.
func SafeText(err error) string {
	if err == nil {
		return ""
	}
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
