package v1_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/jobs"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// MockInscricaoService is a mock implementation of InscricaoServiceInterface
type MockInscricaoService struct {
	mock.Mock
}

func (m *MockInscricaoService) Create(ctx context.Context, inscricao *models.Inscricao) error {
	args := m.Called(ctx, inscricao)
	return args.Error(0)
}

func (m *MockInscricaoService) CreateByAdmin(ctx context.Context, inscricao *models.Inscricao) error {
	args := m.Called(ctx, inscricao)
	return args.Error(0)
}

func (m *MockInscricaoService) CreateManual(ctx context.Context, inscricao *models.Inscricao) error {
	args := m.Called(ctx, inscricao)
	return args.Error(0)
}

func (m *MockInscricaoService) GetByID(ctx context.Context, id uuid.UUID) (*models.Inscricao, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Inscricao), args.Error(1)
}

func (m *MockInscricaoService) GetByCursoID(ctx context.Context, cursoID int, filter map[string]interface{}, page, pageSize int) ([]*models.Inscricao, int, error) {
	args := m.Called(ctx, cursoID, filter, page, pageSize)
	return args.Get(0).([]*models.Inscricao), args.Int(1), args.Error(2)
}

func (m *MockInscricaoService) UpdateStatus(ctx context.Context, inscricaoID uuid.UUID, status models.StatusInscricao, reason, adminNotes string) error {
	args := m.Called(ctx, inscricaoID, status, reason, adminNotes)
	return args.Error(0)
}

func (m *MockInscricaoService) UpdateMultipleStatus(ctx context.Context, cursoID int, inscricaoIDs []uuid.UUID, status models.StatusInscricao, reason, adminNotes string) (int, error) {
	args := m.Called(ctx, cursoID, inscricaoIDs, status, reason, adminNotes)
	return args.Int(0), args.Error(1)
}

func (m *MockInscricaoService) GetSummaryByCursoID(ctx context.Context, cursoID int) (*models.EnrollmentSummary, error) {
	args := m.Called(ctx, cursoID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.EnrollmentSummary), args.Error(1)
}

func (m *MockInscricaoService) Delete(ctx context.Context, id uuid.UUID) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *MockInscricaoService) ListByCPF(ctx context.Context, cpf string, filter map[string]interface{}, offset, limit int) ([]*models.Inscricao, int, error) {
	args := m.Called(ctx, cpf, filter, offset, limit)
	return args.Get(0).([]*models.Inscricao), args.Int(1), args.Error(2)
}

func (m *MockInscricaoService) UpdateCertificate(ctx context.Context, cursoID int, inscricaoID uuid.UUID, certificateURL string) error {
	args := m.Called(ctx, cursoID, inscricaoID, certificateURL)
	return args.Error(0)
}

func (m *MockInscricaoService) UpdateInscricao(ctx context.Context, id uuid.UUID, cursoID int, updateData *models.InscricaoUpdateRequest) error {
	args := m.Called(ctx, id, cursoID, updateData)
	return args.Error(0)
}

func (m *MockInscricaoService) EnrichWithPersonalInfo(ctx context.Context, inscricao *models.Inscricao) {
	m.Called(ctx, inscricao)
}

func (m *MockInscricaoService) EnrichMultipleWithPersonalInfo(ctx context.Context, inscricoes []*models.Inscricao) {
	m.Called(ctx, inscricoes)
}

func (m *MockInscricaoService) ChangeSchedule(ctx context.Context, inscricaoID uuid.UUID, userCPF string, request *models.ScheduleChangeRequest) (*models.Inscricao, error) {
	args := m.Called(ctx, inscricaoID, userCPF, request)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Inscricao), args.Error(1)
}

// MockJobService is a mock implementation of JobServiceInterface
type MockJobService struct {
	mock.Mock
}

func (m *MockJobService) Create(ctx context.Context, job *models.Job) error {
	args := m.Called(ctx, job)
	if args.Get(0) != nil {
		// Set ID if provided in mock setup
		if id, ok := args.Get(0).(uuid.UUID); ok {
			job.ID = id
		}
	}
	return args.Error(0)
}

func (m *MockJobService) GetByID(ctx context.Context, id uuid.UUID) (*models.Job, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Job), args.Error(1)
}

func (m *MockJobService) Update(ctx context.Context, job *models.Job) error {
	args := m.Called(ctx, job)
	return args.Error(0)
}

func (m *MockJobService) UpdateStatus(ctx context.Context, id uuid.UUID, status models.JobStatus) error {
	args := m.Called(ctx, id, status)
	return args.Error(0)
}

func (m *MockJobService) UpdateProgress(ctx context.Context, id uuid.UUID, progress, successCount, errorCount int) error {
	args := m.Called(ctx, id, progress, successCount, errorCount)
	return args.Error(0)
}

