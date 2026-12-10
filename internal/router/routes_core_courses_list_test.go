package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
)

// cursoListFilterSvcStub atende GET /courses e GET /courses/drafts: guarda o
// filtro recebido em List e conta as chamadas, para provar o que o chamador
// enxerga e que um chamador sem perfil de Cursos nunca chega ao serviço. Qualquer
// outro método entra em pânico (interface embutida nula).
type cursoListFilterSvcStub struct {
	cursoServiceNil
	calls  int
	filter map[string]interface{}
}

func (s *cursoListFilterSvcStub) List(_ context.Context, filter map[string]interface{}, _, _ int) ([]*models.Curso, int, error) {
	s.calls++
	s.filter = filter
	return []*models.Curso{}, 0, nil
}

// GET /api/v1/courses e GET /api/v1/courses/drafts listam também rascunhos e
// cursos em curadoria, de qualquer órgão. Sem perfil de Cursos (cidadão ou perfil
// de outro módulo) a lista é vazia e o serviço nem é consultado, com
// RBAC_ENABLED ligado ou não (DEV-1107). O escopo de órgão do editor segue com o
// RBAC: ligado, filtra pelo órgão/secretaria; desligado, não filtra.
func TestRegisterCoreRoutes_CoursesList_Authorization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const orgao = "orgao-a"

	callers := []struct {
		name        string
		rbacEnabled bool
		role        string
		roles       []string
		orgaoID     string
		secretarias []string
		allowed     bool
		wantOrgao   interface{}
		wantOrgaoIN interface{}
	}{
		{"cidadão sem role, RBAC desligado", false, "USER", nil, "", nil, false, nil, nil},
		{"cidadão sem role, RBAC ligado", true, "USER", nil, "", nil, false, nil, nil},
		{"admin de empregabilidade, RBAC desligado", false, "USER", []string{"go:empregabilidade:admin"}, "", nil, false, nil, nil},
		{"admin de empregabilidade, RBAC ligado", true, "USER", []string{"go:empregabilidade:admin"}, "", nil, false, nil, nil},
		{"admin MEI do órgão, RBAC desligado", false, "USER", []string{"go:mei:admin"}, orgao, nil, false, nil, nil},
		{"admin MEI do órgão, RBAC ligado", true, "USER", []string{"go:mei:admin"}, orgao, nil, false, nil, nil},
		{"só secretaria mapeada, sem role, RBAC desligado", false, "USER", nil, "", []string{orgao}, false, nil, nil},
		{"só secretaria mapeada, sem role, RBAC ligado", true, "USER", nil, "", []string{orgao}, false, nil, nil},
		{"editor de cursos sem escopo, RBAC ligado", true, "USER", []string{"go:cursos:editor"}, "", nil, false, nil, nil},
		{"ADMIN, RBAC desligado", false, "ADMIN", []string{"go:admin"}, "", nil, true, nil, nil},
		{"ADMIN, RBAC ligado", true, "ADMIN", []string{"go:admin"}, "", nil, true, nil, nil},
		{"casa civil, RBAC desligado", false, "USER", []string{"go:cursos:casa_civil"}, "", nil, true, nil, nil},
		{"casa civil, RBAC ligado", true, "USER", []string{"go:cursos:casa_civil"}, "", nil, true, nil, nil},
		{"editor de cursos sem escopo, RBAC desligado", false, "USER", []string{"go:cursos:editor"}, "", nil, true, nil, nil},
		{"editor de cursos do órgão, RBAC desligado (escopo segue com o RBAC)", false, "USER", []string{"go:cursos:editor"}, orgao, nil, true, nil, nil},
		{"editor de cursos do órgão (go:orgao), RBAC ligado", true, "USER", []string{"go:cursos:editor"}, orgao, nil, true, orgao, nil},
		{"editor de cursos da secretaria, RBAC ligado", true, "USER", []string{"go:cursos:editor"}, "", []string{"orgao-b", orgao}, true, nil, []string{"orgao-b", orgao}},
	}

	routes := []struct {
		name       string
		path       string
		wantStatus interface{}
	}{
		{"GET /courses", "/api/v1/courses?limit=10", nil},
		{"GET /courses/drafts", "/api/v1/courses/drafts?limit=10", models.StatusCursoDraft},
	}

	for _, route := range routes {
		for _, tt := range callers {
			t.Run(route.name+" — "+tt.name, func(t *testing.T) {
				svc := &cursoListFilterSvcStub{}
				app := createMockApplicationContainer()
				app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

				router := gin.New()
				apiV1 := router.Group("/api/v1", injectCaller(tt.role, tt.roles, tt.orgaoID), func(c *gin.Context) {
					if tt.secretarias != nil {
						c.Set(middlewares.UserSecretariaOrgaoIDsKey, tt.secretarias)
					}
					c.Next()
				})
				cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: tt.rbacEnabled}}
				registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route.path, nil))

				// Sem perfil de Cursos não é 403: a lista vem vazia, como com o RBAC
				// ligado, para quem eventualmente já chama a rota.
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())

				var body struct {
					Data struct {
						Courses    []interface{} `json:"courses"`
						Pagination struct {
							Total int `json:"total"`
						} `json:"pagination"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				assert.Empty(t, body.Data.Courses)
				assert.Equal(t, 0, body.Data.Pagination.Total)

				if !tt.allowed {
					assert.Equal(t, 0, svc.calls, "chamador sem perfil de Cursos não pode chegar ao serviço")
					return
				}

				require.Equal(t, 1, svc.calls, "chamador com perfil de Cursos tem de chegar ao serviço")
				assert.NotContains(t, svc.filter, "_no_results")
				assert.Equal(t, route.wantStatus, svc.filter["status"])
				assert.Equal(t, tt.wantOrgao, svc.filter["orgao_id"])
				assert.Equal(t, tt.wantOrgaoIN, svc.filter["orgao_id IN"])
			})
		}
	}
}
