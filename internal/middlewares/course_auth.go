package middlewares

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/handlers/v1/response"
	"github.com/prefeitura-rio/app-go-api/internal/models"
)

const (
	courseLoadedCursoKey = "course_loaded_curso"
)

func isCursosEditor(c *gin.Context) bool {
	return HasRole(c, "go:cursos:editor")
}

func hasCourseOrgaoScope(c *gin.Context) bool {
	return len(GetUserSecretariaOrgaoIDs(c)) > 0 || GetUserOrgaoID(c) != ""
}

// courseOrgaoInScope reports whether orgaoID is within the caller's authorized
// scope, considering both the CPF→secretaria mapping and a single go:orgao role.
// This mirrors hasCourseOrgaoScope (either source grants access) so that a caller
// authorized by CourseAuthorization is never denied by CourseOwnershipCheck for a
// course in the other source's scope.
func courseOrgaoInScope(c *gin.Context, orgaoID string) bool {
	if slices.Contains(GetUserSecretariaOrgaoIDs(c), orgaoID) {
		return true
	}
	userOrgao := GetUserOrgaoID(c)
	return userOrgao != "" && userOrgao == orgaoID
}

// CourseAuthorization allows only total admins, go:cursos:casa_civil, or go:cursos:editor
// with secretaria/orgao scope. Secretaria alone is not enough.
func CourseAuthorization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			c.Next()
			return
		}

		if isCursosEditor(c) && hasCourseOrgaoScope(c) {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
		c.Abort()
	}
}

// hasCourseGestaoProfile reports whether the caller holds a profile that
// manages courses and enrollments: total admin, go:cursos:casa_civil or
// go:cursos:editor. It says nothing about the editor's orgao scope, which only
// the RBAC middlewares (RBAC_ENABLED) check.
func hasCourseGestaoProfile(c *gin.Context) bool {
	return IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") || isCursosEditor(c)
}

// CourseGestaoAuthorization guards the management routes of courses and
// enrollments that no other always-on middleware covers (GET /users/:userId/courses
// lists every course of an orgao, drafts and courses under review included;
// GET/PUT/DELETE /courses/:courseId, send-to-review, request-deletion,
// request-changes, the manual and bulk enrollment writes and the import job
// status). Only total admins, go:cursos:casa_civil and go:cursos:editor pass;
// anyone else (citizens, other modules' profiles) gets 403.
//
// Unlike CourseAuthorization it is applied always, regardless of
// RBAC_ENABLED (DEV-506, DEV-1101): with RBAC off the RBAC middlewares are
// no-ops and any authenticated user would read and write the courses and the
// enrollments (CPF, name and contacts of the enrolled) of any secretaria. With
// RBAC on, the RBAC middlewares run next and check the editor's orgao scope.
func CourseGestaoAuthorization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if hasCourseGestaoProfile(c) {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
		c.Abort()
	}
}

// CourseOrgaoParamScope lets total admins and go:cursos:casa_civil through and,
// for go:cursos:editor, only when the orgao in the path parameter param is in
// the caller's secretaria/orgao scope (the same rule as CourseOwnershipCheck).
// Anyone else gets 403.
func CourseOrgaoParamScope(param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			c.Next()
			return
		}

		if isCursosEditor(c) {
			if courseOrgaoInScope(c, c.Param(param)) {
				c.Next()
				return
			}
			c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado: órgão não pertence à sua secretaria"})
			c.Abort()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
		c.Abort()
	}
}

// CourseListFilter scopes list queries. Without a cursos role, results are empty
// (secretaria alone does not grant access).
func CourseListFilter() gin.HandlerFunc {
	return func(c *gin.Context) {
		filters := make(map[string]interface{})
		if !IsAdmin(c) && !HasRole(c, "go:cursos:casa_civil") {
			if isCursosEditor(c) {
				secretariaIDs := GetUserSecretariaOrgaoIDs(c)
				if len(secretariaIDs) > 0 {
					filters["orgao_id IN"] = secretariaIDs
				} else if orgaoID := GetUserOrgaoID(c); orgaoID != "" {
					filters["orgao_id"] = orgaoID
				} else {
					filters["_no_results"] = true
				}
			} else {
				filters["_no_results"] = true
			}
		}
		c.Set("course_filters", filters)
		c.Next()
	}
}

