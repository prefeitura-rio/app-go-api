package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
)

// POST /api/v1/courses/draft grava um curso em rascunho em qualquer órgão que o
// corpo informe. Só admin total, go:cursos:casa_civil e go:cursos:editor com
// escopo de órgão a usam, com RBAC_ENABLED ligado ou desligado (DEV-1076): com o
// RBAC desligado courseAuth vira no-op e, sem a checagem sempre ligada, qualquer
// autenticado (cidadão, perfil de outro módulo) gravava rascunho em qualquer
// órgão. As provas rodam o roteador real (routes_core.go) com os middlewares
// reais; o serviço é um dublê que conta as gravações, para provar que o chamador
// barrado não escreve nada.
func TestRegisterCoreRoutes_CourseDraft_Authorization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	callers := []struct {
		name        string
		role        string
		roles       []string
		orgaoID     string
		secretarias []string
		// onlyRBAC marca o chamador que só existe com o RBAC ligado: a
		// resolução de secretaria (ExtractSecretariaOrgaoIDs) só roda com ele.
		onlyRBAC bool
		// bodyOrgao é o órgão do rascunho: o handler recusa o Editor fora do escopo.
		bodyOrgao string
		allowed   bool
	}{
		// Sem perfil de Cursos: 403 e nenhuma gravação, com o RBAC ligado ou não.
		{name: "cidadão sem role", role: "USER", bodyOrgao: "orgao-b"},
		{name: "cidadão sem role e sem papel", bodyOrgao: "orgao-b"},
		{name: "admin de empregabilidade", role: "USER", roles: []string{"go:empregabilidade:admin"}, bodyOrgao: "orgao-b"},
		{name: "editor de empregabilidade do órgão", role: "USER", roles: []string{"go:empregabilidade:editor"}, orgaoID: "orgao-a", bodyOrgao: "orgao-a"},
		{name: "admin MEI do órgão", role: "USER", roles: []string{"go:mei:admin"}, orgaoID: "orgao-a", bodyOrgao: "orgao-a"},
		{name: "cidadão do órgão (go:orgao) sem role de Cursos", role: "USER", orgaoID: "orgao-a", bodyOrgao: "orgao-a"},
		{name: "só secretaria mapeada, sem role", role: "USER", secretarias: []string{"orgao-a"}, onlyRBAC: true, bodyOrgao: "orgao-a"},

		// Editor de cursos: só no escopo de órgão dele.
		{name: "editor de cursos sem escopo", role: "USER", roles: []string{"go:cursos:editor"}, bodyOrgao: "orgao-a"},
		{name: "editor de cursos de outro órgão", role: "USER", roles: []string{"go:cursos:editor"}, orgaoID: "orgao-a", bodyOrgao: "orgao-b"},
		{name: "editor de cursos do órgão", role: "USER", roles: []string{"go:cursos:editor"}, orgaoID: "orgao-a", bodyOrgao: "orgao-a", allowed: true},
		{name: "editor de cursos da secretaria, órgão fora dela", role: "USER", roles: []string{"go:cursos:editor"}, secretarias: []string{"orgao-a"}, onlyRBAC: true, bodyOrgao: "orgao-b"},
		{name: "editor de cursos da secretaria, órgão dela", role: "USER", roles: []string{"go:cursos:editor"}, secretarias: []string{"orgao-b", "orgao-a"}, onlyRBAC: true, bodyOrgao: "orgao-a", allowed: true},

		// Curadoria: qualquer órgão.
		{name: "casa civil", role: "USER", roles: []string{"go:cursos:casa_civil"}, bodyOrgao: "orgao-b", allowed: true},
		{name: "admin total", role: "ADMIN", roles: []string{"go:admin"}, bodyOrgao: "orgao-b", allowed: true},
	}

	for _, rbacEnabled := range []bool{true, false} {
		rbacName := "RBAC ligado"
		if !rbacEnabled {
			rbacName = "RBAC desligado"
		}
		for _, tt := range callers {
			if tt.onlyRBAC && !rbacEnabled {
				continue
			}
			t.Run(rbacName+"/"+tt.name, func(t *testing.T) {
				svc := &curadoriaSvcStub{curso: &models.Curso{ID: 1}, writes: map[string]int{}}
				app := createMockApplicationContainer()
				app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

				router := gin.New()
				apiV1 := router.Group("/api/v1", injectCaller(tt.role, tt.roles, tt.orgaoID), func(c *gin.Context) {
					if tt.secretarias != nil {
						c.Set(middlewares.UserSecretariaOrgaoIDsKey, tt.secretarias)
					}
					c.Next()
				})
				cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
				registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

				req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/draft",
					strings.NewReader(`{"title":"Curso QA","orgao_id":"`+tt.bodyOrgao+`"}`))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				if tt.allowed {
					assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())
					assert.Equal(t, 1, svc.writes["create"], "o chamador autorizado grava o rascunho")
					if assert.Len(t, svc.created, 1) {
						assert.Equal(t, models.StatusCursoDraft, svc.created[0].Status)
						assert.Equal(t, tt.bodyOrgao, svc.created[0].OrgaoID)
					}
					return
				}
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, 0, svc.total(), "o chamador barrado não pode gravar nada")
				assert.Empty(t, svc.created)
			})
		}
	}
}
