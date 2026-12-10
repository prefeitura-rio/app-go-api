package repository

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/stretchr/testify/assert"
)

func TestInscricaoRepository_Create(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("create success", func(t *testing.T) {
		inscricao := &models.Inscricao{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
			Name:    "João Silva",
			Email:   "joao@example.com",
			Status:  models.StatusInscricaoPending,
		}

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(inscricao.ID))
		mock.ExpectCommit()

		err := repo.Create(ctx, inscricao)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("create error", func(t *testing.T) {
		inscricao := &models.Inscricao{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
		}

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "inscricoes"`)).
			WillReturnError(assert.AnError)
		mock.ExpectRollback()

		err := repo.Create(ctx, inscricao)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao criar inscrição")
	})
}

func TestInscricaoRepository_GetByID(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("get by id found", func(t *testing.T) {
		id := uuid.New()
		rows := sqlmock.NewRows([]string{"id", "curso_id", "cpf", "name", "email", "status"}).
			AddRow(id, 1, "12345678901", "João Silva", "joao@example.com", "pending")

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(rows)

		// Expect curso preload query
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "cursos"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))

		inscricao, err := repo.GetByID(ctx, id)
		assert.NoError(t, err)
		assert.NotNil(t, inscricao)
		assert.Equal(t, id, inscricao.ID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("get by id not found", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))

		inscricao, err := repo.GetByID(ctx, id)
		assert.NoError(t, err)
		assert.Nil(t, inscricao)
	})
}

func TestInscricaoRepository_UpdateStatus(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("update status success", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoApproved, "", "")
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("update status with reason", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoRejected, "Não atende requisitos", "")
		assert.NoError(t, err)
	})

	t.Run("update status not found", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoApproved, "", "")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "não encontrada")
	})

	t.Run("update status with admin notes", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoApproved, "", "Revisado pelo admin")
		assert.NoError(t, err)
	})

	t.Run("update status to concluded sets concluded_at", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoConcluded, "", "")
		assert.NoError(t, err)
	})

	t.Run("update status database error", func(t *testing.T) {
		id := uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnError(assert.AnError)
		mock.ExpectRollback()

		err := repo.UpdateStatus(ctx, id, models.StatusInscricaoApproved, "", "")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao atualizar status")
	})
}

func TestInscricaoRepository_GetByCursoID(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("list by curso with filters", func(t *testing.T) {
		cursoID := 1
		filter := map[string]interface{}{
			"status": models.StatusInscricaoPending,
		}

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(5))

		rows := sqlmock.NewRows([]string{"id", "curso_id", "cpf", "status"}).
			AddRow(uuid.New(), cursoID, "12345678901", models.StatusInscricaoPending).
			AddRow(uuid.New(), cursoID, "98765432109", models.StatusInscricaoPending)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(rows)

		inscricoes, total, err := repo.GetByCursoID(ctx, cursoID, filter, 10, 0)
		assert.NoError(t, err)
		assert.Equal(t, 5, total)
		assert.Len(t, inscricoes, 2)
	})

	t.Run("list by curso with search filter", func(t *testing.T) {
		cursoID := 1
		filter := map[string]interface{}{
			"search": "joão",
		}

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		rows := sqlmock.NewRows([]string{"id", "curso_id", "cpf", "name"}).
			AddRow(uuid.New(), cursoID, "12345678901", "João Silva")

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(rows)

		inscricoes, total, err := repo.GetByCursoID(ctx, cursoID, filter, 10, 0)
		assert.NoError(t, err)
		assert.Equal(t, 1, total)
		assert.Len(t, inscricoes, 1)
	})

	t.Run("list by curso no filters", func(t *testing.T) {
		cursoID := 1
		filter := map[string]interface{}{}

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(10))

		rows := sqlmock.NewRows([]string{"id", "curso_id", "cpf"}).
			AddRow(uuid.New(), cursoID, "12345678901")

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(rows)

		inscricoes, total, err := repo.GetByCursoID(ctx, cursoID, filter, 10, 0)
		assert.NoError(t, err)
		assert.Equal(t, 10, total)
		assert.Len(t, inscricoes, 1)
	})

	t.Run("list by curso database error", func(t *testing.T) {
		cursoID := 1
		filter := map[string]interface{}{}

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(10))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnError(assert.AnError)

		inscricoes, total, err := repo.GetByCursoID(ctx, cursoID, filter, 10, 0)
		assert.Error(t, err)
		assert.Nil(t, inscricoes)
		assert.Equal(t, 0, total)
		assert.Contains(t, err.Error(), "erro ao listar inscrições")
	})

	t.Run("list by curso with pagination", func(t *testing.T) {
		cursoID := 1
		filter := map[string]interface{}{}

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(50))

		rows := sqlmock.NewRows([]string{"id", "curso_id", "cpf"}).
			AddRow(uuid.New(), cursoID, "12345678901")

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inscricoes"`)).
			WillReturnRows(rows)

		inscricoes, total, err := repo.GetByCursoID(ctx, cursoID, filter, 10, 20)
		assert.NoError(t, err)
		assert.Equal(t, 50, total)
		assert.Len(t, inscricoes, 1)
	})
}