// CourseListProfileFilter is the part of CourseListFilter that does not depend on
// the orgao scope: a caller without a Cursos profile (total admin,
// go:cursos:casa_civil or go:cursos:editor) gets an empty list (`_no_results`),
// not a 403, so a client that already calls the list routes keeps getting 200.
//
// Unlike CourseListFilter it is applied always, regardless of RBAC_ENABLED
// (DEV-1107): with RBAC off CourseListFilter is a no-op and GET /courses and
// GET /courses/drafts would list drafts and courses under review of every
// orgao to any authenticated user. It never narrows what a Cursos profile
// sees; the editor's orgao/secretaria scope stays with CourseListFilter, which
// runs next only when RBAC is on.
func CourseListProfileFilter() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsAdmin(c) && !HasRole(c, "go:cursos:casa_civil") && !isCursosEditor(c) {
			c.Set("course_filters", map[string]interface{}{"_no_results": true})
		}
		c.Next()
	}
}

func GetCourseFilters(c *gin.Context) map[string]interface{} {
	if filters, exists := c.Get("course_filters"); exists {
		if f, ok := filters.(map[string]interface{}); ok {
			return f
		}
	}
	return make(map[string]interface{})
}

// CourseOrgaoInjector: only total admins / casa_civil may create courses.
// Editors and secretaria-only users are denied.
func CourseOrgaoInjector() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isCursosEditor(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Editores não têm permissão para criar cursos"})
			c.Abort()
			return
		}

		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para criar: órgão não identificado"})
		c.Abort()
	}
}

// CourseDraftAuthorization permite criar rascunho para admin, go:cursos:casa_civil
// e go:cursos:editor com escopo de secretaria/orgao.
// Editores são permitidos porque duplicação de curso é semanticamente diferente
// de criação avulsa (bloqueada por CourseOrgaoInjector em POST /courses).
//
// A regra não depende de dado do curso: o roteador a aplica sempre, com
// RBAC_ENABLED ligado ou não (DEV-1076). Com o RBAC desligado nenhuma
// secretaria é resolvida, então o escopo do Editor é só o grupo go:orgao:{id};
// o órgão do corpo é conferido no handler (CreateDraft).
func CourseDraftAuthorization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			c.Next()
			return
		}
		if isCursosEditor(c) && hasCourseOrgaoScope(c) {
			c.Next()
			return
		}
		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para criar rascunho"})
		c.Abort()
	}
}

type courseLoaderFunc func(ctx context.Context, id int) (orgaoID string, found bool, err error)

type enrollmentCPFLoaderFunc func(ctx context.Context, enrollmentID uuid.UUID) (cpf string, found bool, err error)

func CourseOwnershipCheck(loader courseLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("courseId"))

		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
			c.Abort()
			return
		}

		authorizeCourseOwnership(c, loader, id)
	}
}

// authorizeCourseOwnership loads course id and lets the request through only
// for admin / go:cursos:casa_civil, or go:cursos:editor when the course's orgao
// is in the caller's scope. It is the body of CourseOwnershipCheck, shared with
// middlewares that resolve the course from another resource (JobAccess).
func authorizeCourseOwnership(c *gin.Context, loader courseLoaderFunc, id int) {
	orgaoID, found, err := loader(c.Request.Context(), id)

	if err != nil {
		response.FromError(c, err, "Erro ao buscar curso")
		c.Abort()
		return
	}

	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "Curso não encontrado"})
		c.Abort()
		return
	}

	c.Set(courseLoadedCursoKey, orgaoID)

	if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
		c.Next()
		return
	}

	if isCursosEditor(c) {
		if courseOrgaoInScope(c, orgaoID) {
			c.Next()
			return
		}
		c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado: curso não pertence à sua secretaria"})
		c.Abort()
		return
	}

	c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
	c.Abort()
}

