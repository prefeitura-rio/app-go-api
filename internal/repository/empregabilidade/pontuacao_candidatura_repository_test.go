package empregabilidade

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/repository"
)

// Testes com sqlmock das leituras do ranking: contam na cobertura do CI, que
// roda sem banco. O SQL de verdade é exercitado no teste de integração
// (pontuacao_candidatura_integration_test.go).

func TestCandidaturaRepository_ListRefsParaRanking(t *testing.T) {
	ctx := context.Background()
	vagaID := uuid.New()

	t.Run("aplica o filtro e devolve o CPF só com dígitos", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCandidaturaRepository(db)

		id := uuid.New()
		criada := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, regexp_replace(emp_candidaturas.cpf, '[^0-9]', '', 'g') AS cpf, created_at FROM "emp_candidaturas" WHERE id_vaga = $1`)).
			WithArgs(vagaID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "cpf", "created_at"}).AddRow(id, "12345678900", criada))

		refs, err := repo.ListRefsParaRanking(ctx, empregabilidade.CandidaturaFilter{VagaID: &vagaID})
		require.NoError(t, err)
		require.Equal(t, []RefCandidaturaRanking{{ID: id, CPF: "12345678900", CreatedAt: criada}}, refs)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro do banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCandidaturaRepository(db)

		mock.ExpectQuery(`SELECT id`).WillReturnError(assert.AnError)
		_, err := repo.ListRefsParaRanking(ctx, empregabilidade.CandidaturaFilter{VagaID: &vagaID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao listar candidaturas para o ranking")
	})
}

func TestCandidaturaRepository_ListByIDs(t *testing.T) {
	ctx := context.Background()

	t.Run("sem ids não consulta o banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		got, err := NewCandidaturaRepository(db).ListByIDs(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("devolve na ordem pedida e ignora id que não veio", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		a, b, sumiu := uuid.New(), uuid.New(), uuid.New()
		vagaID := uuid.New()
		// O banco devolve fora da ordem pedida.
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "emp_candidaturas" WHERE id IN ($1,$2,$3)`)).
			WithArgs(b, sumiu, a).
			WillReturnRows(sqlmock.NewRows([]string{"id", "cpf", "id_vaga"}).
				AddRow(a, "11111111111", vagaID).
				AddRow(b, "22222222222", vagaID))
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "emp_vagas"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))

		got, err := NewCandidaturaRepository(db).ListByIDs(ctx, []uuid.UUID{b, sumiu, a})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, b, got[0].ID)
		assert.Equal(t, a, got[1].ID)
	})

	t.Run("erro do banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "emp_candidaturas"`)).WillReturnError(assert.AnError)
		_, err := NewCandidaturaRepository(db).ListByIDs(ctx, []uuid.UUID{uuid.New()})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao listar candidaturas")
	})
}

// esperarRequisitos registra as quatro consultas de RequisitosPontuacao; falhaEm
// (1 a 4) faz a consulta dessa posição falhar e para ali.
func esperarRequisitos(mock sqlmock.Sqlmock, vagaID uuid.UUID, falhaEm int) {
	consultas := []struct {
		sql  string
		rows *sqlmock.Rows
	}{
		{`SELECT COALESCE(rc.descricao, '') AS regime, COALESCE(v.opcao_pcd, '') AS opcao_pcd FROM emp_vagas v`, sqlmock.NewRows([]string{"regime", "opcao_pcd"}).AddRow("CLT", "preferencial")},
		{`SELECT id_area_atuacao FROM emp_vagas_areas_atuacao WHERE id_vaga = $1`, sqlmock.NewRows([]string{"id_area_atuacao"}).AddRow(int64(10)).AddRow(int64(20))},
		{`SELECT id_area_atuacao, id_habilidade FROM emp_vagas_conhecimentos WHERE id_vaga = $1`, sqlmock.NewRows([]string{"id_area_atuacao", "id_habilidade"}).AddRow(int64(10), int64(1))},
		{`SELECT id_comportamento_atitudes FROM emp_vagas_comportamento_atitudes WHERE id_vaga = $1`, sqlmock.NewRows([]string{"id_comportamento_atitudes"}).AddRow(int64(100))},
	}
	for i, c := range consultas {
		q := mock.ExpectQuery(regexp.QuoteMeta(c.sql)).WithArgs(vagaID)
		if i+1 == falhaEm {
			q.WillReturnError(assert.AnError)
			return
		}
		q.WillReturnRows(c.rows)
	}
}

