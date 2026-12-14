package empregabilidade_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	emprepo "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	empservices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

// Os testes de integração das vagas recomendadas rodam as consultas no Postgres
// com as migrations aplicadas, na mesma transação desfeita ao fim usada pelo
// banco de currículos. Os catálogos (áreas, conhecimentos, comportamentos) são
// criados pelo teste, com nomes próprios, para a base local não interferir.

type catalogoRecomendacao struct {
	areaA, areaB, semArea int64
	// conhecimentos: hab1, hab2 e hab4 da área A, hab3 da área B, hab1 também em "Sem área definida"
	hab1, hab2, hab3, hab4       int64
	comport1, comport2, comport3 int64
}

type fixturesRecomendacao struct {
	t       *testing.T
	tx      *gorm.DB
	cat     catalogoRecomendacao
	regime  string
	modelo  string
	empresa string
	execSQL func(sql string, args ...interface{})
	idDoSQL func(sql string, args ...interface{}) int64
}

func novasFixturesRecomendacao(t *testing.T, tx *gorm.DB) *fixturesRecomendacao {
	t.Helper()
	f := &fixturesRecomendacao{tx: tx, t: t, empresa: "99999999000272"}
	f.execSQL = func(sql string, args ...interface{}) {
		t.Helper()
		require.NoError(t, tx.Exec(sql, args...).Error)
	}
	f.idDoSQL = func(sql string, args ...interface{}) int64 {
		t.Helper()
		var id int64
		require.NoError(t, tx.Raw(sql, args...).Scan(&id).Error)
		require.NotZero(t, id, "sem id: %s", sql)
		return id
	}

	area := func(nome string) int64 {
		f.execSQL(`INSERT INTO emp_areas_atuacao (nome) VALUES (?) ON CONFLICT (nome) DO NOTHING`, nome)
		return f.idDoSQL(`SELECT id FROM emp_areas_atuacao WHERE nome = ?`, nome)
	}
	habilidade := func(nome string) int64 {
		return f.idDoSQL(`INSERT INTO emp_habilidades (nome) VALUES (?) RETURNING id`, nome)
	}
	comportamento := func(nome string) int64 {
		return f.idDoSQL(`INSERT INTO emp_comportamento_atitudes (nome) VALUES (?) RETURNING id`, nome)
	}

	c := &f.cat
	c.areaA = area("Integração recomendação área A")
	c.areaB = area("Integração recomendação área B")
	c.semArea = area("Sem área definida")
	c.hab1 = habilidade("Integração recomendação conhecimento 1")
	c.hab2 = habilidade("Integração recomendação conhecimento 2")
	c.hab3 = habilidade("Integração recomendação conhecimento 3")
	c.hab4 = habilidade("Integração recomendação conhecimento 4")
	c.comport1 = comportamento("Integração recomendação comportamento 1")
	c.comport2 = comportamento("Integração recomendação comportamento 2")
	c.comport3 = comportamento("Integração recomendação comportamento 3")
	for _, par := range [][2]int64{{c.hab1, c.areaA}, {c.hab2, c.areaA}, {c.hab4, c.areaA}, {c.hab3, c.areaB}, {c.hab1, c.semArea}} {
		f.execSQL(`INSERT INTO area_atuacao_habilidade (id_habilidade, id_area_atuacao) VALUES (?, ?)`, par[0], par[1])
	}

	f.execSQL(`INSERT INTO emp_empresas (cnpj) VALUES (?)`, f.empresa)
	require.NoError(t, tx.Raw(`SELECT id FROM emp_regimes_contratacao LIMIT 1`).Scan(&f.regime).Error)
	require.NoError(t, tx.Raw(`SELECT id FROM emp_modelos_trabalho LIMIT 1`).Scan(&f.modelo).Error)
	return f
}

// vaga cria uma vaga com o status, o prazo (expressão SQL) e a exclusão dados.
// As datas de criação ficam no passado distante, em ordem, para a ordenação
// não depender de vagas já existentes na base.
func (f *fixturesRecomendacao) vaga(titulo, status, dataLimiteSQL string, excluida bool, criadaEm string) uuid.UUID {
	f.t.Helper()
	deletedAt := "NULL"
	if excluida {
		deletedAt = "NOW()"
	}
	var id string
	require.NoError(f.t, f.tx.Raw(`INSERT INTO emp_vagas
		(titulo, descricao, id_contratante, id_regime_contratacao, id_modelo_trabalho, status, data_limite, deleted_at, created_at)
		VALUES (?, 'Descrição', ?, ?, ?, ?, `+dataLimiteSQL+`, `+deletedAt+`, ?) RETURNING id`,
		titulo, f.empresa, f.regime, f.modelo, status, criadaEm).Scan(&id).Error)
	return uuid.MustParse(id)
}

