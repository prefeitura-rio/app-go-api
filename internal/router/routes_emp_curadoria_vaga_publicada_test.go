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
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
	"github.com/stretchr/testify/assert"
)

// Decisão da DEV-126 aplicada também aos elementos da vaga (DEV-1041): tipos
// PcD, zonas, requisitos de idioma e etapas de vaga publicada, pausada ou
// encerrada só mudam para admin total, go:empregabilidade:admin ou
// go:empregabilidade:editor_sem_curadoria (os papéis somam), a mesma regra de
// VagaHandler.Update. Quem só tem editor_com_curadoria (ou o legado editor)
// recebe 403 sem escrita; rascunho e vaga em aprovação seguem liberados.

// escritasElementos conta as gravações de PcD, zonas, idiomas e etapas.
type escritasElementos struct {
	n int
}

// vagaElementosRepoStub guarda uma vaga e conta as gravações dos elementos. Os
// demais métodos da interface não são usados por estas rotas (chamá-los derruba
// o teste).
type vagaElementosRepoStub struct {
	empServices.VagaRepoInterface
	vaga    *empModels.Vaga
	escrita *escritasElementos
}

func (s *vagaElementosRepoStub) GetByID(_ context.Context, id uuid.UUID) (*empModels.Vaga, error) {
	if s.vaga == nil || s.vaga.ID != id {
		return nil, nil
	}
	copied := *s.vaga
	return &copied, nil
}

func (s *vagaElementosRepoStub) UpdateTiposPCD(_ context.Context, _ uuid.UUID, _ []uuid.UUID) error {
	s.escrita.n++
	return nil
}

func (s *vagaElementosRepoStub) UpdateZonas(_ context.Context, _ uuid.UUID, _ []uuid.UUID) error {
	s.escrita.n++
	return nil
}

func (s *vagaElementosRepoStub) UpdateIdiomasRequisito(_ context.Context, _ uuid.UUID, _ []empModels.VagaIdiomaRequisito) error {
	s.escrita.n++
	return nil
}

// etapaElementosRepoStub tem uma etapa da vaga e conta as gravações.
type etapaElementosRepoStub struct {
	etapa   *empModels.Etapa
	escrita *escritasElementos
}

func (s *etapaElementosRepoStub) Create(_ context.Context, _ *empModels.Etapa) (uuid.UUID, error) {
	s.escrita.n++
	return uuid.New(), nil
}

func (s *etapaElementosRepoStub) GetByID(_ context.Context, id uuid.UUID) (*empModels.Etapa, error) {
	if s.etapa == nil || s.etapa.ID != id {
		return nil, nil
	}
	copied := *s.etapa
	return &copied, nil
}

func (s *etapaElementosRepoStub) Update(_ context.Context, _ *empModels.Etapa) error {
	s.escrita.n++
	return nil
}

func (s *etapaElementosRepoStub) Delete(_ context.Context, _, _ uuid.UUID) error {
	s.escrita.n++
	return nil
}

func (s *etapaElementosRepoStub) ListByVaga(_ context.Context, _ uuid.UUID) ([]*empModels.Etapa, error) {
	return nil, nil
}

func (s *etapaElementosRepoStub) DeleteByVaga(_ context.Context, _ uuid.UUID) error {
	s.escrita.n++
	return nil
}

type rotaElementoVaga struct {
	name        string
	method      string
	path        string
	body        string
	wantSuccess int
}

const (
	elementosVagaID  = "11111111-1111-4111-8111-111111111111"
	elementosEtapaID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
)

// rotasElementosVaga são as rotas de escrita dos elementos da vaga que a regra
// protege, com um corpo válido e o código de sucesso de cada uma.
var rotasElementosVaga = []rotaElementoVaga{
	{"tipos-pcd", http.MethodPut, "/vagas/" + elementosVagaID + "/tipos-pcd", `{"tipos_pcd_ids":[]}`, http.StatusOK},
	{"zonas", http.MethodPut, "/vagas/" + elementosVagaID + "/zonas", `{"zona_ids":[]}`, http.StatusOK},
	{"idiomas-requisito", http.MethodPut, "/vagas/" + elementosVagaID + "/idiomas-requisito", `{"requisitos":[]}`, http.StatusOK},
	{"criar etapa", http.MethodPost, "/vagas/" + elementosVagaID + "/etapas", `{"titulo":"Triagem","ordem":3}`, http.StatusCreated},
	{"alterar etapa", http.MethodPut, "/vagas/" + elementosVagaID + "/etapas/" + elementosEtapaID, `{"titulo":"Alterada","ordem":9}`, http.StatusOK},
	{"excluir etapa", http.MethodDelete, "/vagas/" + elementosVagaID + "/etapas/" + elementosEtapaID, "", http.StatusOK},
}

