package credential

import (
	_ "embed"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// commonPasswords tem uma senha por linha, em minúsculas. A origem e a licença estão no começo do arquivo.
//
//go:embed common_passwords.txt
var commonPasswords string

// CheckPassword confere uma senha nova, sem alterar o que foi digitado. O erro completa a frase "A senha ..." e
// nunca a repete. email é o da conta; vazio, se o digitado não serve.
func CheckPassword(email, password string) error {
	lower := strings.ToLower(password)
	switch n := utf8.RuneCountInString(password); {
	case !utf8.ValidString(password): // a web nunca a reproduziria: o JSON troca o byte
		return errors.New("tem caracteres inválidos")
	case n < 12 || n > 128:
		return errors.New("precisa ter de 12 a 128 caracteres")
	case strings.ContainsFunc(password, unicode.IsControl):
		return errors.New("não pode ter caracteres de controle")
	case strings.Contains(lower, "flowbank"):
		return errors.New(`não pode conter "flowbank"`)
	case email != "" && strings.Contains(lower, strings.ToLower(email)):
		return errors.New("não pode conter o e-mail")
	case strings.Contains(commonPasswords, "\n"+lower+"\n"):
		return errors.New("está entre as mais usadas e seria adivinhada")
	}
	return nil
}

// NormalizeEmail devolve o e-mail digitado como fica no banco: sem espaços nas pontas e em minúsculas. ok é falso, com
// email vazio, se não é um e-mail.
func NormalizeEmail(typed string) (email string, ok bool) {
	email = strings.ToLower(strings.TrimSpace(typed))
	name, host, _ := strings.Cut(email, "@")
	if name == "" || host == "" || strings.Contains(host, "@") || utf8.RuneCountInString(email) > 254 || !utf8.ValidString(email) ||
		strings.ContainsFunc(email, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", false
	}
	return email, true
}
