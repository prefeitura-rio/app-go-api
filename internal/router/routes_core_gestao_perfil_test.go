package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

// Gestão de cursos e de inscrições exige perfil de Cursos (admin total,
// go:cursos:casa_civil ou go:cursos:editor) com o RBAC ligado ou desligado
// (DEV-1101; PREF-11, PREF-38 e PREF-61). Com RBAC_ENABLED=false (valor de
// produção) courseAuth, ownershipCheck, enrollmentListAccess,
// enrollmentSingleAccess e jobAccess viram no-op e, sem uma checagem que valha
// sempre, qualquer autenticado listava os inscritos de qualquer curso, criava,
// excluía e mudava inscrições e editava qualquer curso. O escopo de órgão do
// editor segue com o RBAC. O cidadão mantém o que o RBAC ligado já lhe permite
// sobre o próprio registro: a lista com ?search= igual ao próprio CPF e a
// própria inscrição (o Superapp a consulta e a cancela por DELETE).
//
// As provas rodam o roteador real (routes_core.go) com os middlewares e os
// handlers reais; os serviços e os repositórios são dublês que contam as
// leituras e as gravações, para provar que quem é barrado não lê nem grava nada.

const (
	gestaoCitizenCPF = "11144477735"
	gestaoOtherCPF   = "52998224725"
	gestaoOtherName  = "Pessoa Sintética de Outro Cidadão"
)

var (
	gestaoOwnEnrollmentID   = uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	gestaoOtherEnrollmentID = uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
)

// gestaoEnrollmentStore guarda as inscrições do curso 1 e conta o que o
// handler lê e grava.
type gestaoEnrollmentStore struct {
	mu      sync.Mutex
	items   map[uuid.UUID]*models.Inscricao
	lists   int
	gets    int
	summary int
	deletes int
	creates int
}

func newGestaoEnrollmentStore() *gestaoEnrollmentStore {
	return &gestaoEnrollmentStore{items: map[uuid.UUID]*models.Inscricao{
		gestaoOwnEnrollmentID: {
			ID: gestaoOwnEnrollmentID, CursoID: 1, CPF: gestaoCitizenCPF, Name: "Cidadão Sintético Dono",
			Status: models.StatusInscricaoPending,
		},
		gestaoOtherEnrollmentID: {
			ID: gestaoOtherEnrollmentID, CursoID: 1, CPF: gestaoOtherCPF, Name: gestaoOtherName,
			Status: models.StatusInscricaoPending,
		},
	}}
}

func (s *gestaoEnrollmentStore) find(id uuid.UUID) *models.Inscricao {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item, ok := s.items[id]; ok {
		copied := *item
		return &copied
	}
	return nil
}

// reads e writes somam o que o handler leu e gravou de inscrições.
func (s *gestaoEnrollmentStore) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lists + s.gets + s.summary
}

func (s *gestaoEnrollmentStore) writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deletes + s.creates
}

// gestaoInscricaoRepoStub alimenta o loader de inscrição do roteador
// (enrollmentCPFLoader). Qualquer outro método entra em pânico (interface
// embutida nula).
type gestaoInscricaoRepoStub struct {
	services.InscricaoRepositoryInterface
	store *gestaoEnrollmentStore
}

func (s *gestaoInscricaoRepoStub) GetByID(_ context.Context, id uuid.UUID) (*models.Inscricao, error) {
	return s.store.find(id), nil
}

// gestaoInscricaoSvcStub atende o InscricaoHandler real. UpdateMultipleStatus
// fica sem dublê de propósito: os casos do lote que passam pelo guarda param no
// 400 do corpo vazio, antes do serviço, e o que for barrado nunca o chama (a
// interface embutida nula entraria em pânico).
type gestaoInscricaoSvcStub struct {
	services.InscricaoServiceInterface
	store *gestaoEnrollmentStore
}

func (s *gestaoInscricaoSvcStub) GetByID(_ context.Context, id uuid.UUID) (*models.Inscricao, error) {
	s.store.mu.Lock()
	s.store.gets++
	s.store.mu.Unlock()
	return s.store.find(id), nil
}

func (s *gestaoInscricaoSvcStub) GetByCursoID(_ context.Context, _ int, filter map[string]interface{}, _, _ int) ([]*models.Inscricao, int, error) {
	s.store.mu.Lock()
	s.store.lists++
	s.store.mu.Unlock()

	search, _ := filter["search"].(string)
	var out []*models.Inscricao
	for _, id := range []uuid.UUID{gestaoOwnEnrollmentID, gestaoOtherEnrollmentID} {
		item := s.store.find(id)
		if search != "" && !strings.Contains(strings.Map(digitOnly, search), item.CPF) {
			continue
		}
		out = append(out, item)
	}
	return out, len(out), nil
}