func serveElementoVaga(t *testing.T, tt empCuradoriaCaller, rbacEnabled bool, status empModels.StatusVaga, rt rotaElementoVaga) (*httptest.ResponseRecorder, *escritasElementos) {
	t.Helper()
	vagaID := uuid.MustParse(elementosVagaID)
	etapaID := uuid.MustParse(elementosEtapaID)
	escrita := &escritasElementos{}

	vagaRepo := &vagaElementosRepoStub{
		vaga:    &empModels.Vaga{ID: vagaID, Titulo: "Vaga", IDOrgaoParceiro: empCuradoriaOrgao, Status: status},
		escrita: escrita,
	}
	vagaSvc := empServices.NewVagaServiceWithInterfaces(vagaRepo, nil, nil)
	etapaSvc := empServices.NewEtapaServiceWithInterface(&etapaElementosRepoStub{
		etapa:   &empModels.Etapa{ID: etapaID, IDVaga: vagaID, Titulo: "Triagem", Ordem: 1},
		escrita: escrita,
	})

	router := gin.New()
	apiV1 := router.Group("/api/v1", injectCaller(tt.role, tt.roles, tt.orgaoID))
	app := createMockAppContainer()
	app.EmpVagaService = vagaSvc
	app.EmpVagaHandler = empHandlers.NewVagaHandler(vagaSvc)
	app.EmpEtapaService = etapaSvc
	app.EmpEtapaHandler = empHandlers.NewEtapaHandler(etapaSvc)
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerEmpregabilidadeRoutes(apiV1, router.Group("/api/public"), app, cfg)

	req := httptest.NewRequest(rt.method, "/api/v1/empregabilidade"+rt.path, strings.NewReader(rt.body))
	if rt.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, escrita
}

func nomeComRBAC(base string, rbac bool) string {
	if rbac {
		return base + ", RBAC ligado"
	}
	return base + ", RBAC desligado"
}

// Vaga publicada, pausada ou encerrada: só quem publica altera PcD, zonas,
// idiomas e etapas; o editor com curadoria recebe 403 sem escrita.
func TestRegisterEmpregabilidadeRoutes_VagaPublicadaElementos_Curadoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	publicadas := []empModels.StatusVaga{
		empModels.StatusVagaPublicadoAtivo,
		empModels.StatusVagaPublicadoExpirado,
		empModels.StatusVagaCongelada,
		empModels.StatusVagaDescontinuada,
	}

	for _, rt := range rotasElementosVaga {
		for _, status := range publicadas {
			for _, rbac := range []bool{true, false} {
				for _, tt := range empCuradoriaCallers {
					name := nomeComRBAC(rt.name+" "+string(status)+" "+tt.name, rbac)
					t.Run(name, func(t *testing.T) {
						w, escrita := serveElementoVaga(t, tt, rbac, status, rt)

						if tt.libera {
							assert.Equal(t, rt.wantSuccess, w.Code, w.Body.String())
							assert.Positive(t, escrita.n, "chamador autorizado tem de gravar")
							return
						}
						assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
						assert.Zero(t, escrita.n, "chamador barrado não pode gravar")
					})
				}
			}
		}
	}
}

// Rascunho e vaga em aprovação seguem liberados ao editor com curadoria: a
// regra nova não muda o que ele já fazia.
func TestRegisterEmpregabilidadeRoutes_VagaNaoPublicadaElementos_Curadoria(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Chamadores de empregabilidade (editor de qualquer papel e quem administra o
	// módulo): os demais não chegam a estas rotas com o RBAC ligado, e a regra
	// nova não muda o que já recebiam.
	empregabilidade := map[string]bool{
		"editor com curadoria": true, "editor legado": true, "editor com curadoria e legado": true,
		"editor sem curadoria": true, "admin de empregabilidade": true, "ADMIN": true,
		"com curadoria somado ao sem curadoria": true, "com curadoria somado ao admin de empregabilidade": true,
	}
	naoPublicadas := []empModels.StatusVaga{empModels.StatusVagaEmEdicao, empModels.StatusVagaEmAprovacao}

	for _, rt := range rotasElementosVaga {
		for _, status := range naoPublicadas {
			for _, rbac := range []bool{true, false} {
				for _, tt := range empCuradoriaCallers {
					if !empregabilidade[tt.name] {
						continue
					}
					name := nomeComRBAC(rt.name+" "+string(status)+" "+tt.name, rbac)
					t.Run(name, func(t *testing.T) {
						w, escrita := serveElementoVaga(t, tt, rbac, status, rt)

						assert.Equal(t, rt.wantSuccess, w.Code, w.Body.String())
						assert.Positive(t, escrita.n, "o rascunho segue editável")
					})
				}
			}
		}
	}
}
