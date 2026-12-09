package middlewares_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
)

// Curadoria de cursos (DEV-1038): aprovar, publicar, devolver curso em revisão e
// excluir curso fora de rascunho são da Casa Civil (admin total ou
// go:cursos:casa_civil). O Editor de cursos (go:cursos:editor) recebe 403 nessas
// ações, em qualquer ambiente (com RBAC_ENABLED ligado ou não).

type curadoriaCaller struct {
	name    string
	role    string
	roles   []string
	curator bool
}

var curadoriaCallers = []curadoriaCaller{
	{"admin total", "ADMIN", []string{"go:admin"}, true},
	{"casa civil", "USER", []string{"go:cursos:casa_civil"}, true},
	{"editor de cursos", "USER", []string{"go:cursos:editor"}, false},
	{"cidadão sem role", "USER", nil, false},
	{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}, false},
}

func injectCurador(c curadoriaCaller) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if c.role != "" {
			ctx.Set(middlewares.UserRoleKey, c.role)
		}
		if c.roles != nil {
			ctx.Set(middlewares.UserRolesKey, c.roles)
		}
		ctx.Next()
	}
}

// statusLoaderStub devolve sempre o mesmo status e conta as chamadas.
type statusLoaderStub struct {
	status models.StatusCurso
	found  bool
	err    error
	calls  int
}

func (s *statusLoaderStub) load(_ context.Context, _ int) (models.StatusCurso, bool, error) {
	s.calls++
	return s.status, s.found, s.err
}

func (c curadoriaCaller) isEditor() bool {
	return len(c.roles) > 0 && c.roles[0] == "go:cursos:editor"
}

// assertConditionalGuard confere um guard condicional da curadoria. Na ação
// restrita (editorPasses=false) todo chamador sem a curadoria recebe 403 e não
// chega ao handler. Na ação liberada ao Editor (editorPasses=true) a curadoria e
// o Editor passam; quem não é nenhum dos dois é barrado antes, por
// CourseAuthorization, e não é o que este guard decide (por isso não se afirma
// nada sobre ele aqui).
func assertConditionalGuard(t *testing.T, caller curadoriaCaller, editorPasses bool, w *httptest.ResponseRecorder, reached int) {
	t.Helper()
	switch {
	case caller.curator, caller.isEditor() && editorPasses:
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, 1, reached)
	case !editorPasses:
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Equal(t, 0, reached, "quem não tem a curadoria não pode chegar ao handler")
	default:
		t.Skip("ação liberada ao Editor: quem não é Editor nem curadoria é barrado por CourseAuthorization, não por este guard")
	}
}

// serveCuradoria monta uma rota com o middleware e um handler final que conta
// as chamadas (a "escrita"), e devolve o recorder e quantas vezes o handler rodou.
func serveCuradoria(t *testing.T, caller curadoriaCaller, mw gin.HandlerFunc, method, target, body string) (*httptest.ResponseRecorder, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	reached := 0
	r := gin.New()
	r.Use(injectCurador(caller))
	r.Handle(method, "/courses/:courseId", mw, func(c *gin.Context) {
		reached++
		c.Status(http.StatusOK)
	})

	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, reached
}

// ---------- approve ----------

func TestCourseApprovalAuthorization_OnlyCuradoria(t *testing.T) {
	for _, tt := range curadoriaCallers {
		t.Run(tt.name, func(t *testing.T) {
			w, reached := serveCuradoria(t, tt, middlewares.CourseApprovalAuthorization(), http.MethodPut, "/courses/1", "")
			if tt.curator {
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, 1, reached)
				return
			}
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "curadoria")
			assert.Equal(t, 0, reached, "quem não tem a curadoria não pode chegar ao handler")
		})
	}
}

// ---------- create (curso criado já publicado) ----------

// POST /courses grava o curso com status opened (publicado), sem passar pela
// revisão: só a curadoria o cria (DEV-1066). O Editor, o cidadão e os perfis de
// outros módulos recebem 403 sem chegar ao handler.
func TestCourseCreateAuthorization_OnlyCuradoria(t *testing.T) {
	for _, tt := range curadoriaCallers {
		t.Run(tt.name, func(t *testing.T) {
			w, reached := serveCuradoria(t, tt, middlewares.CourseCreateAuthorization(), http.MethodPost, "/courses/1", `{"title":"Curso QA"}`)
			if tt.curator {
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, 1, reached)
				return
			}
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "curadoria")
			assert.Equal(t, 0, reached, "quem não tem a curadoria não pode chegar ao handler")
		})
	}
}

// ---------- request-changes ----------

