package middlewares_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
)

// CourseListProfileFilter vale sempre, com RBAC_ENABLED ligado ou não (DEV-1107):
// quem não tem perfil de Cursos recebe a lista vazia (`_no_results`), como
// CourseListFilter faz com o RBAC ligado. Para quem tem perfil (admin total,
// go:cursos:casa_civil, go:cursos:editor) não injeta filtro algum: o escopo de
// órgão do editor continua sendo do CourseListFilter, só com o RBAC ligado.
func TestCourseListProfileFilter(t *testing.T) {
	tests := []struct {
		name          string
		setup         gin.HandlerFunc
		wantNoResults bool
	}{
		{"sem papel nenhum", injectCourseRoles("", "", nil), true},
		{"só secretaria mapeada", injectCourseRoles("", "", []string{"orgao-1"}), true},
		{"só go:orgao, sem perfil de Cursos", injectCourseRoles("", "orgao-1", nil), true},
		{"perfil de outro módulo", injectCourseRoles("go:mei:admin", "orgao-1", []string{"orgao-1"}), true},
		{"admin de empregabilidade", injectCourseRoles("go:empregabilidade:admin", "", nil), true},
		{"ADMIN total", func(c *gin.Context) {
			c.Set(middlewares.UserRoleKey, "ADMIN")
			c.Next()
		}, false},
		{"casa civil", injectCourseRoles("go:cursos:casa_civil", "", nil), false},
		{"editor de cursos sem escopo", injectCourseRoles("go:cursos:editor", "", nil), false},
		{"editor de cursos com órgão", injectCourseRoles("go:cursos:editor", "orgao-1", nil), false},
		{"editor de cursos com secretaria", injectCourseRoles("go:cursos:editor", "", []string{"orgao-1", "orgao-2"}), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := setupCourseTestRouter(tt.setup, middlewares.CourseListProfileFilter())
			r.GET("/test", func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"filters": middlewares.GetCourseFilters(c)})
			})

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
			require.Equal(t, http.StatusOK, w.Code)

			var response struct {
				Filters map[string]interface{} `json:"filters"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))

			if tt.wantNoResults {
				assert.Equal(t, map[string]interface{}{"_no_results": true}, response.Filters)
				return
			}
			assert.Empty(t, response.Filters, "quem tem perfil de Cursos não recebe filtro deste middleware")
		})
	}
}

// Encadeado antes do CourseListFilter (RBAC ligado), o resultado é o do
// CourseListFilter sozinho: o editor ganha o filtro de órgão e quem não tem
// perfil continua com a lista vazia.
func TestCourseListProfileFilter_ThenCourseListFilter_KeepsOrgaoScope(t *testing.T) {
	r := setupCourseTestRouter(
		injectCourseRoles("go:cursos:editor", "orgao-42", nil),
		middlewares.CourseListProfileFilter(),
		middlewares.CourseListFilter(),
	)
	r.GET("/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"filters": middlewares.GetCourseFilters(c)})
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var response struct {
		Filters map[string]interface{} `json:"filters"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, map[string]interface{}{"orgao_id": "orgao-42"}, response.Filters)
}
