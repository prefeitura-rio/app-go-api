package empregabilidade_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-991: as rotas públicas de vagas não devolvem o diagnóstico interno da
// sincronização do órgão parceiro com a RMI (sync_status, sync_error,
// last_synced_at) nem os demais campos administrativos do snapshot.

const vagaPublicaOrgaoID = "f3d23675-97e5-4d57-8892-bff6ba805d6d"

func vagaComOrgaoSincronizacaoFalha() *empmodels.Vaga {
	sigla := "SMTE"
	erro := "RMI API returned status 403"
	return &empmodels.Vaga{
		ID:              uuid.MustParse(vagaPublicaOrgaoID),
		Titulo:          "Atendente de Loja",
		Status:          empmodels.StatusVagaPublicadoAtivo,
		IDOrgaoParceiro: "1100",
		OrgaoParceiro: &models.OrgaoSnapshot{
			ID:           14,
			OrgaoID:      "1100",
			CdUA:         "1100",
			Name:         "Secretaria de Teste",
			Sigla:        &sigla,
			Metadata:     models.OrgaoMetadata{"nivel": 2},
			LastSyncedAt: time.Date(2026, 12, 8, 9, 57, 59, 0, time.UTC),
			SyncStatus:   models.SyncStatusFailed,
			SyncError:    &erro,
			CreatedAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			UpdatedAt:    time.Date(2026, 12, 8, 9, 57, 59, 0, time.UTC),
		},
	}
}

var camposInternosOrgaoParceiro = []string{"sync_status", "sync_error", "last_synced_at", "metadata", "created_at", "updated_at"}

func assertOrgaoParceiroPublico(t *testing.T, vaga map[string]any) {
	t.Helper()
	assert.Equal(t, "Atendente de Loja", vaga["titulo"], "os campos da vaga seguem na resposta")
	assert.Equal(t, "1100", vaga["id_orgao_parceiro"])

	orgao, ok := vaga["orgao_parceiro"].(map[string]any)
	require.True(t, ok, "orgao_parceiro deve seguir na resposta pública, veio %T", vaga["orgao_parceiro"])
	assert.Equal(t, map[string]any{
		"id":       float64(14),
		"orgao_id": "1100",
		"cd_ua":    "1100",
		"name":     "Secretaria de Teste",
		"sigla":    "SMTE",
	}, orgao)
	for _, campo := range camposInternosOrgaoParceiro {
		assert.NotContains(t, orgao, campo, "a rota pública não pode devolver orgao_parceiro.%s", campo)
	}
}

func TestVagaHandler_PublicRoutes_OrgaoParceiroSemDiagnosticoInterno(t *testing.T) {
	slug := empmodels.BuildVagaSlug("Atendente de Loja", uuid.MustParse(vagaPublicaOrgaoID))

	t.Run("listagem", func(t *testing.T) {
		repo := &mockVagaRepoH{listItems: []*empmodels.Vaga{vagaComOrgaoSincronizacaoFalha()}, listTotal: 1}
		r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, false)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/vagas?status=publicado_ativo", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var body struct {
			Data []map[string]any `json:"data"`
			Meta map[string]any   `json:"meta"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Len(t, body.Data, 1)
		assert.Equal(t, float64(1), body.Meta["total"])
		assertOrgaoParceiroPublico(t, body.Data[0])
	})

	t.Run("por id", func(t *testing.T) {
		repo := &mockVagaRepoH{entity: vagaComOrgaoSincronizacaoFalha()}
		r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, false)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/vagas/"+vagaPublicaOrgaoID, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assertOrgaoParceiroPublico(t, body)
	})

	t.Run("por slug", func(t *testing.T) {
		vaga := vagaComOrgaoSincronizacaoFalha()
		vaga.Slug = slug
		repo := &mockVagaRepoH{entity: vaga}
		r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, false)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/vagas/slug/"+slug, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assertOrgaoParceiroPublico(t, body)
	})
}

func TestVagaHandler_PublicRoutes_VagaSemOrgaoParceiro_OmiteCampo(t *testing.T) {
	vaga := vagaComOrgaoSincronizacaoFalha()
	vaga.OrgaoParceiro = nil
	repo := &mockVagaRepoH{entity: vaga}
	r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/vagas/"+vagaPublicaOrgaoID, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.NotContains(t, body, "orgao_parceiro")
	assert.Equal(t, "Atendente de Loja", body["titulo"])
}

// A gestão (GET /api/v1/empregabilidade/vagas/{id}) segue com o snapshot
// completo, diagnóstico incluído: a mudança é só do contrato público.
func TestVagaHandler_GetByIDGestao_OrgaoParceiroMantemDiagnostico(t *testing.T) {
	repo := &mockVagaRepoH{entity: vagaComOrgaoSincronizacaoFalha()}
	r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, true)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/vagas/"+vagaPublicaOrgaoID, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	orgao, ok := body["orgao_parceiro"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, models.SyncStatusFailed, orgao["sync_status"])
	assert.Equal(t, "RMI API returned status 403", orgao["sync_error"])
	assert.Contains(t, orgao, "last_synced_at")
}
