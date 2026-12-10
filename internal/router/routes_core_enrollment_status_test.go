package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

// PUT /courses/:courseId/enrollments/status muda o status de várias inscrições
// de uma vez (aprova, rejeita, conclui). É gestão do curso: só admin total,
// go:cursos:casa_civil e go:cursos:editor no escopo do órgão do curso (DEV-14,
// PREF-61). O atalho do cidadão de CourseEnrollmentListAccess (?search= com o
// próprio CPF) é só do GET da lista e não vale aqui (DEV-1100). O cidadão cancela
// a própria inscrição pela rota individual. A exigência de perfil com
// RBAC_ENABLED=false é da DEV-1101; aqui, com o RBAC desligado, só se prova que a
// gravação continua presa ao curso do caminho.

type batchStatusCall struct {
	cursoID int
	ids     []uuid.UUID
	status  models.StatusInscricao
}

// batchStatusSvcStub atende o handler real e registra o que chegaria ao banco.
// Qualquer outro método entra em pânico (interface embutida nula).
type batchStatusSvcStub struct {
	services.InscricaoServiceInterface
	mu    sync.Mutex
	calls []batchStatusCall
}

func (s *batchStatusSvcStub) UpdateMultipleStatus(_ context.Context, cursoID int, ids []uuid.UUID, status models.StatusInscricao, _, _ string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, batchStatusCall{cursoID: cursoID, ids: ids, status: status})
	return len(ids), nil
}

func (s *batchStatusSvcStub) written() []batchStatusCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]batchStatusCall(nil), s.calls...)
}

const (
	batchCitizenCPF = "11144477735"
	batchOtherCPF   = "52998224725"
)

type batchStatusCaller struct {
	role    string
	roles   []string
	orgaoID string
	cpf     string
}

func (c batchStatusCaller) inject() gin.HandlerFunc {
	base := injectCaller(c.role, c.roles, c.orgaoID)
	return func(ctx *gin.Context) {
		if c.cpf != "" {
			ctx.Set(middlewares.UserCPFKey, c.cpf)
		}
		base(ctx)
	}
}

func newBatchStatusRouter(t *testing.T, rbacEnabled bool, caller batchStatusCaller, svc *batchStatusSvcStub) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	curso := &models.Curso{ID: 1, OrgaoID: "orgao-a", Status: models.StatusCursoPublished}
	app := createMockApplicationContainer()
	app.CursoService = services.NewCursoServiceWithInterface(&curadoriaRepoStub{curso: curso})
	app.InscricaoHandler = v1.NewInscricaoHandler(svc, nil, nil)

	router := gin.New()
	apiV1 := router.Group("/api/v1", caller.inject())
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)
	return router
}

func putBatchStatus(router *gin.Engine, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestRegisterCoreRoutes_EnrollmentBatchStatus_RBACOn_OnlyCourseStaff(t *testing.T) {
	foreignEnrollment := uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	body := `{"enrollment_ids":["` + foreignEnrollment.String() + `"],"status":"approved"}`

	tests := []struct {
		name   string
		caller batchStatusCaller
		path   string
		want   int
	}{
		{"cidadão com ?search= do próprio CPF", batchStatusCaller{"USER", nil, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=" + batchCitizenCPF, http.StatusForbidden},
		{"cidadão com ?search= do próprio CPF formatado", batchStatusCaller{"USER", nil, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=111.444.777-35", http.StatusForbidden},
		{"cidadão sem ?search=", batchStatusCaller{"USER", nil, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status", http.StatusForbidden},
		{"cidadão com ?search= de outro CPF", batchStatusCaller{"USER", nil, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=" + batchOtherCPF, http.StatusForbidden},
		{"perfil de outro módulo com ?search= do próprio CPF", batchStatusCaller{"USER", []string{"go:empregabilidade:admin"}, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=" + batchCitizenCPF, http.StatusForbidden},
		{"editor de cursos sem escopo de órgão com ?search= do próprio CPF", batchStatusCaller{"USER", []string{"go:cursos:editor"}, "", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=" + batchCitizenCPF, http.StatusForbidden},
		{"editor do órgão B no curso do órgão A", batchStatusCaller{"USER", []string{"go:cursos:editor"}, "orgao-b", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status", http.StatusForbidden},
		{"editor do órgão B no curso do órgão A, com ?search= do próprio CPF", batchStatusCaller{"USER", []string{"go:cursos:editor"}, "orgao-b", batchCitizenCPF},
			"/api/v1/courses/1/enrollments/status?search=" + batchCitizenCPF, http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &batchStatusSvcStub{}
			router := newBatchStatusRouter(t, true, tt.caller, svc)

			w := putBatchStatus(router, tt.path, body)

			assert.Equal(t, tt.want, w.Code, w.Body.String())
			assert.Empty(t, svc.written(), "quem não é da equipe do curso não pode gravar nenhuma inscrição")
		})
	}
}

func TestRegisterCoreRoutes_EnrollmentBatchStatus_RBACOn_StaffUpdatesCourseEnrollments(t *testing.T) {
	enrollmentID := uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	body := `{"enrollment_ids":["` + enrollmentID.String() + `"],"status":"approved"}`

	tests := []struct {
		name   string
		caller batchStatusCaller
		query  string
	}{
		{"admin total", batchStatusCaller{"ADMIN", []string{"go:admin"}, "", ""}, ""},
		{"casa civil", batchStatusCaller{"USER", []string{"go:cursos:casa_civil"}, "", ""}, ""},
		{"editor de cursos do órgão do curso", batchStatusCaller{"USER", []string{"go:cursos:editor"}, "orgao-a", ""}, ""},
		{"editor de cursos do órgão do curso, com ?search= de outro CPF", batchStatusCaller{"USER", []string{"go:cursos:editor"}, "orgao-a", batchCitizenCPF}, "?search=" + batchOtherCPF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &batchStatusSvcStub{}
			router := newBatchStatusRouter(t, true, tt.caller, svc)

			w := putBatchStatus(router, "/api/v1/courses/1/enrollments/status"+tt.query, body)

			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			calls := svc.written()
			if assert.Len(t, calls, 1) {
				assert.Equal(t, 1, calls[0].cursoID, "a gravação tem de ser presa ao curso do caminho")
				assert.Equal(t, []uuid.UUID{enrollmentID}, calls[0].ids)
				assert.Equal(t, models.StatusInscricaoApproved, calls[0].status)
			}
		})
	}
}

// O curso do caminho vai ao serviço com o RBAC ligado e desligado: o ID de uma
// inscrição de outro curso, no corpo, não escapa dele (DEV-1100).
func TestRegisterCoreRoutes_EnrollmentBatchStatus_WriteIsScopedToPathCourse(t *testing.T) {
	otherCourseEnrollment := uuid.MustParse("cccccccc-cccc-4ccc-8ccc-cccccccccccc")
	body := `{"enrollment_ids":["` + otherCourseEnrollment.String() + `"],"status":"rejected"}`
	editor := batchStatusCaller{"USER", []string{"go:cursos:editor"}, "orgao-a", ""}

	for _, rbacEnabled := range []bool{true, false} {
		name := "RBAC ligado"
		if !rbacEnabled {
			name = "RBAC desligado"
		}
		t.Run(name, func(t *testing.T) {
			svc := &batchStatusSvcStub{}
			router := newBatchStatusRouter(t, rbacEnabled, editor, svc)

			w := putBatchStatus(router, "/api/v1/courses/1/enrollments/status", body)

			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			calls := svc.written()
			if assert.Len(t, calls, 1) {
				assert.Equal(t, 1, calls[0].cursoID)
			}
		})
	}
}