func (s *gestaoInscricaoSvcStub) GetSummaryByCursoID(_ context.Context, _ int) (*models.EnrollmentSummary, error) {
	s.store.mu.Lock()
	s.store.summary++
	s.store.mu.Unlock()
	return &models.EnrollmentSummary{Total: 2, Pending: 2}, nil
}

func (s *gestaoInscricaoSvcStub) EnrichMultipleWithPersonalInfo(_ context.Context, _ []*models.Inscricao) {
}

func (s *gestaoInscricaoSvcStub) EnrichWithPersonalInfo(_ context.Context, _ *models.Inscricao) {}

func (s *gestaoInscricaoSvcStub) Delete(_ context.Context, id uuid.UUID) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.deletes++
	delete(s.store.items, id)
	return nil
}

func (s *gestaoInscricaoSvcStub) CreateManual(_ context.Context, inscricao *models.Inscricao) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.creates++
	inscricao.ID = uuid.New()
	return nil
}

func digitOnly(r rune) rune {
	if r >= '0' && r <= '9' {
		return r
	}
	return -1
}

type gestaoCaller struct {
	name  string
	role  string
	roles []string
	orgao string
	cpf   string
	// staff diz se o perfil é de gestão de Cursos (admin total, casa civil ou
	// editor do órgão do curso).
	staff bool
}

func (c gestaoCaller) inject() gin.HandlerFunc {
	base := injectCaller(c.role, c.roles, c.orgao)
	return func(ctx *gin.Context) {
		if c.cpf != "" {
			ctx.Set(middlewares.UserCPFKey, c.cpf)
		}
		base(ctx)
	}
}

func gestaoCallers() []gestaoCaller {
	return []gestaoCaller{
		{"admin total", "ADMIN", []string{"go:admin"}, "", "", true},
		{"casa civil", "USER", []string{"go:cursos:casa_civil"}, "", "", true},
		{"editor de cursos do órgão do curso", "USER", []string{"go:cursos:editor"}, "orgao-a", "", true},
		{"cidadão sem papel", "USER", nil, "", gestaoCitizenCPF, false},
		{"cidadão sem papel e sem CPF no token", "USER", nil, "", "", false},
		{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}, "", gestaoCitizenCPF, false},
		{"admin MEI do órgão do curso", "USER", []string{"go:mei:admin"}, "orgao-a", gestaoCitizenCPF, false},
	}
}

type gestaoFixture struct {
	router  *gin.Engine
	courses *curadoriaSvcStub
	store   *gestaoEnrollmentStore
	jobs    *jobRepoGetByIDStub
	jobID   uuid.UUID
}

func newGestaoFixture(t *testing.T, rbacEnabled bool, caller gestaoCaller, cursoStatus models.StatusCurso) *gestaoFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	curso := &models.Curso{ID: 1, OrgaoID: "orgao-a", Status: cursoStatus}
	courses := &curadoriaSvcStub{curso: curso, writes: map[string]int{}}
	store := newGestaoEnrollmentStore()

	jobID := uuid.New()
	jobErrors, err := json.Marshal([]models.JobError{{Line: 2, Message: "CPF já inscrito neste curso", Data: "P. S. - 529******25"}})
	require.NoError(t, err)
	jobs := &jobRepoGetByIDStub{job: &models.Job{
		ID:       jobID,
		Type:     models.JobTypeEnrollmentImport,
		Status:   models.JobStatusCompleted,
		Errors:   datatypes.JSON(jobErrors),
		Metadata: datatypes.JSON(`{"curso_id":1,"file_name":"inscricoes.csv"}`),
	}}

	app := createMockApplicationContainer()
	app.CursoService = services.NewCursoServiceWithInterface(&curadoriaRepoStub{curso: curso})
	app.CourseHandler = v1.NewCourseHandler(courses, nil, nil)
	app.InscricaoService = services.NewInscricaoServiceWithInterface(&gestaoInscricaoRepoStub{store: store}, nil, nil, nil, nil, nil)
	app.InscricaoHandler = v1.NewInscricaoHandler(&gestaoInscricaoSvcStub{store: store}, nil, nil)
	app.JobService = services.NewJobServiceWithInterface(jobs)
	app.JobHandler = v1.NewJobHandler(app.JobService)

	router := gin.New()
	router.Use(gin.Recovery())
	apiV1 := router.Group("/api/v1", caller.inject())
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

	return &gestaoFixture{router: router, courses: courses, store: store, jobs: jobs, jobID: jobID}
}

