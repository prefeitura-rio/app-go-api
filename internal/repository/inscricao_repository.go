package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/prefeitura-rio/app-go-api/internal/models"
)

type InscricaoRepository struct {
	db *gorm.DB
}

func NewInscricaoRepository(db *gorm.DB) *InscricaoRepository {
	return &InscricaoRepository{
		db: db,
	}
}

// txContextKey carries, in a context, the transaction opened by WithScheduleLock.
type txContextKey struct{}

// dbFromContext returns the transaction WithScheduleLock put in ctx, or db when
// there is none. Repository methods called inside WithScheduleLock must use it
// to run in the locked transaction.
func dbFromContext(ctx context.Context, db *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(txContextKey{}).(*gorm.DB); ok && tx != nil {
		return tx
	}
	return db
}

// scheduleLockKeyPrefix namespaces the advisory lock key of a turma, so it does
// not share keys with other advisory locks of the database.
const scheduleLockKeyPrefix = "inscricoes:schedule:"

// WithScheduleLock runs fn in a transaction that holds a lock on the turma
// (schedule) scheduleID until it commits or rolls back. Callers that count the
// turma's vacancies and then insert or move an enrollment into it are
// serialized, so each count sees the writes of the ones before it (DEV-199).
//
// The lock is a transaction-level advisory lock keyed by the schedule id, which
// covers both course_schedules and remote_schedules. The context passed to fn
// carries the transaction: Create, Update and the CursoRepository counts called
// with it run inside the locked transaction. An error returned by fn rolls the
// transaction back.
func (r *InscricaoRepository) WithScheduleLock(ctx context.Context, scheduleID uuid.UUID, fn func(ctx context.Context) error) error {
	return dbFromContext(ctx, r.db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", scheduleLockKeyPrefix+scheduleID.String()).Error; err != nil {
			return fmt.Errorf("erro ao bloquear turma para controle de vagas: %w", err)
		}
		return fn(context.WithValue(ctx, txContextKey{}, tx))
	})
}

func (r *InscricaoRepository) Create(ctx context.Context, inscricao *models.Inscricao) error {
	result := dbFromContext(ctx, r.db).WithContext(ctx).Create(inscricao)
	if result.Error != nil {
		return fmt.Errorf("erro ao criar inscrição: %w", result.Error)
	}
	return nil
}

func (r *InscricaoRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.Inscricao, error) {
	var inscricao models.Inscricao

	result := r.db.WithContext(ctx).
		Preload("Curso").
		First(&inscricao, "id = ?", id)

	if result.Error != nil {
		if result.Error == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("erro ao buscar inscrição por ID: %w", result.Error)
	}

	return &inscricao, nil
}