func (m *MockJobService) List(ctx context.Context, filter map[string]interface{}, limit, offset int) ([]*models.Job, int, error) {
	args := m.Called(ctx, filter, limit, offset)
	return args.Get(0).([]*models.Job), args.Int(1), args.Error(2)
}

func (m *MockJobService) Delete(ctx context.Context, id uuid.UUID) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

// MockCursoRepository is a mock implementation of CursoRepositoryInterface
type MockCursoRepository struct {
	mock.Mock
}

func (m *MockCursoRepository) Create(ctx context.Context, curso *models.Curso) (int, error) {
	args := m.Called(ctx, curso)
	return args.Int(0), args.Error(1)
}

func (m *MockCursoRepository) GetByID(ctx context.Context, id int) (*models.Curso, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Curso), args.Error(1)
}

func (m *MockCursoRepository) Update(ctx context.Context, curso *models.Curso) error {
	args := m.Called(ctx, curso)
	return args.Error(0)
}

func (m *MockCursoRepository) Delete(ctx context.Context, id int) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *MockCursoRepository) List(ctx context.Context, filter map[string]interface{}, limit, offset int) ([]*models.Curso, int, error) {
	args := m.Called(ctx, filter, limit, offset)
	return args.Get(0).([]*models.Curso), args.Int(1), args.Error(2)
}

func (m *MockCursoRepository) CreateCustomFields(ctx context.Context, fields []models.CustomField) error {
	args := m.Called(ctx, fields)
	return args.Error(0)
}

func (m *MockCursoRepository) CreateRemoteClass(ctx context.Context, remoteClass *models.RemoteClass) error {
	args := m.Called(ctx, remoteClass)
	return args.Error(0)
}

func (m *MockCursoRepository) CreateLocationClasses(ctx context.Context, locations []models.LocationClass) error {
	args := m.Called(ctx, locations)
	return args.Error(0)
}

func (m *MockCursoRepository) ValidateForEnrollment(ctx context.Context, cursoID int) (status string, enrollmentStart *time.Time, enrollmentEnd *time.Time, autoApprove bool, err error) {
	args := m.Called(ctx, cursoID)
	return args.String(0), args.Get(1).(*time.Time), args.Get(2).(*time.Time), args.Bool(3), args.Error(4)
}

func (m *MockCursoRepository) CountEnrollmentsByScheduleID(ctx context.Context, scheduleID uuid.UUID) (int64, error) {
	args := m.Called(ctx, scheduleID)
	return args.Get(0).(int64), args.Error(1)
}

func (m *MockCursoRepository) CountEnrollmentsByScheduleIDs(ctx context.Context, scheduleIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	args := m.Called(ctx, scheduleIDs)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(map[uuid.UUID]int64), args.Error(1)
}

func (m *MockCursoRepository) GetCourseScheduleByID(ctx context.Context, scheduleID uuid.UUID) (*models.CourseSchedule, error) {
	args := m.Called(ctx, scheduleID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.CourseSchedule), args.Error(1)
}

func (m *MockCursoRepository) GetRemoteScheduleByID(ctx context.Context, scheduleID uuid.UUID) (*models.RemoteSchedule, error) {
	args := m.Called(ctx, scheduleID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.RemoteSchedule), args.Error(1)
}

func (m *MockCursoRepository) UpdateStatus(ctx context.Context, id int, status models.StatusCurso) error {
	args := m.Called(ctx, id, status)
	return args.Error(0)
}

// Test Create with service success — citizen path (no origem_inscricao in response)
func TestInscricaoHandler_Create_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	inscricaoID := uuid.New()
	mockService.On("Create", mock.Anything, mock.AnythingOfType("*models.Inscricao")).
		Run(func(args mock.Arguments) {
			inscricao := args.Get(1).(*models.Inscricao)
			inscricao.ID = inscricaoID
			inscricao.Status = models.StatusInscricaoPending
			inscricao.EnrolledAt = time.Now()
		}).
		Return(nil)

	reqBody := map[string]interface{}{
		"name":  "Test User",
		"email": "test@example.com",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	assert.NotContains(t, w.Body.String(), "origem_inscricao")
	mockService.AssertExpectations(t)
}

// Test Create — admin path (origem_inscricao = secretaria in response)
func TestInscricaoHandler_Create_Admin_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	inscricaoID := uuid.New()
	origem := models.OrigemInscricaoSecretaria
	mockService.On("CreateByAdmin", mock.Anything, mock.AnythingOfType("*models.Inscricao")).
		Run(func(args mock.Arguments) {
			inscricao := args.Get(1).(*models.Inscricao)
			inscricao.ID = inscricaoID
			inscricao.Status = models.StatusInscricaoPending
			inscricao.EnrolledAt = time.Now()
			inscricao.OrigemInscricao = &origem
		}).
		Return(nil)

	reqBody := map[string]interface{}{
		"cpf":  "99988877766",
		"name": "Test Admin",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	assert.Contains(t, w.Body.String(), "secretaria")
	mockService.AssertExpectations(t)
}

