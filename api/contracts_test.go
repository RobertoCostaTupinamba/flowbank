package api

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strings"
	"testing"
)

const spec = "../docs/architecture/"

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestContractsAreExactCopies(t *testing.T) {
	for _, name := range []string{"app.openapi.yaml", "admin.openapi.yaml", "provider.openapi.yaml", "events.schema.json"} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Equal(read(t, name), read(t, spec+"contracts/"+name)) {
				t.Errorf("api/%s differs from the approved contract", name)
			}
		})
	}
}

var sqlComment = regexp.MustCompile(`--[^\n]*`)

func TestSchemasAreCopies(t *testing.T) {
	// Espaços viram um só, em vez de sumir: assim 'a b' e 'ab' continuam diferentes.
	normalize := func(b []byte) string {
		return strings.Join(strings.Fields(sqlComment.ReplaceAllString(string(b), "")), " ")
	}
	for path, original := range map[string]string{
		"core/migrations/0001_init.up.sql":   "core.sql",
		"core/migrations/reconciliation.sql": "reconciliation.sql",
		"audit/migrations/0001_init.up.sql":  "audit.sql",
		"provider/schema/schema.sql":         "provider.sql",
		"risk/schema/schema.sql":             "risk.sql",
	} {
		t.Run(path, func(t *testing.T) {
			if normalize(read(t, "../"+path)) != normalize(read(t, spec+"data/"+original)) {
				t.Errorf("%s differs from the approved %s", path, original)
			}
		})
	}
}

// Lê o código gerado como texto: api/ não pode importar o internal dos serviços.
func TestGeneratedMoneyIsInt64(t *testing.T) {
	for _, path := range []string{
		"core/internal/appapi/gen.go",
		"core/internal/adminapi/gen.go",
		"provider/internal/providerapi/gen.go",
		"core/internal/deposits/providerclient/gen.go",
		"audit/internal/providerclient/gen.go",
	} {
		t.Run(path, func(t *testing.T) {
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, "../"+path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			aliases := map[string]ast.Expr{}
			ast.Inspect(file, func(n ast.Node) bool {
				if spec, ok := n.(*ast.TypeSpec); ok && spec.Assign.IsValid() {
					aliases[spec.Name.Name] = spec.Type
				}
				return true
			})
			money := 0
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Ident:
					if n.Name == "float32" || n.Name == "float64" {
						t.Errorf("%s: %s", files.Position(n.Pos()), n.Name)
					}
				case *ast.Field:
					for _, name := range n.Names {
						if !strings.HasSuffix(name.Name, "Cents") {
							continue
						}
						money++
						typ := n.Type
						if p, ok := typ.(*ast.StarExpr); ok { // opcional ou nulo
							typ = p.X
						}
						id, ok := typ.(*ast.Ident)
						if ok && aliases[id.Name] != nil { // type AmountCents = int64
							id, ok = aliases[id.Name].(*ast.Ident)
						}
						if !ok || id.Name != "int64" {
							t.Errorf("%s: %s is not int64", files.Position(n.Pos()), name.Name)
						}
					}
				}
				return true
			})
			if money == 0 {
				t.Error("no money field found")
			}
		})
	}
}
