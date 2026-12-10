package router

import (
	"context"
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/wire"
)

// registerTypesenseRoutes registers the Typesense search routes. Every route
// here must carry a Swagger @Router annotation: Heimdall builds its
// endpoint→action mappings from the generated spec and denies unmapped routes.
func registerTypesenseRoutes(apiV1 *gin.RouterGroup, h *v1.TypesenseHandler) {
	apiV1.POST("/typesense/multi-search", h.SearchMultiCollection)
	apiV1.POST("/typesense/cursos/search", h.SearchCursos)
	apiV1.POST("/typesense/empregos/search", h.SearchEmpregos)
	apiV1.Group("/typesense/collections").POST("/:collection/documents/search", h.SearchDocuments)
}

// registerCoreRoutes registers all core (non-empregabilidade) API routes.
func registerCoreRoutes(apiV1, apiPublic *gin.RouterGroup, app *wire.ApplicationContainer, cfg *config.AppConfig) {
	registerLookup(apiV1.Group("/empregos"), app.EmpregoHandler)
	registerLookup(apiV1.Group("/acessibilidades"), app.AcessibilidadeHandler)
	registerLookup(apiV1.Group("/categorias"), app.CategoriaHandler)
	registerLookup(apiV1.Group("/empresas"), app.EmpresaHandler)
	registerLookup(apiV1.Group("/escolaridades"), app.EscolaridadeHandler)
	registerLookup(apiV1.Group("/instituicoes"), app.InstituicaoHandler)

	if app.TypesenseHandler != nil {
		registerTypesenseRoutes(apiV1, app.TypesenseHandler)
	}

	cursoLoader := func(ctx context.Context, id int) (orgaoID string, found bool, err error) {
		curso, err := app.CursoService.GetByID(ctx, id)
		if err != nil {
			return "", false, err
		}
		if curso == nil {
			return "", false, nil
		}
		return curso.OrgaoID, true, nil
	}

	cursoStatusLoader := func(ctx context.Context, id int) (status models.StatusCurso, found bool, err error) {
		curso, err := app.CursoService.GetByID(ctx, id)
		if err != nil {
			return "", false, err
		}
		if curso == nil {
			return "", false, nil
		}
		return curso.Status, true, nil
	}

	ownershipCheck := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseOwnershipCheck(cursoLoader))
	courseAuth := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseAuthorization())
	courseOrgaoInjector := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseOrgaoInjector())
	// A listagem de gestão (GET /courses e /courses/drafts) devolve rascunhos e
	// cursos em curadoria de qualquer órgão: quem não tem perfil de Cursos recebe a
	// lista vazia com RBAC_ENABLED ligado ou não (DEV-1107). Só o escopo de órgão
	// do editor depende do RBAC.
	courseListProfile := middlewares.CourseListProfileFilter()
	courseListFilter := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseListFilter())
	courseOrgaoUpdateScope := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseOrgaoUpdateScope())
	// A curadoria (admin total e go:cursos:casa_civil) é a única que cria curso
	// já publicado, aprova, publica, devolve curso em revisão e exclui curso fora
	// de rascunho (DEV-1038, DEV-1066, PREF-11/PREF-38). Estas checagens dependem
	// do status do curso, que o gateway não vê, e valem sempre, com
	// RBAC_ENABLED ligado ou não (como a regra de vaga publicada): o Editor só
	// envia para revisão, propõe edição de curso publicado, propõe exclusão,
	// exclui rascunho e salva sem mudar o status.
	courseCreateAuth := middlewares.CourseCreateAuthorization()
	// POST /courses/draft grava um rascunho no órgão que o corpo informar: só
	// admin total, go:cursos:casa_civil e go:cursos:editor com escopo de órgão
	// passam (DEV-1076). A regra não depende de dado do curso, então vale sempre,
	// com RBAC_ENABLED ligado ou não: com o RBAC desligado courseAuth vira no-op e
	// qualquer autenticado, cidadão inclusive, gravava rascunho em qualquer órgão.
	// O órgão do corpo do Editor é conferido no handler.
	courseDraftAuth := middlewares.CourseDraftAuthorization()
	courseApprovalAuth := middlewares.CourseApprovalAuthorization()
	courseRequestChangesAuth := middlewares.CourseRequestChangesAuthorization(cursoStatusLoader)
	courseDeleteAuth := middlewares.CourseDeleteAuthorization(cursoStatusLoader)
	courseStatusChangeAuth := middlewares.CourseStatusChangeAuthorization(cursoStatusLoader)
	// Gestão de curso e de inscrições exige perfil de Cursos (admin total,
	// go:cursos:casa_civil ou go:cursos:editor) sempre, com RBAC_ENABLED ligado ou
	// não (DEV-1101): com o RBAC desligado courseAuth, ownershipCheck,
	// enrollmentListAccess, enrollmentSingleAccess e jobAccess viram no-op e, sem
	// estas checagens, qualquer autenticado listaria os inscritos (CPF, nome e
	// contatos) de qualquer curso e criaria, excluiria e mudaria inscrições e
	// cursos. O escopo de órgão do editor segue com o RBAC. O cidadão mantém só o
	// próprio registro: a lista com ?search= igual ao próprio CPF e a própria
	// inscrição (o Superapp a lê e a cancela por DELETE). Cada checagem roda antes
	// da correspondente do RBAC, para o 403 sair antes de qualquer leitura.
	courseGestaoAuth := middlewares.CourseGestaoAuthorization()
	enrollmentListProfile := middlewares.CourseEnrollmentListProfileAccess()
	enrollmentListAccess := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseEnrollmentListAccess(cursoLoader))

	enrollmentCPFLoader := func(ctx context.Context, id uuid.UUID) (string, bool, error) {
		insc, err := app.InscricaoService.GetByID(ctx, id)
		if err != nil {
			return "", false, err
		}
		if insc == nil {
			return "", false, nil
		}
		return insc.CPF, true, nil
	}
	enrollmentSingleProfile := middlewares.CourseEnrollmentSingleProfileAccess(enrollmentCPFLoader)
	enrollmentSingleAccess := rbacMiddleware(cfg.App.RBACEnabled,
		middlewares.CourseEnrollmentSingleAccess(cursoLoader, enrollmentCPFLoader))

	courses := apiV1.Group("/courses")
	{
		courses.POST("", courseAuth, courseOrgaoInjector, courseCreateAuth, app.CourseHandler.Create)
		courses.POST("/draft", courseAuth, courseDraftAuth, app.CourseHandler.CreateDraft)
		courses.GET("", courseListProfile, courseListFilter, app.CourseHandler.List)
		courses.GET("/drafts", courseListProfile, courseListFilter, app.CourseHandler.ListDrafts)
		courses.GET("/:courseId", courseGestaoAuth, courseAuth, ownershipCheck, app.CourseHandler.GetByID)
		courses.DELETE("/:courseId", courseGestaoAuth, courseAuth, ownershipCheck, courseDeleteAuth, app.CourseHandler.Delete)
		courses.PUT("/:courseId", courseGestaoAuth, courseAuth, ownershipCheck, courseOrgaoUpdateScope, courseStatusChangeAuth, app.CourseHandler.Update)
		courses.PUT("/:courseId/send-to-review", courseGestaoAuth, courseAuth, ownershipCheck, app.CourseHandler.SendToReview)
		courses.PUT("/:courseId/approve", courseAuth, ownershipCheck, courseApprovalAuth, app.CourseHandler.Approve)
		courses.PUT("/:courseId/request-changes", courseGestaoAuth, courseAuth, ownershipCheck, courseRequestChangesAuth, app.CourseHandler.RequestChanges)
		courses.PUT("/:courseId/request-deletion", courseGestaoAuth, courseAuth, ownershipCheck, app.CourseHandler.RequestDeletion)
		courses.POST("/:courseId/enrollments", app.InscricaoHandler.Create)
		courses.POST("/:courseId/enrollments/manual", courseGestaoAuth, courseAuth, ownershipCheck, app.InscricaoHandler.CreateManual)
		courses.POST("/:courseId/enrollments/import", courseGestaoAuth, courseAuth, ownershipCheck, app.InscricaoHandler.Import)
		courses.GET("/:courseId/enrollments", enrollmentListProfile, enrollmentListAccess, app.InscricaoHandler.List)
		// Mudança de status em lote é gestão do curso: courseAuth e ownershipCheck, sem
		// o atalho de leitura do cidadão de enrollmentListAccess (?search= com o
		// próprio CPF), que vale só para o GET da lista (DEV-1100). O cidadão cancela a
		// própria inscrição pela rota individual. O handler grava só inscrições do curso
		// do caminho, com o RBAC ligado ou não. O perfil de Cursos vale sempre, com o
		// RBAC ligado ou não (DEV-1101).
		courses.PUT("/:courseId/enrollments/status", courseGestaoAuth, courseAuth, ownershipCheck, app.InscricaoHandler.UpdateStatus)
		courses.PUT("/:courseId/enrollments/:enrollmentId", app.InscricaoHandler.Update)
		courses.PUT("/:courseId/enrollments/:enrollmentId/status", enrollmentSingleAccess, app.InscricaoHandler.UpdateIndividualStatus)
		courses.GET("/:courseId/enrollments/:enrollmentId", enrollmentSingleProfile, enrollmentSingleAccess, app.InscricaoHandler.GetByID)
		courses.PUT("/:courseId/enrollments/:enrollmentId/certificate", enrollmentSingleAccess, app.InscricaoHandler.UpdateCertificate)
		courses.DELETE("/:courseId/enrollments/:enrollmentId", enrollmentSingleProfile, enrollmentSingleAccess, app.InscricaoHandler.Delete)
	}

	jobCursoLoader := func(ctx context.Context, id uuid.UUID) (int, bool, error) {
		job, err := app.JobService.GetByID(ctx, id)
		if err != nil {
			return 0, false, err
		}
		if job == nil {
			return 0, false, nil
		}
		var metadata models.EnrollmentImportMetadata
		if len(job.Metadata) == 0 || json.Unmarshal(job.Metadata, &metadata) != nil {
			return 0, true, nil
		}
		return metadata.CursoID, true, nil
	}
	jobAccess := rbacMiddleware(cfg.App.RBACEnabled, middlewares.JobAccess(jobCursoLoader, cursoLoader))

	apiV1.Group("/jobs").GET("/:jobId/status", courseGestaoAuth, jobAccess, app.JobHandler.GetStatus)
	// Lista todos os cursos do órgão (rascunhos e em revisão incluídos): exige
	// perfil de Cursos mesmo com RBAC_ENABLED=false (DEV-506); com o RBAC
	// ligado, o editor só lista órgão do seu escopo.
	userCoursesScope := rbacMiddleware(cfg.App.RBACEnabled, middlewares.CourseOrgaoParamScope("userId"))
	apiV1.Group("/users").GET("/:userId/courses", courseGestaoAuth, userCoursesScope, app.CourseHandler.ListByUser)
	enrollments := apiV1.Group("/enrollments")
	enrollments.GET("/user/:cpf", app.InscricaoHandler.ListByUser)
	enrollments.PUT("/:enrollmentId/schedule", app.InscricaoHandler.ChangeSchedule)

	// A gestão das oportunidades MEI (mutações, rascunhos) e a mudança de status
	// das propostas exigem perfil de gestão MEI mesmo com RBAC_ENABLED=false
	// (DEV-478). O GET por id esconde rascunhos e as listagens de propostas
	// checam o perfil, a posse do CNPJ ou as ReadPermissions no handler.
	meiGestaoAuth := middlewares.MEIGestaoAuthorization()
	oportunidades := apiV1.Group("/oportunidades-mei")
	{
		oportunidades.POST("", meiGestaoAuth, app.OportunidadeMEIHandler.Create)
		oportunidades.POST("/draft", meiGestaoAuth, app.OportunidadeMEIHandler.CreateDraft)
		oportunidades.GET("", app.OportunidadeMEIHandler.List)
		oportunidades.GET("/drafts", meiGestaoAuth, app.OportunidadeMEIHandler.ListDrafts)
		oportunidades.GET("/:id", app.OportunidadeMEIHandler.GetByID)
		oportunidades.PUT("/:id", meiGestaoAuth, app.OportunidadeMEIHandler.Update)
		oportunidades.PUT("/:id/publish", meiGestaoAuth, app.OportunidadeMEIHandler.Publish)
		oportunidades.DELETE("/:id", meiGestaoAuth, app.OportunidadeMEIHandler.Delete)
		oportunidades.POST("/:id/propostas", app.PropostaMEIHandler.Create)
		oportunidades.GET("/:id/propostas", app.PropostaMEIHandler.List)
		oportunidades.PUT("/:id/propostas/status", meiGestaoAuth, app.PropostaMEIHandler.UpdateStatusBulk)
		oportunidades.GET("/:id/propostas/:propostaId", app.PropostaMEIHandler.GetByID)
		oportunidades.PUT("/:id/propostas/:propostaId", app.PropostaMEIHandler.Update)
		oportunidades.PUT("/:id/propostas/:propostaId/status", meiGestaoAuth, app.PropostaMEIHandler.UpdateStatus)
		oportunidades.DELETE("/:id/propostas/:propostaId", app.PropostaMEIHandler.Delete)
	}
	apiV1.Group("/propostas-mei").GET("/por-empresa", app.PropostaMEIHandler.ListByMEIEmpresa)

	apiPublic.GET("/courses", app.CourseHandler.ListPublic)
	apiPublic.GET("/courses/:courseId", app.CourseHandler.GetByIDPublic)
	apiPublic.GET("/oportunidades-mei", app.OportunidadeMEIHandler.List)
	apiPublic.GET("/oportunidades-mei/:id", app.OportunidadeMEIHandler.GetByID)
}