func (f *fixturesRecomendacao) habilidadesDaVaga(vaga uuid.UUID, areas []int64, conhecimentos [][2]int64, comportamentos []int64) {
	f.t.Helper()
	for _, a := range areas {
		f.execSQL(`INSERT INTO emp_vagas_areas_atuacao (id_vaga, id_area_atuacao) VALUES (?, ?)`, vaga, a)
	}
	for _, c := range conhecimentos { // {área, habilidade}
		f.execSQL(`INSERT INTO emp_vagas_conhecimentos (id_vaga, id_area_atuacao, id_habilidade) VALUES (?, ?, ?)`, vaga, c[0], c[1])
	}
	for _, c := range comportamentos {
		f.execSQL(`INSERT INTO emp_vagas_comportamento_atitudes (id_vaga, id_comportamento_atitudes) VALUES (?, ?)`, vaga, c)
	}
}

func (f *fixturesRecomendacao) candidatura(cpf string, vaga uuid.UUID, excluida bool) {
	f.t.Helper()
	if excluida {
		f.execSQL(`INSERT INTO emp_candidaturas (cpf, id_vaga, deleted_at) VALUES (?, ?, NOW())`, cpf, vaga)
		return
	}
	f.execSQL(`INSERT INTO emp_candidaturas (cpf, id_vaga) VALUES (?, ?)`, cpf, vaga)
}

func (f *fixturesRecomendacao) curriculo(cpf string, area int64, conhecimentos [][2]int64, comportamentos []int64) {
	f.t.Helper()
	f.execSQL(`INSERT INTO emp_curriculo_area_atuacao (cpf, id_area_atuacao) VALUES (?, ?)`, cpf, area)
	for _, c := range conhecimentos { // {área, habilidade}
		f.execSQL(`INSERT INTO emp_curriculo_area_atuacao_habilidade (cpf, id_area_atuacao_habilidade)
			SELECT ?, id FROM area_atuacao_habilidade WHERE id_area_atuacao = ? AND id_habilidade = ?`, cpf, c[0], c[1])
	}
	for _, c := range comportamentos {
		f.execSQL(`INSERT INTO emp_curriculo_comportamento_atitudes (cpf, id_comportamento_atitudes) VALUES (?, ?)`, cpf, c)
	}
}

func posicaoDaVaga(vagas []empregabilidade.VagaAbertaHabilidades, id uuid.UUID) int {
	for i, v := range vagas {
		if v.ID == id {
			return i
		}
	}
	return -1
}

