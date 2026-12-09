package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

// Curadoria de cursos (DEV-1038, PREF-11/PREF-38): o go-api nega ao Editor de
// cursos (go:cursos:editor) o que é da Casa Civil, e não só o BFF do Portal
// Interno. As provas aqui rodam o roteador real (routes_core.go) com os
// middlewares reais; o serviço e o repositório são dublês que contam as
// escritas, para provar que o Editor barrado não escreve nada.

// curadoriaRepoStub alimenta os loaders do roteador (status e órgão do curso).
// Qualquer outro método entra em pânico (interface embutida nula).
type curadoriaRepoStub struct {
	services.CursoRepositoryInterface
	curso *models.Curso
}

func (s *curadoriaRepoStub) GetByID(_ context.Context, _ int) (*models.Curso, error) {
	if s.curso == nil {
		return nil, nil
	}
	c := *s.curso
	return &c, nil
}

// curadoriaSvcStub atende os handlers e conta as escritas.
type curadoriaSvcStub struct {
	cursoServiceNil
	curso   *models.Curso
	writes  map[string]int
	created []models.Curso
}

func (s *curadoriaSvcStub) GetByID(_ context.Context, _ int) (*models.Curso, error) {
	c := *s.curso
	return &c, nil
}

func (s *curadoriaSvcStub) Create(_ context.Context, curso *models.Curso) (int, error) {
	s.writes["create"]++
	s.created = append(s.created, *curso)
	return 1, nil
}

func (s *curadoriaSvcStub) Update(_ context.Context, _ *models.Curso) error {
	s.writes["update"]++
	return nil
}

func (s *curadoriaSvcStub) Delete(_ context.Context, _ int) error {
	s.writes["delete"]++
	return nil
}

func (s *curadoriaSvcStub) SendToReview(_ context.Context, _ int) error {
	s.writes["send-to-review"]++
	return nil
}

func (s *curadoriaSvcStub) Approve(_ context.Context, _ int) error {
	s.writes["approve"]++
	return nil
}

func (s *curadoriaSvcStub) RequestChanges(_ context.Context, _ int) error {
	s.writes["request-changes"]++
	return nil
}

func (s *curadoriaSvcStub) RequestDeletion(_ context.Context, _ int) error {
	s.writes["request-deletion"]++
	return nil
}

func (s *curadoriaSvcStub) List(_ context.Context, _ map[string]interface{}, _, _ int) ([]*models.Curso, int, error) {
	return nil, 0, nil
}

func (s *curadoriaSvcStub) total() int {
	n := 0
	for _, v := range s.writes {
		n += v
	}
	return n
}

type curadoriaCaller struct {
	name    string
	role    string
	roles   []string
	orgaoID string
	curator bool
}

func curadoriaCallers() []curadoriaCaller {
	return []curadoriaCaller{
		{"admin total", "ADMIN", []string{"go:admin"}, "", true},
		{"casa civil", "USER", []string{"go:cursos:casa_civil"}, "", true},
		{"editor de cursos do órgão", "USER", []string{"go:cursos:editor"}, "orgao-a", false},
	}
}