func (r *InscricaoRepository) GetByCursoID(ctx context.Context, cursoID int, filter map[string]interface{}, limit, offset int) ([]*models.Inscricao, int, error) {
	var inscricoes []*models.Inscricao
	var total int64

	// Base query for the course
	baseQuery := r.db.WithContext(ctx).Model(&models.Inscricao{}).Where("curso_id = ?", cursoID)

	// Apply filters
	for key, value := range filter {
		switch key {
		case "status":
			baseQuery = baseQuery.Where("status = ?", value)
		case "search":
			// Search in CPF, name, or email
			searchTerm := fmt.Sprintf("%%%s%%", value)
			baseQuery = baseQuery.Where("cpf ILIKE ? OR name ILIKE ? OR email ILIKE ?", searchTerm, searchTerm, searchTerm)
		}
	}

	// Count total records
	baseQuery.Count(&total)

	// Get paginated results
	result := baseQuery.
		Order("enrolled_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&inscricoes)

	if result.Error != nil {
		return nil, 0, fmt.Errorf("erro ao listar inscrições: %w", result.Error)
	}

	return inscricoes, int(total), nil
}

func (r *InscricaoRepository) UpdateStatus(ctx context.Context, inscricaoID uuid.UUID, status models.StatusInscricao, reason, adminNotes string) error {
	updates := map[string]interface{}{
		"status":     status,
		"updated_at": time.Now(),
	}

	if reason != "" {
		updates["reason"] = reason
	}

	if adminNotes != "" {
		updates["admin_notes"] = adminNotes
	}

	if status == models.StatusInscricaoConcluded {
		now := time.Now()
		updates["concluded_at"] = now
	}

	result := r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Where("id = ?", inscricaoID).
		Updates(updates)

	if result.Error != nil {
		return fmt.Errorf("erro ao atualizar status da inscrição: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return fmt.Errorf("inscrição não encontrada")
	}

	return nil
}

// UpdateMultipleStatus muda o status das inscrições inscricaoIDs que pertencem ao
// curso cursoID e devolve quantas gravou. O filtro por curso_id fica no próprio
// UPDATE, sem leitura antes, para que o ID de uma inscrição de outro curso seja
// ignorado (como um ID inexistente) e nunca alterado (DEV-1100).
func (r *InscricaoRepository) UpdateMultipleStatus(ctx context.Context, cursoID int, inscricaoIDs []uuid.UUID, status models.StatusInscricao, reason, adminNotes string) (int, error) {
	updates := map[string]interface{}{
		"status":     status,
		"updated_at": time.Now(),
	}

	if reason != "" {
		updates["reason"] = reason
	}

	if adminNotes != "" {
		updates["admin_notes"] = adminNotes
	}

	if status == models.StatusInscricaoConcluded {
		now := time.Now()
		updates["concluded_at"] = now
	}

	result := r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Where("id IN ? AND curso_id = ?", inscricaoIDs, cursoID).
		Updates(updates)

	if result.Error != nil {
		return 0, fmt.Errorf("erro ao atualizar status das inscrições: %w", result.Error)
	}

	return int(result.RowsAffected), nil
}

func (r *InscricaoRepository) GetSummaryByCursoID(ctx context.Context, cursoID int) (*models.EnrollmentSummary, error) {
	var summary models.EnrollmentSummary
	var total int64

	// Count total enrollments
	r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Where("curso_id = ?", cursoID).
		Count(&total)

	summary.Total = int(total)

	// Count by status
	var statusCounts []struct {
		Status string
		Count  int64
	}

	r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Select("status, count(*) as count").
		Where("curso_id = ?", cursoID).
		Group("status").
		Scan(&statusCounts)

	// Map counts to summary
	for _, sc := range statusCounts {
		switch models.StatusInscricao(sc.Status) {
		case models.StatusInscricaoPending:
			summary.Pending = int(sc.Count)
		case models.StatusInscricaoApproved:
			summary.Approved = int(sc.Count)
		case models.StatusInscricaoRejected:
			summary.Rejected = int(sc.Count)
		case models.StatusInscricaoCancelled:
			summary.Cancelled = int(sc.Count)
		case models.StatusInscricaoConcluded:
			summary.Concluded = int(sc.Count)
		}
	}

	return &summary, nil
}

func (r *InscricaoRepository) Delete(ctx context.Context, id uuid.UUID) error {
	result := r.db.WithContext(ctx).Delete(&models.Inscricao{}, "id = ?", id)
	if result.Error != nil {
		return fmt.Errorf("erro ao excluir inscrição: %w", result.Error)
	}
	return nil
}

func (r *InscricaoRepository) ExistsByCPFAndCurso(ctx context.Context, cpf string, cursoID int) (bool, error) {
	var count int64
	result := r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Where("cpf = ? AND curso_id = ?", cpf, cursoID).
		Count(&count)

	if result.Error != nil {
		return false, fmt.Errorf("erro ao verificar inscrição existente: %w", result.Error)
	}

	return count > 0, nil
}

func (r *InscricaoRepository) ListByCPF(ctx context.Context, cpf string, filter map[string]interface{}, offset, limit int) ([]*models.Inscricao, int, error) {
	var inscricoes []*models.Inscricao
	var total int64

	// Base query
	query := r.db.WithContext(ctx).Model(&models.Inscricao{}).Where("cpf = ?", cpf)

	// Apply additional filters
	for key, value := range filter {
		if key != "cpf" { // cpf already applied above
			query = query.Where(key+" = ?", value)
		}
	}

	// Count total
	countQuery := query
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("erro ao contar inscrições: %w", err)
	}

	// Get records with pagination and preload course data
	result := query.
		Preload("Curso").
		Preload("Curso.Instituicao").
		Offset(offset).
		Limit(limit).
		Order("enrolled_at DESC").
		Find(&inscricoes)

	if result.Error != nil {
		return nil, 0, fmt.Errorf("erro ao buscar inscrições por CPF: %w", result.Error)
	}

	return inscricoes, int(total), nil
}

func (r *InscricaoRepository) UpdateCertificate(ctx context.Context, inscricaoID uuid.UUID, certificateURL string) error {
	updates := map[string]interface{}{
		"certificate_url": certificateURL,
		"updated_at":      time.Now(),
	}

	result := r.db.WithContext(ctx).
		Model(&models.Inscricao{}).
		Where("id = ?", inscricaoID).
		Updates(updates)

	if result.Error != nil {
		return fmt.Errorf("erro ao atualizar certificado: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return fmt.Errorf("inscrição não encontrada")
	}

	return nil
}

// ListApprovedStartingBetween returns approved enrollments whose class starts within [start, end).
// It matches course_schedules, remote_schedules, enrolled_unit.schedules dates, or
// curso.data_inicio when schedule_id is nil and enrolled_unit has no schedule dates.
func (r *InscricaoRepository) ListApprovedStartingBetween(ctx context.Context, start, end time.Time) ([]*models.Inscricao, error) {
	var inscricoes []*models.Inscricao

	startDate := start.Format("2006-01-02")
	endDate := end.Format("2006-01-02")

	err := r.db.WithContext(ctx).
		Preload("Curso").
		Where("status = ?", models.StatusInscricaoApproved).
		Where(`(
			schedule_id IN (
				SELECT id FROM course_schedules
				WHERE class_start_date >= ? AND class_start_date < ?
			)
			OR schedule_id IN (
				SELECT id FROM remote_schedules
				WHERE class_start_date IS NOT NULL
				  AND class_start_date >= ? AND class_start_date < ?
			)
			OR (
				schedule_id IS NULL
				AND enrolled_unit IS NOT NULL
				AND EXISTS (
					SELECT 1
					FROM jsonb_array_elements(COALESCE(enrolled_unit->'schedules', '[]'::jsonb)) AS sched
					WHERE sched->>'class_start_date' ~ '^\d{4}-\d{2}-\d{2}'
					  AND LEFT(sched->>'class_start_date', 10)::date >= ?::date
					  AND LEFT(sched->>'class_start_date', 10)::date < ?::date
				)
			)
			OR (
				schedule_id IS NULL
				AND NOT EXISTS (
					SELECT 1
					FROM jsonb_array_elements(COALESCE(enrolled_unit->'schedules', '[]'::jsonb)) AS sched
					WHERE sched->>'class_start_date' ~ '^\d{4}-\d{2}-\d{2}'
				)
				AND curso_id IN (
					SELECT id FROM cursos
					WHERE data_inicio IS NOT NULL
					  AND data_inicio >= ? AND data_inicio < ?
				)
			)
		)`, start, end, start, end, startDate, endDate, start, end).
		Find(&inscricoes).Error

	if err != nil {
		return nil, fmt.Errorf("erro ao listar inscrições para lembrete de aula: %w", err)
	}

	return inscricoes, nil
}

func (r *InscricaoRepository) Update(ctx context.Context, inscricao *models.Inscricao) error {
	result := dbFromContext(ctx, r.db).WithContext(ctx).
		Model(inscricao).
		Where("id = ?", inscricao.ID).
		Updates(inscricao)

	if result.Error != nil {
		return fmt.Errorf("erro ao atualizar inscrição: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return fmt.Errorf("inscrição não encontrada")
	}

	return nil
}
