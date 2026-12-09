package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/config"
	empHandlers "github.com/prefeitura-rio/app-go-api/internal/handlers/v1/empregabilidade"
	empModels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	services "github.com/prefeitura-rio/app-go-api/internal/services"
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
	"github.com/stretchr/testify/assert"
)

// Decisão da DEV-126 aplicada também na API (DEV-1039): publicar, pausar,
// retomar, encerrar e reativar vaga, excluir vaga publicada e aprovar
// candidatura exigem admin total, go:empregabilidade:admin ou
// go:empregabilidade:editor_sem_curadoria. Quem só tem editor_com_curadoria (ou
// o legado editor) recebe 403 sem escrita; os papéis somam.

// empCuradoriaCaller é um perfil de chamador das rotas protegidas pela curadoria.
// libera diz se o perfil publica vaga e aprova candidatura.
type empCuradoriaCaller struct {
	name    string
	role    string
	roles   []string
	libera  bool
	orgaoID string
}

const empCuradoriaOrgao = "orgao-a"

var empCuradoriaCallers = []empCuradoriaCaller{
	{"editor com curadoria", "USER", []string{"go:empregabilidade:editor_com_curadoria"}, false, empCuradoriaOrgao},
	{"editor legado", "USER", []string{"go:empregabilidade:editor"}, false, empCuradoriaOrgao},
	{"editor com curadoria e legado", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:editor"}, false, empCuradoriaOrgao},
	{"editor de cursos com órgão", "USER", []string{"go:cursos:editor"}, false, empCuradoriaOrgao},
	{"cidadão sem role", "USER", nil, false, ""},
	{"editor sem curadoria", "USER", []string{"go:empregabilidade:editor_sem_curadoria"}, true, empCuradoriaOrgao},
	{"admin de empregabilidade", "USER", []string{"go:empregabilidade:admin"}, true, ""},
	{"ADMIN", "ADMIN", []string{"go:admin"}, true, ""},
	{"com curadoria somado ao sem curadoria", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:editor_sem_curadoria"}, true, empCuradoriaOrgao},
	{"com curadoria somado ao admin de empregabilidade", "USER", []string{"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:admin"}, true, ""},
}

// ---------------------------------------------------------------------------
// Vagas
// ---------------------------------------------------------------------------

// vagaCuradoriaRepoStub guarda uma vaga e conta as gravações. Os demais métodos
// da interface não são usados por estas rotas (chamá-los derruba o teste).
type vagaCuradoriaRepoStub struct {
	empServices.VagaRepoInterface
	vaga   *empModels.Vaga
	writes int
}

func (s *vagaCuradoriaRepoStub) GetByID(_ context.Context, id uuid.UUID) (*empModels.Vaga, error) {
	if s.vaga == nil || s.vaga.ID != id {
		return nil, nil
	}
	copied := *s.vaga
	return &copied, nil
}

func (s *vagaCuradoriaRepoStub) Update(_ context.Context, v *empModels.Vaga) error {
	s.writes++
	s.vaga.Status = v.Status
	return nil
}

func (s *vagaCuradoriaRepoStub) Delete(_ context.Context, _ uuid.UUID) error {
	s.writes++
	return nil
}

func (s *vagaCuradoriaRepoStub) GetHabilidadesCompetencias(_ context.Context, _ uuid.UUID) (*empModels.VagaHabilidadesCompetencias, error) {
	return &empModels.VagaHabilidadesCompetencias{
		AreasAtuacao: []empModels.VagaAreaAtuacao{
			{IDAreaAtuacao: 3, Nome: "Tecnologia", Conhecimentos: []empModels.CatalogoItem{{ID: 10, Nome: "Go"}}},
		},
		ComportamentosAtitudes: []empModels.CatalogoItem{{ID: 7, Nome: "Proatividade"}},
	}, nil
}

// candidaturasDaVagaStub atende o congelamento e a reativação das candidaturas
// da vaga e conta no mesmo contador do repositório da vaga.
type candidaturasDaVagaStub struct {
	repo *vagaCuradoriaRepoStub
}

func (s candidaturasDaVagaStub) BulkSaveAndUpdateStatusByVagaID(_ context.Context, _ uuid.UUID, _ empModels.StatusCandidatura) error {
	s.repo.writes++
	return nil
}

func (s candidaturasDaVagaStub) BulkRestoreStatusByVagaID(_ context.Context, _ uuid.UUID) error {
	s.repo.writes++
	return nil
}

func serveVagaCuradoria(t *testing.T, tt empCuradoriaCaller, rbacEnabled bool, status empModels.StatusVaga, method, path string) (*httptest.ResponseRecorder, *vagaCuradoriaRepoStub) {
	t.Helper()
	vagaID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	repo := &vagaCuradoriaRepoStub{vaga: &empModels.Vaga{ID: vagaID, Titulo: "Vaga", IDOrgaoParceiro: empCuradoriaOrgao, Status: status}}
	svc := empServices.NewVagaServiceWithInterfaces(repo, nil, candidaturasDaVagaStub{repo: repo})

	router := gin.New()
	apiV1 := router.Group("/api/v1", injectCaller(tt.role, tt.roles, tt.orgaoID))
	app := createMockAppContainer()
	app.EmpVagaService = svc
	app.EmpVagaHandler = empHandlers.NewVagaHandler(svc)
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerEmpregabilidadeRoutes(apiV1, router.Group("/api/public"), app, cfg)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, strings.ReplaceAll(path, "{id}", vagaID.String()), nil))
	return w, repo
}

