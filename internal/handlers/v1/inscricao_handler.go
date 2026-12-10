package v1

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/datatypes"

	"github.com/prefeitura-rio/app-go-api/internal/handlers/v1/response"
	"github.com/prefeitura-rio/app-go-api/internal/jobs"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

const (
	// maxImportFileSize is the largest enrollment import file accepted (10MB).
	maxImportFileSize = int64(10 << 20)
	// maxImportRequestSize caps the whole multipart request body: the file plus
	// a margin for the multipart envelope (boundaries and part headers).
	maxImportRequestSize      = maxImportFileSize + int64(1<<20)
	importFileTooLargeMessage = "Arquivo muito grande. Tamanho máximo: 10MB"
)

type InscricaoHandler struct {
	service    services.InscricaoServiceInterface
	jobService services.JobServiceInterface
	cursoRepo  services.CursoRepositoryInterface
}

func NewInscricaoHandler(service services.InscricaoServiceInterface, jobService services.JobServiceInterface, cursoRepo services.CursoRepositoryInterface) *InscricaoHandler {
	return &InscricaoHandler{
		service:    service,
		jobService: jobService,
		cursoRepo:  cursoRepo,
	}
}

// isEnrollmentStaff reports whether the caller is course staff (admin,
// casa civil or cursos editor). With RBAC_ENABLED=true the route middleware
// additionally restricts editors to courses of their own orgao.
func isEnrollmentStaff(c *gin.Context) bool {
	return isEnrollmentAdmin(c) || middlewares.HasRole(c, "go:cursos:editor")
}

func isEnrollmentAdmin(c *gin.Context) bool {
	return middlewares.IsAdmin(c) || middlewares.HasRole(c, "go:cursos:casa_civil")
}

// isEnrollmentStaffFor reports whether the caller acts as staff on an
// enrollment of enrollmentCPF. An editor who owns the enrollment is held to the
// owner rules: CourseEnrollmentSingleAccess lets the owner through before the
// orgao check, so the editor scope is never verified for their own enrollment.
func isEnrollmentStaffFor(c *gin.Context, enrollmentCPF string) bool {
	if isEnrollmentAdmin(c) {
		return true
	}
	if !middlewares.HasRole(c, "go:cursos:editor") {
		return false
	}
	userCPF := middlewares.GetUserCPF(c)
	return userCPF == "" || userCPF != enrollmentCPF
}

// normalizeEnrollmentCPF tira pontos e traço do CPF, como o ExtractUserContext
// faz com o CPF do token, para comparar e consultar um CPF formatado.
func normalizeEnrollmentCPF(cpf string) string {
	return cpfFormattingReplacer.Replace(strings.TrimSpace(cpf))
}

var cpfFormattingReplacer = strings.NewReplacer(".", "", "-", "")

// populateRemainingVacanciesForEnrollment calculates remaining vacancies for a single enrollment's enrolled_unit
func (h *InscricaoHandler) populateRemainingVacanciesForEnrollment(c *gin.Context, inscricao *models.Inscricao) error {
	if inscricao.EnrolledUnit == nil || len(inscricao.EnrolledUnit.Schedules) == 0 {
		return nil
	}

	// Collect schedule IDs from enrolled_unit
	scheduleIDs := make([]uuid.UUID, 0, len(inscricao.EnrolledUnit.Schedules))
	for _, schedule := range inscricao.EnrolledUnit.Schedules {
		scheduleID, err := uuid.Parse(schedule.ID)
		if err != nil {
			continue
		}
		scheduleIDs = append(scheduleIDs, scheduleID)
	}

	if len(scheduleIDs) == 0 {
		return nil
	}

	// Get enrollment counts for all schedules
	enrollmentCounts, err := h.cursoRepo.CountEnrollmentsByScheduleIDs(c.Request.Context(), scheduleIDs)
	if err != nil {
		return err
	}

	// Update enrolled_unit schedules with remaining vacancies
	for i := range inscricao.EnrolledUnit.Schedules {
		schedule := &inscricao.EnrolledUnit.Schedules[i]
		scheduleID, err := uuid.Parse(schedule.ID)
		if err != nil {
			continue
		}

		enrolledCount := enrollmentCounts[scheduleID]
		remaining := schedule.Vacancies - int(enrolledCount)

		if remaining < 0 {
			remaining = 0
		}

		schedule.RemainingVacancies = remaining
	}

	return nil
}

