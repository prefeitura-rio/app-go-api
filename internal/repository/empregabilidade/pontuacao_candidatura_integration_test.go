package empregabilidade_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	emprepo "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

// Teste de banco do ranking de candidatos da vaga: lê de verdade a vaga, o
// currículo e o cadastro e ordena pela nota.

const (
	cpfRankingMaria = "91000000001" // desempregada, imediato, CLT, área e 1 conhecimento e 1 comportamento da vaga, mulher cis 45 anos
	cpfRankingJoao  = "91000000002" // empregado, candidatura gravada com máscara
	cpfRankingSemVi = "91000000003" // vínculo desejado gravado como JSON null
)

func idCatalogo(t *testing.T, tx *gorm.DB, tabela, descricao string) string {
	t.Helper()
	var id string
	require.NoError(t, tx.Raw("SELECT id::text FROM "+tabela+" WHERE descricao = ?", descricao).Row().Scan(&id),
		"%s %q não encontrado no seed", tabela, descricao)
	return id
}

func TestPontuacaoCandidaturaIntegration(t *testing.T) {
	tx := bancoCurriculosIntegrationTx(t)
	ctx := context.Background()

	clt := idCatalogo(t, tx, "emp_regimes_contratacao", "CLT")
	pj := idCatalogo(t, tx, "emp_regimes_contratacao", "PJ")
	desempregado := idCatalogo(t, tx, "emp_situacoes_atual", "Desempregado(a)")
	empregado := idCatalogo(t, tx, "emp_situacoes_atual", "Empregado(a)")
	imediato := idCatalogo(t, tx, "emp_disponibilidades", "Imediato")
	par1, par2, _ := paresDoCatalogo(t, tx)
	comportamento := comportamentoDoCatalogo(t, tx)

	// Vaga CLT que pede a área de teste, os dois conhecimentos e o comportamento.
	var modelo empregabilidade.ModeloTrabalho
	require.NoError(t, tx.First(&modelo).Error)
	require.NoError(t, tx.Create(&empregabilidade.Empresa{CNPJ: "11222333000182", NomeFantasia: "Empresa Ranking"}).Error)
	vaga := &empregabilidade.Vaga{
		Titulo: "Vaga Ranking", Descricao: "x", IDContratante: "11222333000182",
		IDRegimeContratacao: uuid.MustParse(clt), IDModeloTrabalho: modelo.ID, Status: empregabilidade.StatusVagaPublicadoAtivo,
		OpcaoPCD: empregabilidade.OpcaoPCDPreferencial,
	}
	require.NoError(t, tx.Create(vaga).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_vagas_areas_atuacao (id_vaga, id_area_atuacao) VALUES (?, ?)`, vaga.ID, par1.IDArea).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_vagas_conhecimentos (id_vaga, id_area_atuacao, id_habilidade) VALUES (?, ?, ?), (?, ?, ?)`,
		vaga.ID, par1.IDArea, par1.IDHabilidade, vaga.ID, par2.IDArea, par2.IDHabilidade).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_vagas_comportamento_atitudes (id_vaga, id_comportamento_atitudes) VALUES (?, ?)`, vaga.ID, comportamento).Error)

	// Currículos.
	require.NoError(t, tx.Exec(`INSERT INTO emp_curriculo_situacao_interesses (cpf, id_situacao, id_disponibilidade, ids_tipos_vinculo_preferencia)
		VALUES (?, ?, ?, jsonb_build_array(?::text, ?::text)), (?, ?, NULL, NULL), (?, ?, NULL, 'null'::jsonb)`,
		cpfRankingMaria, desempregado, imediato, clt, pj,
		cpfRankingJoao, empregado,
		cpfRankingSemVi, empregado).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_curriculo_area_atuacao (cpf, id_area_atuacao) VALUES (?, ?)`, cpfRankingMaria, par1.IDArea).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_curriculo_area_atuacao_habilidade (cpf, id_area_atuacao_habilidade)
		SELECT ?, id FROM area_atuacao_habilidade WHERE id_area_atuacao = ? AND id_habilidade = ?`,
		cpfRankingMaria, par1.IDArea, par1.IDHabilidade).Error)
	require.NoError(t, tx.Exec(`INSERT INTO emp_curriculo_comportamento_atitudes (cpf, id_comportamento_atitudes) VALUES (?, ?)`, cpfRankingMaria, comportamento).Error)
	require.NoError(t, tx.Create(&models.CitizenSnapshot{
		CPF: cpfRankingMaria, Nome: "Maria Ranking", Genero: "Mulher cisgênero", DataNascimento: nascidoHa(45), Deficiencia: "Visual", LastSyncedAt: time.Now(),
	}).Error)
	require.NoError(t, tx.Create(&models.CitizenSnapshot{
		CPF: cpfRankingSemVi, Nome: "Sem Vinculo Ranking", Deficiencia: "Não sou pessoa com deficiência", LastSyncedAt: time.Now(),
	}).Error)

	// Candidaturas: a do João é a mais antiga e foi gravada com máscara.
	base := time.Now().Add(-time.Hour)
	for i, cand := range []*empregabilidade.Candidatura{
		{CPF: "910.000.000-02", IDVaga: vaga.ID, Status: empregabilidade.StatusCandidaturaEnviada},
		{CPF: cpfRankingSemVi, IDVaga: vaga.ID, Status: empregabilidade.StatusCandidaturaEnviada},
		{CPF: cpfRankingMaria, IDVaga: vaga.ID, Status: empregabilidade.StatusCandidaturaEnviada},
	} {
		require.NoError(t, tx.Create(cand).Error)
		require.NoError(t, tx.Exec(`UPDATE emp_candidaturas SET created_at = ? WHERE id = ?`, base.Add(time.Duration(i)*time.Minute), cand.ID).Error)
	}

	repo := emprepo.NewCandidaturaRepository(tx)
	filtro := empregabilidade.CandidaturaFilter{VagaID: &vaga.ID}

	t.Run("refs trazem o CPF só com dígitos", func(t *testing.T) {
		refs, err := repo.ListRefsParaRanking(ctx, filtro)
		require.NoError(t, err)
		cpfs := []string{}
		for _, r := range refs {
			cpfs = append(cpfs, r.CPF)
		}
		assert.ElementsMatch(t, []string{cpfRankingMaria, cpfRankingJoao, cpfRankingSemVi}, cpfs)
	})

	t.Run("requisitos da vaga", func(t *testing.T) {
		req, err := repo.RequisitosPontuacao(ctx, vaga.ID)
		require.NoError(t, err)
		assert.Equal(t, "CLT", req.RegimeContratacao)
		assert.True(t, req.PreferencialPCD)
		assert.Equal(t, []int64{par1.IDArea}, req.AreasAtuacao)
		assert.ElementsMatch(t, []empregabilidade.ConhecimentoArea{
			{IDAreaAtuacao: par1.IDArea, IDHabilidade: par1.IDHabilidade},
			{IDAreaAtuacao: par2.IDArea, IDHabilidade: par2.IDHabilidade},
		}, req.Conhecimentos)
		assert.Equal(t, []int64{comportamento}, req.Comportamentos)
	})

	t.Run("perfis do currículo e do cadastro", func(t *testing.T) {
		perfis, err := repo.PerfisPontuacao(ctx, []string{cpfRankingMaria, cpfRankingJoao, cpfRankingSemVi})
		require.NoError(t, err)

		maria := perfis[cpfRankingMaria]
		require.NotNil(t, maria)
		assert.Equal(t, "Desempregado(a)", maria.Situacao)
		assert.Equal(t, "Imediato", maria.Disponibilidade)
		assert.ElementsMatch(t, []string{"CLT", "PJ"}, maria.VinculosDesejados)
		assert.Equal(t, "Mulher cisgênero", maria.Genero)
		assert.True(t, maria.PCD, "declarou deficiência visual")
		require.NotNil(t, maria.DataNascimento)
		require.NotNil(t, maria.IDAreaAtuacao)
		assert.Equal(t, par1.IDArea, *maria.IDAreaAtuacao)
		assert.Equal(t, []empregabilidade.ConhecimentoArea{{IDAreaAtuacao: par1.IDArea, IDHabilidade: par1.IDHabilidade}}, maria.Conhecimentos)
		assert.Equal(t, []int64{comportamento}, maria.Comportamentos)

		semVinculo := perfis[cpfRankingSemVi]
		require.NotNil(t, semVinculo, "JSON null no vínculo não pode derrubar a consulta")
		assert.Empty(t, semVinculo.VinculosDesejados)
		assert.False(t, semVinculo.PCD, "declarou não ter deficiência")
	})

	t.Run("serviço ordena pela nota", func(t *testing.T) {
		s := empServices.NewCandidaturaService(repo, nil, nil, nil, nil, nil)
		s.SetRanking(repo)

		got, total, err := s.ListOrdenadaPorPontuacao(ctx, filtro, 1, 10)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		require.Len(t, got, 3)

		// Maria: desempregada 1 + disponibilidade 1 + vínculo 1 + mulher cis 1 +
		// 45 anos 1 + PcD na vaga preferencial 1 + área 1 + 0,25 + 0,25 = 7,5. João e
		// o sem vínculo: empregados, 0; empate resolvido pela candidatura mais antiga (João).
		assert.Equal(t, cpfRankingMaria, got[0].CPF)
		assert.InDelta(t, 7.5, got[0].Pontuacao.Total, 1e-9)
		assert.Equal(t, "910.000.000-02", got[1].CPF)
		assert.Equal(t, cpfRankingSemVi, got[2].CPF)
		assert.InDelta(t, 0.0, got[2].Pontuacao.Total, 1e-9)
		require.NotNil(t, got[0].Vaga, "a página vem com a vaga carregada, como na listagem comum")
	})
}