// CourseOrgaoUpdateScope guards PUT /courses/:courseId against an editor moving
// a course out of their scope. CourseOwnershipCheck only validates the course's
// current orgao; the body's orgao_id is untrusted input and is persisted as-is
// (an omitted field is persisted as empty), so for go:cursos:editor the value
// that would be written must be within the caller's secretaria/orgao scope —
// the same rule CreateDraft applies. Admin and go:cursos:casa_civil may move
// courses freely. The body is restored for the handler.
func CourseOrgaoUpdateScope() gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") || !isCursosEditor(c) {
			c.Next()
			return
		}

		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
			c.Abort()
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))

		var payload struct {
			OrgaoID string `json:"orgao_id"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
			c.Abort()
			return
		}

		if !courseOrgaoInScope(c, payload.OrgaoID) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Acesso negado: orgão do curso não pertence à sua secretaria",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// CanCurateCourses reports whether the caller holds the curation of courses:
// total admin or go:cursos:casa_civil. Only the curation approves, publishes,
// returns a course under review and deletes a course that left the draft
// stage; go:cursos:editor (Editor da secretaria) does not (PREF-11, PREF-38).
func CanCurateCourses(c *gin.Context) bool {
	return IsAdmin(c) || HasRole(c, "go:cursos:casa_civil")
}

// courseStatusLoaderFunc loads the current status of course id (derived
// statuses included: Normalize maps them back to published).
type courseStatusLoaderFunc func(ctx context.Context, id int) (status models.StatusCurso, found bool, err error)

// The curation guards below (DEV-1038, DEV-1066) are applied always,
// regardless of RBAC_ENABLED, like the status rule of vagas (VagaHandler.Update)
// and the DEV-478/DEV-506 guards: with the RBAC off the course middlewares are
// no-ops and any authenticated caller could create a published course, approve,
// publish, return and delete courses. They run after
// CourseAuthorization/CourseOwnershipCheck, which still decide the caller's
// scope; these only decide who may do what, by the course status (data the
// gateway cannot see) or by the status the route writes.

func abortCourseCuradoria(c *gin.Context, message string) {
	c.JSON(http.StatusForbidden, gin.H{"error": message})
	c.Abort()
}

// courseStatusFor parses :courseId and loads the course status for a guard.
// It writes the error response and returns ok=false when the request must stop.
func courseStatusFor(c *gin.Context, loader courseStatusLoaderFunc) (models.StatusCurso, bool) {
	id, err := strconv.Atoi(c.Param("courseId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
		c.Abort()
		return "", false
	}

	status, found, err := loader(c.Request.Context(), id)
	if err != nil {
		response.FromError(c, err, "Erro ao buscar curso")
		c.Abort()
		return "", false
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "Curso não encontrado"})
		c.Abort()
		return "", false
	}
	return status, true
}

// CourseApprovalAuthorization guards PUT /courses/:courseId/approve, which
// publishes the course: only the curation (CanCurateCourses) passes.
func CourseApprovalAuthorization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanCurateCourses(c) {
			c.Next()
			return
		}
		abortCourseCuradoria(c, "Apenas a curadoria da Casa Civil pode aprovar e publicar cursos")
	}
}

// CourseCreateAuthorization guards POST /courses, which writes the course
// already published (status opened), without going through the review: only
// the curation (CanCurateCourses) passes (DEV-1066). It does not depend on the
// course, so it stays correct with RBAC_ENABLED off, where CourseAuthorization
// and CourseOrgaoInjector are no-ops.
func CourseCreateAuthorization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanCurateCourses(c) {
			c.Next()
			return
		}
		abortCourseCuradoria(c, "Apenas a curadoria da Casa Civil pode criar um curso já publicado; crie um rascunho e envie para revisão")
	}
}

// CourseRequestChangesAuthorization guards PUT /courses/:courseId/request-changes.
// The curation returns any course; the editor only proposes an edit of a
// published course (published → needs_changes, derived statuses included). A
// course under review is returned only by the curation.
func CourseRequestChangesAuthorization(loader courseStatusLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanCurateCourses(c) {
			c.Next()
			return
		}

		status, ok := courseStatusFor(c, loader)
		if !ok {
			return
		}
		if status.Normalize() == models.StatusCursoPublished {
			c.Next()
			return
		}
		abortCourseCuradoria(c, "Apenas a curadoria da Casa Civil pode devolver para edição um curso que não está publicado")
	}
}

// CourseDeleteAuthorization guards DELETE /courses/:courseId. The curation
// deletes any course; the editor only deletes a draft (outside the draft stage
// it proposes the deletion with request-deletion).
func CourseDeleteAuthorization(loader courseStatusLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanCurateCourses(c) {
			c.Next()
			return
		}

		status, ok := courseStatusFor(c, loader)
		if !ok {
			return
		}
		if status.Normalize() == models.StatusCursoDraft {
			c.Next()
			return
		}
		abortCourseCuradoria(c, "Apenas a curadoria da Casa Civil pode excluir um curso fora de rascunho; proponha a exclusão")
	}
}

// CourseStatusChangeAuthorization guards PUT /courses/:courseId against a
// status change. The PUT writes the whole course, status included, without
// CanTransitionTo, so the curation moves the status as it wants but any other
// caller must send the status the course already has (compared after
// Normalize, so legacy and derived values of the same status are the same).
// The body is restored for the handler.
func CourseStatusChangeAuthorization(loader courseStatusLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanCurateCourses(c) {
			c.Next()
			return
		}

		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
			c.Abort()
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))

		var payload struct {
			Status models.StatusCurso `json:"status"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos: " + err.Error()})
			c.Abort()
			return
		}

		current, ok := courseStatusFor(c, loader)
		if !ok {
			return
		}
		if payload.Status.Normalize() == current.Normalize() {
			c.Next()
			return
		}
		abortCourseCuradoria(c, "Apenas a curadoria da Casa Civil pode mudar o status de um curso pela edição")
	}
}

