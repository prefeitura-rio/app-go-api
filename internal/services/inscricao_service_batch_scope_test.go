package services_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

// A mudança de status em lote só vale para inscrições do curso do caminho
// (DEV-1100): o ID de uma inscrição de outro curso não é gravado nem gera e-mail.

func TestInscricaoService_UpdateMultipleStatus_PassesCourseToRepository(t *testing.T) {
	ids := []uuid.UUID{uuid.New(), uuid.New()}

	var mu sync.Mutex
	gotCursoID := 0
	var gotIDs []uuid.UUID
	repo := &MockInscricaoRepository{
		UpdateMultipleStatusFunc: func(_ context.Context, cursoID int, inscricaoIDs []uuid.UUID, _ models.StatusInscricao, _, _ string) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			gotCursoID = cursoID
			gotIDs = inscricaoIDs
			return len(inscricaoIDs), nil
		},
	}
	svc := services.NewInscricaoServiceWithInterface(repo, &MockCursoRepository{}, nil, nil, nil, &config.AppConfig{})

	count, err := svc.UpdateMultipleStatus(context.Background(), 7, ids, models.StatusInscricaoApproved, "", "")

	assert.NoError(t, err)
	assert.Equal(t, 2, count)
	assert.Equal(t, 7, gotCursoID, "o repositório tem de receber o curso do caminho")
	assert.Equal(t, ids, gotIDs)
}

func TestInscricaoService_UpdateMultipleStatus_RepositoryCountIsWhatWasUpdated(t *testing.T) {
	// O repositório ignora o ID que não é do curso: o total devolvido é só o que gravou.
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	repo := &MockInscricaoRepository{
		UpdateMultipleStatusFunc: func(context.Context, int, []uuid.UUID, models.StatusInscricao, string, string) (int, error) {
			return 1, nil
		},
	}
	svc := services.NewInscricaoServiceWithInterface(repo, &MockCursoRepository{}, nil, nil, nil, &config.AppConfig{})

	count, err := svc.UpdateMultipleStatus(context.Background(), 1, ids, models.StatusInscricaoRejected, "", "")

	assert.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestInscricaoService_UpdateMultipleStatus_NoEmailForEnrollmentOfAnotherCourse(t *testing.T) {
	ownID := uuid.New()
	foreignID := uuid.New()

	repo := &MockInscricaoRepository{
		GetByIDFunc: func(_ context.Context, id uuid.UUID) (*models.Inscricao, error) {
			cursoID := 1
			if id == foreignID {
				cursoID = 2
			}
			return &models.Inscricao{ID: id, CursoID: cursoID, Status: models.StatusInscricaoPending}, nil
		},
	}
	cursoRepo := &MockCursoRepository{
		GetByIDFunc: func(_ context.Context, id int) (*models.Curso, error) {
			return &models.Curso{ID: id, Titulo: "Curso"}, nil
		},
	}
	notifier := newMockEmailNotifier()
	svc := services.NewInscricaoServiceWithInterface(repo, cursoRepo, nil, nil, notifier, &config.AppConfig{})

	_, err := svc.UpdateMultipleStatus(context.Background(), 1, []uuid.UUID{ownID, foreignID}, models.StatusInscricaoApproved, "", "")

	assert.NoError(t, err)
	assert.True(t, notifier.waitForCall("enrollment.approved", 2*time.Second), "a inscrição do curso recebe o e-mail de aprovação")
	// Dá tempo de a goroutine terminar o lote antes de contar.
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, 1, notifier.callCount("enrollment.approved"), "a inscrição de outro curso não foi alterada e não pode receber e-mail")
}