func (f *gestaoFixture) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

// untouched diz que nada foi lido de inscrição ou de job nem gravado em curso
// ou inscrição.
func (f *gestaoFixture) untouched() bool {
	return f.courses.total() == 0 && f.store.writes() == 0 && f.store.reads() == 0 && f.jobs.calls == 0
}

func rbacName(rbacEnabled bool) string {
	if rbacEnabled {
		return "RBAC ligado"
	}
	return "RBAC desligado"
}

// As rotas de gestão de curso e de inscrições (lista da DEV-1101): quem não é
// admin total, go:cursos:casa_civil nem go:cursos:editor recebe 403 sem ler
// nem gravar nada, com o RBAC ligado e desligado; a equipe passa.
func TestRegisterCoreRoutes_CourseAndEnrollmentManagement_RequiresCursosProfile(t *testing.T) {
	otherEnrollment := gestaoOtherEnrollmentID.String()
	manualBody := `{"cpf":"` + gestaoOtherCPF + `","name":"Pessoa Sintética","email":"sintetico@example.com","phone":"21999990000","age":30}`

	routes := []struct {
		name   string
		method string
		path   string
		body   string
		status models.StatusCurso
		// wantStaff é a resposta quando o guarda deixa passar.
		wantStaff int
		// wrote diz o que a equipe grava: "" nada (leitura ou parada na validação).
		wrote string
	}{
		{"lista de inscritos", http.MethodGet, "/api/v1/courses/1/enrollments", "", models.StatusCursoPublished, http.StatusOK, ""},
		{"inscrição por id", http.MethodGet, "/api/v1/courses/1/enrollments/" + otherEnrollment, "", models.StatusCursoPublished, http.StatusOK, ""},
		{"exclusão de inscrição", http.MethodDelete, "/api/v1/courses/1/enrollments/" + otherEnrollment, "", models.StatusCursoPublished, http.StatusOK, "enrollment-delete"},
		{"inscrição manual", http.MethodPost, "/api/v1/courses/1/enrollments/manual", manualBody, models.StatusCursoPublished, http.StatusCreated, "enrollment-create"},
		{"importação de inscrições", http.MethodPost, "/api/v1/courses/1/enrollments/import", "", models.StatusCursoPublished, http.StatusBadRequest, ""},
		{"lote de status", http.MethodPut, "/api/v1/courses/1/enrollments/status", "{}", models.StatusCursoPublished, http.StatusBadRequest, ""},
		{"edição de curso publicado", http.MethodPut, "/api/v1/courses/1", `{"titulo":"Alterado","orgao_id":"orgao-a","status":"published"}`, models.StatusCursoPublished, http.StatusOK, "update"},
		{"exclusão de rascunho", http.MethodDelete, "/api/v1/courses/1", "", models.StatusCursoDraft, http.StatusOK, "delete"},
		{"envio para revisão", http.MethodPut, "/api/v1/courses/1/send-to-review", "", models.StatusCursoDraft, http.StatusOK, "send-to-review"},
		{"pedido de exclusão", http.MethodPut, "/api/v1/courses/1/request-deletion", "", models.StatusCursoPublished, http.StatusOK, "request-deletion"},
		{"proposta de edição de curso publicado", http.MethodPut, "/api/v1/courses/1/request-changes", "", models.StatusCursoPublished, http.StatusOK, "request-changes"},
		{"curso por id", http.MethodGet, "/api/v1/courses/1", "", models.StatusCursoDraft, http.StatusOK, ""},
	}

	for _, rbacEnabled := range []bool{true, false} {
		for _, rt := range routes {
			for _, caller := range gestaoCallers() {
				t.Run(rbacName(rbacEnabled)+"/"+rt.name+"/"+caller.name, func(t *testing.T) {
					f := newGestaoFixture(t, rbacEnabled, caller, rt.status)

					w := f.do(rt.method, rt.path, rt.body)

					if !caller.staff {
						assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
						assert.True(t, f.untouched(), "quem não é da gestão de Cursos não pode ler nem gravar nada")
						assert.NotContains(t, w.Body.String(), gestaoOtherCPF)
						assert.NotContains(t, w.Body.String(), gestaoOtherName)
						return
					}

					assert.Equal(t, rt.wantStaff, w.Code, w.Body.String())
					switch rt.wrote {
					case "enrollment-delete":
						assert.Equal(t, 1, f.store.deletes)
					case "enrollment-create":
						assert.Equal(t, 1, f.store.creates)
					case "":
						assert.Zero(t, f.store.writes())
						assert.Zero(t, f.courses.total())
					default:
						assert.Equal(t, 1, f.courses.writes[rt.wrote], "a ação autorizada tem de chegar ao serviço")
					}
				})
			}
		}
	}
}

