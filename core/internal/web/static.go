package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// serveStatic entrega os arquivos da aplicação. Um caminho sem extensão que não é arquivo é uma rota do navegador e
// recebe index.html; com extensão, 404.
func serveStatic(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if files == nil || r.Method != http.MethodGet && r.Method != http.MethodHead ||
			strings.Contains(r.URL.Path, "..") { // o ServeFileFS recusaria com texto puro
			NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
			if path.Ext(name) != "" {
				NotFound(w, r)
				return
			}
			name = "index.html"
		}
		w.Header().Set("Cache-Control", "no-cache") // uma versão nova aparece ao recarregar
		http.ServeFileFS(w, r, files, name)         //nolint:gosec // o fs.FS não sai da própria raiz
	})
}
