package empregabilidade_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewOrgaoParceiroPublico_SemSnapshot_RetornaNil(t *testing.T) {
	assert.Nil(t, empregabilidade.NewOrgaoParceiroPublico(nil))
}

func TestNewVagaPublica_SemVaga_RetornaNil(t *testing.T) {
	assert.Nil(t, empregabilidade.NewVagaPublica(nil))
}

func TestNewVagasPublicas(t *testing.T) {
	tests := []struct {
		name      string
		vagas     []*empregabilidade.Vaga
		wantNil   bool
		wantTitul []string
	}{
		{"lista nil segue nil", nil, true, nil},
		{"lista vazia segue vazia", []*empregabilidade.Vaga{}, false, []string{}},
		{"mantém a ordem e ignora nil", []*empregabilidade.Vaga{{Titulo: "A"}, nil, {Titulo: "B"}}, false, []string{"A", "B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := empregabilidade.NewVagasPublicas(tt.vagas)
			if tt.wantNil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			titulos := make([]string, 0, len(got))
			for _, v := range got {
				titulos = append(titulos, v.Titulo)
			}
			assert.Equal(t, tt.wantTitul, titulos)
		})
	}
}

// O JSON da vaga pública troca orgao_parceiro pelo órgão sem o diagnóstico da
// sincronização e não altera a vaga de origem.
func TestVagaPublica_JSON_OrgaoParceiroSemDiagnostico(t *testing.T) {
	erro := "RMI API returned status 403"
	vaga := &empregabilidade.Vaga{
		Titulo:          "Vaga",
		IDOrgaoParceiro: "1100",
		OrgaoParceiro: &models.OrgaoSnapshot{
			ID:           14,
			OrgaoID:      "1100",
			Name:         "",
			LastSyncedAt: time.Now(),
			SyncStatus:   models.SyncStatusFailed,
			SyncError:    &erro,
		},
	}

	raw, err := json.Marshal(empregabilidade.NewVagaPublica(vaga))
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))

	assert.Equal(t, "Vaga", body["titulo"])
	assert.Equal(t, map[string]any{"id": float64(14), "orgao_id": "1100", "cd_ua": "", "name": ""}, body["orgao_parceiro"])
	assert.NotContains(t, string(raw), "sync_")
	assert.NotContains(t, string(raw), "last_synced_at")
	assert.NotContains(t, string(raw), erro)

	require.NotNil(t, vaga.OrgaoParceiro.SyncError, "a vaga de origem não muda")
	assert.Equal(t, models.SyncStatusFailed, vaga.OrgaoParceiro.SyncStatus)
}

func TestNewCandidaturaCidadao_SemCandidatura_RetornaNil(t *testing.T) {
	assert.Nil(t, empregabilidade.NewCandidaturaCidadao(nil))
}

// O JSON da candidatura do cidadão troca a vaga pela vaga pública e não altera
// a candidatura de origem; sem vaga, a chave sai da resposta.
func TestCandidaturaCidadao_JSON_VagaSemDiagnosticoDoOrgao(t *testing.T) {
	erro := "RMI API returned status 403"
	candidatura := &empregabilidade.Candidatura{
		CPF: "12345678900",
		Vaga: &empregabilidade.Vaga{
			Titulo: "Vaga",
			OrgaoParceiro: &models.OrgaoSnapshot{
				ID:         14,
				OrgaoID:    "1100",
				SyncStatus: models.SyncStatusFailed,
				SyncError:  &erro,
			},
		},
	}

	raw, err := json.Marshal(empregabilidade.NewCandidaturaCidadao(candidatura))
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, "12345678900", body["cpf"])
	vaga, ok := body["vaga"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Vaga", vaga["titulo"])
	assert.Equal(t, map[string]any{"id": float64(14), "orgao_id": "1100", "cd_ua": "", "name": ""}, vaga["orgao_parceiro"])
	assert.NotContains(t, string(raw), "sync_")
	assert.NotContains(t, string(raw), erro)
	require.NotNil(t, candidatura.Vaga.OrgaoParceiro.SyncError, "a candidatura de origem não muda")

	candidatura.Vaga = nil
	raw, err = json.Marshal(empregabilidade.NewCandidaturaCidadao(candidatura))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"vaga"`)
}