func TestCourseRequestChangesAuthorization(t *testing.T) {
	tests := []struct {
		name         string
		status       models.StatusCurso
		editorPasses bool
	}{
		{"published", models.StatusCursoPublished, true},
		{"opened (legado de published)", models.StatusCursoOpened, true},
		{"ABERTO (legado de published)", models.StatusCurso("ABERTO"), true},
		{"scheduled (derivado de published)", models.StatusCursoScheduled, true},
		{"accepting_enrollments (derivado)", models.StatusCursoAcceptingEnrollments, true},
		{"in_progress (derivado)", models.StatusCursoInProgress, true},
		{"finished (derivado)", models.StatusCursoFinished, true},
		{"in_review", models.StatusCursoInReview, false},
		{"draft", models.StatusCursoDraft, false},
		{"needs_changes", models.StatusCursoNeedsChanges, false},
		{"approved", models.StatusCursoApproved, false},
		{"pending_deletion", models.StatusCursoPendingDeletion, false},
		{"closed", models.StatusCursoClosed, false},
	}

	for _, st := range tests {
		for _, caller := range curadoriaCallers {
			t.Run(st.name+"/"+caller.name, func(t *testing.T) {
				loader := &statusLoaderStub{status: st.status, found: true}
				w, reached := serveCuradoria(t, caller, middlewares.CourseRequestChangesAuthorization(loader.load), http.MethodPut, "/courses/1", "")

				assertConditionalGuard(t, caller, st.editorPasses, w, reached)
			})
		}
	}
}

func TestCourseRequestChangesAuthorization_CuratorSkipsLoader(t *testing.T) {
	loader := &statusLoaderStub{status: models.StatusCursoInReview, found: true}
	w, reached := serveCuradoria(t, curadoriaCallers[1], middlewares.CourseRequestChangesAuthorization(loader.load), http.MethodPut, "/courses/1", "")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 1, reached)
	assert.Equal(t, 0, loader.calls, "a curadoria não precisa do status do curso")
}

// ---------- delete ----------

func TestCourseDeleteAuthorization(t *testing.T) {
	tests := []struct {
		name         string
		status       models.StatusCurso
		editorPasses bool
	}{
		{"draft", models.StatusCursoDraft, true},
		{"CRIADO (legado de draft)", models.StatusCursoCriado, true},
		{"in_review", models.StatusCursoInReview, false},
		{"needs_changes", models.StatusCursoNeedsChanges, false},
		{"approved", models.StatusCursoApproved, false},
		{"published", models.StatusCursoPublished, false},
		{"accepting_enrollments (derivado)", models.StatusCursoAcceptingEnrollments, false},
		{"pending_deletion", models.StatusCursoPendingDeletion, false},
		{"closed", models.StatusCursoClosed, false},
		{"canceled", models.StatusCursoCanceled, false},
	}

	for _, st := range tests {
		for _, caller := range curadoriaCallers {
			t.Run(st.name+"/"+caller.name, func(t *testing.T) {
				loader := &statusLoaderStub{status: st.status, found: true}
				w, reached := serveCuradoria(t, caller, middlewares.CourseDeleteAuthorization(loader.load), http.MethodDelete, "/courses/1", "")

				assertConditionalGuard(t, caller, st.editorPasses, w, reached)
			})
		}
	}
}

// ---------- PUT: mudança de status ----------

func TestCourseStatusChangeAuthorization(t *testing.T) {
	tests := []struct {
		name         string
		current      models.StatusCurso
		body         string
		editorPasses bool
	}{
		{"draft salvo como draft", models.StatusCursoDraft, `{"titulo":"x","status":"draft"}`, true},
		{"draft publicado por opened", models.StatusCursoDraft, `{"titulo":"x","status":"opened"}`, false},
		{"draft publicado por published", models.StatusCursoDraft, `{"titulo":"x","status":"published"}`, false},
		{"draft enviado para revisão pelo PUT", models.StatusCursoDraft, `{"titulo":"x","status":"in_review"}`, false},
		{"draft aprovado pelo PUT", models.StatusCursoDraft, `{"titulo":"x","status":"approved"}`, false},
		{"CRIADO legado salvo como draft", models.StatusCursoCriado, `{"titulo":"x","status":"draft"}`, true},
		{"published salvo como published", models.StatusCursoPublished, `{"titulo":"x","status":"published"}`, true},
		{"published salvo como opened (mesmo status normalizado)", models.StatusCursoPublished, `{"titulo":"x","status":"opened"}`, true},
		{"published derivado devolvido como veio da API", models.StatusCursoAcceptingEnrollments, `{"titulo":"x","status":"accepting_enrollments"}`, true},
		{"published derivado salvo como published", models.StatusCursoInProgress, `{"titulo":"x","status":"published"}`, true},
		{"published rebaixado a draft", models.StatusCursoPublished, `{"titulo":"x","status":"draft"}`, false},
		{"published encerrado pelo PUT", models.StatusCursoPublished, `{"titulo":"x","status":"closed"}`, false},
		{"in_review salvo como in_review", models.StatusCursoInReview, `{"titulo":"x","status":"in_review"}`, true},
		{"in_review publicado pelo PUT", models.StatusCursoInReview, `{"titulo":"x","status":"published"}`, false},
		{"needs_changes salvo como needs_changes", models.StatusCursoNeedsChanges, `{"titulo":"x","status":"needs_changes"}`, true},
		{"needs_changes publicado pelo PUT", models.StatusCursoNeedsChanges, `{"titulo":"x","status":"opened"}`, false},
		{"status omitido", models.StatusCursoPublished, `{"titulo":"x"}`, false},
		{"status vazio", models.StatusCursoPublished, `{"titulo":"x","status":""}`, false},
	}

	for _, st := range tests {
		for _, caller := range curadoriaCallers {
			t.Run(st.name+"/"+caller.name, func(t *testing.T) {
				loader := &statusLoaderStub{status: st.current, found: true}
				w, reached := serveCuradoria(t, caller, middlewares.CourseStatusChangeAuthorization(loader.load), http.MethodPut, "/courses/1", st.body)

				assertConditionalGuard(t, caller, st.editorPasses, w, reached)
			})
		}
	}
}

