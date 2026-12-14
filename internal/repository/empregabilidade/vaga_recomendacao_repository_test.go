package empregabilidade

import (
	"context"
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

// Testes com sqlmock das leituras das vagas recomendadas: contam na cobertura
// do CI, que roda sem banco.

func TestVagaRepository_ListHabilidadesVagasAbertas(t *testing.T) {
	ctx := context.Background()

	t.Run("junta áreas, conhecimentos e comportamentos de cada vaga aberta", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewVagaRepository(db)

		recente, antiga := uuid.New(), uuid.New()
		criadaRecente := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
		criadaAntiga := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT v.id, v.created_at FROM emp_vagas v WHERE v.status = $1 AND (v.data_limite IS NULL OR v.data_limite > NOW()) AND v.deleted_at IS NULL ORDER BY v.created_at DESC`)).
			WithArgs(string(empregabilidade.StatusVagaPublicadoAtivo)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).
				AddRow(recente, criadaRecente).
				AddRow(antiga, criadaAntiga))

		// "Sem área definida" não conta como área (pergunta 6 à PM).
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT va.id_vaga, va.id_area_atuacao FROM emp_vagas_areas_atuacao va JOIN emp_vagas v ON v.id = va.id_vaga JOIN emp_areas_atuacao a ON a.id = va.id_area_atuacao WHERE v.status = $1 AND (v.data_limite IS NULL OR v.data_limite > NOW()) AND v.deleted_at IS NULL AND lower(btrim(a.nome)) NOT IN ($2,$3)`)).
			WithArgs(string(empregabilidade.StatusVagaPublicadoAtivo), "sem área definida", "sem area definida").
			WillReturnRows(sqlmock.NewRows([]string{"id_vaga", "id_area_atuacao"}).
				AddRow(recente, int64(11)).
				AddRow(recente, int64(12)))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT vc.id_vaga, vc.id_area_atuacao, vc.id_habilidade FROM emp_vagas_conhecimentos vc JOIN emp_vagas v ON v.id = vc.id_vaga JOIN emp_areas_atuacao a ON a.id = vc.id_area_atuacao WHERE v.status = $1 AND (v.data_limite IS NULL OR v.data_limite > NOW()) AND v.deleted_at IS NULL AND lower(btrim(a.nome)) NOT IN ($2,$3)`)).
			WithArgs(string(empregabilidade.StatusVagaPublicadoAtivo), "sem área definida", "sem area definida").
			WillReturnRows(sqlmock.NewRows([]string{"id_vaga", "id_area_atuacao", "id_habilidade"}).
				AddRow(recente, int64(11), int64(101)))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT vca.id_vaga, vca.id_comportamento_atitudes FROM emp_vagas_comportamento_atitudes vca JOIN emp_vagas v ON v.id = vca.id_vaga WHERE v.status = $1 AND (v.data_limite IS NULL OR v.data_limite > NOW()) AND v.deleted_at IS NULL`)).
			WithArgs(string(empregabilidade.StatusVagaPublicadoAtivo)).
			WillReturnRows(sqlmock.NewRows([]string{"id_vaga", "id_comportamento_atitudes"}).
				AddRow(recente, int64(201)).
				AddRow(antiga, int64(202)))

		got, err := repo.ListHabilidadesVagasAbertas(ctx)
		require.NoError(t, err)
		require.Equal(t, []empregabilidade.VagaAbertaHabilidades{
			{
				ID:        recente,
				CreatedAt: criadaRecente,
				Requisitos: empregabilidade.RequisitosPontuacao{
					AreasAtuacao:   []int64{11, 12},
					Conhecimentos:  []empregabilidade.ConhecimentoArea{{IDAreaAtuacao: 11, IDHabilidade: 101}},
					Comportamentos: []int64{201},
				},
			},
			{
				ID:         antiga,
				CreatedAt:  criadaAntiga,
				Requisitos: empregabilidade.RequisitosPontuacao{Comportamentos: []int64{202}},
			},
		}, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("sem vagas abertas não lê as habilidades", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		mock.ExpectQuery(`SELECT v.id, v.created_at FROM emp_vagas v`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}))

		got, err := NewVagaRepository(db).ListHabilidadesVagasAbertas(ctx)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro do banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		mock.ExpectQuery(`SELECT v.id`).WillReturnError(assert.AnError)
		_, err := NewVagaRepository(db).ListHabilidadesVagasAbertas(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao listar as vagas abertas")
	})
}

func TestVagaRepository_ListPublicByIDs(t *testing.T) {
	ctx := context.Background()

	t.Run("sem ids não consulta o banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		got, err := NewVagaRepository(db).ListPublicByIDs(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("devolve na ordem pedida e ignora id que não veio", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		a, b, sumiu := uuid.New(), uuid.New(), uuid.New()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "emp_vagas" WHERE id IN ($1,$2,$3)`)).
			WithArgs(b, sumiu, a).
			WillReturnRows(sqlmock.NewRows([]string{"id", "titulo"}).
				AddRow(a, "Vaga A").
				AddRow(b, "Vaga B"))

		got, err := NewVagaRepository(db).ListPublicByIDs(ctx, []uuid.UUID{b, sumiu, a})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, b, got[0].ID)
		assert.Equal(t, a, got[1].ID)
	})
}

func TestCandidaturaRepository_ListVagaIDsCandidatadas(t *testing.T) {
	ctx := context.Background()

	t.Run("compara o CPF só com dígitos", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		vaga := uuid.New()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT DISTINCT "id_vaga" FROM "emp_candidaturas" WHERE regexp_replace(emp_candidaturas.cpf, '[^0-9]', '', 'g') = $1`)).
			WithArgs("12345678900").
			WillReturnRows(sqlmock.NewRows([]string{"id_vaga"}).AddRow(vaga))

		got, err := NewCandidaturaRepository(db).ListVagaIDsCandidatadas(ctx, "12345678900")
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{vaga}, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro do banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()

		mock.ExpectQuery(`SELECT DISTINCT`).WillReturnError(assert.AnError)
		_, err := NewCandidaturaRepository(db).ListVagaIDsCandidatadas(ctx, "12345678900")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao listar as vagas em que o candidato se candidatou")
	})
}
