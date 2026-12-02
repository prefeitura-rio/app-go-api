package empregabilidade

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bancoCurriculosCountSQL = `SELECT COUNT(*) FROM emp_curriculos c LEFT JOIN citizen_snapshots cs ON cs.cpf = c.cpf`

var bancoCurriculosListCols = []string{"cpf", "data_inclusao", "nome", "nome_social", "escolaridade", "profissao"}

func TestCurriculoRepository_ListBancoCurriculos(t *testing.T) {
	ctx := context.Background()
	inclusao := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	t.Run("sem busca pagina pela inclusão mais recente", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(12))
		mock.ExpectQuery(`ORDER BY c\.created_at DESC, c\.cpf ASC LIMIT \$1 OFFSET \$2`).
			WithArgs(10, 10).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("11111111111", inclusao, "Ana Silva", nil, "Médio completo", "Redatora").
				AddRow("22222222222", inclusao, nil, nil, nil, nil))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{}, 2, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(12), total)
		require.Len(t, items, 2)
		assert.Equal(t, "11111111111", items[0].CPF)
		require.NotNil(t, items[0].Nome)
		assert.Equal(t, "Ana Silva", *items[0].Nome)
		require.NotNil(t, items[0].Profissao)
		assert.Equal(t, "Redatora", *items[0].Profissao)
		require.NotNil(t, items[0].Escolaridade)
		assert.Equal(t, "Médio completo", *items[0].Escolaridade)
		assert.True(t, inclusao.Equal(items[0].DataInclusao))
		assert.Nil(t, items[1].Nome)
		assert.Nil(t, items[1].Profissao)
		assert.Nil(t, items[1].Escolaridade)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	// O banco segue a regra das vagas: além de disponível, o currículo precisa
	// do mínimo para se candidatar (termos aceitos e situação atual, com o tempo
	// procurando emprego para quem está sem trabalho).
	t.Run("somente disponíveis exige o currículo mínimo", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+` WHERE c.disponivel_banco AND EXISTS (SELECT 1 FROM emp_termos_uso t WHERE t.cpf = c.cpf AND t.user_consent) AND EXISTS (SELECT 1 FROM emp_curriculo_situacao_interesses si LEFT JOIN emp_situacoes_atual sa ON sa.id = si.id_situacao WHERE si.cpf = c.cpf AND si.id_situacao IS NOT NULL AND (sa.descricao IS NULL OR sa.descricao NOT IN ($1,$2) OR btrim(COALESCE(si.tempo_procurando_emprego, '')) <> ''))`)).
			WithArgs("Desempregado(a)", "Buscando primeiro emprego").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{SomenteDisponiveis: true}, 1, 10)

		require.NoError(t, err)
		assert.Zero(t, total)
		assert.Empty(t, items)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("busca por nome ou nome social ignorando acento", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		where := ` WHERE (unaccent(cs.nome) ILIKE unaccent($1) OR unaccent(cs.nome_social) ILIKE unaccent($2))`
		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+where)).
			WithArgs("%ana%", "%ana%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(where+` ORDER BY c.created_at DESC, c.cpf ASC LIMIT $3 OFFSET $4`)).
			WithArgs("%ana%", "%ana%", 10, 0).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("11111111111", inclusao, "Ana Silva", nil, nil, nil))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{Search: "  ana "}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		assert.Len(t, items, 1)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("curingas do LIKE digitados valem ao pé da letra", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		where := ` WHERE (unaccent(cs.nome) ILIKE unaccent($1) OR unaccent(cs.nome_social) ILIKE unaccent($2))`
		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+where)).
			WithArgs(`%\%\_\\%`, `%\%\_\\%`).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{Search: `%_\`}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(0), total)
		assert.Empty(t, items)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("busca por CPF mascarado casa os dígitos gravados", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		where := ` WHERE (unaccent(cs.nome) ILIKE unaccent($1) OR unaccent(cs.nome_social) ILIKE unaccent($2) OR c.cpf LIKE $3)`
		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+where)).
			WithArgs("%100.000.000-01%", "%100.000.000-01%", "%10000000001%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(where+` ORDER BY c.created_at DESC, c.cpf ASC LIMIT $4 OFFSET $5`)).
			WithArgs("%100.000.000-01%", "%100.000.000-01%", "%10000000001%", 10, 0).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("10000000001", inclusao, "Ana Silva", nil, nil, nil))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{Search: " 100.000.000-01 "}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		require.Len(t, items, 1)
		assert.Equal(t, "10000000001", items[0].CPF)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("busca por trecho do CPF também casa o CPF", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		where := ` WHERE (unaccent(cs.nome) ILIKE unaccent($1) OR unaccent(cs.nome_social) ILIKE unaccent($2) OR c.cpf LIKE $3)`
		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+where)).
			WithArgs("%1000000%", "%1000000%", "%1000000%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(where+` ORDER BY c.created_at DESC, c.cpf ASC LIMIT $4 OFFSET $5`)).
			WithArgs("%1000000%", "%1000000%", "%1000000%", 10, 0).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("10000000001", inclusao, nil, nil, nil, nil))

		_, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{Search: "1000000"}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("busca só com letras não gera a condição de CPF", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		// O fechamento do parêntese logo após $2 e o LIMIT em $3 provam que não
		// entrou um terceiro argumento para o CPF.
		where := ` WHERE (unaccent(cs.nome) ILIKE unaccent($1) OR unaccent(cs.nome_social) ILIKE unaccent($2))`
		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL+where)).
			WithArgs("%ana%", "%ana%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(where+` ORDER BY c.created_at DESC, c.cpf ASC LIMIT $3 OFFSET $4`)).
			WithArgs("%ana%", "%ana%", 10, 0).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("11111111111", inclusao, "Ana Silva", nil, nil, nil))

		_, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{Search: "ana"}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("profissão vem do emprego atual ou da maior experiência", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(`FROM emp_curriculo_experiencias e WHERE e.cpf = c.cpf ORDER BY e.eh_trabalho_atual DESC, e.tempo_experiencia_meses DESC NULLS LAST, e.cargo ASC LIMIT 1`)).
			WillReturnRows(sqlmock.NewRows(bancoCurriculosListCols).
				AddRow("11111111111", inclusao, nil, nil, nil, "Redatora"))

		_, _, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{}, 1, 10)

		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("sem resultados não consulta a página", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		items, total, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(0), total)
		assert.NotNil(t, items)
		assert.Empty(t, items)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro na contagem", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL)).
			WillReturnError(sql.ErrConnDone)

		items, _, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{}, 1, 10)

		require.Error(t, err)
		assert.Nil(t, items)
		assert.Contains(t, err.Error(), "erro ao contar currículos")
	})

	t.Run("erro na listagem", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(bancoCurriculosCountSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
		mock.ExpectQuery(`ORDER BY c\.created_at DESC`).
			WillReturnError(sql.ErrConnDone)

		items, _, err := repo.ListBancoCurriculos(ctx, empregabilidade.BancoCurriculoFilter{}, 1, 10)

		require.Error(t, err)
		assert.Nil(t, items)
		assert.Contains(t, err.Error(), "erro ao listar currículos")
	})
}

func TestCurriculoRepository_RegistroDoCurriculo(t *testing.T) {
	ctx := context.Background()
	experiencia := func() *empregabilidade.CurriculoExperiencia {
		return &empregabilidade.CurriculoExperiencia{CPF: "11111111111", Cargo: "Redatora", Empresa: "BR Transportadora"}
	}

	t.Run("não sobrescreve a data de quem já está no banco", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "emp_curriculo_experiencias"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
		mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "emp_curriculos" ("cpf","created_at") VALUES ($1,$2) ON CONFLICT ("cpf") DO NOTHING`)).
			WithArgs("11111111111", sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		_, err := repo.CreateExperiencia(ctx, experiencia())

		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("falha ao registrar desfaz a escrita da seção", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "emp_curriculo_experiencias"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
		mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "emp_curriculos"`)).
			WillReturnError(sql.ErrConnDone)
		mock.ExpectRollback()

		id, err := repo.CreateExperiencia(ctx, experiencia())

		require.Error(t, err)
		assert.Equal(t, uuid.Nil, id)
		assert.Contains(t, err.Error(), "erro ao registrar currículo")
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestCurriculoRepository_GetCurriculoByCPF(t *testing.T) {
	ctx := context.Background()
	cpf := "11111111111"
	query := regexp.QuoteMeta(`SELECT * FROM "emp_curriculos" WHERE cpf = $1 ORDER BY "emp_curriculos"."cpf" LIMIT $2`)

	t.Run("encontrado", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)
		inclusao := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

		mock.ExpectQuery(query).
			WithArgs(cpf, 1).
			WillReturnRows(sqlmock.NewRows([]string{"cpf", "created_at"}).AddRow(cpf, inclusao))

		curriculo, err := repo.GetCurriculoByCPF(ctx, cpf)

		require.NoError(t, err)
		require.NotNil(t, curriculo)
		assert.Equal(t, cpf, curriculo.CPF)
		assert.True(t, inclusao.Equal(curriculo.CreatedAt))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("não encontrado", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(query).
			WithArgs(cpf, 1).
			WillReturnRows(sqlmock.NewRows([]string{"cpf", "created_at"}))

		curriculo, err := repo.GetCurriculoByCPF(ctx, cpf)

		require.NoError(t, err)
		assert.Nil(t, curriculo)
	})

	t.Run("erro", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(query).WillReturnError(sql.ErrConnDone)

		curriculo, err := repo.GetCurriculoByCPF(ctx, cpf)

		require.Error(t, err)
		assert.Nil(t, curriculo)
		assert.Contains(t, err.Error(), "erro ao buscar currículo")
	})
}

// A ficha e o histórico só servem quem a listagem mostra: currículo disponível
// e com o mínimo, pela mesma condição SQL da listagem com SomenteDisponiveis.
const curriculoDisponivelSQL = `SELECT EXISTS (SELECT 1 FROM emp_curriculos c WHERE c.cpf = $1 AND c.disponivel_banco AND ` +
	`EXISTS (SELECT 1 FROM emp_termos_uso t WHERE t.cpf = c.cpf AND t.user_consent) AND EXISTS (SELECT 1 FROM emp_curriculo_situacao_interesses si LEFT JOIN emp_situacoes_atual sa ON sa.id = si.id_situacao WHERE si.cpf = c.cpf AND si.id_situacao IS NOT NULL AND (sa.descricao IS NULL OR sa.descricao NOT IN ($2,$3) OR btrim(COALESCE(si.tempo_procurando_emprego, '')) <> '')))`

func TestCurriculoRepository_CurriculoDisponivelNoBanco(t *testing.T) {
	ctx := context.Background()
	cpf := "11111111111"

	for _, tc := range []struct {
		name string
		row  bool
	}{
		{"disponível com o mínimo", true},
		{"fora do banco ou sem o mínimo", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, cleanup := repository.SetupMockDB(t)
			defer cleanup()
			repo := NewCurriculoRepository(db)

			mock.ExpectQuery(regexp.QuoteMeta(curriculoDisponivelSQL)).
				WithArgs(cpf, "Desempregado(a)", "Buscando primeiro emprego").
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.row))

			disponivel, err := repo.CurriculoDisponivelNoBanco(ctx, cpf)

			require.NoError(t, err)
			assert.Equal(t, tc.row, disponivel)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}

	t.Run("erro", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(regexp.QuoteMeta(curriculoDisponivelSQL)).WillReturnError(sql.ErrConnDone)

		disponivel, err := repo.CurriculoDisponivelNoBanco(ctx, cpf)

		require.Error(t, err)
		assert.False(t, disponivel)
		assert.Contains(t, err.Error(), "erro ao verificar currículo no banco")
	})
}

// A data de atualização é o maior updated_at das sete seções do currículo, que o
// formulário reescreve a cada salvamento. O CPF vai uma vez por seção.
const ultimaAtualizacaoSQL = `SELECT MAX(atualizado) AT TIME ZONE 'America/Sao_Paulo' FROM ( ` +
	`SELECT MAX(updated_at) AS atualizado FROM emp_curriculo_formacoes WHERE cpf = $1 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_idiomas WHERE cpf = $2 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_cursos_complementares WHERE cpf = $3 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_experiencias WHERE cpf = $4 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_conquistas WHERE cpf = $5 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_situacao_interesses WHERE cpf = $6 ` +
	`UNION ALL SELECT MAX(updated_at) FROM emp_curriculo_perfil WHERE cpf = $7 ) secoes`

func TestCurriculoRepository_GetUltimaAtualizacao(t *testing.T) {
	ctx := context.Background()
	cpf := "11111111111"
	query := regexp.QuoteMeta(ultimaAtualizacaoSQL)
	cpfSeteVezes := []driver.Value{cpf, cpf, cpf, cpf, cpf, cpf, cpf}

	t.Run("currículo com seções", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)
		atualizacao := time.Date(2026, 9, 18, 14, 30, 0, 0, time.UTC)

		mock.ExpectQuery(query).
			WithArgs(cpfSeteVezes...).
			WillReturnRows(sqlmock.NewRows([]string{"timezone"}).AddRow(atualizacao))

		quando, err := repo.GetUltimaAtualizacao(ctx, cpf)

		require.NoError(t, err)
		require.NotNil(t, quando)
		assert.True(t, atualizacao.Equal(*quando))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("sem nenhuma seção devolve nulo", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(query).
			WithArgs(cpfSeteVezes...).
			WillReturnRows(sqlmock.NewRows([]string{"timezone"}).AddRow(nil))

		quando, err := repo.GetUltimaAtualizacao(ctx, cpf)

		require.NoError(t, err)
		assert.Nil(t, quando)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(query).WillReturnError(sql.ErrConnDone)

		quando, err := repo.GetUltimaAtualizacao(ctx, cpf)

		require.Error(t, err)
		assert.Nil(t, quando)
		assert.Contains(t, err.Error(), "erro ao buscar última atualização do currículo")
	})
}

// O histórico completo, com as vagas, é coberto pelo teste de integração; aqui
// ficam a busca pelos dois formatos de CPF e os atalhos sem banco de verdade.
func TestCurriculoRepository_ListCandidaturasByCPF(t *testing.T) {
	ctx := context.Background()
	countSQL := regexp.QuoteMeta(`SELECT count(*) FROM "emp_candidaturas" WHERE emp_candidaturas.cpf IN ($1,$2) AND "emp_candidaturas"."deleted_at" IS NULL`)

	t.Run("sem candidatura não busca as vagas", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(countSQL).
			WithArgs("11111111111", "111.111.111-11").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		historico, total, err := repo.ListCandidaturasByCPF(ctx, "11111111111", empregabilidade.BancoCurriculoCandidaturaFilter{}, 1, 10)

		require.NoError(t, err)
		assert.Equal(t, int64(0), total)
		assert.NotNil(t, historico)
		assert.Empty(t, historico)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("busca pelo título da vaga", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(`JOIN emp_vagas v ON v\.id = emp_candidaturas\.id_vaga WHERE emp_candidaturas\.cpf IN \(\$1,\$2\) AND unaccent\(v\.titulo\) ILIKE unaccent\(\$3\)`).
			WithArgs("11111111111", "111.111.111-11", `%100\%%`).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		_, _, err := repo.ListCandidaturasByCPF(ctx, "11111111111", empregabilidade.BancoCurriculoCandidaturaFilter{Search: " 100% "}, 1, 10)

		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro ao contar", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(countSQL).WillReturnError(sql.ErrConnDone)

		historico, _, err := repo.ListCandidaturasByCPF(ctx, "11111111111", empregabilidade.BancoCurriculoCandidaturaFilter{}, 1, 10)

		require.Error(t, err)
		assert.Nil(t, historico)
		assert.Contains(t, err.Error(), "erro ao contar candidaturas")
	})

	t.Run("erro ao listar", func(t *testing.T) {
		db, mock, cleanup := repository.SetupMockDB(t)
		defer cleanup()
		repo := NewCurriculoRepository(db)

		mock.ExpectQuery(countSQL).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
		mock.ExpectQuery(`ORDER BY emp_candidaturas\.created_at DESC, emp_candidaturas\.id ASC LIMIT \$3 OFFSET \$4`).
			WithArgs("11111111111", "111.111.111-11", 10, 10).
			WillReturnError(sql.ErrConnDone)

		historico, _, err := repo.ListCandidaturasByCPF(ctx, "11111111111", empregabilidade.BancoCurriculoCandidaturaFilter{}, 2, 10)

		require.Error(t, err)
		assert.Nil(t, historico)
		assert.Contains(t, err.Error(), "erro ao listar candidaturas")
	})
}
