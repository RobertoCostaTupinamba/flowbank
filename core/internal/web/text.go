package web

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text apara o texto de um campo e confere o tamanho, em caracteres Unicode, não em bytes. Caractere de controle no
// meio não passa. problem vazio quer dizer que serve; senão, é a mensagem do campo, pronta para Field, e text é vazio.
func Text(value string, min, max int) (text, problem string) {
	text = strings.TrimSpace(value)
	if strings.ContainsFunc(text, unicode.IsControl) || !utf8.ValidString(text) {
		return "", "Retire as quebras de linha e os caracteres especiais invisíveis."
	}
	if n := utf8.RuneCountInString(text); n < min || n > max {
		if min == 0 {
			return "", fmt.Sprintf("Use até %d caracteres.", max)
		}
		return "", fmt.Sprintf("Use de %d a %d caracteres.", min, max)
	}
	return text, ""
}