func TestInscricaoRepository_ExistsByCPFAndCurso(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("exists returns true", func(t *testing.T) {
		cpf := "12345678901"
		cursoID := 1

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		exists, err := repo.ExistsByCPFAndCurso(ctx, cpf, cursoID)
		assert.NoError(t, err)
		assert.True(t, exists)
	})

	t.Run("exists returns false", func(t *testing.T) {
		cpf := "12345678901"
		cursoID := 1

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		exists, err := repo.ExistsByCPFAndCurso(ctx, cpf, cursoID)
		assert.NoError(t, err)
		assert.False(t, exists)
	})

	t.Run("exists database error", func(t *testing.T) {
		cpf := "12345678901"
		cursoID := 1

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnError(assert.AnError)

		exists, err := repo.ExistsByCPFAndCurso(ctx, cpf, cursoID)
		assert.Error(t, err)
		assert.False(t, exists)
		assert.Contains(t, err.Error(), "erro ao verificar inscrição existente")
	})

	t.Run("exists multiple matches", func(t *testing.T) {
		cpf := "12345678901"
		cursoID := 1

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		exists, err := repo.ExistsByCPFAndCurso(ctx, cpf, cursoID)
		assert.NoError(t, err)
		assert.True(t, exists)
	})
}

func TestInscricaoRepository_UpdateCertificate(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("update certificate success", func(t *testing.T) {
		id := uuid.New()
		certURL := "https://example.com/cert.pdf"

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.UpdateCertificate(ctx, id, certURL)
		assert.NoError(t, err)
	})

	t.Run("update certificate not found", func(t *testing.T) {
		id := uuid.New()
		certURL := "https://example.com/cert.pdf"

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.UpdateCertificate(ctx, id, certURL)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "não encontrada")
	})
}

func TestInscricaoRepository_GetSummaryByCursoID(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("get summary", func(t *testing.T) {
		cursoID := 1

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "inscricoes"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(10))

		statusRows := sqlmock.NewRows([]string{"status", "count"}).
			AddRow("pending", 3).
			AddRow("approved", 5).
			AddRow("rejected", 2)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT status, count(*) as count FROM "inscricoes"`)).
			WillReturnRows(statusRows)

		summary, err := repo.GetSummaryByCursoID(ctx, cursoID)
		assert.NoError(t, err)
		assert.NotNil(t, summary)
		assert.Equal(t, 10, summary.Total)
		assert.Equal(t, 3, summary.Pending)
		assert.Equal(t, 5, summary.Approved)
		assert.Equal(t, 2, summary.Rejected)
	})
}

func TestInscricaoRepository_Update(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("update success", func(t *testing.T) {
		inscricao := &models.Inscricao{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
			Name:    "João Updated",
		}

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.Update(ctx, inscricao)
		assert.NoError(t, err)
	})

	t.Run("update not found", func(t *testing.T) {
		inscricao := &models.Inscricao{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
			Name:    "João Updated",
		}

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.Update(ctx, inscricao)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "não encontrada")
	})

	t.Run("update database error", func(t *testing.T) {
		inscricao := &models.Inscricao{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
			Name:    "João Updated",
		}

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "inscricoes"`)).
			WillReturnError(assert.AnError)
		mock.ExpectRollback()

		err := repo.Update(ctx, inscricao)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao atualizar inscrição")
	})
}

func TestInscricaoRepository_Delete(t *testing.T) {
	db, mock, cleanup := SetupMockDB(t)
	defer cleanup()

	repo := NewInscricaoRepository(db)
	ctx := context.Background()

	t.Run("delete success", func(t *testing.T) {
		id := uuid.New()

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		err := repo.Delete(ctx, id)
		assert.NoError(t, err)
	})

	t.Run("delete database error", func(t *testing.T) {
		id := uuid.New()

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "inscricoes"`)).
			WillReturnError(assert.AnError)
		mock.ExpectRollback()

		err := repo.Delete(ctx, id)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "erro ao excluir inscrição")
	})

	t.Run("delete no rows affected", func(t *testing.T) {
		id := uuid.New()

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "inscricoes"`)).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.Delete(ctx, id)
		assert.NoError(t, err)
	})
}

// A mudança de status em lote grava só as inscrições do curso informado: o ID de
// uma inscrição de outro curso fica de fora do UPDATE (DEV-1100).
func TestInscricaoRepository_UpdateMultipleStatus_ScopedToCourse(t *testing.T) {
	ctx := context.Background()

	t.Run("filtra por id e por curso_id", func(t *testing.T) {
		db, mock, cleanup := SetupMockDB(t)
		defer cleanup()
		repo := NewInscricaoRepository(db)

		ownID, foreignID := uuid.New(), uuid.New()
		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "inscricoes" SET .* WHERE id IN \(\$\d+,\$\d+\) AND curso_id = \$\d+`).
			WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), ownID, foreignID, 5).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		count, err := repo.UpdateMultipleStatus(ctx, 5, []uuid.UUID{ownID, foreignID}, models.StatusInscricaoApproved, "", "")

		assert.NoError(t, err)
		assert.Equal(t, 1, count, "o total é o das linhas que o UPDATE gravou")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("concluded registra concluded_at e segue preso ao curso", func(t *testing.T) {
		db, mock, cleanup := SetupMockDB(t)
		defer cleanup()
		repo := NewInscricaoRepository(db)

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "inscricoes" SET .*"concluded_at".* WHERE id IN \(\$\d+\) AND curso_id = \$\d+`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		count, err := repo.UpdateMultipleStatus(ctx, 5, []uuid.UUID{uuid.New()}, models.StatusInscricaoConcluded, "", "")

		assert.NoError(t, err)
		assert.Equal(t, 1, count)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("erro de banco", func(t *testing.T) {
		db, mock, cleanup := SetupMockDB(t)
		defer cleanup()
		repo := NewInscricaoRepository(db)

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "inscricoes"`).WillReturnError(assert.AnError)
		mock.ExpectRollback()

		count, err := repo.UpdateMultipleStatus(ctx, 5, []uuid.UUID{uuid.New()}, models.StatusInscricaoApproved, "", "")

		assert.Error(t, err)
		assert.Equal(t, 0, count)
	})
}