func TestCandidaturaRepository_RequisitosPontuacao(t *testing.T) {
	ctx := context.Background()
	vagaID := uuid.New()

	t.Run("lê regime, opção PcD, áreas, conhecimentos e comportamentos", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		esperarRequisitos(mock, vagaID, 0)

		req, err := NewCandidaturaRepository(db).RequisitosPontuacao(ctx, vagaID)
		require.NoError(t, err)
		assert.Equal(t, empregabilidade.RequisitosPontuacao{
			RegimeContratacao: "CLT",
			PreferencialPCD:   true,
			AreasAtuacao:      []int64{10, 20},
			Conhecimentos:     []empregabilidade.ConhecimentoArea{{IDAreaAtuacao: 10, IDHabilidade: 1}},
			Comportamentos:    []int64{100},
		}, req)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("vaga sem regime nem habilidades", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		mock.ExpectQuery(`SELECT COALESCE`).WillReturnRows(sqlmock.NewRows([]string{"regime", "opcao_pcd"}))
		mock.ExpectQuery(`emp_vagas_areas_atuacao`).WillReturnRows(sqlmock.NewRows([]string{"id_area_atuacao"}))
		mock.ExpectQuery(`emp_vagas_conhecimentos`).WillReturnRows(sqlmock.NewRows([]string{"id_area_atuacao", "id_habilidade"}))
		mock.ExpectQuery(`emp_vagas_comportamento_atitudes`).WillReturnRows(sqlmock.NewRows([]string{"id_comportamento_atitudes"}))

		req, err := NewCandidaturaRepository(db).RequisitosPontuacao(ctx, vagaID)
		require.NoError(t, err)
		assert.Empty(t, req.RegimeContratacao)
		assert.False(t, req.PreferencialPCD)
		assert.Empty(t, req.AreasAtuacao)
		assert.Empty(t, req.Conhecimentos)
		assert.Empty(t, req.Comportamentos)
	})

	for falha, msg := range map[int]string{
		1: "erro ao ler o regime da vaga",
		2: "erro ao ler as áreas de atuação da vaga",
		3: "erro ao ler os conhecimentos da vaga",
		4: "erro ao ler os comportamentos da vaga",
	} {
		t.Run(fmt.Sprintf("erro na consulta %d", falha), func(t *testing.T) {
			db, mock, cleanup := repository.SetupMockDB(t)
			defer cleanup()
			esperarRequisitos(mock, vagaID, falha)

			_, err := NewCandidaturaRepository(db).RequisitosPontuacao(ctx, vagaID)
			require.Error(t, err)
			assert.Contains(t, err.Error(), msg)
		})
	}
}