// populateRemainingVacanciesForEnrollments calculates remaining vacancies for multiple enrollments in a single batched query
func (h *InscricaoHandler) populateRemainingVacanciesForEnrollments(c *gin.Context, inscricoes []*models.Inscricao) error {
	if len(inscricoes) == 0 {
		return nil
	}

	// Collect all schedule IDs from all enrolled_units
	var allScheduleIDs []uuid.UUID
	for _, inscricao := range inscricoes {
		if inscricao.EnrolledUnit == nil {
			continue
		}
		for _, schedule := range inscricao.EnrolledUnit.Schedules {
			scheduleID, err := uuid.Parse(schedule.ID)
			if err != nil {
				continue
			}
			allScheduleIDs = append(allScheduleIDs, scheduleID)
		}
	}

	if len(allScheduleIDs) == 0 {
		return nil
	}

	// Single query to count all enrollments
	enrollmentCounts, err := h.cursoRepo.CountEnrollmentsByScheduleIDs(c.Request.Context(), allScheduleIDs)
	if err != nil {
		return err
	}

	// Apply counts to each enrollment
	for _, inscricao := range inscricoes {
		if inscricao.EnrolledUnit == nil {
			continue
		}
		for i := range inscricao.EnrolledUnit.Schedules {
			schedule := &inscricao.EnrolledUnit.Schedules[i]
			scheduleID, err := uuid.Parse(schedule.ID)
			if err != nil {
				continue
			}

			enrolledCount := enrollmentCounts[scheduleID]
			remaining := schedule.Vacancies - int(enrolledCount)

			if remaining < 0 {
				remaining = 0
			}

			schedule.RemainingVacancies = remaining
		}
	}

	return nil
}

// @Summary      Criar inscrição
// @Description  Cria uma nova inscrição em um curso
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId path      int               true  "ID do curso"
// @Param        request  body      models.Inscricao  true  "Dados da inscrição"
// @Success      201      {object}  models.Inscricao
// @Failure      400      {object}  response.ErrorResponse
// @Failure      409      {object}  response.ErrorResponse
// @Failure      500      {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments [post]
func (h *InscricaoHandler) Create(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	var inscricao models.Inscricao
	if err := c.ShouldBindJSON(&inscricao); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	// Set the course ID from URL
	inscricao.CursoID = cursoID

	if middlewares.IsAdmin(c) || middlewares.HasRole(c, "go:cursos:casa_civil") {
		if err := h.service.CreateByAdmin(c.Request.Context(), &inscricao); err != nil {
			respondCreateInscricaoError(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{
			"success": true,
			"data": gin.H{
				"id":               inscricao.ID,
				"course_id":        inscricao.CursoID,
				"status":           inscricao.Status,
				"origem_inscricao": inscricao.OrigemInscricao,
				"enrolled_unit":    inscricao.EnrolledUnit,
				"enrolled_at":      inscricao.EnrolledAt,
			},
			"message": "Inscrição criada com sucesso",
		})
	} else {
		cpf := middlewares.GetUserCPF(c)
		if cpf == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "CPF não encontrado no token de autenticação"})
			return
		}
		inscricao.CPF = cpf
		// Campos administrativos não podem vir do cidadão que cria a própria
		// inscrição (mass assignment): são descartados, como no Update. O
		// enrolled_unit é montado pelo serviço a partir da schedule_id validada;
		// o id é gerado pelo banco e o curso é sempre o da URL.
		inscricao.ID = uuid.Nil
		inscricao.Curso = nil
		inscricao.AdminNotes = ""
		inscricao.CertificateURL = ""
		inscricao.ConcludedAt = nil
		if err := h.service.Create(c.Request.Context(), &inscricao); err != nil {
			respondCreateInscricaoError(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{
			"success": true,
			"data": gin.H{
				"id":            inscricao.ID,
				"course_id":     inscricao.CursoID,
				"status":        inscricao.Status,
				"enrolled_unit": inscricao.EnrolledUnit,
				"enrolled_at":   inscricao.EnrolledAt,
			},
			"message": "Inscrição criada com sucesso",
		})
	}
}