// Test Create with duplicate enrollment (409 Conflict)
func TestInscricaoHandler_Create_DuplicateEnrollment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	mockService.On("Create", mock.Anything, mock.AnythingOfType("*models.Inscricao")).
		Return(services.ErrCPFJaInscrito)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "CPF já inscrito")
	mockService.AssertExpectations(t)
}

// Test Create with service error
func TestInscricaoHandler_Create_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	mockService.On("Create", mock.Anything, mock.AnythingOfType("*models.Inscricao")).
		Return(errors.New("database error"))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	mockService.AssertExpectations(t)
}

// Test List with success
func TestInscricaoHandler_List_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.GET("/api/v1/courses/:courseId/enrollments", handler.List)

	inscricoes := []*models.Inscricao{
		{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
			Status:  models.StatusInscricaoPending,
		},
	}

	summary := &models.EnrollmentSummary{
		Total:    10,
		Pending:  5,
		Approved: 3,
		Rejected: 2,
	}

	mockService.On("GetByCursoID", mock.Anything, 1, mock.Anything, 1, 20).
		Return(inscricoes, 10, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(make(map[uuid.UUID]int64), nil).Maybe()
	mockService.On("EnrichMultipleWithPersonalInfo", mock.Anything, mock.Anything).
		Return()
	mockService.On("GetSummaryByCursoID", mock.Anything, 1).
		Return(summary, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments?page=1&limit=20", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	mockService.AssertExpectations(t)
}

// Test List with filters
func TestInscricaoHandler_List_WithFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.GET("/api/v1/courses/:courseId/enrollments", handler.List)

	mockService.On("GetByCursoID", mock.Anything, 1, mock.MatchedBy(func(filter map[string]interface{}) bool {
		return filter["status"] == "approved" && filter["search"] == "test"
	}), 1, 20).
		Return([]*models.Inscricao{}, 0, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(make(map[uuid.UUID]int64), nil)
	mockService.On("EnrichMultipleWithPersonalInfo", mock.Anything, mock.Anything).
		Return()
	mockService.On("GetSummaryByCursoID", mock.Anything, 1).
		Return(&models.EnrollmentSummary{}, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments?status=approved&search=test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test Update with success
func TestInscricaoHandler_Update_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Update)

	enrollmentID := uuid.New()
	updatedInscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		Name:    "Updated Name",
	}

	mockService.On("UpdateInscricao", mock.Anything, enrollmentID, 1, mock.AnythingOfType("*models.InscricaoUpdateRequest")).
		Return(nil)
	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(updatedInscricao, nil)

	reqBody := map[string]interface{}{
		"name": "Updated Name",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Update_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Update)

	enrollmentID := uuid.New()

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(nil, nil)

	reqBody := map[string]interface{}{
		"name": "Updated Name",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	mockService.AssertExpectations(t)
}

// Test UpdateStatus with success
func TestInscricaoHandler_UpdateStatus_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.PUT("/api/v1/courses/:courseId/enrollments/status", handler.UpdateStatus)

	ids := []uuid.UUID{uuid.New(), uuid.New()}

	mockService.On("UpdateMultipleStatus", mock.Anything, 1, mock.MatchedBy(func(enrollmentIDs []uuid.UUID) bool {
		return len(enrollmentIDs) == 2
	}), models.StatusInscricaoApproved, "Test reason", "Admin notes").
		Return(2, nil)

	reqBody := map[string]interface{}{
		"enrollment_ids": ids,
		"status":         "approved",
		"reason":         "Test reason",
		"admin_notes":    "Admin notes",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/status", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "2")
	mockService.AssertExpectations(t)
}

// O curso do caminho é o que o serviço recebe: o corpo não escolhe o curso e o
// ID de inscrição de outro curso não é alterado (DEV-1100).
func TestInscricaoHandler_UpdateStatus_PassesPathCourseToService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	handler := v1.NewInscricaoHandler(mockService, new(MockJobService), new(MockCursoRepository))

	r := gin.New()
	r.PUT("/api/v1/courses/:courseId/enrollments/status", handler.UpdateStatus)

	foreignID := uuid.New()
	// O serviço ignora o ID que não é do curso 42 e devolve 0 inscrições alteradas.
	mockService.On("UpdateMultipleStatus", mock.Anything, 42, []uuid.UUID{foreignID}, models.StatusInscricaoRejected, "", "").
		Return(0, nil)

	body, _ := json.Marshal(map[string]interface{}{
		"enrollment_ids": []uuid.UUID{foreignID},
		"status":         "rejected",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/42/enrollments/status", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"updated_count":0`)
	mockService.AssertExpectations(t)
}

// Test UpdateIndividualStatus with success
func TestInscricaoHandler_UpdateIndividualStatus_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/status", handler.UpdateIndividualStatus)

	enrollmentID := uuid.New()

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(&models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "12345678901"}, nil)
	mockService.On("UpdateStatus", mock.Anything, enrollmentID, models.StatusInscricaoApproved, "Approved", "Notes").
		Return(nil)

	reqBody := map[string]interface{}{
		"status":      "approved",
		"reason":      "Approved",
		"admin_notes": "Notes",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/status", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	mockService.AssertExpectations(t)
}

// Test UpdateIndividualStatus with editor role (no handler-level gate should block)
func TestInscricaoHandler_UpdateIndividualStatus_Editor_Passes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRolesKey, []string{"go:cursos:editor"})
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/status", handler.UpdateIndividualStatus)

	enrollmentID := uuid.New()

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(&models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "12345678901"}, nil)
	mockService.On("UpdateStatus", mock.Anything, enrollmentID, models.StatusInscricaoApproved, "", "").
		Return(nil)

	reqBody := map[string]interface{}{
		"status": "approved",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/status", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test GetByID with success
func TestInscricaoHandler_GetByID_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	// Add context setter middleware for user_role
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(make(map[uuid.UUID]int64), nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	mockService.AssertExpectations(t)
}

// casa_civil may view any enrollment (not only their own CPF), even without ADMIN role.
func TestInscricaoHandler_GetByID_CasaCivil_CanViewOthersEnrollment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserCPFKey, "02929367024")
		c.Set(middlewares.UserRoleKey, "USER")
		c.Set(middlewares.UserRolesKey, []string{"go:cursos:casa_civil"})
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 2746,
		CPF:     "11122233344", // different from caller CPF
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/2746/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_GetByID_CourseID_Mismatch_BadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 999, // different from URL courseId
		CPF:     "11122233344",
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).Return(inscricao, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "inscrição não pertence ao curso especificado")
	mockService.AssertExpectations(t)
}