func TestVagasRecomendadasIntegration_HabilidadesDasVagasAbertas(t *testing.T) {
	tx := bancoCurriculosIntegrationTx(t)
	ctx := context.Background()
	f := novasFixturesRecomendacao(t, tx)
	c := f.cat

	comPrazo := f.vaga("Aberta com prazo", "publicado_ativo", "NOW() + interval '7 days'", false, "2001-01-02 10:00")
	semPrazo := f.vaga("Aberta sem prazo", "publicado_ativo", "NULL", false, "2001-01-03 10:00")
	semHabilidades := f.vaga("Aberta sem habilidades", "publicado_ativo", "NULL", false, "2001-01-01 10:00")
	prazoVencido := f.vaga("Prazo vencido", "publicado_ativo", "NOW() - interval '1 day'", false, "2001-01-04 10:00")
	emEdicao := f.vaga("Em edição", "em_edicao", "NULL", false, "2001-01-05 10:00")
	excluida := f.vaga("Excluída", "publicado_ativo", "NULL", true, "2001-01-06 10:00")

	f.habilidadesDaVaga(comPrazo, []int64{c.areaA, c.areaB},
		[][2]int64{{c.areaA, c.hab1}, {c.areaA, c.hab2}, {c.areaB, c.hab3}}, []int64{c.comport1, c.comport2})
	f.habilidadesDaVaga(semPrazo, []int64{c.semArea}, [][2]int64{{c.semArea, c.hab1}}, []int64{c.comport1})
	for _, fechada := range []uuid.UUID{prazoVencido, emEdicao, excluida} {
		f.habilidadesDaVaga(fechada, []int64{c.areaA}, [][2]int64{{c.areaA, c.hab1}}, []int64{c.comport1})
	}

	vagas, err := emprepo.NewVagaRepository(tx).ListHabilidadesVagasAbertas(ctx)
	require.NoError(t, err)

	t.Run("só entram vagas publicadas, ativas, no prazo e não excluídas", func(t *testing.T) {
		assert.NotEqual(t, -1, posicaoDaVaga(vagas, comPrazo))
		assert.NotEqual(t, -1, posicaoDaVaga(vagas, semPrazo))
		assert.NotEqual(t, -1, posicaoDaVaga(vagas, semHabilidades))
		assert.Equal(t, -1, posicaoDaVaga(vagas, prazoVencido), "prazo vencido")
		assert.Equal(t, -1, posicaoDaVaga(vagas, emEdicao), "em edição")
		assert.Equal(t, -1, posicaoDaVaga(vagas, excluida), "excluída")
	})

	t.Run("da mais recente para a mais antiga", func(t *testing.T) {
		assert.Less(t, posicaoDaVaga(vagas, semPrazo), posicaoDaVaga(vagas, comPrazo))
		assert.Less(t, posicaoDaVaga(vagas, comPrazo), posicaoDaVaga(vagas, semHabilidades))
	})

	t.Run("áreas, conhecimentos por área e comportamentos de cada vaga", func(t *testing.T) {
		req := vagas[posicaoDaVaga(vagas, comPrazo)].Requisitos
		assert.ElementsMatch(t, []int64{c.areaA, c.areaB}, req.AreasAtuacao)
		assert.ElementsMatch(t, []empregabilidade.ConhecimentoArea{
			{IDAreaAtuacao: c.areaA, IDHabilidade: c.hab1},
			{IDAreaAtuacao: c.areaA, IDHabilidade: c.hab2},
			{IDAreaAtuacao: c.areaB, IDHabilidade: c.hab3},
		}, req.Conhecimentos)
		assert.ElementsMatch(t, []int64{c.comport1, c.comport2}, req.Comportamentos)
	})

	t.Run("\"Sem área definida\" sai junto com os conhecimentos dela; comportamentos ficam", func(t *testing.T) {
		req := vagas[posicaoDaVaga(vagas, semPrazo)].Requisitos
		assert.Empty(t, req.AreasAtuacao)
		assert.Empty(t, req.Conhecimentos)
		assert.Equal(t, []int64{c.comport1}, req.Comportamentos)
	})

	t.Run("vaga sem habilidades vem sem requisitos", func(t *testing.T) {
		req := vagas[posicaoDaVaga(vagas, semHabilidades)].Requisitos
		assert.Empty(t, req.AreasAtuacao)
		assert.Empty(t, req.Conhecimentos)
		assert.Empty(t, req.Comportamentos)
	})
}

func TestVagasRecomendadasIntegration_VagasPublicasNaOrdemPedida(t *testing.T) {
	tx := bancoCurriculosIntegrationTx(t)
	ctx := context.Background()
	f := novasFixturesRecomendacao(t, tx)
	primeira := f.vaga("Primeira", "publicado_ativo", "NULL", false, "2001-02-01 10:00")
	segunda := f.vaga("Segunda", "publicado_ativo", "NULL", false, "2001-02-02 10:00")
	repo := emprepo.NewVagaRepository(tx)

	for nome, ids := range map[string][]uuid.UUID{
		"na ordem":         {primeira, segunda},
		"na ordem inversa": {segunda, primeira},
	} {
		t.Run(nome, func(t *testing.T) {
			pedido := append([]uuid.UUID{}, ids...)
			vagas, err := repo.ListPublicByIDs(ctx, append(pedido, uuid.New()))
			require.NoError(t, err)
			require.Len(t, vagas, 2, "id inexistente fica de fora")
			for i, v := range vagas {
				assert.Equal(t, ids[i], v.ID)
				require.NotNil(t, v.Contratante, "carrega a empresa como na listagem pública")
				assert.Equal(t, f.empresa, v.Contratante.CNPJ)
			}
		})
	}
}

func TestVagasRecomendadasIntegration_VagasJaCandidatadas(t *testing.T) {
	tx := bancoCurriculosIntegrationTx(t)
	ctx := context.Background()
	f := novasFixturesRecomendacao(t, tx)
	const cpf = "52998224725"

	comMascara := f.vaga("CPF com máscara", "publicado_ativo", "NULL", false, "2001-03-01 10:00")
	soDigitos := f.vaga("CPF só dígitos", "publicado_ativo", "NULL", false, "2001-03-02 10:00")
	desistiu := f.vaga("Candidatura excluída", "publicado_ativo", "NULL", false, "2001-03-03 10:00")
	deOutro := f.vaga("Candidatura de outra pessoa", "publicado_ativo", "NULL", false, "2001-03-04 10:00")

	f.candidatura("529.982.247-25", comMascara, false)
	f.candidatura(cpf, soDigitos, false)
	f.candidatura(cpf, desistiu, true)
	f.candidatura("11144477735", deOutro, false)

	ids, err := emprepo.NewCandidaturaRepository(tx).ListVagaIDsCandidatadas(ctx, cpf)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{comMascara, soDigitos}, ids)
}

