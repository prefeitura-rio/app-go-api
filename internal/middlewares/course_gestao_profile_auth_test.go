package middlewares_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
)

// Checagens de perfil que valem sempre, com RBAC_ENABLED ligado ou não
// (DEV-1101): lista de inscritos e inscrição por id.

const (
	profileCitizenCPF = "11144477735"
	profileOtherCPF   = "52998224725"
)

// injectProfile reproduz o que ExtractUserContext deixa no contexto: o papel
// ADMIN, as roles go:* e o CPF do token.
func injectProfile(role string, roles []string, cpf string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if role != "" {
			c.Set(middlewares.UserRoleKey, role)
		}
		if roles != nil {
			c.Set(middlewares.UserRolesKey, roles)
		}
		if cpf != "" {
			c.Set(middlewares.UserCPFKey, cpf)
		}
		c.Next()
	}
}

func TestCourseEnrollmentListProfileAccess(t *testing.T) {
	tests := []struct {
		name     string
		inject   gin.HandlerFunc
		url      string
		wantCode int
		wantSelf bool
	}{
		{"admin total", injectProfile("ADMIN", nil, ""), "/courses/1/enrollments", http.StatusOK, false},
		{"casa civil", injectProfile("USER", []string{"go:cursos:casa_civil"}, ""), "/courses/1/enrollments", http.StatusOK, false},
		{"editor de cursos, sem checar o escopo de órgão (é do RBAC)", injectProfile("USER", []string{"go:cursos:editor"}, ""), "/courses/1/enrollments", http.StatusOK, false},
		{"cidadão sem papel", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments", http.StatusForbidden, false},
		{"perfil de outro módulo", injectProfile("USER", []string{"go:empregabilidade:admin", "go:mei:admin"}, profileCitizenCPF), "/courses/1/enrollments", http.StatusForbidden, false},
		{"cidadão com ?search= do próprio CPF", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments?search=" + profileCitizenCPF, http.StatusOK, true},
		{"cidadão com ?search= do próprio CPF formatado", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments?search=111.444.777-35", http.StatusOK, true},
		{"cidadão com ?search= de outro CPF", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments?search=" + profileOtherCPF, http.StatusForbidden, false},
		{"cidadão com ?search= vazio", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments?search=", http.StatusForbidden, false},
		{"cidadão com ?search= que só contém o CPF dele entre outros dígitos", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments?search=" + profileCitizenCPF + profileOtherCPF, http.StatusForbidden, false},
		{"token sem CPF e ?search= sem dígitos", injectProfile("USER", nil, ""), "/courses/1/enrollments?search=silva", http.StatusForbidden, false},
		{"token sem CPF e sem ?search=", injectProfile("USER", nil, ""), "/courses/1/enrollments", http.StatusForbidden, false},
		{"username não numérico no lugar do CPF e ?search= sem dígitos", injectProfile("USER", nil, "joao@example.com"), "/courses/1/enrollments?search=silva", http.StatusForbidden, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reached := false
			r := setupCourseTestRouter(tt.inject, middlewares.CourseEnrollmentListProfileAccess())
			r.GET("/courses/:courseId/enrollments", func(c *gin.Context) {
				reached = true
				assert.Equal(t, tt.wantSelf, middlewares.IsEnrollmentListSelfAccess(c))
				c.Status(http.StatusOK)
			})

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.url, nil))

			assert.Equal(t, tt.wantCode, w.Code, w.Body.String())
			assert.Equal(t, tt.wantCode == http.StatusOK, reached, "o handler só roda se o guarda deixa passar")
			if tt.wantCode == http.StatusForbidden {
				assert.Contains(t, w.Body.String(), "Sem permissão para acessar este recurso")
			}
		})
	}
}

func TestCourseEnrollmentSingleProfileAccess(t *testing.T) {
	enrollmentID := uuid.New()
	path := "/courses/1/enrollments/" + enrollmentID.String()

	tests := []struct {
		name        string
		inject      gin.HandlerFunc
		path        string
		loader      func(context.Context, uuid.UUID) (string, bool, error)
		wantCode    int
		wantLoaded  bool
		wantMessage string
	}{
		{"admin total, sem ler a inscrição", injectProfile("ADMIN", nil, ""), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusOK, false, ""},
		{"casa civil, sem ler a inscrição", injectProfile("USER", []string{"go:cursos:casa_civil"}, ""), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusOK, false, ""},
		{"editor de cursos, sem ler a inscrição (o escopo é do RBAC)", injectProfile("USER", []string{"go:cursos:editor"}, ""), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusOK, false, ""},
		{"cidadão dono da inscrição", injectProfile("USER", nil, profileCitizenCPF), path, enrollmentCPFLoader(profileCitizenCPF, true, nil), http.StatusOK, true, ""},
		{"cidadão e inscrição de outro cidadão", injectProfile("USER", nil, profileCitizenCPF), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusForbidden, true, "Acesso negado"},
		{"perfil de outro módulo e inscrição de outro cidadão", injectProfile("USER", []string{"go:empregabilidade:admin"}, profileCitizenCPF), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusForbidden, true, "Acesso negado"},
		{"token sem CPF", injectProfile("USER", nil, ""), path, enrollmentCPFLoader(profileOtherCPF, true, nil), http.StatusForbidden, true, "Acesso negado"},
		{"token sem CPF e inscrição sem CPF", injectProfile("USER", nil, ""), path, enrollmentCPFLoader("", true, nil), http.StatusForbidden, true, "Acesso negado"},
		{"inscrição inexistente", injectProfile("USER", nil, profileCitizenCPF), path, enrollmentCPFLoader("", false, nil), http.StatusNotFound, true, "inscrição não encontrada"},
		{"erro ao ler a inscrição", injectProfile("USER", nil, profileCitizenCPF), path, enrollmentCPFLoader("", false, errors.New("banco fora")), http.StatusInternalServerError, true, "Erro ao verificar inscrição"},
		{"id de inscrição inválido", injectProfile("USER", nil, profileCitizenCPF), "/courses/1/enrollments/nao-e-uuid", enrollmentCPFLoader(profileCitizenCPF, true, nil), http.StatusBadRequest, false, "ID da inscrição inválido"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loaded := false
			loader := func(ctx context.Context, id uuid.UUID) (string, bool, error) {
				loaded = true
				return tt.loader(ctx, id)
			}
			reached := false
			r := setupCourseTestRouter(tt.inject, middlewares.CourseEnrollmentSingleProfileAccess(loader))
			r.GET("/courses/:courseId/enrollments/:enrollmentId", func(c *gin.Context) {
				reached = true
				c.Status(http.StatusOK)
			})
			r.DELETE("/courses/:courseId/enrollments/:enrollmentId", func(c *gin.Context) {
				reached = true
				c.Status(http.StatusOK)
			})

			for _, method := range []string{http.MethodGet, http.MethodDelete} {
				loaded, reached = false, false
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(method, tt.path, nil))

				assert.Equal(t, tt.wantCode, w.Code, method+" "+w.Body.String())
				assert.Equal(t, tt.wantCode == http.StatusOK, reached, method)
				assert.Equal(t, tt.wantLoaded, loaded, method+": a inscrição só é lida para quem não tem perfil de Cursos")
				if tt.wantMessage != "" {
					assert.Contains(t, w.Body.String(), tt.wantMessage)
				}
			}
		})
	}
}