func GetLoadedCursoOrgaoID(c *gin.Context) string {
	if v, exists := c.Get(courseLoadedCursoKey); exists {
		if id, ok := v.(string); ok {
			return id
		}
	}
	return ""
}

// CourseEnrollmentSingleAccess authorizes GET/DELETE /courses/:courseId/enrollments/:enrollmentId.
//
// Allows:
//   - citizen self-access: CPF do token bate com CPF da inscrição
//   - admin / go:cursos:casa_civil: acesso irrestrito (ownership check valida que curso existe)
//   - go:cursos:editor com escopo de órgão: apenas se o curso pertencer ao seu órgão
func CourseEnrollmentSingleAccess(courseLoader courseLoaderFunc, enrollmentCPFLoader enrollmentCPFLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
			c.Abort()
			return
		}

		enrollmentCPF, found, err := enrollmentCPFLoader(c.Request.Context(), enrollmentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Erro ao verificar inscrição"})
			c.Abort()
			return
		}
		if !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
			c.Abort()
			return
		}

		userCPF := GetUserCPF(c)
		if userCPF != "" && enrollmentCPF == userCPF {
			c.Next()
			return
		}

		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			CourseOwnershipCheck(courseLoader)(c)
			return
		}

		if HasRole(c, "go:cursos:editor") {
			CourseOwnershipCheck(courseLoader)(c)
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado"})
		c.Abort()
	}
}

const enrollmentListSelfAccessKey = "enrollment_list_self_access"