func TestRegisterEmpregabilidadeRoutes_VagaTransicoes_Curadoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const base = "/api/v1/empregabilidade/vagas/{id}"
	routes := []struct {
		name    string
		method  string
		path    string
		status  empModels.StatusVaga
		wantNew empModels.StatusVaga
	}{
		{"publish", http.MethodPut, base + "/publish", empModels.StatusVagaEmEdicao, empModels.StatusVagaPublicadoAtivo},
		{"publish vaga em aprovação", http.MethodPut, base + "/publish", empModels.StatusVagaEmAprovacao, empModels.StatusVagaPublicadoAtivo},
		{"freeze", http.MethodPut, base + "/freeze", empModels.StatusVagaPublicadoAtivo, empModels.StatusVagaCongelada},
		{"unfreeze", http.MethodPut, base + "/unfreeze", empModels.StatusVagaCongelada, empModels.StatusVagaPublicadoAtivo},
		{"discontinue", http.MethodPut, base + "/discontinue", empModels.StatusVagaPublicadoAtivo, empModels.StatusVagaDescontinuada},
		{"reactivate", http.MethodPut, base + "/reactivate", empModels.StatusVagaDescontinuada, empModels.StatusVagaPublicadoAtivo},
	}

	for _, rt := range routes {
		for _, rbac := range []bool{true, false} {
			for _, tt := range empCuradoriaCallers {
				name := rt.name + " " + tt.name
				if rbac {
					name += ", RBAC ligado"
				} else {
					name += ", RBAC desligado"
				}
				t.Run(name, func(t *testing.T) {
					w, repo := serveVagaCuradoria(t, tt, rbac, rt.status, rt.method, rt.path)

					if tt.libera {
						assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
						assert.Positive(t, repo.writes, "chamador autorizado tem de gravar")
						assert.Equal(t, rt.wantNew, repo.vaga.Status)
						return
					}
					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.Zero(t, repo.writes, "chamador barrado não pode gravar")
					assert.Equal(t, rt.status, repo.vaga.Status, "o estado da vaga não pode mudar")
				})
			}
		}
	}
}

