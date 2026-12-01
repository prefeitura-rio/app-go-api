package empregabilidade_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

// DEV-860: PUT {} numa vaga publicada gravava título, descrição e o resto
// vazios com 200. Fora do rascunho, o corpo sem os campos obrigatórios é 400.

func TestVagaHandler_Update_ForaDoRascunho_CorpoSemObrigatorios_400PorCampo(t *testing.T) {
	casos := []struct {
		name   string
		body   string
		campos []string
	}{
		{"corpo vazio", `{}`, []string{"titulo", "descricao", "bairro", "requisitos", "responsabilidades", "data_limite"}},
		{"só o título", `{"titulo":"Atendente"}`, []string{"descricao", "bairro", "requisitos", "responsabilidades", "data_limite"}},
		{"título em branco e data nula", `{"titulo":"  ",` + camposObrigatoriosVagaJSON + `,"data_limite":null}`, []string{"titulo", "data_limite"}},
	}
	for _, status := range []empmodels.StatusVaga{empmodels.StatusVagaEmAprovacao, empmodels.StatusVagaPublicadoAtivo, empmodels.StatusVagaPublicadoExpirado} {
		for _, tt := range casos {
			t.Run(string(status)+"/"+tt.name, func(t *testing.T) {
				id := uuid.New()
				repo := &mockVagaRepoH{entity: &empmodels.Vaga{ID: id, Titulo: "Atendente de Loja", Status: status}}
				r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, true)

				w, body := doJSON(t, r, http.MethodPut, "/vagas/"+id.String(), tt.body)

				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				fields, ok := body["fields"].(map[string]any)
				require.True(t, ok, w.Body.String())
				assert.Len(t, fields, len(tt.campos), w.Body.String())
				for _, campo := range tt.campos {
					assert.Contains(t, fields, campo)
				}
				assert.Equal(t, "Atendente de Loja", repo.entity.Titulo, "a vaga não pode ser gravada")
			})
		}
	}
}

func TestVagaHandler_Update_Rascunho_CorpoVazio_200(t *testing.T) {
	id := uuid.New()
	repo := &mockVagaRepoH{entity: &empmodels.Vaga{ID: id, Titulo: "Rascunho", Status: empmodels.StatusVagaEmEdicao}}
	r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, true)

	w, _ := doJSON(t, r, http.MethodPut, "/vagas/"+id.String(), `{}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestVagaHandler_Update_ForaDoRascunho_CorpoCompleto_200(t *testing.T) {
	id := uuid.New()
	repo := &mockVagaRepoH{entity: &empmodels.Vaga{ID: id, Titulo: "Atendente de Loja", Status: empmodels.StatusVagaPublicadoAtivo}}
	r := setupVagaRouter(repo, &mockEmpresaRepoForVaga{}, true)

	w, _ := doJSON(t, r, http.MethodPut, "/vagas/"+id.String(), `{"titulo":"Atendente de Loja - Natal",`+camposObrigatoriosVagaJSON+`}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "Atendente de Loja - Natal", repo.entity.Titulo)
}