// GET /jobs/:jobId/status (progresso e erros de importação de inscrições):
// mesma regra, com o RBAC ligado e desligado.
func TestRegisterCoreRoutes_JobStatus_RequiresCursosProfileWithOrWithoutRBAC(t *testing.T) {
	for _, rbacEnabled := range []bool{true, false} {
		for _, caller := range gestaoCallers() {
			t.Run(rbacName(rbacEnabled)+"/"+caller.name, func(t *testing.T) {
				f := newGestaoFixture(t, rbacEnabled, caller, models.StatusCursoPublished)

				w := f.do(http.MethodGet, "/api/v1/jobs/"+f.jobID.String()+"/status", "")

				if !caller.staff {
					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.Zero(t, f.jobs.calls, "o job de quem é barrado nem é consultado")
					assert.NotContains(t, w.Body.String(), f.jobID.String())
					return
				}
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), f.jobID.String())
			})
		}
	}
}

// A lista de inscritos é aberta ao cidadão só com ?search= igual ao próprio CPF
// (o Superapp a chama assim para achar a própria inscrição), com o RBAC ligado
// e desligado: ele recebe só o registro dele, sem o resumo do curso.
func TestRegisterCoreRoutes_EnrollmentList_CitizenSelfSearchStaysAllowed(t *testing.T) {
	citizen := gestaoCaller{"cidadão sem papel", "USER", nil, "", gestaoCitizenCPF, false}

	tests := []struct {
		name  string
		query string
	}{
		{"CPF só com dígitos", "?search=" + gestaoCitizenCPF + "&limit=1"},
		{"CPF formatado", "?search=111.444.777-35"},
	}

	for _, rbacEnabled := range []bool{true, false} {
		for _, tt := range tests {
			t.Run(rbacName(rbacEnabled)+"/"+tt.name, func(t *testing.T) {
				f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

				w := f.do(http.MethodGet, "/api/v1/courses/1/enrollments"+tt.query, "")

				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), gestaoCitizenCPF)
				assert.NotContains(t, w.Body.String(), gestaoOtherCPF)
				assert.NotContains(t, w.Body.String(), gestaoOtherName)
				assert.Zero(t, f.store.summary, "a leitura do próprio registro não traz o resumo do curso")
			})
		}
	}
}

// ?search= de outro CPF, vazio ou sem CPF no token não abre a lista.
func TestRegisterCoreRoutes_EnrollmentList_OtherSearchIsDenied(t *testing.T) {
	tests := []struct {
		name   string
		caller gestaoCaller
		query  string
	}{
		{"cidadão com ?search= de outro CPF", gestaoCaller{"", "USER", nil, "", gestaoCitizenCPF, false}, "?search=" + gestaoOtherCPF},
		{"cidadão sem ?search=", gestaoCaller{"", "USER", nil, "", gestaoCitizenCPF, false}, ""},
		{"cidadão com ?search= vazio", gestaoCaller{"", "USER", nil, "", gestaoCitizenCPF, false}, "?search="},
		{"cidadão sem CPF no token com ?search= só de letras", gestaoCaller{"", "USER", nil, "", "", false}, "?search=abc"},
		{"perfil de outro módulo com ?search= de outro CPF", gestaoCaller{"", "USER", []string{"go:empregabilidade:admin"}, "", gestaoCitizenCPF, false}, "?search=" + gestaoOtherCPF},
	}

	for _, rbacEnabled := range []bool{true, false} {
		for _, tt := range tests {
			t.Run(rbacName(rbacEnabled)+"/"+tt.name, func(t *testing.T) {
				f := newGestaoFixture(t, rbacEnabled, tt.caller, models.StatusCursoPublished)

				w := f.do(http.MethodGet, "/api/v1/courses/1/enrollments"+tt.query, "")

				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.True(t, f.untouched())
				assert.NotContains(t, w.Body.String(), gestaoOtherCPF)
			})
		}
	}
}