// Excluir vaga publicada, pausada ou encerrada exige o mesmo perfil; o
// rascunho e a vaga em aprovação continuam liberados ao editor com curadoria.
func TestRegisterEmpregabilidadeRoutes_VagaDelete_Curadoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const path = "/api/v1/empregabilidade/vagas/{id}"
	// Chamadores de empregabilidade (editor de qualquer papel e quem administra o
	// módulo). Só eles interessam à vaga que não está publicada: a regra nova
	// não muda o que os demais já recebiam.
	empregabilidade := map[string]bool{
		"editor com curadoria": true, "editor legado": true, "editor com curadoria e legado": true,
		"editor sem curadoria": true, "admin de empregabilidade": true, "ADMIN": true,
		"com curadoria somado ao sem curadoria": true, "com curadoria somado ao admin de empregabilidade": true,
	}

	statuses := []struct {
		status    empModels.StatusVaga
		publicada bool
	}{
		{empModels.StatusVagaEmEdicao, false},
		{empModels.StatusVagaEmAprovacao, false},
		{empModels.StatusVagaPublicadoAtivo, true},
		{empModels.StatusVagaPublicadoExpirado, true},
		{empModels.StatusVagaCongelada, true},
		{empModels.StatusVagaDescontinuada, true},
	}

	for _, st := range statuses {
		for _, rbac := range []bool{true, false} {
			for _, tt := range empCuradoriaCallers {
				if !st.publicada && !empregabilidade[tt.name] {
					continue
				}
				name := string(st.status) + " " + tt.name
				if rbac {
					name += ", RBAC ligado"
				} else {
					name += ", RBAC desligado"
				}
				t.Run(name, func(t *testing.T) {
					w, repo := serveVagaCuradoria(t, tt, rbac, st.status, http.MethodDelete, path)

					// Vaga publicada: só o perfil que publica. Vaga não publicada: o
					// editor com curadoria exclui, como antes.
					podeExcluir := tt.libera || !st.publicada

					if podeExcluir {
						assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
						assert.Equal(t, 1, repo.writes, "chamador autorizado tem de excluir")
						return
					}
					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.Zero(t, repo.writes, "chamador barrado não pode excluir")
				})
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Candidaturas
// ---------------------------------------------------------------------------

// candidaturaCuradoriaRepoStub devolve uma candidatura enviada de vaga do órgão
// empCuradoriaOrgao e guarda o último status gravado.
type candidaturaCuradoriaRepoStub struct {
	candidaturaRepoStub
	writes []empModels.StatusCandidatura
}

func (s *candidaturaCuradoriaRepoStub) candidatura() *empModels.Candidatura {
	return &empModels.Candidatura{
		ID:     uuid.MustParse("55555555-5555-4555-8555-555555555555"),
		CPF:    "00000000000",
		Status: empModels.StatusCandidaturaEnviada,
		Vaga:   &empModels.Vaga{IDOrgaoParceiro: empCuradoriaOrgao},
	}
}

func (s *candidaturaCuradoriaRepoStub) GetByID(_ context.Context, _ uuid.UUID) (*empModels.Candidatura, error) {
	return s.candidatura(), nil
}

func (s *candidaturaCuradoriaRepoStub) BulkGetByCPFs(_ context.Context, _ uuid.UUID, _ []string) ([]*empModels.Candidatura, error) {
	return []*empModels.Candidatura{s.candidatura()}, nil
}

func (s *candidaturaCuradoriaRepoStub) UpdateStatus(_ context.Context, _ uuid.UUID, status empModels.StatusCandidatura) error {
	s.writes = append(s.writes, status)
	return nil
}

func (s *candidaturaCuradoriaRepoStub) BulkUpdateStatus(_ context.Context, _ uuid.UUID, cpfs []string, status empModels.StatusCandidatura) (empRepository.BulkUpdateResult, error) {
	s.writes = append(s.writes, status)
	return empRepository.BulkUpdateResult{Updated: len(cpfs)}, nil
}

// candidaturaVagaCuradoriaStub devolve a vaga do órgão empCuradoriaOrgao.
type candidaturaVagaCuradoriaStub struct{}

func (candidaturaVagaCuradoriaStub) GetByID(_ context.Context, id uuid.UUID) (*empModels.Vaga, error) {
	return &empModels.Vaga{ID: id, IDOrgaoParceiro: empCuradoriaOrgao, Status: empModels.StatusVagaPublicadoAtivo}, nil
}

func serveCandidaturaCuradoria(t *testing.T, tt empCuradoriaCaller, rbacEnabled bool, method, path, body string) (*httptest.ResponseRecorder, *candidaturaCuradoriaRepoStub) {
	t.Helper()
	repo := &candidaturaCuradoriaRepoStub{}
	app := createMockAppContainer()
	app.EmpCandidaturaHandler = empHandlers.NewCandidaturaHandler(
		empServices.NewCandidaturaService(repo, candidaturaVagaCuradoriaStub{}, nil, nil, nil, services.NewEmailNotificationService(nil, nil, nil, nil, false, "")),
	)

	router := gin.New()
	apiV1 := router.Group("/api/v1", injectCaller(tt.role, tt.roles, tt.orgaoID))
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerEmpregabilidadeRoutes(apiV1, router.Group("/api/public"), app, cfg)

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, repo
}

func TestRegisterEmpregabilidadeRoutes_CandidaturaAprovacao_Curadoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const base = "/api/v1/empregabilidade/candidaturas"
	id := "55555555-5555-4555-8555-555555555555"
	vagaID := "66666666-6666-4666-8666-666666666666"

	routes := []struct {
		name string
		path string
		body string
	}{
		{"approve", base + "/" + id + "/approve", ""},
		{"status aprovada", base + "/" + id + "/status", `{"status":"aprovada"}`},
		{"bulk-status aprovada", base + "/bulk-status", `{"cpfs":["00000000000"],"vaga_id":"` + vagaID + `","status":"aprovada"}`},
	}

	for _, rt := range routes {
		for _, rbac := range []bool{true, false} {
			for _, tt := range empCuradoriaCallers {
				name := rt.name + " " + tt.name
				if rbac {
					name += ", RBAC ligado"
				} else {
					name += ", RBAC desligado"
				}
				t.Run(name, func(t *testing.T) {
					// Quem não é editor nem administra a Empregabilidade já era
					// barrado pela gestão de candidaturas (DEV-435), com ou sem RBAC.
					w, repo := serveCandidaturaCuradoria(t, tt, rbac, http.MethodPut, rt.path, rt.body)

					if tt.libera {
						assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
						assert.Equal(t, []empModels.StatusCandidatura{empModels.StatusCandidaturaAprovada}, repo.writes)
						return
					}
					assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
					assert.Empty(t, repo.writes, "aprovação barrada não pode gravar")
				})
			}
		}
	}
}

// Continuam liberados ao editor com curadoria: recusar candidatura (por
// /reject, /status e /bulk-status) e enviar vaga para aprovação.
func TestRegisterEmpregabilidadeRoutes_Curadoria_AcoesQueContinuamLiberadas(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const base = "/api/v1/empregabilidade/candidaturas"
	id := "55555555-5555-4555-8555-555555555555"
	vagaID := "66666666-6666-4666-8666-666666666666"
	editor := empCuradoriaCaller{"editor com curadoria", "USER", []string{"go:empregabilidade:editor_com_curadoria"}, false, empCuradoriaOrgao}
	legado := empCuradoriaCaller{"editor legado", "USER", []string{"go:empregabilidade:editor"}, false, empCuradoriaOrgao}

	for _, tt := range []empCuradoriaCaller{editor, legado} {
		for _, rbac := range []bool{true, false} {
			nome := tt.name + ", RBAC desligado"
			if rbac {
				nome = tt.name + ", RBAC ligado"
			}
			t.Run(nome, func(t *testing.T) {
				rotas := []struct{ name, path, body string }{
					{"reject", base + "/" + id + "/reject", ""},
					{"status reprovada", base + "/" + id + "/status", `{"status":"reprovada"}`},
					{"bulk-status reprovada", base + "/bulk-status", `{"cpfs":["00000000000"],"vaga_id":"` + vagaID + `","status":"reprovada"}`},
				}
				for _, rt := range rotas {
					w, repo := serveCandidaturaCuradoria(t, tt, rbac, http.MethodPut, rt.path, rt.body)
					assert.Equal(t, http.StatusOK, w.Code, rt.name+": "+w.Body.String())
					assert.Equal(t, []empModels.StatusCandidatura{empModels.StatusCandidaturaReprovada}, repo.writes, rt.name)
				}

				w, repo := serveVagaCuradoria(t, tt, rbac, empModels.StatusVagaEmEdicao, http.MethodPut,
					"/api/v1/empregabilidade/vagas/{id}/send-to-approval")
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, empModels.StatusVagaEmAprovacao, repo.vaga.Status)
			})
		}
	}
}
