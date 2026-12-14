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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	handlers "github.com/prefeitura-rio/app-go-api/internal/handlers/v1/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	services "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

type fakeVagasRecomendacaoH struct {
	abertas []empmodels.VagaAbertaHabilidades
	err     error
}

func (f *fakeVagasRecomendacaoH) ListHabilidadesVagasAbertas(context.Context) ([]empmodels.VagaAbertaHabilidades, error) {
	return f.abertas, f.err
}

func (f *fakeVagasRecomendacaoH) ListPublicByIDs(_ context.Context, ids []uuid.UUID) ([]*empmodels.Vaga, error) {
	out := make([]*empmodels.Vaga, len(ids))
	for i, id := range ids {
		out[i] = &empmodels.Vaga{ID: id, Titulo: "Designer gráfico"}
	}
	return out, nil
}

type fakePerfisRecomendacaoH struct {
	perfis map[string]*empmodels.PerfilPontuacao
	// cpf é o CPF que a recomendação pediu ao repositório.
	cpf string
}

func (f *fakePerfisRecomendacaoH) PerfisPontuacao(_ context.Context, cpfs []string) (map[string]*empmodels.PerfilPontuacao, error) {
	f.cpf = cpfs[0]
	return f.perfis, nil
}

func (f *fakePerfisRecomendacaoH) ListVagaIDsCandidatadas(context.Context, string) ([]uuid.UUID, error) {
	return nil, nil
}

func rotaRecomendadas(cpf string, vagas *fakeVagasRecomendacaoH, perfis *fakePerfisRecomendacaoH) *gin.Engine {
	gin.SetMode(gin.TestMode)
	svc := services.NewVagaServiceWithInterfaces(nil, nil, nil)
	if vagas != nil {
		svc.SetRecomendacao(vagas, perfis)
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if cpf != "" {
			c.Set(middlewares.UserCPFKey, cpf)
		}
		c.Next()
	})
	r.GET("/api/v1/empregabilidade/vagas/recomendadas", handlers.NewVagaHandler(svc).Recomendadas)
	return r
}

func TestVagaHandler_Recomendadas_UsaOCPFDoToken(t *testing.T) {
	area := int64(11)
	vaga := empmodels.VagaAbertaHabilidades{
		ID:         uuid.New(),
		CreatedAt:  time.Now(),
		Requisitos: empmodels.RequisitosPontuacao{AreasAtuacao: []int64{area}, Comportamentos: []int64{1, 2, 3, 4}},
	}
	perfis := &fakePerfisRecomendacaoH{perfis: map[string]*empmodels.PerfilPontuacao{
		"12345678900": {IDAreaAtuacao: &area, Comportamentos: []int64{1, 2}},
	}}
	r := rotaRecomendadas("12345678900", &fakeVagasRecomendacaoH{abertas: []empmodels.VagaAbertaHabilidades{vaga}}, perfis)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/empregabilidade/vagas/recomendadas", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "12345678900", perfis.cpf)
	var body struct {
		Data []struct {
			ID              uuid.UUID `json:"id"`
			Titulo          string    `json:"titulo"`
			Compatibilidade int       `json:"compatibilidade"`
		} `json:"data"`
		CurriculoSemHabilidades bool `json:"curriculo_sem_habilidades"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, vaga.ID, body.Data[0].ID)
	assert.Equal(t, "Designer gráfico", body.Data[0].Titulo)
	assert.Equal(t, 75, body.Data[0].Compatibilidade)
	assert.False(t, body.CurriculoSemHabilidades)
}

func TestVagaHandler_Recomendadas_ExcluiAVagaInformada(t *testing.T) {
	area := int64(11)
	vaga := empmodels.VagaAbertaHabilidades{
		ID:         uuid.New(),
		CreatedAt:  time.Now(),
		Requisitos: empmodels.RequisitosPontuacao{AreasAtuacao: []int64{area}},
	}
	perfis := &fakePerfisRecomendacaoH{perfis: map[string]*empmodels.PerfilPontuacao{
		"12345678900": {IDAreaAtuacao: &area},
	}}
	r := rotaRecomendadas("12345678900", &fakeVagasRecomendacaoH{abertas: []empmodels.VagaAbertaHabilidades{vaga}}, perfis)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/empregabilidade/vagas/recomendadas?excluir_vaga_id="+vaga.ID.String()+"&limite=5", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"data":[],"curriculo_sem_habilidades":false}`, w.Body.String())
}

func TestVagaHandler_Recomendadas_CurriculoSemHabilidades(t *testing.T) {
	r := rotaRecomendadas("12345678900", &fakeVagasRecomendacaoH{}, &fakePerfisRecomendacaoH{})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/empregabilidade/vagas/recomendadas", nil))

	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"data":[],"curriculo_sem_habilidades":true}`, w.Body.String())
}

func TestVagaHandler_Recomendadas_Erros(t *testing.T) {
	tests := []struct {
		name   string
		cpf    string
		query  string
		ligada bool
		status int
	}{
		{"sem usuário", "", "", true, http.StatusUnauthorized},
		{"vaga a excluir inválida", "12345678900", "?excluir_vaga_id=abc", true, http.StatusBadRequest},
		{"limite inválido", "12345678900", "?limite=x", true, http.StatusBadRequest},
		{"recomendação desligada", "12345678900", "", false, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var vagas *fakeVagasRecomendacaoH
			if tt.ligada {
				vagas = &fakeVagasRecomendacaoH{}
			}
			r := rotaRecomendadas(tt.cpf, vagas, &fakePerfisRecomendacaoH{})

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/empregabilidade/vagas/recomendadas"+tt.query, nil))

			assert.Equal(t, tt.status, w.Code, w.Body.String())
		})
	}
}