// O fluxo inteiro do serviço com os repositórios de verdade: perfil lido do
// currículo, vagas lidas do banco, conta, filtros e vaga pública no fim.
func TestVagasRecomendadasIntegration_ServicoDePontaAPonta(t *testing.T) {
	tx := bancoCurriculosIntegrationTx(t)
	ctx := context.Background()
	f := novasFixturesRecomendacao(t, tx)
	c := f.cat
	const (
		cpf          = "39053344705"
		cpfSemNada   = "86288366757"
		cpfMascarado = "390.533.447-05"
	)

	// Área A, os 2 conhecimentos e 1 dos 2 comportamentos: 7 de 8 quartos, 87%.
	recomendada := f.vaga("Recomendada", "publicado_ativo", "NULL", false, "2001-04-01 10:00")
	f.habilidadesDaVaga(recomendada, []int64{c.areaA},
		[][2]int64{{c.areaA, c.hab1}, {c.areaA, c.hab2}}, []int64{c.comport1, c.comport2})
	// Mesmas habilidades, mas o cidadão já se candidatou.
	jaCandidatou := f.vaga("Já candidatou", "publicado_ativo", "NULL", false, "2001-04-02 10:00")
	f.habilidadesDaVaga(jaCandidatou, []int64{c.areaA},
		[][2]int64{{c.areaA, c.hab1}, {c.areaA, c.hab2}}, []int64{c.comport1, c.comport2})
	f.candidatura(cpf, jaCandidatou, false)
	// Mesmas habilidades: é a vaga que o cidadão está vendo.
	vendoAgora := f.vaga("Vendo agora", "publicado_ativo", "NULL", false, "2001-04-03 10:00")
	f.habilidadesDaVaga(vendoAgora, []int64{c.areaA},
		[][2]int64{{c.areaA, c.hab1}, {c.areaA, c.hab2}}, []int64{c.comport1, c.comport2})
	// Outra área: sem área em comum.
	outraArea := f.vaga("Outra área", "publicado_ativo", "NULL", false, "2001-04-04 10:00")
	f.habilidadesDaVaga(outraArea, []int64{c.areaB}, [][2]int64{{c.areaB, c.hab3}}, []int64{c.comport1})
	// Área A, mas só pede o que o cidadão não tem: 4 de 7 quartos, 57%.
	abaixoDoCorte := f.vaga("Abaixo do corte", "publicado_ativo", "NULL", false, "2001-04-05 10:00")
	f.habilidadesDaVaga(abaixoDoCorte, []int64{c.areaA},
		[][2]int64{{c.areaA, c.hab4}}, []int64{c.comport2, c.comport3})

	f.curriculo(cpf, c.areaA, [][2]int64{{c.areaA, c.hab1}, {c.areaA, c.hab2}}, []int64{c.comport1})

	vagaRepo := emprepo.NewVagaRepository(tx)
	candidaturaRepo := emprepo.NewCandidaturaRepository(tx)
	service := empservices.NewVagaService(vagaRepo, emprepo.NewEmpresaRepository(tx), candidaturaRepo)
	service.SetRecomendacao(vagaRepo, candidaturaRepo)

	t.Run("recomenda só a vaga compatível, com o percentual", func(t *testing.T) {
		resp, err := service.ListRecomendadas(ctx, cpfMascarado, &vendoAgora, 0)
		require.NoError(t, err)
		assert.False(t, resp.CurriculoSemHabilidades)
		require.Len(t, resp.Data, 1, "as áreas do teste são novas: nenhuma outra vaga da base é compatível")
		assert.Equal(t, recomendada, resp.Data[0].ID)
		assert.Equal(t, 87, resp.Data[0].Compatibilidade)
		require.NotNil(t, resp.Data[0].Contratante)
	})

	t.Run("sem excluir, a vaga que estava na tela volta", func(t *testing.T) {
		resp, err := service.ListRecomendadas(ctx, cpf, nil, 0)
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(resp.Data))
		for _, v := range resp.Data {
			ids = append(ids, v.ID)
		}
		assert.ElementsMatch(t, []uuid.UUID{recomendada, vendoAgora}, ids)
		assert.NotContains(t, ids, jaCandidatou)
		assert.NotContains(t, ids, outraArea)
		assert.NotContains(t, ids, abaixoDoCorte)
	})

	t.Run("currículo sem habilidades avisa em vez de calcular", func(t *testing.T) {
		resp, err := service.ListRecomendadas(ctx, cpfSemNada, nil, 0)
		require.NoError(t, err)
		assert.True(t, resp.CurriculoSemHabilidades)
		assert.Empty(t, resp.Data)
	})
}