func digitsOnly(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

// isEnrollmentListSelfSearch reports whether ?search= is the caller's own CPF
// (digits-only compare, so a formatted CPF matches too). A token without CPF
// never matches.
func isEnrollmentListSelfSearch(c *gin.Context) bool {
	cpfDigits := digitsOnly(GetUserCPF(c))
	return cpfDigits != "" && digitsOnly(c.Query("search")) == cpfDigits
}

// IsEnrollmentListSelfAccess reports whether CourseEnrollmentListAccess (or
// CourseEnrollmentListProfileAccess) allowed the request because search CPF
// matches the JWT CPF (citizen self-read).
func IsEnrollmentListSelfAccess(c *gin.Context) bool {
	v, ok := c.Get(enrollmentListSelfAccessKey)
	if !ok {
		return false
	}
	flag, _ := v.(bool)
	return flag
}

// CourseEnrollmentListAccess authorizes GET /courses/:courseId/enrollments.
//
// Allows:
//   - admin / go:cursos:casa_civil / go:cursos:editor with org ownership (same as
//     CourseAuthorization + CourseOwnershipCheck)
//   - citizen self-read when ?search= matches the JWT CPF (digits-only compare)
//
// Self-read sets IsEnrollmentListSelfAccess so the handler can omit the
// course-wide enrollment summary (search already scopes the list).
func CourseEnrollmentListAccess(loader courseLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if isEnrollmentListSelfSearch(c) {
			id, err := strconv.Atoi(c.Param("courseId"))
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "ID do curso inválido"})
				c.Abort()
				return
			}
			orgaoID, found, err := loader(c.Request.Context(), id)
			if err != nil {
				response.FromError(c, err, "Erro ao buscar curso")
				c.Abort()
				return
			}
			if !found {
				c.JSON(http.StatusNotFound, gin.H{"error": "Curso não encontrado"})
				c.Abort()
				return
			}
			c.Set(courseLoadedCursoKey, orgaoID)
			c.Set(enrollmentListSelfAccessKey, true)
			c.Next()
			return
		}

		if IsAdmin(c) || HasRole(c, "go:cursos:casa_civil") {
			CourseOwnershipCheck(loader)(c)
			return
		}

		if isCursosEditor(c) && hasCourseOrgaoScope(c) {
			CourseOwnershipCheck(loader)(c)
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
		c.Abort()
	}
}

// CourseEnrollmentListProfileAccess is the always-on profile check of GET
// /courses/:courseId/enrollments (DEV-1101): it lists the enrolled of a course,
// CPF, name and contacts included. Only the Cursos profiles of
// hasCourseGestaoProfile and the citizen reading their own record (?search= is
// the JWT CPF) pass; anyone else gets 403 before the course is read.
//
// It does not check the editor's orgao scope nor that the course exists: with
// RBAC_ENABLED on, CourseEnrollmentListAccess runs next and does. The self
// access flag is set here too, so with RBAC off the self-read also omits the
// course-wide enrollment summary.
func CourseEnrollmentListProfileAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isEnrollmentListSelfSearch(c) {
			c.Set(enrollmentListSelfAccessKey, true)
			c.Next()
			return
		}

		if hasCourseGestaoProfile(c) {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Sem permissão para acessar este recurso"})
		c.Abort()
	}
}

// CourseEnrollmentSingleProfileAccess is the always-on profile check of GET and
// DELETE /courses/:courseId/enrollments/:enrollmentId (DEV-1101): the Cursos
// profiles of hasCourseGestaoProfile pass, and so does the citizen whose CPF
// (JWT) owns the enrollment (the Superapp reads and cancels the own
// enrollment). Anyone else gets 403.
//
// It does not check the editor's orgao scope: with RBAC_ENABLED on,
// CourseEnrollmentSingleAccess runs next and does. The enrollment is looked up
// only for a caller without a Cursos profile, so the staff pays no extra read.
func CourseEnrollmentSingleProfileAccess(enrollmentCPFLoader enrollmentCPFLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if hasCourseGestaoProfile(c) {
			c.Next()
			return
		}

		enrollmentID, err := uuid.Parse(c.Param("enrollmentId"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID da inscrição inválido"})
			c.Abort()
			return
		}

		enrollmentCPF, found, err := enrollmentCPFLoader(c.Request.Context(), enrollmentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Erro ao verificar inscrição"})
			c.Abort()
			return
		}
		if !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "inscrição não encontrada"})
			c.Abort()
			return
		}

		if userCPF := GetUserCPF(c); userCPF != "" && enrollmentCPF == userCPF {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado"})
		c.Abort()
	}
}