// @Summary      Listar inscrições de um curso
// @Description  Retorna lista paginada de inscrições de um curso específico. Só admin total, go:cursos:casa_civil e go:cursos:editor (do órgão do curso, com o RBAC ligado) listam as inscrições do curso; o cidadão só lê o próprio registro, com search igual ao próprio CPF. Os demais recebem 403, com o RBAC ligado ou desligado.
// @Tags         inscricoes
// @Produce      json
// @Param        courseId path      int     true   "ID do curso"
// @Param        page     query     int     false  "Número da página (default: 1)"
// @Param        limit    query     int     false  "Tamanho da página (default: 20)"
// @Param        status   query     string  false  "Filtrar por status"
// @Param        search   query     string  false  "Buscar por CPF, nome ou email"
// @Success      200      {object}  object
// @Failure      400      {object}  response.ErrorResponse
// @Failure      403      {object}  response.ErrorResponse  "Sem perfil de Cursos (admin total, go:cursos:casa_civil ou go:cursos:editor) e sem search igual ao próprio CPF, ou curso de outro órgão (editor)"
// @Failure      500      {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments [get]
func (h *InscricaoHandler) List(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))

	if page < 1 {
		page = 1
	}

	if limit < 1 || limit > 1000 {
		limit = 20
	}

	// Build filters
	filter := make(map[string]interface{})

	if status := c.Query("status"); status != "" {
		filter["status"] = status
	}

	if search := c.Query("search"); search != "" {
		filter["search"] = search
	}

	inscricoes, total, err := h.service.GetByCursoID(c.Request.Context(), cursoID, filter, page, limit)
	if err != nil {
		response.FromError(c, err, "Erro ao listar inscrições")
		return
	}

	// Calculate remaining vacancies for all enrollments in a single batched query
	if err := h.populateRemainingVacanciesForEnrollments(c, inscricoes); err != nil {
		response.FromError(c, err, "Erro ao calcular vagas restantes")
		return
	}

	// Enrich enrollments with personal info from citizen snapshots
	h.service.EnrichMultipleWithPersonalInfo(c.Request.Context(), inscricoes)

	var summary interface{}
	selfAccess := middlewares.IsEnrollmentListSelfAccess(c)

	if !selfAccess {
		summary, err = h.service.GetSummaryByCursoID(c.Request.Context(), cursoID)
		if err != nil {
			response.FromError(c, err, "Erro ao obter resumo")
			return
		}
	}

	totalPages := (total + limit - 1) / limit

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enrollments": inscricoes,
			"pagination": gin.H{
				"page":        page,
				"limit":       limit,
				"total":       total,
				"total_pages": totalPages,
			},
			"summary": summary,
		},
	})
}

// @Summary      Atualizar inscrição
// @Description  Atualiza os dados de uma inscrição existente (exceto CPF, curso e status)
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId     path      int                           true  "ID do curso"
// @Param        enrollmentId path      string                        true  "UUID da inscrição"
// @Param        request      body      models.InscricaoUpdateRequest true  "Dados para atualização"
// @Success      200          {object}  models.Inscricao
// @Failure      400          {object}  response.ErrorResponse
// @Failure      404          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/{enrollmentId} [put]
func (h *InscricaoHandler) Update(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	var updateData models.InscricaoUpdateRequest
	if err := c.ShouldBindJSON(&updateData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	existing, err := h.service.GetByID(c.Request.Context(), enrollmentID)

	if err != nil {
		response.FromError(c, err, "Erro ao buscar inscrição")
		return
	}
	if existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
		return
	}
	if existing.CursoID != cursoID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "inscrição não pertence ao curso especificado"})
		return
	}

	isAdmin := middlewares.IsAdmin(c) || middlewares.HasRole(c, "go:cursos:casa_civil")
	if !isAdmin && existing.CPF != middlewares.GetUserCPF(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "acesso negado"})
		return
	}

	// admin_notes é campo administrativo interno: o cidadão dono da inscrição
	// não pode defini-lo nem alterá-lo (mass assignment). O valor é descartado
	// em vez de recusado para não quebrar clientes que reenviam o objeto inteiro.
	if !isAdmin {
		updateData.AdminNotes = nil
		// A unidade de matrícula só pode ser alterada diretamente por perfis
		// administrativos; o cidadão troca de turma pelo endpoint dedicado
		// PUT /api/v1/enrollments/:enrollmentId/schedule.
		updateData.EnrolledUnit = nil
	}

	if err := h.service.UpdateInscricao(c.Request.Context(), existing.ID, cursoID, &updateData); err != nil {
		response.FromError(c, err, "Erro ao atualizar inscrição")
		return
	}

	updated, _ := h.service.GetByID(c.Request.Context(), existing.ID)
	c.JSON(http.StatusOK, updated)
}

