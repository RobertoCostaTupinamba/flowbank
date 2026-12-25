package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5/pgxpool"

	adminserver "flowbank/core/internal/adminapi/server"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/core/internal/web"
)

const id = "019b5170-0a00-7000-8000-000000000002"

var pathParam = regexp.MustCompile(`\{\w+\}`)

// Os dois contratos ficam em um só teste para subir um só banco.
func TestEveryOperationIsWired(t *testing.T) {
	db := sessiontest.Start(t)
	coretest.Keys(t)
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
		routes, ok := api.(*http.ServeMux)
		if !ok {
			t.Fatalf("%s: the routes are a %T", audience, api)
		}
		// No lugar das operações: confere a rota que atenderia o pedido, sem depender do que ela faz.
		h := web.Handler(audience, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, pattern := routes.Handler(r)
			w.Header().Set("Route", pattern)
			w.WriteHeader(http.StatusNoContent)
		}), nil, pool)
		full, half := db.Login(t, audience, "full"), db.Login(t, audience, "password")
		problem := contract.Components.Schemas["Problem"].Value

		operations := 0
		for path, item := range contract.Paths.Map() {
			for method, operation := range item.Operations() {
				operations++
				t.Run(audience+" "+operation.OperationID, func(t *testing.T) {
					target := "/v1" + pathParam.ReplaceAllString(path, id)
					// Sem "security: []", a operação herda a exigência de sessão do contrato.
					public := operation.Security != nil && len(*operation.Security) == 0
					withoutFactor := operation.OperationID == "submitSecondFactor" || operation.OperationID == "logout"
					for name, cookie := range map[string]*http.Cookie{"no session": nil, "without the second factor": half, "session": full} {
						r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
						if cookie != nil {
							r.AddCookie(cookie)
						}
						w := httptest.NewRecorder()
						h.ServeHTTP(w, r)
						if public || cookie == full || cookie == half && withoutFactor {
							if got, want := w.Header().Get("Route"), method+" /v1"+path; w.Code != http.StatusNoContent || got != want {
								t.Errorf("%s: %s %s: got %d and the route %q, want %q", name, method, target, w.Code, got, want)
							}
							continue
						}
						kind, raw := w.Header().Get("Content-Type"), w.Body.Bytes()
						if w.Code != http.StatusUnauthorized || kind != "application/problem+json" {
							t.Errorf("%s: %s %s: got %d %s %s, want 401", name, method, target, w.Code, kind, raw)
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