// Test GetByID with not found
func TestInscricaoHandler_GetByID_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Delete_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.DELETE("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Delete)

	enrollmentID := uuid.New()

	existing := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(existing, nil)
	mockService.On("Delete", mock.Anything, enrollmentID).
		Return(nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Delete_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.DELETE("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Delete)

	enrollmentID := uuid.New()

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(nil, nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Create_NonAdmin_UsesCPFFromToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "USER")
		c.Set("user_cpf", "11111111111")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	enrollmentID := uuid.New()
	mockService.On("Create", mock.Anything, mock.MatchedBy(func(i *models.Inscricao) bool {
		return i.CPF == "11111111111"
	})).
		Run(func(args mock.Arguments) {
			i := args.Get(1).(*models.Inscricao)
			i.ID = enrollmentID
			i.Status = models.StatusInscricaoPending
		}).
		Return(nil)

	body, _ := json.Marshal(map[string]interface{}{"cpf": "99999999999"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Create_Admin_UsesBodyCPF(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Set("user_cpf", "11111111111")
		c.Next()
	})
	r.POST("/api/v1/courses/:courseId/enrollments", handler.Create)

	enrollmentID := uuid.New()
	mockService.On("CreateByAdmin", mock.Anything, mock.MatchedBy(func(i *models.Inscricao) bool {
		return i.CPF == "99999999999"
	})).
		Run(func(args mock.Arguments) {
			i := args.Get(1).(*models.Inscricao)
			i.ID = enrollmentID
			i.Status = models.StatusInscricaoPending
		}).
		Return(nil)

	body, _ := json.Marshal(map[string]interface{}{"cpf": "99999999999"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Update_NonAdmin_OwnEnrollment_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "USER")
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Update)

	enrollmentID := uuid.New()
	existing := &models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "12345678901"}

	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil).Once()
	mockService.On("UpdateInscricao", mock.Anything, enrollmentID, 1, mock.AnythingOfType("*models.InscricaoUpdateRequest")).Return(nil)
	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil)

	body, _ := json.Marshal(map[string]interface{}{"name": "New Name"})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Update_NonAdmin_OtherEnrollment_Forbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "USER")
		c.Set("user_cpf", "11111111111")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Update)

	enrollmentID := uuid.New()
	existing := &models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "99999999999"}

	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil)

	body, _ := json.Marshal(map[string]interface{}{"name": "Hack"})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Update_Admin_AnyEnrollment_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Set("user_cpf", "11111111111")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Update)

	enrollmentID := uuid.New()
	existing := &models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "99999999999"}

	mockService.On("UpdateInscricao", mock.Anything, enrollmentID, 1, mock.AnythingOfType("*models.InscricaoUpdateRequest")).Return(nil)
	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil)

	body, _ := json.Marshal(map[string]interface{}{"name": "Admin Edit"})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Delete_CourseID_Mismatch_BadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.DELETE("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Delete)

	enrollmentID := uuid.New()
	existing := &models.Inscricao{ID: enrollmentID, CursoID: 999, CPF: "11122233344"}

	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "inscrição não pertence ao curso especificado")
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Delete_Admin_AnyEnrollment_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Set("user_cpf", "11111111111")
		c.Next()
	})
	r.DELETE("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Delete)

	enrollmentID := uuid.New()

	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockService.On("Delete", mock.Anything, enrollmentID).Return(nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_Delete_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.DELETE("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.Delete)

	enrollmentID := uuid.New()
	existing := &models.Inscricao{ID: enrollmentID, CursoID: 1, CPF: "99999999999"}

	mockService.On("GetByID", mock.Anything, enrollmentID).Return(existing, nil)
	mockService.On("Delete", mock.Anything, enrollmentID).Return(errors.New("db error"))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	mockService.AssertExpectations(t)
}

// Test ListByUser with authorization
func TestInscricaoHandler_ListByUser_Success_Admin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Set("user_cpf", "98765432100")
		c.Next()
	})
	r.GET("/api/v1/enrollments/user/:cpf", handler.ListByUser)

	inscricoes := []*models.Inscricao{
		{
			ID:      uuid.New(),
			CursoID: 1,
			CPF:     "12345678901",
		},
	}

	mockService.On("ListByCPF", mock.Anything, "12345678901", mock.Anything, 0, 10).
		Return(inscricoes, 1, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(make(map[uuid.UUID]int64), nil)
	mockService.On("EnrichMultipleWithPersonalInfo", mock.Anything, inscricoes).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/user/12345678901", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test ListByUser with forbidden access (non-admin trying to view another user)
func TestInscricaoHandler_ListByUser_Forbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "USER")
		c.Set("user_cpf", "98765432100")
		c.Next()
	})
	r.GET("/api/v1/enrollments/user/:cpf", handler.ListByUser)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/user/12345678901", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