// @Summary      Atualizar status de múltiplas inscrições
// @Description  Atualiza o status de várias inscrições de uma vez (aprovação em lote). Só admin total, casa civil e editor de cursos (este do órgão do curso, com o RBAC ligado); os demais recebem 403, com o RBAC ligado ou desligado, e o cidadão cancela a própria inscrição pela rota individual. Só altera inscrições do curso do caminho: o ID de uma inscrição de outro curso é ignorado e não entra em updated_count.
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId path      int                                   true  "ID do curso"
// @Param        request  body      models.EnrollmentStatusUpdateRequest true  "Dados para atualização"
// @Success      200      {object}  models.EnrollmentStatusUpdateResponse
// @Failure      400      {object}  response.ErrorResponse
// @Failure      403      {object}  response.ErrorResponse  "Sem perfil de Cursos (admin total, go:cursos:casa_civil ou go:cursos:editor), ou curso de outro órgão (editor)"
// @Failure      500      {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/status [put]
func (h *InscricaoHandler) UpdateStatus(c *gin.Context) {
	courseID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	var request models.EnrollmentStatusUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	// O curso do caminho vai até o UPDATE: o corpo é entrada não confiável e o
	// ID de uma inscrição de outro curso não pode ser alterado por esta rota.
	updatedCount, err := h.service.UpdateMultipleStatus(
		c.Request.Context(),
		courseID,
		request.EnrollmentIDs,
		request.Status,
		request.Reason,
		request.AdminNotes,
	)
	if err != nil {
		response.FromError(c, err, "Erro ao atualizar status")
		return
	}

	response := models.EnrollmentStatusUpdateResponse{
		UpdatedCount: updatedCount,
		Status:       request.Status,
		UpdatedAt:    time.Now(),
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    response,
		"message": "Status de " + strconv.Itoa(updatedCount) + " inscrições atualizado para '" + string(request.Status) + "'",
	})
}

// @Summary      Atualizar status de inscrição individual
// @Description  Atualiza o status de uma inscrição específica. Admin, casa civil e editor de cursos alteram qualquer status e admin_notes; o cidadão dono da inscrição só pode cancelá-la (status cancelled), exceto quando ela já está concluded ou cancelled (409), e admin_notes enviado por ele é descartado.
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId     path      int     true  "ID do curso"
// @Param        enrollmentId path      string  true  "UUID da inscrição"
// @Param        request      body      object  true  "Dados para atualização: {\"status\": \"approved\", \"reason\": \"...\", \"admin_notes\": \"...\"}"
// @Success      200          {object}  object
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse
// @Failure      404          {object}  response.ErrorResponse
// @Failure      409          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/{enrollmentId}/status [put]
func (h *InscricaoHandler) UpdateIndividualStatus(c *gin.Context) {
	courseID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	var request struct {
		Status     models.StatusInscricao `json:"status" binding:"required"`
		Reason     string                 `json:"reason"`
		AdminNotes string                 `json:"admin_notes"`
	}

	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	existing, err := h.service.GetByID(c.Request.Context(), enrollmentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Erro ao buscar inscrição"})
		return
	}
	if existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
		return
	}
	if existing.CursoID != courseID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "inscrição não pertence ao curso especificado"})
		return
	}

	// Fora da equipe do curso, só o cidadão dono da inscrição chega aqui, e ele
	// só pode cancelá-la. admin_notes é campo administrativo interno e é
	// descartado (como no PUT da inscrição). A checagem fica no handler para
	// valer também com RBAC_ENABLED=false, quando enrollmentSingleAccess não roda.
	if !isEnrollmentStaffFor(c, existing.CPF) {
		userCPF := middlewares.GetUserCPF(c)
		if userCPF == "" || existing.CPF != userCPF {
			c.JSON(http.StatusForbidden, gin.H{"error": "acesso negado"})
			return
		}
		if request.Status != models.StatusInscricaoCancelled {
			c.JSON(http.StatusForbidden, gin.H{"error": "o cidadão só pode cancelar a própria inscrição"})
			return
		}
		// Para o cidadão, concluded e cancelled são terminais (como em
		// ChangeSchedule). A equipe segue sem a trava: o portal interno usa esta
		// rota para desfazer a conclusão e para reprovar uma inscrição concluída.
		if existing.Status == models.StatusInscricaoCancelled || existing.Status == models.StatusInscricaoConcluded {
			c.JSON(http.StatusConflict, gin.H{"error": "não é possível cancelar inscrições com status '" + string(existing.Status) + "'"})
			return
		}
		request.AdminNotes = ""
	}

	if err := h.service.UpdateStatus(c.Request.Context(), enrollmentID, request.Status, request.Reason, request.AdminNotes); err != nil {
		response.FromError(c, err, "Erro ao atualizar status")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enrollment_id": enrollmentID,
			"status":        request.Status,
			"reason":        request.Reason,
			"updated_at":    time.Now(),
		},
		"message": "Status da inscrição atualizado para '" + string(request.Status) + "'",
	})
}