// O cidadão lê e cancela (DELETE, como o Superapp faz) a própria inscrição, e
// só a própria, com o RBAC ligado e desligado.
func TestRegisterCoreRoutes_EnrollmentSingle_CitizenOwnsOnlyOwnRecord(t *testing.T) {
	citizen := gestaoCaller{"cidadão sem papel", "USER", nil, "", gestaoCitizenCPF, false}
	own := "/api/v1/courses/1/enrollments/" + gestaoOwnEnrollmentID.String()
	other := "/api/v1/courses/1/enrollments/" + gestaoOtherEnrollmentID.String()

	for _, rbacEnabled := range []bool{true, false} {
		t.Run(rbacName(rbacEnabled)+"/lê a própria inscrição", func(t *testing.T) {
			f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

			w := f.do(http.MethodGet, own, "")

			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), gestaoCitizenCPF)
		})

		t.Run(rbacName(rbacEnabled)+"/cancela a própria inscrição", func(t *testing.T) {
			f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

			w := f.do(http.MethodDelete, own, "")

			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, 1, f.store.deletes)
		})

		t.Run(rbacName(rbacEnabled)+"/não lê a inscrição de outro cidadão", func(t *testing.T) {
			f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

			w := f.do(http.MethodGet, other, "")

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.True(t, f.untouched())
			assert.NotContains(t, w.Body.String(), gestaoOtherCPF)
		})

		t.Run(rbacName(rbacEnabled)+"/não exclui a inscrição de outro cidadão", func(t *testing.T) {
			f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

			w := f.do(http.MethodDelete, other, "")

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.True(t, f.untouched())
		})

		t.Run(rbacName(rbacEnabled)+"/inscrição inexistente", func(t *testing.T) {
			f := newGestaoFixture(t, rbacEnabled, citizen, models.StatusCursoPublished)

			w := f.do(http.MethodDelete, "/api/v1/courses/1/enrollments/"+uuid.NewString(), "")

			assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			assert.True(t, f.untouched())
		})
	}
}

// Com o RBAC ligado o escopo de órgão do editor segue valendo: o editor de
// outro órgão não lê, não exclui nem edita o curso e as inscrições do órgão A.
func TestRegisterCoreRoutes_CourseAndEnrollmentManagement_RBACOnKeepsEditorOrgaoScope(t *testing.T) {
	editorOrgaoB := gestaoCaller{"editor do órgão B", "USER", []string{"go:cursos:editor"}, "orgao-b", gestaoCitizenCPF, false}

	routes := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"lista de inscritos", http.MethodGet, "/api/v1/courses/1/enrollments", ""},
		{"exclusão de inscrição", http.MethodDelete, "/api/v1/courses/1/enrollments/" + gestaoOtherEnrollmentID.String(), ""},
		{"inscrição manual", http.MethodPost, "/api/v1/courses/1/enrollments/manual", `{"cpf":"` + gestaoOtherCPF + `","name":"Pessoa Sintética"}`},
		{"edição do curso", http.MethodPut, "/api/v1/courses/1", `{"titulo":"Alterado","orgao_id":"orgao-a","status":"published"}`},
		{"curso por id", http.MethodGet, "/api/v1/courses/1", ""},
	}

	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			f := newGestaoFixture(t, true, editorOrgaoB, models.StatusCursoPublished)

			w := f.do(rt.method, rt.path, rt.body)

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.True(t, f.untouched())
		})
	}
}

// O lote de status é gestão do curso: o atalho da lista (?search= com o próprio
// CPF) não vale nele, com o RBAC ligado e desligado (DEV-1100, DEV-1101). Um
// serviço chamado cairia no pânico do dublê (UpdateMultipleStatus sem
// implementação), que o Recovery transforma em 500.
func TestRegisterCoreRoutes_EnrollmentBatchStatus_SelfSearchShortcutDoesNotApply(t *testing.T) {
	body := `{"enrollment_ids":["` + gestaoOtherEnrollmentID.String() + `"],"status":"approved"}`

	callers := []gestaoCaller{
		{"cidadão com ?search= do próprio CPF", "USER", nil, "", gestaoCitizenCPF, false},
		{"perfil de outro módulo com ?search= do próprio CPF", "USER", []string{"go:empregabilidade:admin"}, "", gestaoCitizenCPF, false},
	}
	queries := []string{"?search=" + gestaoCitizenCPF, "?search=111.444.777-35"}

	for _, rbacEnabled := range []bool{true, false} {
		for _, caller := range callers {
			for _, query := range queries {
				t.Run(rbacName(rbacEnabled)+"/"+caller.name+"/"+query, func(t *testing.T) {
					f := newGestaoFixture(t, rbacEnabled, caller, models.StatusCursoPublished)

					w := f.do(http.MethodPut, "/api/v1/courses/1/enrollments/status"+query, body)

					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.True(t, f.untouched())
				})
			}
		}
	}
}