func TestCourseStatusChangeAuthorization_BodyIsRestoredForHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	loader := &statusLoaderStub{status: models.StatusCursoDraft, found: true}
	var seen string
	r := gin.New()
	r.Use(injectCurador(curadoriaCallers[2]))
	r.PUT("/courses/:courseId", middlewares.CourseStatusChangeAuthorization(loader.load), func(c *gin.Context) {
		var payload struct {
			Titulo string `json:"titulo"`
		}
		_ = c.ShouldBindJSON(&payload)
		seen = payload.Titulo
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPut, "/courses/1", strings.NewReader(`{"titulo":"Curso X","status":"draft"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "Curso X", seen, "o corpo tem de chegar inteiro ao handler")
}

func TestCourseStatusChangeAuthorization_CuratorSkipsLoaderAndBody(t *testing.T) {
	loader := &statusLoaderStub{status: models.StatusCursoDraft, found: true}
	w, reached := serveCuradoria(t, curadoriaCallers[0], middlewares.CourseStatusChangeAuthorization(loader.load), http.MethodPut, "/courses/1", `{"status":"published"}`)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 1, reached)
	assert.Equal(t, 0, loader.calls)
}

func TestCourseStatusChangeAuthorization_InvalidJSON_BadRequest(t *testing.T) {
	loader := &statusLoaderStub{status: models.StatusCursoDraft, found: true}
	w, reached := serveCuradoria(t, curadoriaCallers[2], middlewares.CourseStatusChangeAuthorization(loader.load), http.MethodPut, "/courses/1", `{"status":`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, 0, reached)
}

// ---------- erros do loader e do id (valem nas três rotas condicionais) ----------

func TestCourseCuradoriaConditionalGuards_LoaderFailures(t *testing.T) {
	editor := curadoriaCallers[2]
	guards := []struct {
		name   string
		method string
		body   string
		build  func(loader func(context.Context, int) (models.StatusCurso, bool, error)) gin.HandlerFunc
	}{
		{"request-changes", http.MethodPut, "", func(l func(context.Context, int) (models.StatusCurso, bool, error)) gin.HandlerFunc {
			return middlewares.CourseRequestChangesAuthorization(l)
		}},
		{"delete", http.MethodDelete, "", func(l func(context.Context, int) (models.StatusCurso, bool, error)) gin.HandlerFunc {
			return middlewares.CourseDeleteAuthorization(l)
		}},
		{"put", http.MethodPut, `{"status":"draft"}`, func(l func(context.Context, int) (models.StatusCurso, bool, error)) gin.HandlerFunc {
			return middlewares.CourseStatusChangeAuthorization(l)
		}},
	}

	for _, g := range guards {
		t.Run(g.name+"/curso inexistente", func(t *testing.T) {
			loader := &statusLoaderStub{found: false}
			w, reached := serveCuradoria(t, editor, g.build(loader.load), g.method, "/courses/1", g.body)
			assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			assert.Equal(t, 0, reached)
		})
		t.Run(g.name+"/erro ao carregar o curso", func(t *testing.T) {
			loader := &statusLoaderStub{err: errors.New("db fora do ar")}
			w, reached := serveCuradoria(t, editor, g.build(loader.load), g.method, "/courses/1", g.body)
			assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			assert.Equal(t, 0, reached)
		})
		t.Run(g.name+"/id inválido", func(t *testing.T) {
			loader := &statusLoaderStub{status: models.StatusCursoDraft, found: true}
			w, reached := serveCuradoria(t, editor, g.build(loader.load), g.method, "/courses/abc", g.body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, 0, reached)
			assert.Equal(t, 0, loader.calls)
		})
	}
}