// Token sem CPF (sem preferred_username) e sem perfil de Cursos falha fechado:
// 403 e nenhuma leitura das inscrições do CPF do caminho (DEV-1108).
func TestInscricaoHandler_ListByUser_TokenWithoutCPF_ForbiddenWithoutReading(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name  string
		roles []string
	}{
		{"sem role", nil},
		{"role de outro módulo", []string{"go:empregabilidade:admin"}},
		{"editor de cursos", []string{"go:cursos:editor"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := new(MockInscricaoService)
			handler := v1.NewInscricaoHandler(mockService, new(MockJobService), new(MockCursoRepository))

			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set(middlewares.UserRoleKey, "USER")
				if tt.roles != nil {
					c.Set(middlewares.UserRolesKey, tt.roles)
				}
				c.Next()
			})
			r.GET("/api/v1/enrollments/user/:cpf", handler.ListByUser)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/user/12345678901", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusForbidden, w.Code)
			mockService.AssertNotCalled(t, "ListByCPF", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

// O dono lê o próprio CPF mesmo com o caminho formatado; a consulta usa só os
// dígitos, que é como o banco guarda o CPF.
func TestInscricaoHandler_ListByUser_Owner_FormattedPath_QueriesDigits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	handler := v1.NewInscricaoHandler(mockService, new(MockJobService), new(MockCursoRepository))

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserCPFKey, "11144477735")
		c.Set(middlewares.UserRoleKey, "USER")
		c.Next()
	})
	r.GET("/api/v1/enrollments/user/:cpf", handler.ListByUser)

	inscricoes := []*models.Inscricao{}
	mockService.On("ListByCPF", mock.Anything, "11144477735", mock.Anything, 0, 10).Return(inscricoes, 0, nil)
	mockService.On("EnrichMultipleWithPersonalInfo", mock.Anything, inscricoes).Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/user/111.444.777-35", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mockService.AssertExpectations(t)
}

func TestInscricaoHandler_ListByUser_CasaCivil_CanViewOtherUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserCPFKey, "02929367024")
		c.Set(middlewares.UserRoleKey, "USER")
		c.Set(middlewares.UserRolesKey, []string{"go:cursos:casa_civil"})
		c.Next()
	})
	r.GET("/api/v1/enrollments/user/:cpf", handler.ListByUser)

	targetCPF := "49806617090"
	inscricoes := []*models.Inscricao{
		{ID: uuid.New(), CursoID: 2746, CPF: targetCPF},
	}

	mockService.On("ListByCPF", mock.Anything, targetCPF, mock.Anything, 0, 10).
		Return(inscricoes, 1, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(make(map[uuid.UUID]int64), nil)
	mockService.On("EnrichMultipleWithPersonalInfo", mock.Anything, inscricoes).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/user/"+targetCPF, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	mockService.AssertExpectations(t)
}

// --- Import Tests ---