// @Summary      Obter inscrição por ID
// @Description  Retorna dados completos de uma inscrição específica. Lê a inscrição o cidadão dono dela (CPF do token) e, com perfil de Cursos, admin total, go:cursos:casa_civil e go:cursos:editor (do órgão do curso, com o RBAC ligado); os demais recebem 403, com o RBAC ligado ou desligado.
// @Tags         inscricoes
// @Produce      json
// @Param        courseId     path      int     true  "ID do curso"
// @Param        enrollmentId path      string  true  "UUID da inscrição"
// @Success      200          {object}  models.Inscricao
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse
// @Failure      404          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/{enrollmentId} [get]
func (h *InscricaoHandler) GetByID(c *gin.Context) {
	courseID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	inscricao, err := h.service.GetByID(c.Request.Context(), enrollmentID)
	if err != nil {
		response.FromError(c, err, "Erro ao buscar inscrição")
		return
	}

	if inscricao == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Inscrição não encontrada"})
		return
	}

	if inscricao.CursoID != courseID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "inscrição não pertence ao curso especificado"})
		return
	}

	// Calculate remaining vacancies for enrolled_unit schedules
	if err := h.populateRemainingVacanciesForEnrollment(c, inscricao); err != nil {
		response.FromError(c, err, "Erro ao calcular vagas restantes")
		return
	}

	// Enrich enrollment with personal info from citizen snapshot
	h.service.EnrichWithPersonalInfo(c.Request.Context(), inscricao)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    inscricao,
	})
}

// @Summary      Atualizar certificado de inscrição
// @Description  Adiciona ou atualiza a URL do certificado de uma inscrição (somente admin, casa civil e editor de cursos)
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId     path      int                            true  "ID do curso"
// @Param        enrollmentId path      string                         true  "UUID da inscrição"
// @Param        request      body      models.CertificateUpdateRequest true  "URL do certificado"
// @Success      200          {object}  models.CertificateUpdateResponse
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse
// @Failure      404          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/{enrollmentId}/certificate [put]
func (h *InscricaoHandler) UpdateCertificate(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	if !isEnrollmentStaff(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "acesso negado"})
		return
	}
	if !isEnrollmentAdmin(c) {
		existing, err := h.service.GetByID(c.Request.Context(), enrollmentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Erro ao buscar inscrição"})
			return
		}
		if existing == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
			return
		}
		if !isEnrollmentStaffFor(c, existing.CPF) {
			c.JSON(http.StatusForbidden, gin.H{"error": "acesso negado"})
			return
		}
	}

	var request models.CertificateUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	if err := h.service.UpdateCertificate(c.Request.Context(), cursoID, enrollmentID, request.CertificateURL); err != nil {
		response.FromError(c, err, "Erro ao atualizar certificado")
		return
	}

	c.JSON(http.StatusOK, models.CertificateUpdateResponse{
		Message:        "Certificado atualizado com sucesso",
		CertificateURL: request.CertificateURL,
	})
}

