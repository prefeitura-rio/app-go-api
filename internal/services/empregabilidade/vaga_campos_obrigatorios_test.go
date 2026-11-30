package empregabilidade_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	services "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-860: fora do rascunho, o PUT não pode gravar vazio os campos que a vaga
// precisa ter para estar em aprovação ou publicada.

func vagaCompletaParaCamposObrigatorios(id uuid.UUID, status empregabilidade.StatusVaga) *empregabilidade.Vaga {
	limite := time.Now().Add(30 * 24 * time.Hour)
	return &empregabilidade.Vaga{
		ID:                id,
		Titulo:            "Atendente de Loja",
		Descricao:         "Atendimento ao público",
		IDContratante:     "12.345.678/0001-90",
		Bairro:            "Centro",
		Requisitos:        "Ensino médio",
		Responsabilidades: "Atender clientes",
		DataLimite:        &limite,
		Status:            status,
	}
}

// comCamposObrigatorios completa o corpo do PUT com os campos que a vaga fora
// do rascunho exige, mantendo o título e o resto do que veio.
func comCamposObrigatorios(v *empregabilidade.Vaga) *empregabilidade.Vaga {
	limite := time.Now().Add(30 * 24 * time.Hour)
	v.Descricao = "Atendimento ao público"
	v.Bairro = "Centro"
	v.Requisitos = "Ensino médio"
	v.Responsabilidades = "Atender clientes"
	v.DataLimite = &limite
	return v
}

func newVagaServiceCamposObrigatorios(t *testing.T, status empregabilidade.StatusVaga) (*services.VagaService, *MockVagaRepoForService, *empregabilidade.Vaga) {
	t.Helper()
	repo := NewMockVagaRepoForService()
	gravada := vagaCompletaParaCamposObrigatorios(uuid.New(), status)
	repo.vagas[gravada.ID] = gravada
	return services.NewVagaServiceWithInterfaces(repo, NewMockEmpresaRepoForService(), nil), repo, gravada
}

func TestVagaService_Update_ForaDoRascunho_CorpoVazio_Recusa400SemGravar(t *testing.T) {
	for _, status := range statusForaDoRascunho() {
		t.Run(string(status), func(t *testing.T) {
			svc, repo, gravada := newVagaServiceCamposObrigatorios(t, status)

			err := svc.Update(context.Background(), &empregabilidade.Vaga{ID: gravada.ID})

			require.Error(t, err)
			appErr, ok := apperrors.As(err)
			require.True(t, ok, "erro deve ser apperrors: %v", err)
			assert.Equal(t, http.StatusBadRequest, appErr.HTTPStatus())
			for _, campo := range []string{"titulo", "descricao", "bairro", "requisitos", "responsabilidades", "data_limite"} {
				assert.Contains(t, appErr.Fields, campo, "falta o erro do campo %s", campo)
			}
			assert.Nil(t, repo.updateWithAssocArg, "nada pode ser gravado")
			assert.Equal(t, "Atendente de Loja", repo.vagas[gravada.ID].Titulo)
		})
	}
}

func TestVagaService_Update_ForaDoRascunho_CampoSoComEspacos_Recusa(t *testing.T) {
	svc, repo, gravada := newVagaServiceCamposObrigatorios(t, empregabilidade.StatusVagaPublicadoAtivo)

	corpo := vagaCompletaParaCamposObrigatorios(gravada.ID, "")
	corpo.Titulo = "   "
	corpo.Responsabilidades = "\n\t"

	err := svc.Update(context.Background(), corpo)

	require.Error(t, err)
	appErr, ok := apperrors.As(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, appErr.HTTPStatus())
	assert.Len(t, appErr.Fields, 2)
	assert.Contains(t, appErr.Fields, "titulo")
	assert.Contains(t, appErr.Fields, "responsabilidades")
	assert.Nil(t, repo.updateWithAssocArg)
}

func TestVagaService_Update_ForaDoRascunho_CorpoCompleto_Grava(t *testing.T) {
	for _, status := range statusForaDoRascunho() {
		t.Run(string(status), func(t *testing.T) {
			svc, repo, gravada := newVagaServiceCamposObrigatorios(t, status)

			corpo := vagaCompletaParaCamposObrigatorios(gravada.ID, "")
			corpo.Titulo = "Atendente de Loja - Natal"

			require.NoError(t, svc.Update(context.Background(), corpo))
			require.NotNil(t, repo.updateWithAssocArg)
			assert.Equal(t, "Atendente de Loja - Natal", repo.vagas[gravada.ID].Titulo)
			assert.Equal(t, status, repo.vagas[gravada.ID].Status)
		})
	}
}

func TestVagaService_Update_ForaDoRascunho_OpcionaisAusentes_Grava(t *testing.T) {
	// valor_vaga, diferenciais, beneficios e quantidade_estimada_contratacoes
	// continuam opcionais: o Portal limpa valor_vaga omitindo a chave.
	svc, repo, gravada := newVagaServiceCamposObrigatorios(t, empregabilidade.StatusVagaPublicadoAtivo)
	valor := 1500.0
	gravada.ValorVaga = &valor
	gravada.Diferenciais = "Inglês"

	corpo := vagaCompletaParaCamposObrigatorios(gravada.ID, "")

	require.NoError(t, svc.Update(context.Background(), corpo))
	assert.Nil(t, repo.vagas[gravada.ID].ValorVaga)
	assert.Empty(t, repo.vagas[gravada.ID].Diferenciais)
}

func TestVagaService_Update_Rascunho_CorpoVazio_SegueGravando(t *testing.T) {
	svc, repo, gravada := newVagaServiceCamposObrigatorios(t, empregabilidade.StatusVagaEmEdicao)

	require.NoError(t, svc.Update(context.Background(), &empregabilidade.Vaga{ID: gravada.ID}))
	require.NotNil(t, repo.updateWithAssocArg)
	assert.Equal(t, empregabilidade.StatusVagaEmEdicao, repo.vagas[gravada.ID].Status)
}