func TestRegisterCoreRoutes_CourseCuradoria_EditorIsDenied(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const orgao = "orgao-a"
	now := time.Now()
	inscricoesAbertas := &models.Curso{
		ID: 1, OrgaoID: orgao, Status: models.StatusCursoPublished,
		EnrollmentStartDate: ptrTime(now.Add(-24 * time.Hour)),
		EnrollmentEndDate:   ptrTime(now.Add(24 * time.Hour)),
	}

	tests := []struct {
		name   string
		curso  *models.Curso
		method string
		path   string
		body   string
		// write é a escrita que o handler faz quando a requisição passa.
		write string
		// editorAllowed diz se o Editor continua liberado nesta ação.
		editorAllowed bool
	}{
		// Ações da curadoria: o Editor recebe 403 sem escrita.
		{"aprovar curso em revisão", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoInReview},
			http.MethodPut, "/api/v1/courses/1/approve", "", "approve", false},
		{"aprovar curso já aprovado (legado)", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoApproved},
			http.MethodPut, "/api/v1/courses/1/approve", "", "approve", false},
		{"devolver curso em revisão", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoInReview},
			http.MethodPut, "/api/v1/courses/1/request-changes", "", "request-changes", false},
		{"excluir curso publicado", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoPublished},
			http.MethodDelete, "/api/v1/courses/1", "", "delete", false},
		{"excluir curso com inscrições abertas (status derivado)", inscricoesAbertas,
			http.MethodDelete, "/api/v1/courses/1", "", "delete", false},
		{"excluir curso em pending_deletion", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoPendingDeletion},
			http.MethodDelete, "/api/v1/courses/1", "", "delete", false},
		{"excluir curso em revisão", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoInReview},
			http.MethodDelete, "/api/v1/courses/1", "", "delete", false},
		{"publicar rascunho pelo PUT (opened)", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoDraft},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"opened"}`, "update", false},
		{"publicar rascunho pelo PUT (published)", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoDraft},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"published"}`, "update", false},
		{"aprovar curso em revisão pelo PUT", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoInReview},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"published"}`, "update", false},
		{"devolver curso em revisão pelo PUT", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoInReview},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"needs_changes"}`, "update", false},

		// Ações que continuam liberadas ao Editor.
		{"propor edição de curso publicado", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoPublished},
			http.MethodPut, "/api/v1/courses/1/request-changes", "", "request-changes", true},
		{"propor edição de curso com inscrições abertas (status derivado)", inscricoesAbertas,
			http.MethodPut, "/api/v1/courses/1/request-changes", "", "request-changes", true},
		{"excluir rascunho", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoDraft},
			http.MethodDelete, "/api/v1/courses/1", "", "delete", true},
		{"salvar rascunho sem mudar o status", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoDraft},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"draft"}`, "update", true},
		{"salvar curso publicado sem mudar o status", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoPublished},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"published"}`, "update", true},
		{"salvar curso com inscrições abertas devolvendo o status derivado", inscricoesAbertas,
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"accepting_enrollments"}`, "update", true},
		{"salvar curso devolvido sem mudar o status", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoNeedsChanges},
			http.MethodPut, "/api/v1/courses/1", `{"titulo":"Curso","orgao_id":"orgao-a","status":"needs_changes"}`, "update", true},
		{"enviar rascunho para revisão", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoDraft},
			http.MethodPut, "/api/v1/courses/1/send-to-review", "", "send-to-review", true},
		{"propor exclusão de curso publicado", &models.Curso{ID: 1, OrgaoID: orgao, Status: models.StatusCursoPublished},
			http.MethodPut, "/api/v1/courses/1/request-deletion", "", "request-deletion", true},
	}

	// Os middlewares de curadoria valem com o RBAC ligado e desligado
	// (RBAC_ENABLED=false desliga só os de escopo, CourseAuthorization e
	// CourseOwnershipCheck).
	for _, rbacEnabled := range []bool{true, false} {
		rbacName := "RBAC ligado"
		if !rbacEnabled {
			rbacName = "RBAC desligado"
		}
		for _, tt := range tests {
			for _, caller := range curadoriaCallers() {
				name := rbacName + "/" + tt.name + "/" + caller.name
				t.Run(name, func(t *testing.T) {
					svc := &curadoriaSvcStub{curso: tt.curso, writes: map[string]int{}}
					app := createMockApplicationContainer()
					app.CursoService = services.NewCursoServiceWithInterface(&curadoriaRepoStub{curso: tt.curso})
					app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

					router := gin.New()
					apiV1 := router.Group("/api/v1", injectCaller(caller.role, caller.roles, caller.orgaoID))
					cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
					registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

					var body *strings.Reader
					if tt.body != "" {
						body = strings.NewReader(tt.body)
					} else {
						body = strings.NewReader("")
					}
					req := httptest.NewRequest(tt.method, tt.path, body)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)

					if caller.curator || tt.editorAllowed {
						assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
						assert.Equal(t, 1, svc.writes[tt.write], "a ação autorizada tem de chegar ao serviço")
						return
					}
					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.Equal(t, 0, svc.total(), "o Editor barrado não pode escrever nada")
				})
			}
		}
	}
}

// Com o RBAC desligado, ninguém sem a curadoria (cidadão, perfis de outros
// módulos) aprova um curso: a rota de approve só aceita a Casa Civil e o admin.
func TestRegisterCoreRoutes_CourseCuradoria_ApproveWithoutCuradoriaIsDenied(t *testing.T) {
	gin.SetMode(gin.TestMode)

	callers := []struct {
		name  string
		role  string
		roles []string
	}{
		{"cidadão sem role", "USER", nil},
		{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}},
		{"editor de cursos sem escopo", "USER", []string{"go:cursos:editor"}},
	}

	for _, rbacEnabled := range []bool{true, false} {
		for _, caller := range callers {
			t.Run(caller.name, func(t *testing.T) {
				curso := &models.Curso{ID: 1, OrgaoID: "orgao-a", Status: models.StatusCursoInReview}
				svc := &curadoriaSvcStub{curso: curso, writes: map[string]int{}}
				app := createMockApplicationContainer()
				app.CursoService = services.NewCursoServiceWithInterface(&curadoriaRepoStub{curso: curso})
				app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

				router := gin.New()
				apiV1 := router.Group("/api/v1", injectCaller(caller.role, caller.roles, ""))
				cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
				registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/approve", nil))

				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, 0, svc.total())
			})
		}
	}
}

// POST /courses cria o curso já publicado (status opened), sem a revisão: só a
// curadoria (admin total e go:cursos:casa_civil) o faz, com o RBAC ligado ou
// desligado (DEV-1066). Os demais recebem 403 sem gravar nada; o escopo de órgão
// segue com o RBAC (CourseAuthorization/CourseOrgaoInjector).
func TestRegisterCoreRoutes_CourseCuradoria_CreatePublishedOnlyCuradoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	callers := append(curadoriaCallers(),
		curadoriaCaller{"cidadão sem role", "USER", nil, "", false},
		curadoriaCaller{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}, "", false},
		curadoriaCaller{"editor de cursos sem escopo de órgão", "USER", []string{"go:cursos:editor"}, "", false},
	)

	for _, rbacEnabled := range []bool{true, false} {
		rbacName := "RBAC ligado"
		if !rbacEnabled {
			rbacName = "RBAC desligado"
		}
		for _, caller := range callers {
			t.Run(rbacName+"/"+caller.name, func(t *testing.T) {
				svc := &curadoriaSvcStub{curso: &models.Curso{ID: 1}, writes: map[string]int{}}
				app := createMockApplicationContainer()
				app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

				router := gin.New()
				apiV1 := router.Group("/api/v1", injectCaller(caller.role, caller.roles, caller.orgaoID))
				cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
				registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

				req := httptest.NewRequest(http.MethodPost, "/api/v1/courses",
					strings.NewReader(`{"title":"Curso QA","orgao_id":"orgao-a"}`))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				if caller.curator {
					assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())
					assert.Equal(t, 1, svc.writes["create"], "a curadoria cria o curso")
					if assert.Len(t, svc.created, 1) {
						assert.Equal(t, models.StatusCursoOpened, svc.created[0].Status)
					}
					return
				}
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, 0, svc.total(), "quem não tem a curadoria não pode gravar nenhum curso")
				assert.Empty(t, svc.created)
			})
		}
	}
}

// Curso inexistente: o Editor recebe 404 (não 403) nas rotas que dependem do
// status, igual ao CourseOwnershipCheck com o RBAC ligado.
func TestRegisterCoreRoutes_CourseCuradoria_MissingCourse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodDelete, "/api/v1/courses/9", ""},
		{http.MethodPut, "/api/v1/courses/9/request-changes", ""},
		{http.MethodPut, "/api/v1/courses/9", `{"titulo":"Curso","orgao_id":"orgao-a","status":"draft"}`},
	}

	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			svc := &curadoriaSvcStub{curso: &models.Curso{ID: 9}, writes: map[string]int{}}
			app := createMockApplicationContainer()
			app.CursoService = services.NewCursoServiceWithInterface(&curadoriaRepoStub{curso: nil})
			app.CourseHandler = v1.NewCourseHandler(svc, nil, nil)

			router := gin.New()
			apiV1 := router.Group("/api/v1", injectCaller("USER", []string{"go:cursos:editor"}, "orgao-a"))
			cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: true}}
			registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

			req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			assert.Equal(t, 0, svc.total())
		})
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