// @Summary      Excluir inscrição
// @Description  Remove uma inscrição específica (exclusão definitiva). Exclui a inscrição o cidadão dono dela (CPF do token, que a cancela assim) e, com perfil de Cursos, admin total, go:cursos:casa_civil e go:cursos:editor (do órgão do curso, com o RBAC ligado); os demais recebem 403, com o RBAC ligado ou desligado.
// @Tags         inscricoes
// @Produce      json
// @Param        courseId     path      int     true  "ID do curso"
// @Param        enrollmentId path      string  true  "UUID da inscrição"
// @Success      200          {object}  object
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse  "Inscrição de outro cidadão sem perfil de Cursos, ou curso de outro órgão (editor)"
// @Failure      404          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/{enrollmentId} [delete]
func (h *InscricaoHandler) Delete(c *gin.Context) {
	courseID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	existing, err := h.service.GetByID(c.Request.Context(), enrollmentID)
	if err != nil {
		response.FromError(c, err, "Erro ao verificar inscrição")
		return
	}
	if existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
		return
	}

	if existing.CursoID != courseID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "inscrição não pertence ao curso especificado"})
		return
	}

	if err := h.service.Delete(c.Request.Context(), enrollmentID); err != nil {
		response.FromError(c, err, "Erro ao excluir inscrição")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Inscrição excluída com sucesso",
	})
}

// @Summary      Criar inscrição manual
// @Description  Cria uma inscrição manual no curso (para uso do admin). Aplica mesmas validações do endpoint regular. Só admin total, go:cursos:casa_civil e go:cursos:editor (do órgão do curso, com o RBAC ligado); os demais recebem 403, com o RBAC ligado ou desligado.
// @Tags         inscricoes
// @Accept       json
// @Produce      json
// @Param        courseId path      int               true  "ID do curso"
// @Param        request  body      models.Inscricao  true  "Dados da inscrição (nome, cpf, idade, telefone, email, endereço, bairro)"
// @Success      201      {object}  models.Inscricao
// @Failure      400      {object}  response.ErrorResponse
// @Failure      403      {object}  response.ErrorResponse  "Sem perfil de Cursos (admin total, go:cursos:casa_civil ou go:cursos:editor), ou curso de outro órgão (editor)"
// @Failure      409      {object}  response.ErrorResponse
// @Failure      500      {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/manual [post]
func (h *InscricaoHandler) CreateManual(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	var inscricao models.Inscricao
	if err := c.ShouldBindJSON(&inscricao); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	// Set the course ID from URL
	inscricao.CursoID = cursoID

	if err := h.service.CreateManual(c.Request.Context(), &inscricao); err != nil {
		respondCreateInscricaoError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data": gin.H{
			"id":               inscricao.ID,
			"course_id":        inscricao.CursoID,
			"cpf":              inscricao.CPF,
			"name":             inscricao.Name,
			"email":            inscricao.Email,
			"phone":            inscricao.Phone,
			"age":              inscricao.Age,
			"address":          inscricao.Address,
			"neighborhood":     inscricao.Neighborhood,
			"status":           inscricao.Status,
			"origem_inscricao": inscricao.OrigemInscricao,
			"enrolled_unit":    inscricao.EnrolledUnit,
			"enrolled_at":      inscricao.EnrolledAt,
		},
		"message": "Inscrição manual criada com sucesso",
	})
}

