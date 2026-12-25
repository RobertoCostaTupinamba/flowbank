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
// nunca a repete. email é o da conta.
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
	case strings.Contains(lower, strings.ToLower(email)):
		return errors.New("não pode conter o e-mail")
	case strings.Contains(commonPasswords, "\n"+lower+"\n"):
		return errors.New("está entre as mais usadas e seria adivinhada")
	}
	return nil
}