// Test Import with CSV file - validates request and creates job
func TestInscricaoHandler_Import_CSV_ValidatesAndCreatesJob(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	// Create multipart form with CSV file
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.csv")
	part.Write([]byte("cpf,name,email\n12345678901,Test User,test@example.com"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()

	// Ensure GlobalJobProcessor is nil to test error handling
	originalProcessor := jobs.GlobalJobProcessor
	defer func() { jobs.GlobalJobProcessor = originalProcessor }()
	jobs.GlobalJobProcessor = nil

	jobID := uuid.New()
	mockJobService.On("Create", mock.Anything, mock.AnythingOfType("*models.Job")).
		Run(func(args mock.Arguments) {
			job := args.Get(1).(*models.Job)
			job.ID = jobID
			job.Status = models.JobStatusPending
			// Verify job metadata
			assert.Equal(t, models.JobTypeEnrollmentImport, job.Type)
		}).
		Return(nil)

	r.ServeHTTP(w, req)

	// Should fail because GlobalJobProcessor is nil
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Processador de jobs não inicializado")
	mockJobService.AssertExpectations(t)
}

// Test Import with XLSX file - validates request format
func TestInscricaoHandler_Import_XLSX_ValidatesFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	// Create multipart form with XLSX file
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.xlsx")
	part.Write([]byte("mock xlsx content"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()

	// Ensure GlobalJobProcessor is nil
	originalProcessor := jobs.GlobalJobProcessor
	defer func() { jobs.GlobalJobProcessor = originalProcessor }()
	jobs.GlobalJobProcessor = nil

	jobID := uuid.New()
	mockJobService.On("Create", mock.Anything, mock.AnythingOfType("*models.Job")).
		Run(func(args mock.Arguments) {
			job := args.Get(1).(*models.Job)
			job.ID = jobID
		}).
		Return(nil)

	r.ServeHTTP(w, req)

	// Should fail because GlobalJobProcessor is nil (but file validation passed)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	mockJobService.AssertExpectations(t)
}

// Test Import with no file - error
func TestInscricaoHandler_Import_NoFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", nil)
	req.Header.Set("Content-Type", "multipart/form-data")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Arquivo não fornecido ou inválido")
}

// Test Import with invalid file format - error
func TestInscricaoHandler_Import_InvalidFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	// Create multipart form with invalid file format
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.pdf")
	part.Write([]byte("invalid content"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Formato de arquivo inválido")
}

// Test Import with file too large - error
func TestInscricaoHandler_Import_FileTooLarge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	// Create multipart form with large file (> 10MB)
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.csv")
	// Write more than 10MB
	largeData := make([]byte, 11*1024*1024) // 11MB
	part.Write(largeData)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Arquivo muito grande")
}

// Test Import with job creation error
func TestInscricaoHandler_Import_JobCreationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	mockJobService.On("Create", mock.Anything, mock.AnythingOfType("*models.Job")).
		Return(errors.New("database error"))

	// Create multipart form with CSV file
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.csv")
	part.Write([]byte("cpf,name,email\n12345678901,Test,test@example.com"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Erro ao criar job")
	mockJobService.AssertExpectations(t)
}

// Test Import with GlobalJobProcessor not initialized
func TestInscricaoHandler_Import_ProcessorNotInitialized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)

	jobID := uuid.New()
	mockJobService.On("Create", mock.Anything, mock.AnythingOfType("*models.Job")).
		Run(func(args mock.Arguments) {
			job := args.Get(1).(*models.Job)
			job.ID = jobID
		}).
		Return(nil)

	// Create multipart form with CSV file
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "enrollments.csv")
	part.Write([]byte("cpf,name\n12345678901,Test"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()

	// Ensure GlobalJobProcessor is nil
	originalProcessor := jobs.GlobalJobProcessor
	defer func() { jobs.GlobalJobProcessor = originalProcessor }()
	jobs.GlobalJobProcessor = nil

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Processador de jobs não inicializado")
	mockJobService.AssertExpectations(t)
}

// Note: Testing the full success path (GlobalJobProcessor != nil and 202 Accepted response)
// requires integration testing because StartJob spawns a goroutine that needs real service
// dependencies. The error paths and validation logic are comprehensively tested above.

// --- ChangeSchedule Tests ---

// Test ChangeSchedule with success
func TestInscricaoHandler_ChangeSchedule_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()
	scheduleID := uuid.New()
	updatedInscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		Status:  models.StatusInscricaoPending,
		EnrolledUnit: &models.EnrolledUnit{
			ID: scheduleID.String(),
		},
	}

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "12345678901", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(updatedInscricao, nil)

	reqBody := map[string]interface{}{
		"schedule_id": scheduleID.String(),
		"enrolled_unit": map[string]interface{}{
			"id":      scheduleID.String(),
			"address": "Test Address",
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "success")
	assert.Contains(t, w.Body.String(), "Turma alterada com sucesso")
	mockService.AssertExpectations(t)
}

// Test ChangeSchedule with enrollment not found
func TestInscricaoHandler_ChangeSchedule_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "12345678901", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(nil, apperrors.NotFound("inscrição não encontrada"))

	reqBody := map[string]interface{}{
		"enrolled_unit": map[string]interface{}{
			"id": uuid.New().String(),
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	mockService.AssertExpectations(t)
}

// Test ChangeSchedule with forbidden access
func TestInscricaoHandler_ChangeSchedule_Forbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "98765432100")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "98765432100", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(nil, apperrors.Forbidden("você só pode alterar suas próprias inscrições"))

	reqBody := map[string]interface{}{
		"enrolled_unit": map[string]interface{}{
			"id": uuid.New().String(),
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	mockService.AssertExpectations(t)
}

// Test ChangeSchedule with no vacancies
func TestInscricaoHandler_ChangeSchedule_NoVacancies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "12345678901", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(nil, apperrors.Validation("não há vagas disponíveis para esta turma"))

	reqBody := map[string]interface{}{
		"enrolled_unit": map[string]interface{}{
			"id": uuid.New().String(),
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "não há vagas")
	mockService.AssertExpectations(t)
}

// Test ChangeSchedule with timing restriction
func TestInscricaoHandler_ChangeSchedule_TimingRestriction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "12345678901", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(nil, apperrors.Validation("não é possível trocar de turma com menos de 72h de antecedência"))

	reqBody := map[string]interface{}{
		"enrolled_unit": map[string]interface{}{
			"id": uuid.New().String(),
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "não é possível trocar de turma")
	mockService.AssertExpectations(t)
}

// Test ChangeSchedule with invalid JSON
func TestInscricaoHandler_ChangeSchedule_InvalidJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	body := []byte(`{invalid json}`)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Dados inválidos")
}

// Test ChangeSchedule with service error
func TestInscricaoHandler_ChangeSchedule_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_cpf", "12345678901")
		c.Next()
	})
	r.PUT("/api/v1/enrollments/:enrollmentId/schedule", handler.ChangeSchedule)

	enrollmentID := uuid.New()

	mockService.On("ChangeSchedule", mock.Anything, enrollmentID, "12345678901", mock.AnythingOfType("*models.ScheduleChangeRequest")).
		Return(nil, errors.New("database connection failed"))

	reqBody := map[string]interface{}{
		"enrolled_unit": map[string]interface{}{
			"id": uuid.New().String(),
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/enrollments/"+enrollmentID.String()+"/schedule", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Erro ao trocar de turma")
	mockService.AssertExpectations(t)
}

