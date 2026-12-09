package middlewares_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/stretchr/testify/assert"
)

// callersCuradoria lista os perfis que as regras de curadoria da Empregabilidade
// (DEV-126, DEV-1039) distinguem. allowed é o que vale para publicar, pausar,
// retomar, encerrar e reativar vaga, excluir vaga publicada e aprovar candidatura:
// admin total, go:empregabilidade:admin e editor_sem_curadoria. Os papéis somam.
var callersCuradoria = []struct {
	name    string
	role    string
	roles   []string
	allowed bool
}{
	{"sem contexto de usuário", "", nil, false},
	{"cidadão sem role", "USER", nil, false},
	{"editor com curadoria", "USER", []string{"go:empregabilidade:editor_com_curadoria"}, false},
	{"editor legado", "USER", []string{"go:empregabilidade:editor"}, false},
	{"editor com curadoria e legado", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:editor"}, false},
	{"editor de cursos", "USER", []string{"go:cursos:editor"}, false},
	{"admin de cursos", "USER", []string{"go:cursos:admin"}, false},
	{"role parecida, mas não exata", "USER", []string{"go:empregabilidade:editor_sem_curadoria:x"}, false},
	{"editor sem curadoria", "USER", []string{"go:empregabilidade:editor_sem_curadoria"}, true},
	{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}, true},
	{"ADMIN", "ADMIN", []string{"go:admin"}, true},
	{"ADMIN sem lista de roles", "ADMIN", nil, true},
	{"com curadoria somado ao sem curadoria", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:editor_sem_curadoria"}, true},
	{"com curadoria somado ao admin de empregabilidade", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:admin"}, true},
}

func runCuradoriaMiddleware(t *testing.T, mw gin.HandlerFunc, role string, roles []string) (code int, reached bool, body string) {
	t.Helper()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if role != "" {
			c.Set(middlewares.UserRoleKey, role)
		}
		if roles != nil {
			c.Set(middlewares.UserRolesKey, roles)
		}
		c.Next()
	})
	r.PUT("/test", mw, func(c *gin.Context) {
		reached = true
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/test", nil))
	return w.Code, reached, w.Body.String()
}

func TestVagaPublicacaoAuthorization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range callersCuradoria {
		t.Run(tt.name, func(t *testing.T) {
			code, reached, body := runCuradoriaMiddleware(t, middlewares.VagaPublicacaoAuthorization(), tt.role, tt.roles)

			if tt.allowed {
				assert.Equal(t, http.StatusOK, code)
				assert.True(t, reached)
				return
			}
			assert.Equal(t, http.StatusForbidden, code)
			assert.False(t, reached, "chamador barrado não pode chegar ao handler")
			assert.Contains(t, body, middlewares.MsgSemCuradoriaPublicarVaga)
		})
	}
}

func TestCandidaturaAprovacaoAuthorization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range callersCuradoria {
		t.Run(tt.name, func(t *testing.T) {
			code, reached, body := runCuradoriaMiddleware(t, middlewares.CandidaturaAprovacaoAuthorization(), tt.role, tt.roles)

			if tt.allowed {
				assert.Equal(t, http.StatusOK, code)
				assert.True(t, reached)
				return
			}
			assert.Equal(t, http.StatusForbidden, code)
			assert.False(t, reached, "chamador barrado não pode chegar ao handler")
			assert.Contains(t, body, middlewares.MsgSemCuradoriaAprovarCandidatura)
		})
	}
}

func TestCanPublishVagaECanApproveCandidatura(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range callersCuradoria {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if tt.role != "" {
				c.Set(middlewares.UserRoleKey, tt.role)
			}
			if tt.roles != nil {
				c.Set(middlewares.UserRolesKey, tt.roles)
			}

			assert.Equal(t, tt.allowed, middlewares.CanPublishVaga(c))
			assert.Equal(t, tt.allowed, middlewares.CanApproveCandidatura(c))
		})
	}
}