// @Summary      Importar inscrições via CSV/XLSX
// @Description  Faz upload de arquivo CSV ou XLSX para importar inscrições em lote. Processamento assíncrono. Só admin total, go:cursos:casa_civil e go:cursos:editor (do órgão do curso, com o RBAC ligado); os demais recebem 403, com o RBAC ligado ou desligado.
// @Tags         inscricoes
// @Accept       multipart/form-data
// @Produce      json
// @Param        courseId path      int    true  "ID do curso"
// @Param        file     formData  file   true  "Arquivo CSV ou XLSX com as inscrições"
// @Success      202      {object}  object "Job ID para acompanhar o progresso"
// @Failure      400      {object}  response.ErrorResponse
// @Failure      403      {object}  response.ErrorResponse  "Sem perfil de Cursos (admin total, go:cursos:casa_civil ou go:cursos:editor), ou curso de outro órgão (editor)"
// @Failure      500      {object}  response.ErrorResponse
// @Router       /api/v1/courses/{courseId}/enrollments/import [post]
func (h *InscricaoHandler) Import(c *gin.Context) {
	cursoID, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		return
	}

	// Apply the size limit while reading the body, before the multipart form is
	// materialized in memory or spilled to temporary files on disk.
	if c.Request.ContentLength > maxImportRequestSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": importFileTooLargeMessage})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxImportRequestSize)

	// Get uploaded file
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusBadRequest, gin.H{"error": importFileTooLargeMessage})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Arquivo não fornecido ou inválido: " + err.Error()})
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			// Log error but don't fail the request
			fmt.Printf("Error closing uploaded file: %v\n", err)
		}
	}()

	// Validate file size (max 10MB)
	if header.Size > maxImportFileSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": importFileTooLargeMessage})
		return
	}

	// Validate file extension
	fileName := header.Filename
	ext := strings.ToLower(filepath.Ext(fileName))
	if ext != ".csv" && ext != ".xlsx" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Formato de arquivo inválido. Aceito: CSV ou XLSX"})
		return
	}

	// Create temporary file
	tempFile, err := os.CreateTemp("", "enrollment-import-*"+ext)
	if err != nil {
		response.FromError(c, err, "Erro ao criar arquivo temporário")
		return
	}
	defer func() {
		if err := tempFile.Close(); err != nil {
			fmt.Printf("Error closing temp file: %v\n", err)
		}
	}()

	// Copy uploaded file to temp file
	if _, err := io.Copy(tempFile, file); err != nil {
		if removeErr := os.Remove(tempFile.Name()); removeErr != nil {
			fmt.Printf("Error removing temp file: %v\n", removeErr)
		}
		response.FromError(c, err, "Erro ao salvar arquivo")
		return
	}

	// Create job metadata
	metadata := models.EnrollmentImportMetadata{
		CursoID:  cursoID,
		FileName: tempFile.Name(),
	}

	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		if removeErr := os.Remove(tempFile.Name()); removeErr != nil {
			fmt.Printf("Error removing temp file: %v\n", removeErr)
		}
		response.FromError(c, err, "Erro ao criar metadata do job")
		return
	}

	// Create job
	job := &models.Job{
		Type:     models.JobTypeEnrollmentImport,
		Metadata: datatypes.JSON(metadataJSON),
	}

	if err := h.jobService.Create(c.Request.Context(), job); err != nil {
		if removeErr := os.Remove(tempFile.Name()); removeErr != nil {
			fmt.Printf("Error removing temp file: %v\n", removeErr)
		}
		response.FromError(c, err, "Erro ao criar job")
		return
	}

	// Start processing in background
	if jobs.GlobalJobProcessor != nil {
		jobs.GlobalJobProcessor.StartJob(job.ID)
	} else {
		if err := os.Remove(tempFile.Name()); err != nil {
			fmt.Printf("Error removing temp file: %v\n", err)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Processador de jobs não inicializado"})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"data": gin.H{
			"job_id":   job.ID,
			"status":   job.Status,
			"type":     job.Type,
			"filename": fileName,
		},
		"message": fmt.Sprintf("Importação iniciada. Use GET /api/v1/jobs/%s/status para acompanhar o progresso", job.ID),
	})
}