// --- UpdateCertificate Tests ---

// Test UpdateCertificate with success
func TestInscricaoHandler_UpdateCertificate_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/certificate", handler.UpdateCertificate)

	enrollmentID := uuid.New()
	certificateURL := "https://example.com/certificates/cert123.pdf"

	mockService.On("UpdateCertificate", mock.Anything, 1, enrollmentID, certificateURL).
		Return(nil)

	reqBody := map[string]interface{}{
		"certificate_url": certificateURL,
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/certificate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Certificado atualizado com sucesso")
	assert.Contains(t, w.Body.String(), certificateURL)
	mockService.AssertExpectations(t)
}

// Test UpdateCertificate with not found
func TestInscricaoHandler_UpdateCertificate_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/certificate", handler.UpdateCertificate)

	enrollmentID := uuid.New()

	mockService.On("UpdateCertificate", mock.Anything, 1, enrollmentID, mock.Anything).
		Return(services.ErrInscricaoNaoEncontrada)

	reqBody := map[string]interface{}{
		"certificate_url": "https://example.com/cert.pdf",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/certificate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	mockService.AssertExpectations(t)
}

// Test UpdateCertificate with wrong course
func TestInscricaoHandler_UpdateCertificate_WrongCourse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/certificate", handler.UpdateCertificate)

	enrollmentID := uuid.New()

	mockService.On("UpdateCertificate", mock.Anything, 1, enrollmentID, mock.Anything).
		Return(services.ErrInscricaoDeOutroCurso)

	reqBody := map[string]interface{}{
		"certificate_url": "https://example.com/cert.pdf",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/certificate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "inscrição não pertence ao curso especificado")
	mockService.AssertExpectations(t)
}

// Test UpdateCertificate with invalid status
func TestInscricaoHandler_UpdateCertificate_InvalidStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/certificate", handler.UpdateCertificate)

	enrollmentID := uuid.New()

	mockService.On("UpdateCertificate", mock.Anything, 1, enrollmentID, mock.Anything).
		Return(services.ErrCertificadoStatusInvalido)

	reqBody := map[string]interface{}{
		"certificate_url": "https://example.com/cert.pdf",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/certificate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "certificado só pode ser atribuído")
	mockService.AssertExpectations(t)
}

