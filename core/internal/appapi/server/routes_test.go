package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5/pgxpool"

	adminserver "flowbank/core/internal/adminapi/server"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/core/internal/web"
)

const id = "019b5170-0a00-7000-8000-000000000002"

var pathParam = regexp.MustCompile(`\{\w+\}`)

// Os dois contratos ficam em um só teste para subir um só banco.
func TestEveryOperationIsWired(t *testing.T) {
	db := sessiontest.Start(t)
	for audience, tc := range map[string]struct {
		contract, role string
		operations     int
		api            func(*pgxpool.Pool) (http.Handler, error)
	}{
		"app":   {contract: "../../../../api/app.openapi.yaml", role: "core_api", operations: 28, api: appserver.New},
		"admin": {contract: "../../../../api/admin.openapi.yaml", role: "core_admin", operations: 20, api: adminserver.New},
	} {
		contract, err := openapi3.NewLoader().LoadFromFile(tc.contract)
		if err != nil {
			t.Fatal(err)
		}
		pool := db.Pool(t, tc.role)
		api, err := tc.api(pool)
		if err != nil {
			t.Fatal(err)
		}
		h := web.Handler(audience, api, nil, pool)
		full, half := db.Login(t, audience, "full"), db.Login(t, audience, "password")
		problem := contract.Components.Schemas["Problem"].Value

		operations := 0
		for path, item := range contract.Paths.Map() {
			for method, operation := range item.Operations() {
				operations++
				t.Run(audience+" "+operation.OperationID, func(t *testing.T) {
					target := "/v1" + pathParam.ReplaceAllString(path, id)
					body := ""
					if operation.RequestBody != nil {
						body = "{}" // quem confere os campos é o tratador
					}
					header := http.Header{}
					query := ""
					for _, p := range operation.Parameters {
						switch {
						case p.Value.In == "header":
							header.Set(p.Value.Name, id)
						case p.Value.In == "query" && p.Value.Required:
							query = "?" + p.Value.Name + "=abc"
						}
					}
					// Sem "security: []", a operação herda a exigência de sessão do contrato.
					public := operation.Security != nil && len(*operation.Security) == 0
					withoutFactor := operation.OperationID == "submitSecondFactor" || operation.OperationID == "logout"
					for name, cookie := range map[string]*http.Cookie{"no session": nil, "without the second factor": half, "session": full} {
						want := http.StatusUnauthorized
						if public || cookie == full || cookie == half && withoutFactor {
							want = http.StatusNotImplemented
						}
						r := httptest.NewRequestWithContext(t.Context(), method, target+query, strings.NewReader(body))
						r.Header = header.Clone()
						if cookie != nil {
							r.AddCookie(cookie)
						}
						w := httptest.NewRecorder()
						h.ServeHTTP(w, r)
						kind, raw := w.Header().Get("Content-Type"), w.Body.Bytes()
						if w.Code != want || kind != "application/problem+json" {
							t.Errorf("%s: %s %s: got %d %s %s, want %d", name, method, target, w.Code, kind, raw, want)
						}
						var value any
						if err := json.Unmarshal(raw, &value); err != nil {
							t.Errorf("%s: %v", name, err)
						} else if err := problem.VisitJSON(value); err != nil {
							t.Errorf("%s: the answer is not a Problem of the contract: %v", name, err)
						}
					}
				})
			}
		}
		if operations != tc.operations {
			t.Errorf("%s: %d operations, want %d", audience, operations, tc.operations)
		}
	}
}