// @Summary      Listar inscrições de um usuário específico
// @Description  Retorna lista paginada de inscrições realizadas por um usuário (identificado pelo CPF), incluindo certificate_url
// @Tags         enrollments
// @Produce      json
// @Param        cpf          path      string  true   "CPF do usuário"
// @Param        page         query     int     false  "Número da página (default: 1)"
// @Param        limit        query     int     false  "Tamanho da página (default: 10)"
// @Param        status       query     string  false  "Filtrar por status"
// @Success      200          {object}  object
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/enrollments/user/{cpf} [get]
func (h *InscricaoHandler) ListByUser(c *gin.Context) {
	cpf := normalizeEnrollmentCPF(c.Param("cpf"))
	if cpf == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "CPF é obrigatório"})
		return
	}

	// Admin / casa_civil podem ver inscrições de qualquer CPF. Os demais só leem
	// as do CPF do próprio token. Token sem CPF não lê nenhum: falha fechada
	// (DEV-1108). O caminho e o token são comparados sem pontos e traço, e a
	// consulta usa o CPF normalizado (o banco guarda só dígitos).
	if !isEnrollmentAdmin(c) {
		userCPF := normalizeEnrollmentCPF(middlewares.GetUserCPF(c))
		if userCPF == "" || cpf != userCPF {
			c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado: você só pode visualizar suas próprias inscrições"})
			return
		}
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))

	if page < 1 {
		page = 1
	}

	if limit < 1 || limit > 1000 {
		limit = 10
	}

	offset := (page - 1) * limit

	// Build filters for user's enrollments
	filter := map[string]interface{}{
		"cpf": cpf,
	}

	// Add status filter if provided
	if status := c.Query("status"); status != "" {
		filter["status"] = status
	}

	inscricoes, total, err := h.service.ListByCPF(c.Request.Context(), cpf, filter, offset, limit)
	if err != nil {
		response.FromError(c, err, "Erro ao listar inscrições do usuário")
		return
	}

	// Calculate remaining vacancies for all enrollments in a single batched query
	if err := h.populateRemainingVacanciesForEnrollments(c, inscricoes); err != nil {
		response.FromError(c, err, "Erro ao calcular vagas restantes")
		return
	}

	// Enrich enrollments with personal info from citizen snapshots
	h.service.EnrichMultipleWithPersonalInfo(c.Request.Context(), inscricoes)

	totalPages := (total + limit - 1) / limit

	// Transform enrollments to include course information and personal_info
	enrollmentsData := make([]gin.H, len(inscricoes))
	for i, inscricao := range inscricoes {
		enrollmentsData[i] = gin.H{
			"id":              inscricao.ID,
			"course_id":       inscricao.CursoID,
			"cpf":             inscricao.CPF,
			"name":            inscricao.Name,
			"email":           inscricao.Email,
			"phone":           inscricao.Phone,
			"status":          inscricao.Status,
			"custom_fields":   inscricao.CustomFieldsData,
			"admin_notes":     inscricao.AdminNotes,
			"reason":          inscricao.Reason,
			"certificate_url": inscricao.CertificateURL,
			"enrolled_unit":   inscricao.EnrolledUnit,
			"enrolled_at":     inscricao.EnrolledAt,
			"updated_at":      inscricao.UpdatedAt,
			"curso":           inscricao.Curso,
			"personal_info":   inscricao.PersonalInfo,
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enrollments": enrollmentsData,
			"pagination": gin.H{
				"page":        page,
				"limit":       limit,
				"total":       total,
				"total_pages": totalPages,
			},
		},
	})
}

// @Summary      Trocar turma/horário de inscrição
// @Description  Permite ao cidadão trocar de turma em uma inscrição existente. Deve ser feito com a antecedência mínima do início da aula configurada em ENROLLMENT_SCHEDULE_CHANGE_DEADLINE_HOURS (48h por padrão). A troca para a turma em que a inscrição já está é recusada com 400 ("você já está nesta turma"). Se a inscrição estava aprovada, volta para status pendente.
// @Tags         enrollments
// @Accept       json
// @Produce      json
// @Param        enrollmentId path      string                         true  "UUID da inscrição"
// @Param        request      body      models.ScheduleChangeRequest   true  "Dados da nova turma"
// @Success      200          {object}  models.Inscricao
// @Failure      400          {object}  response.ErrorResponse
// @Failure      403          {object}  response.ErrorResponse
// @Failure      404          {object}  response.ErrorResponse
// @Failure      500          {object}  response.ErrorResponse
// @Router       /api/v1/enrollments/{enrollmentId}/schedule [put]
func (h *InscricaoHandler) ChangeSchedule(c *gin.Context) {
	enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
		return
	}

	// Get user CPF from token
	userCPF := middlewares.GetUserCPF(c)
	if userCPF == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "CPF do usuário não encontrado no token"})
		return
	}

	var request models.ScheduleChangeRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
		return
	}

	inscricao, err := h.service.ChangeSchedule(c.Request.Context(), enrollmentID, userCPF, &request)
	if err != nil {
		response.FromError(c, err, "Erro ao trocar de turma")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    inscricao,
		"message": "Turma alterada com sucesso",
	})
}

// respondCreateInscricaoError responde as falhas de criação de inscrição.
// Regras de negócio (Validation), duplicidade (Conflict) e ausência (NotFound)
// seguem response.FromError — a mensagem pública chega íntegra ao portal.
func respondCreateInscricaoError(c *gin.Context, err error) {
	response.FromError(c, err, "Erro ao criar inscrição")
}