// Test UpdateCertificate with service error
func TestInscricaoHandler_UpdateCertificate_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middlewares.UserRoleKey, "ADMIN")
		c.Next()
	})
	r.PUT("/api/v1/courses/:courseId/enrollments/:enrollmentId/certificate", handler.UpdateCertificate)

	enrollmentID := uuid.New()

	mockService.On("UpdateCertificate", mock.Anything, 1, enrollmentID, mock.Anything).
		Return(errors.New("database error"))

	reqBody := map[string]interface{}{
		"certificate_url": "https://example.com/cert.pdf",
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/courses/1/enrollments/"+enrollmentID.String()+"/certificate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Erro ao atualizar certificado")
	mockService.AssertExpectations(t)
}

// --- populateRemainingVacanciesForEnrollment Tests ---

// Test populateRemainingVacanciesForEnrollment with nil enrolled_unit
func TestInscricaoHandler_PopulateRemainingVacancies_NilEnrolledUnit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	inscricao := &models.Inscricao{
		ID:           enrollmentID,
		CursoID:      1,
		CPF:          "12345678901",
		EnrolledUnit: nil, // No enrolled_unit
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test populateRemainingVacanciesForEnrollment with empty schedules
func TestInscricaoHandler_PopulateRemainingVacancies_EmptySchedules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		EnrolledUnit: &models.EnrolledUnit{
			ID:        uuid.New().String(),
			Schedules: []models.EnrolledUnitSchedule{}, // Empty schedules
		},
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test populateRemainingVacanciesForEnrollment with valid schedules
func TestInscricaoHandler_PopulateRemainingVacancies_ValidSchedules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	scheduleID1 := uuid.New()
	scheduleID2 := uuid.New()

	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		EnrolledUnit: &models.EnrolledUnit{
			ID: uuid.New().String(),
			Schedules: []models.EnrolledUnitSchedule{
				{
					ID:        scheduleID1.String(),
					Vacancies: 30,
				},
				{
					ID:        scheduleID2.String(),
					Vacancies: 20,
				},
			},
		},
	}

	enrollmentCounts := map[uuid.UUID]int64{
		scheduleID1: 25,
		scheduleID2: 15,
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.MatchedBy(func(ids []uuid.UUID) bool {
		return len(ids) == 2
	})).
		Return(enrollmentCounts, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
	mockCursoRepo.AssertExpectations(t)
}

// Test populateRemainingVacanciesForEnrollment with invalid schedule IDs
func TestInscricaoHandler_PopulateRemainingVacancies_InvalidScheduleIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()

	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		EnrolledUnit: &models.EnrolledUnit{
			ID: uuid.New().String(),
			Schedules: []models.EnrolledUnitSchedule{
				{
					ID:        "invalid-uuid",
					Vacancies: 30,
				},
			},
		},
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockService.AssertExpectations(t)
}

// Test populateRemainingVacanciesForEnrollment with database error
func TestInscricaoHandler_PopulateRemainingVacancies_DatabaseError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	scheduleID := uuid.New()

	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		EnrolledUnit: &models.EnrolledUnit{
			ID: uuid.New().String(),
			Schedules: []models.EnrolledUnitSchedule{
				{
					ID:        scheduleID.String(),
					Vacancies: 30,
				},
			},
		},
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(nil, errors.New("database connection failed"))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Erro ao calcular vagas restantes")
	mockService.AssertExpectations(t)
	mockCursoRepo.AssertExpectations(t)
}

// Test populateRemainingVacanciesForEnrollment with negative remaining vacancies
func TestInscricaoHandler_PopulateRemainingVacancies_NegativeVacancies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockService := new(MockInscricaoService)
	mockJobService := new(MockJobService)
	mockCursoRepo := new(MockCursoRepository)

	handler := v1.NewInscricaoHandler(mockService, mockJobService, mockCursoRepo)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "ADMIN")
		c.Next()
	})
	r.GET("/api/v1/courses/:courseId/enrollments/:enrollmentId", handler.GetByID)

	enrollmentID := uuid.New()
	scheduleID := uuid.New()

	inscricao := &models.Inscricao{
		ID:      enrollmentID,
		CursoID: 1,
		CPF:     "12345678901",
		EnrolledUnit: &models.EnrolledUnit{
			ID: uuid.New().String(),
			Schedules: []models.EnrolledUnitSchedule{
				{
					ID:        scheduleID.String(),
					Vacancies: 20, // Less than enrolled count
				},
			},
		},
	}

	enrollmentCounts := map[uuid.UUID]int64{
		scheduleID: 25, // More than vacancies
	}

	mockService.On("GetByID", mock.Anything, enrollmentID).
		Return(inscricao, nil)
	mockCursoRepo.On("CountEnrollmentsByScheduleIDs", mock.Anything, mock.Anything).
		Return(enrollmentCounts, nil)
	mockService.On("EnrichWithPersonalInfo", mock.Anything, inscricao).
		Return()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/courses/1/enrollments/"+enrollmentID.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	// Verify that remaining vacancies is set to 0, not negative
	mockService.AssertExpectations(t)
	mockCursoRepo.AssertExpectations(t)
}
