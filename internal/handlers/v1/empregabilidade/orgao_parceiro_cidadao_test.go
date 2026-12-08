package empregabilidade_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	handlers "github.com/prefeitura-rio/app-go-api/internal/handlers/v1/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	services "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-992: as rotas autenticadas que o cidadão alcança não devolvem o
// diagnóstico da sincronização do órgão parceiro com a RMI; só os perfis de
// gestão (admin ou go:empregabilidade:*) veem o snapshot completo.

// setupVagaLeituraRouter monta as leituras de /vagas sem o RBAC (como em
// produção, RBAC_ENABLED=false), com o usuário das roles informadas.
func setupVagaLeituraRouter(repo services.VagaRepoInterface, role string, roles []string) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if role != "" {
			c.Set(middlewares.UserRoleKey, role)
		}
		if len(roles) > 0 {
			c.Set(middlewares.UserRolesKey, roles)
		}
		c.Next()
	})
	svc := services.NewVagaServiceWithInterfaces(repo, &mockEmpresaRepoForVaga{}, &mockCandidaturaRepoForVaga{})
	h := handlers.NewVagaHandler(svc)
	r.GET("/vagas", h.List)
	r.GET("/vagas/:id", h.GetByID)
	return r
}

func assertOrgaoParceiroComDiagnostico(t *testing.T, vaga map[string]any) {
	t.Helper()
	orgao, ok := vaga["orgao_parceiro"].(map[string]any)
	require.True(t, ok, "orgao_parceiro deve vir na resposta, veio %T", vaga["orgao_parceiro"])
	assert.Equal(t, models.SyncStatusFailed, orgao["sync_status"])
	assert.Equal(t, "RMI API returned status 403", orgao["sync_error"])
	assert.Contains(t, orgao, "last_synced_at")
	assert.Contains(t, orgao, "metadata")
}

func getVaga(t *testing.T, r *gin.Engine) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/vagas/"+vagaPublicaOrgaoID, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body
}

func listVagas(t *testing.T, r *gin.Engine) []map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/vagas", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, float64(1), body.Meta["total"])
	require.Len(t, body.Data, 1)
	return body.Data
}

func TestVagaHandler_LeituraGestao_OrgaoParceiroPorPerfil(t *testing.T) {
	tests := []struct {
		name         string
		role         string
		roles        []string
		comDiagnosis bool
	}{
		{"cidadão sem papel", "", nil, false},
		{"cidadão com role de outro módulo", "", []string{"go:cursos:editor"}, false},
		{"admin total", "ADMIN", nil, true},
		{"admin de empregabilidade", "", []string{"go:empregabilidade:admin"}, true},
		{"editor de empregabilidade", "", []string{"go:empregabilidade:editor"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Run("por id", func(t *testing.T) {
				repo := &mockVagaRepoH{entity: vagaComOrgaoSincronizacaoFalha()}
				body := getVaga(t, setupVagaLeituraRouter(repo, tt.role, tt.roles))
				if tt.comDiagnosis {
					assertOrgaoParceiroComDiagnostico(t, body)
				} else {
					assertOrgaoParceiroPublico(t, body)
				}
			})
			t.Run("listagem", func(t *testing.T) {
				repo := &mockVagaRepoH{listItems: []*empmodels.Vaga{vagaComOrgaoSincronizacaoFalha()}, listTotal: 1}
				data := listVagas(t, setupVagaLeituraRouter(repo, tt.role, tt.roles))
				if tt.comDiagnosis {
					assertOrgaoParceiroComDiagnostico(t, data[0])
				} else {
					assertOrgaoParceiroPublico(t, data[0])
				}
			})
		})
	}
}

func TestVagaHandler_GetByID_Cidadao_VagaSemOrgaoParceiro_OmiteCampo(t *testing.T) {
	vaga := vagaComOrgaoSincronizacaoFalha()
	vaga.OrgaoParceiro = nil
	body := getVaga(t, setupVagaLeituraRouter(&mockVagaRepoH{entity: vaga}, "", nil))
	assert.NotContains(t, body, "orgao_parceiro")
	assert.Equal(t, "Atendente de Loja", body["titulo"])
}

func postCandidaturaResposta(t *testing.T, r *gin.Engine, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/candidaturas", bodyOf(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

func TestCandidaturaHandler_Create_OrgaoParceiroDaVagaPorPerfil(t *testing.T) {
	corpoCidadao := `{"id_vaga":"` + vagaPublicaOrgaoID + `"}`
	corpoGestao := `{"cpf":"12345678900","id_vaga":"` + vagaPublicaOrgaoID + `"}`

	t.Run("cidadão recebe só a identificação do órgão", func(t *testing.T) {
		vaga := vagaComOrgaoSincronizacaoFalha()
		r := setupCandidaturaRouter(&mockCandidaturaRepoH{}, &mockVagaForCandidaturaH{entity: vaga}, "12345678900", false)
		resp := postCandidaturaResposta(t, r, corpoCidadao)

		assert.Equal(t, "12345678900", resp["cpf"], "os campos da candidatura seguem na resposta")
		assert.Equal(t, vagaPublicaOrgaoID, resp["id_vaga"])
		vagaResp, ok := resp["vaga"].(map[string]any)
		require.True(t, ok, "vaga deve seguir na resposta, veio %T", resp["vaga"])
		assertOrgaoParceiroPublico(t, vagaResp)

		require.NotNil(t, vaga.OrgaoParceiro.SyncError, "a vaga de origem não muda")
		assert.Equal(t, models.SyncStatusFailed, vaga.OrgaoParceiro.SyncStatus)
	})

	t.Run("admin de empregabilidade mantém o diagnóstico", func(t *testing.T) {
		r := setupCandidaturaRouterWithRoles(&mockCandidaturaRepoH{}, &mockVagaForCandidaturaH{entity: vagaComOrgaoSincronizacaoFalha()}, "98765432100", []string{"go:empregabilidade:admin"})
		resp := postCandidaturaResposta(t, r, corpoGestao)
		vagaResp, ok := resp["vaga"].(map[string]any)
		require.True(t, ok)
		assertOrgaoParceiroComDiagnostico(t, vagaResp)
	})

	t.Run("admin total mantém o diagnóstico", func(t *testing.T) {
		r := setupCandidaturaRouter(&mockCandidaturaRepoH{}, &mockVagaForCandidaturaH{entity: vagaComOrgaoSincronizacaoFalha()}, "98765432100", true)
		resp := postCandidaturaResposta(t, r, corpoGestao)
		vagaResp, ok := resp["vaga"].(map[string]any)
		require.True(t, ok)
		assertOrgaoParceiroComDiagnostico(t, vagaResp)
	})

	t.Run("vaga sem órgão parceiro segue sem o campo", func(t *testing.T) {
		vaga := vagaComOrgaoSincronizacaoFalha()
		vaga.OrgaoParceiro = nil
		r := setupCandidaturaRouter(&mockCandidaturaRepoH{}, &mockVagaForCandidaturaH{entity: vaga}, "12345678900", false)
		resp := postCandidaturaResposta(t, r, corpoCidadao)
		vagaResp, ok := resp["vaga"].(map[string]any)
		require.True(t, ok)
		assert.NotContains(t, vagaResp, "orgao_parceiro")
		assert.Equal(t, "Atendente de Loja", vagaResp["titulo"])
	})
}
