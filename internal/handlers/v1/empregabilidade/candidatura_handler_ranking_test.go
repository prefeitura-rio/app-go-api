package empregabilidade_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	handlers "github.com/prefeitura-rio/app-go-api/internal/handlers/v1/empregabilidade"
	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

// rankingRepoH devolve duas candidaturas: a mais antiga com currículo vazio e a
// mais nova desempregada, que deve vir primeiro na ordenação por pontuação.
type rankingRepoH struct {
	antiga, nova uuid.UUID
}

func (f *rankingRepoH) ListRefsParaRanking(context.Context, empmodels.CandidaturaFilter) ([]empRepository.RefCandidaturaRanking, error) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	return []empRepository.RefCandidaturaRanking{
		{ID: f.antiga, CPF: "11111111111", CreatedAt: base},
		{ID: f.nova, CPF: "22222222222", CreatedAt: base.Add(time.Hour)},
	}, nil
}

func (f *rankingRepoH) ListByIDs(_ context.Context, ids []uuid.UUID) ([]*empmodels.Candidatura, error) {
	out := make([]*empmodels.Candidatura, len(ids))
	for i, id := range ids {
		out[i] = &empmodels.Candidatura{ID: id}
	}
	return out, nil
}

func (f *rankingRepoH) RequisitosPontuacao(context.Context, uuid.UUID) (empmodels.RequisitosPontuacao, error) {
	return empmodels.RequisitosPontuacao{RegimeContratacao: "CLT"}, nil
}

func (f *rankingRepoH) PerfisPontuacao(context.Context, []string) (map[string]*empmodels.PerfilPontuacao, error) {
	return map[string]*empmodels.PerfilPontuacao{"22222222222": {Situacao: "Desempregado(a)"}}, nil
}

func routerRanking(comRanking bool, ranking *rankingRepoH) *gin.Engine {
	svc := empServices.NewCandidaturaService(&mockCandidaturaRepoH{}, &mockVagaForCandidaturaH{}, &mockCurriculoSvcH{}, nil, nil, nil)
	if comRanking {
		svc.SetRanking(ranking)
	}
	r := gin.New()
	r.GET("/candidaturas", handlers.NewCandidaturaHandler(svc).List)
	return r
}

func TestCandidaturaHandler_List_OrdenarPontuacao(t *testing.T) {
	ranking := &rankingRepoH{antiga: uuid.New(), nova: uuid.New()}
	vagaID := uuid.NewString()

	get := func(r *gin.Engine, url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		return w
	}

	t.Run("ordena pela nota e devolve o detalhamento", func(t *testing.T) {
		w := get(routerRanking(true, ranking), "/candidaturas?ordenar=pontuacao&vagaId="+vagaID)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
		}
		var body struct {
			Data []struct {
				ID        uuid.UUID                     `json:"id"`
				Pontuacao *empmodels.PontuacaoCandidato `json:"pontuacao"`
			} `json:"data"`
			Meta struct {
				Total int `json:"total"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("json: %v", err)
		}
		if body.Meta.Total != 2 || len(body.Data) != 2 {
			t.Fatalf("total %d, itens %d", body.Meta.Total, len(body.Data))
		}
		if body.Data[0].ID != ranking.nova || body.Data[0].Pontuacao == nil || body.Data[0].Pontuacao.Total != 1 {
			t.Fatalf("primeiro = %+v, esperado a candidatura nova com nota 1", body.Data[0])
		}
	})

	t.Run("sem vaga é 400", func(t *testing.T) {
		if w := get(routerRanking(true, ranking), "/candidaturas?ordenar=pontuacao"); w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, esperado 400", w.Code)
		}
	})

	t.Run("ordenação desconhecida é 400", func(t *testing.T) {
		if w := get(routerRanking(true, ranking), "/candidaturas?ordenar=nome&vagaId="+vagaID); w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, esperado 400", w.Code)
		}
	})

	t.Run("ranking não configurado é 503", func(t *testing.T) {
		if w := get(routerRanking(false, ranking), "/candidaturas?ordenar=pontuacao&vagaId="+vagaID); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, esperado 503", w.Code)
		}
	})

	t.Run("recentes segue a listagem comum", func(t *testing.T) {
		if w := get(routerRanking(true, ranking), "/candidaturas?ordenar=recentes&vagaId="+vagaID); w.Code != http.StatusOK {
			t.Fatalf("status = %d, esperado 200", w.Code)
		}
	})
}