// esperarPerfis registra as seis consultas de um lote de PerfisPontuacao com os
// dados de um único CPF; falhaEm (1 a 6) faz a consulta dessa posição falhar.
func esperarPerfis(mock sqlmock.Sqlmock, cpf string, nascimento time.Time, falhaEm int) {
	consultas := []struct {
		sql  string
		rows *sqlmock.Rows
	}{
		{`FROM emp_curriculo_situacao_interesses si
		LEFT JOIN emp_situacoes_atual`, sqlmock.NewRows([]string{"cpf", "situacao", "disponibilidade"}).AddRow(cpf, "Desempregado(a)", "Imediato")},
		{`jsonb_array_elements_text`, sqlmock.NewRows([]string{"cpf", "descricao"}).AddRow(cpf, "CLT").AddRow(cpf, "PJ")},
		{`FROM citizen_snapshots`, sqlmock.NewRows([]string{"cpf", "genero", "data_nascimento", "pcd"}).AddRow(cpf, "Mulher cisgênero", nascimento, true)},
		{`FROM emp_curriculo_area_atuacao WHERE`, sqlmock.NewRows([]string{"cpf", "id_area_atuacao"}).AddRow(cpf, int64(10))},
		{`FROM emp_curriculo_area_atuacao_habilidade`, sqlmock.NewRows([]string{"cpf", "id_area_atuacao", "id_habilidade"}).AddRow(cpf, int64(10), int64(1))},
		{`FROM emp_curriculo_comportamento_atitudes`, sqlmock.NewRows([]string{"cpf", "id_comportamento_atitudes"}).AddRow(cpf, int64(100))},
	}
	for i, c := range consultas {
		q := mock.ExpectQuery(regexp.QuoteMeta(c.sql))
		if i+1 == falhaEm {
			q.WillReturnError(assert.AnError)
			return
		}
		q.WillReturnRows(c.rows)
	}
}

func TestCandidaturaRepository_PerfisPontuacao(t *testing.T) {
	ctx := context.Background()
	nascimento := time.Date(1981, 1, 10, 0, 0, 0, 0, time.UTC)

	t.Run("junta currículo e cadastro por CPF", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		esperarPerfis(mock, "11111111111", nascimento, 0)

		perfis, err := NewCandidaturaRepository(db).PerfisPontuacao(ctx, []string{"11111111111"})
		require.NoError(t, err)
		require.Len(t, perfis, 1)
		p := perfis["11111111111"]
		require.NotNil(t, p)
		area := int64(10)
		assert.Equal(t, empregabilidade.PerfilPontuacao{
			Situacao:          "Desempregado(a)",
			Disponibilidade:   "Imediato",
			VinculosDesejados: []string{"CLT", "PJ"},
			Genero:            "Mulher cisgênero",
			DataNascimento:    &nascimento,
			PCD:               true,
			IDAreaAtuacao:     &area,
			Conhecimentos:     []empregabilidade.ConhecimentoArea{{IDAreaAtuacao: 10, IDHabilidade: 1}},
			Comportamentos:    []int64{100},
		}, *p)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("sem CPFs não consulta o banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		perfis, err := NewCandidaturaRepository(db).PerfisPontuacao(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, perfis)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("divide CPFs em lotes", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		cpfs := make([]string, lotePontuacao+1)
		for i := range cpfs {
			cpfs[i] = fmt.Sprintf("%011d", i)
		}
		// Primeiro lote com lotePontuacao CPFs, segundo com o que sobra.
		esperarPerfis(mock, cpfs[0], nascimento, 0)
		esperarPerfis(mock, cpfs[lotePontuacao], nascimento, 0)

		perfis, err := NewCandidaturaRepository(db).PerfisPontuacao(ctx, cpfs)
		require.NoError(t, err)
		assert.Len(t, perfis, 2)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	for falha, msg := range map[int]string{
		1: "erro ao ler situação e interesses",
		2: "erro ao ler os vínculos desejados",
		3: "erro ao ler o cadastro dos candidatos",
		4: "erro ao ler a área de atuação",
		5: "erro ao ler os conhecimentos",
		6: "erro ao ler os comportamentos",
	} {
		t.Run(fmt.Sprintf("erro na consulta %d", falha), func(t *testing.T) {
			db, mock, cleanup := repository.SetupMockDB(t)
			defer cleanup()
			esperarPerfis(mock, "11111111111", nascimento, falha)

			_, err := NewCandidaturaRepository(db).PerfisPontuacao(ctx, []string{"11111111111"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), msg)
		})
	}
}
