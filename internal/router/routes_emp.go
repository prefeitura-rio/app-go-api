package router

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/config"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/wire"
)

// registerEmpregabilidadeRoutes registers all empregabilidade API routes.
func registerEmpregabilidadeRoutes(apiV1, apiPublic *gin.RouterGroup, app *wire.ApplicationContainer, cfg *config.AppConfig) {
	emp := apiV1.Group("/empregabilidade")

	// Lookup tables
	registerLookup(emp.Group("/regimes-contratacao"), app.EmpRegimeContratacaoHandler)
	registerLookup(emp.Group("/modelos-trabalho"), app.EmpModeloTrabalhoHandler)
	registerLookup(emp.Group("/tipos-pcd"), app.EmpTipoPCDHandler)
	registerLookup(emp.Group("/idiomas"), app.EmpIdiomaHandler)
	registerLookup(emp.Group("/niveis-idioma"), app.EmpNivelIdiomaHandler)
	registerLookup(emp.Group("/escolaridades"), app.EmpEscolaridadeHandler)
	registerLookup(emp.Group("/tipos-conquista"), app.EmpTipoConquistaHandler)
	registerLookup(emp.Group("/situacoes-atual"), app.EmpSituacaoAtualHandler)
	registerLookup(emp.Group("/disponibilidades"), app.EmpDisponibilidadeHandler)
	registerLookup(emp.Group("/zonas"), app.EmpZonaHandler)

	// Empresas
	empEmpresas := emp.Group("/empresas")
	{
		empEmpresas.POST("", app.EmpEmpresaHandler.Create)
		empEmpresas.GET("", app.EmpEmpresaHandler.List)
		empEmpresas.GET("/consulta-cnpj/:cnpj", app.EmpEmpresaHandler.ConsultaCNPJ)
		empEmpresas.GET("/:cnpj", app.EmpEmpresaHandler.GetByID)
		empEmpresas.PUT("/:cnpj", app.EmpEmpresaHandler.Update)
		empEmpresas.DELETE("/:cnpj", app.EmpEmpresaHandler.Delete)
	}

	vagaLoader := func(ctx context.Context, id uuid.UUID) (*middlewares.VagaOwnershipInfo, error) {
		vaga, err := app.EmpVagaService.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if vaga == nil {
			return nil, nil
		}
		return &middlewares.VagaOwnershipInfo{
			OrgaoParceiroID: vaga.IDOrgaoParceiro,
			Published:       vaga.Status.IsPublished(),
		}, nil
	}

	catalogoAuth := rbacMiddleware(
		cfg.App.RBACEnabled,
		middlewares.EmpregabilidadeCatalogoAuthorization(),
	)

	// vagaAuth também protege o grupo /candidaturas mais abaixo nesta função.
	vagaAuth := rbacMiddleware(cfg.App.RBACEnabled, middlewares.VagaAuthorization())
	vagaOrgaoInjector := rbacMiddleware(cfg.App.RBACEnabled, middlewares.VagaOrgaoInjector())
	vagaListFilter := rbacMiddleware(cfg.App.RBACEnabled, middlewares.VagaListFilter())
	vagaOwnership := rbacMiddleware(cfg.App.RBACEnabled, middlewares.VagaOwnershipCheck(vagaLoader))
	vagaReadOwnership := rbacMiddleware(cfg.App.RBACEnabled, middlewares.VagaReadOwnershipCheck(vagaLoader))

	// Curadoria (DEV-126, DEV-1039): publicar, pausar, retomar, encerrar e
	// reativar vaga exigem admin, go:empregabilidade:admin ou editor_sem_curadoria.
	// Fora do rbacMiddleware de propósito: a regra não depende do escopo de órgão
	// e vale em qualquer ambiente, como a edição de vaga publicada (VagaHandler.Update).
	vagaPublicacao := middlewares.VagaPublicacaoAuthorization()
	// Alterar tipos PcD, zonas, idiomas e etapas de vaga já publicada, pausada ou
	// encerrada exige o mesmo perfil (DEV-1041, como o VagaHandler.Update). Fora
	// do rbacMiddleware pelo mesmo motivo, e depois de vagaOwnership, para o
	// escopo de órgão responder antes do status da vaga.
	vagaPublicadaCuradoria := middlewares.VagaPublicadaCuradoria(vagaLoader)

	// Vagas
	empVagas := emp.Group("/vagas")
	{
		empVagas.POST("", vagaAuth, vagaOrgaoInjector, app.EmpVagaHandler.Create)
		empVagas.POST("/draft", vagaAuth, vagaOrgaoInjector, app.EmpVagaHandler.Create)
		empVagas.GET("", vagaAuth, vagaListFilter, app.EmpVagaHandler.List)
		// Vagas recomendadas ao cidadão logado, pelo CPF do token: sem vagaAuth,
		// que é só dos perfis de gestão.
		empVagas.GET("/recomendadas", app.EmpVagaHandler.Recomendadas)
		empVagas.GET("/:id", vagaAuth, vagaReadOwnership, app.EmpVagaHandler.GetByID)
		empVagas.PUT("/:id", vagaAuth, vagaOrgaoInjector, vagaOwnership, app.EmpVagaHandler.Update)
		empVagas.DELETE("/:id", vagaAuth, vagaOwnership, app.EmpVagaHandler.Delete)
		empVagas.PUT("/:id/send-to-draft", vagaAuth, vagaOwnership, app.EmpVagaHandler.SendToDraft)
		empVagas.PUT("/:id/send-to-approval", vagaAuth, vagaOwnership, app.EmpVagaHandler.SendToApproval)
		empVagas.PUT("/:id/publish", vagaPublicacao, vagaAuth, vagaOwnership, app.EmpVagaHandler.Publish)
		empVagas.PUT("/:id/freeze", vagaPublicacao, vagaAuth, vagaOwnership, app.EmpVagaHandler.Freeze)
		empVagas.PUT("/:id/unfreeze", vagaPublicacao, vagaAuth, vagaOwnership, app.EmpVagaHandler.Unfreeze)
		empVagas.PUT("/:id/discontinue", vagaPublicacao, vagaAuth, vagaOwnership, app.EmpVagaHandler.Discontinue)
		empVagas.PUT("/:id/reactivate", vagaPublicacao, vagaAuth, vagaOwnership, app.EmpVagaHandler.Reactivate)
		empVagas.PUT("/:id/tipos-pcd", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpVagaHandler.UpdateTiposPCD)
		empVagas.PUT("/:id/zonas", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpVagaHandler.UpdateZonas)
		empVagas.PUT("/:id/idiomas-requisito", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpVagaHandler.UpdateIdiomasRequisito)
		empVagas.POST("/:id/etapas", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpEtapaHandler.Create)
		empVagas.GET("/:id/etapas", vagaAuth, vagaReadOwnership, app.EmpEtapaHandler.ListByVaga)
		empVagas.GET("/:id/etapas/:etapaId", vagaAuth, vagaReadOwnership, app.EmpEtapaHandler.GetByID)
		empVagas.PUT("/:id/etapas/:etapaId", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpEtapaHandler.Update)
		empVagas.DELETE("/:id/etapas/:etapaId", vagaAuth, vagaOwnership, vagaPublicadaCuradoria, app.EmpEtapaHandler.Delete)
	}

	// Candidaturas
	// A gestão (listagem com CPF do candidato, status e etapa) exige perfil de
	// empregabilidade mesmo com RBAC_ENABLED=false (DEV-435); com o RBAC ligado,
	// vagaAuth exige também o escopo de órgão/secretaria do editor e
	// vagaListFilter restringe o editor às candidaturas de vagas desse escopo
	// (DEV-517).
	candidaturaGestaoAuth := middlewares.CandidaturaGestaoAuthorization()
	// Aprovar candidatura exige admin, go:empregabilidade:admin ou
	// editor_sem_curadoria (DEV-126, DEV-1039), em qualquer ambiente. /status e
	// /bulk-status conferem a mesma regra no handler, quando o status pedido é
	// aprovada.
	candidaturaAprovacaoAuth := middlewares.CandidaturaAprovacaoAuthorization()
	empCandidaturas := emp.Group("/candidaturas")
	{
		empCandidaturas.POST("", app.EmpCandidaturaHandler.Create)
		empCandidaturas.GET("", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.List)
		empCandidaturas.PUT("/bulk-status", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.BulkUpdateStatus)
		empCandidaturas.PUT("/bulk-etapa", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.BulkUpdateEtapa)
		empCandidaturas.GET("/usuario/:cpf", vagaListFilter, app.EmpCandidaturaHandler.ListByCPF)
		empCandidaturas.PUT("/usuario/:cpf/visualizar", app.EmpCandidaturaHandler.MarcarAtualizacoesVistas)
		empCandidaturas.GET("/:id", app.EmpCandidaturaHandler.GetByID)
		empCandidaturas.PUT("/:id", app.EmpCandidaturaHandler.Update)
		empCandidaturas.DELETE("/:id", app.EmpCandidaturaHandler.Delete)
		empCandidaturas.PUT("/:id/status", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.UpdateStatus)
		empCandidaturas.PUT("/:id/approve", candidaturaGestaoAuth, candidaturaAprovacaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.Approve)
		empCandidaturas.PUT("/:id/reject", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.Reject)
		empCandidaturas.PUT("/:id/etapa", candidaturaGestaoAuth, vagaAuth, vagaListFilter, app.EmpCandidaturaHandler.UpdateEtapa)
	}

	// Candidatura Bloqueios (tentativas de candidatura bloqueadas por critérios de elegibilidade)
	empCandidaturaBloqueios := emp.Group("/candidatura-bloqueios")
	{
		empCandidaturaBloqueios.POST("", app.EmpCandidaturaBloqueioHandler.Create)
		// A listagem traz CPFs de cidadãos: CandidaturaBloqueioListAuthorization vale
		// mesmo com RBAC_ENABLED=false (DEV-434); com o RBAC ligado, vagaAuth exige
		// também o escopo de órgão/secretaria do editor e vagaListFilter restringe
		// a listagem aos bloqueios de vagas desse escopo (DEV-518).
		empCandidaturaBloqueios.GET("", middlewares.CandidaturaBloqueioListAuthorization(), vagaAuth, vagaListFilter, app.EmpCandidaturaBloqueioHandler.List)
	}

	// Curriculo
	registerEmpCurriculoRoutes(emp, app)

	// Banco de currículos (backoffice). A autorização não passa por rbacMiddleware:
	// vale mesmo com RBAC_ENABLED=false, senão qualquer usuário autenticado
	// listaria todos os currículos.
	bancoCurriculos := emp.Group("/banco-curriculos", middlewares.BancoCurriculosAuthorization())
	bancoCurriculos.GET("", app.EmpBancoCurriculoHandler.List)
	bancoCurriculos.GET("/:cpf", app.EmpBancoCurriculoHandler.GetByCPF)
	bancoCurriculos.GET("/:cpf/candidaturas", app.EmpBancoCurriculoHandler.ListCandidaturas)
	// Associar exige, além do acesso ao banco (grupo), um perfil de empregabilidade.
	bancoCurriculos.POST("/:cpf/associacoes", middlewares.BancoCurriculosAssociacaoAuthorization(), app.EmpAssociacaoCandidatoHandler.Associar)

	// Onboarding
	empOnboarding := emp.Group("/onboarding")
	empOnboarding.GET("/:cpf", app.EmpOnboardingHandler.IsFirstLogin)
	empOnboarding.PUT("/:cpf/complete", app.EmpOnboardingHandler.MarkFirstLoginCompleted)

	// Termos de Uso
	empTermosUso := emp.Group("/termos-uso")
	empTermosUso.GET("/:cpf", app.EmpTermosUsoHandler.HasAcceptedTerms)
	empTermosUso.PUT("/:cpf/accept", app.EmpTermosUsoHandler.AcceptTerms)
	empTermosUso.GET("/:cpf/details", app.EmpTermosUsoHandler.GetDetails)

	// Public empregabilidade
	apiPublicEmp := apiPublic.Group("/empregabilidade")
	apiPublicEmp.GET("/vagas", app.EmpVagaHandler.PublicList)
	apiPublicEmp.GET("/vagas/slug/:slug", app.EmpVagaHandler.PublicGetBySlug)
	apiPublicEmp.GET("/vagas/:id", app.EmpVagaHandler.PublicGetByID)

	// Habilidades & Áreas de Atuação
	// Reutiliza ou declara o grupo /empregabilidade
	empGroup := apiV1.Group("/empregabilidade")

	// -----------------------------------------------------------------
	// 1. Tabela Global / Autocomplete / Admin de Habilidades e Áreas
	// -----------------------------------------------------------------
	empHabilidades := empGroup.Group("/habilidades")
	{
		// CRUD Habilidades
		empHabilidades.GET("", app.EmpHabilidadeHandler.ListHabilidades)
		empHabilidades.POST("", catalogoAuth, app.EmpHabilidadeHandler.CreateHabilidade)
		empHabilidades.GET("/:id", app.EmpHabilidadeHandler.GetHabilidadeByID)
		empHabilidades.PUT("/:id", catalogoAuth, app.EmpHabilidadeHandler.UpdateHabilidade)
		empHabilidades.DELETE("/:id", catalogoAuth, app.EmpHabilidadeHandler.DeleteHabilidade)

		// CRUD Áreas de Atuação
		empHabilidades.POST("/areas-atuacao", catalogoAuth, app.EmpHabilidadeHandler.CreateAreaAtuacao)
		empHabilidades.GET("/areas-atuacao/:id", app.EmpHabilidadeHandler.GetAreaAtuacaoByID)
		empHabilidades.PUT("/areas-atuacao/:id", catalogoAuth, app.EmpHabilidadeHandler.UpdateAreaAtuacao)
		empHabilidades.DELETE("/areas-atuacao/:id", catalogoAuth, app.EmpHabilidadeHandler.DeleteAreaAtuacao)
		empHabilidades.GET("/areas-atuacao", app.EmpHabilidadeHandler.ListAreasAtuacao)

		empHabilidades.GET("/areas-atuacao/:id/habilidades", app.EmpHabilidadeHandler.ListHabilidadesDaArea)
		empHabilidades.POST("/areas-atuacao/:id/habilidades", catalogoAuth, app.EmpHabilidadeHandler.AttachHabilidadeNaArea)
		empHabilidades.DELETE("/areas-atuacao/:id/habilidades/:habilidadeId", catalogoAuth, app.EmpHabilidadeHandler.DetachHabilidadeDaArea)
	}

	empComportamentosAtitudes := empGroup.Group("/comportamentos-atitudes")
	{
		// CRUD Comportamentos e Atitudes
		empComportamentosAtitudes.GET("", app.EmpComportamentoAtitudesHandler.ListComportamentoAtitudes)
		empComportamentosAtitudes.POST("", catalogoAuth, app.EmpComportamentoAtitudesHandler.CreateComportamentoAtitudes)
		empComportamentosAtitudes.GET("/:id", app.EmpComportamentoAtitudesHandler.GetComportamentoAtitudesByID)
		empComportamentosAtitudes.PUT("/:id", catalogoAuth, app.EmpComportamentoAtitudesHandler.UpdateComportamentoAtitudes)
		empComportamentosAtitudes.DELETE("/:id", catalogoAuth, app.EmpComportamentoAtitudesHandler.DeleteComportamentoAtitudes)
	}

	// -----------------------------------------------------------------
	// 2. Gestão do Currículo do Candidato (Autenticado via JWT)
	// -----------------------------------------------------------------
	empCurriculo := empGroup.Group("/curriculo")
	{
		empCurriculo.GET("/habilidades-competencias", app.EmpCurriculoHandler.GetHabilidadesCompetencias)
		empCurriculo.PUT("/habilidades-competencias", app.EmpCurriculoHandler.SaveHabilidadesCompetencias)
	}

	// -----------------------------------------------------------------
	// 3. Consultas Públicas (Sem necessidade de JWT / Token)
	// -----------------------------------------------------------------
	publicEmpGroup := apiPublic.Group("/empregabilidade")
	{
		publicEmpGroup.GET("/habilidades", app.EmpHabilidadeHandler.ListHabilidades)
		publicEmpGroup.GET("/areas-atuacao", app.EmpHabilidadeHandler.ListAreasAtuacao)
	}
}

// registerEmpCurriculoRoutes registers curriculo sub-routes.
func registerEmpCurriculoRoutes(emp *gin.RouterGroup, app *wire.ApplicationContainer) {
	c := emp.Group("/curriculo")
	c.GET("/:cpf", app.EmpCurriculoHandler.GetCurriculoCompleto)

	registerCurriculoSection(c, "formacoes", app.EmpCurriculoHandler.CreateFormacao,
		app.EmpCurriculoHandler.GetFormacaoByID, app.EmpCurriculoHandler.UpdateFormacao,
		app.EmpCurriculoHandler.DeleteFormacao, app.EmpCurriculoHandler.ListFormacoesByCPF,
		app.EmpCurriculoHandler.ReplaceAllFormacoesByCPF)

	registerCurriculoSection(c, "idiomas", app.EmpCurriculoHandler.CreateIdioma,
		app.EmpCurriculoHandler.GetIdiomaByID, app.EmpCurriculoHandler.UpdateIdioma,
		app.EmpCurriculoHandler.DeleteIdioma, app.EmpCurriculoHandler.ListIdiomasByCPF,
		app.EmpCurriculoHandler.ReplaceAllIdiomasByCPF)

	registerCurriculoSection(c, "cursos-complementares", app.EmpCurriculoHandler.CreateCursoComplementar,
		app.EmpCurriculoHandler.GetCursoComplementarByID, app.EmpCurriculoHandler.UpdateCursoComplementar,
		app.EmpCurriculoHandler.DeleteCursoComplementar, app.EmpCurriculoHandler.ListCursosComplementaresByCPF,
		app.EmpCurriculoHandler.ReplaceAllCursosComplementaresByCPF)

	registerCurriculoSection(c, "experiencias", app.EmpCurriculoHandler.CreateExperiencia,
		app.EmpCurriculoHandler.GetExperienciaByID, app.EmpCurriculoHandler.UpdateExperiencia,
		app.EmpCurriculoHandler.DeleteExperiencia, app.EmpCurriculoHandler.ListExperienciasByCPF,
		app.EmpCurriculoHandler.ReplaceAllExperienciasByCPF)

	registerCurriculoSection(c, "conquistas", app.EmpCurriculoHandler.CreateConquista,
		app.EmpCurriculoHandler.GetConquistaByID, app.EmpCurriculoHandler.UpdateConquista,
		app.EmpCurriculoHandler.DeleteConquista, app.EmpCurriculoHandler.ListConquistasByCPF,
		app.EmpCurriculoHandler.ReplaceAllConquistasByCPF)

	c.PUT("/situacao-interesses", app.EmpCurriculoHandler.UpsertSituacaoInteresses)
	c.GET("/:cpf/situacao-interesses", app.EmpCurriculoHandler.GetSituacaoInteressesByCPF)

	// Card do banco de currículos no app: o cidadão ativa ou desativa o próprio
	// currículo no banco consultado pelos recrutadores.
	c.GET("/:cpf/banco-curriculos", app.EmpParticipacaoBancoHandler.Get)
	c.PUT("/:cpf/banco-curriculos", app.EmpParticipacaoBancoHandler.Atualizar)
}

// registerCurriculoSection registers CRUD + list-by-CPF + replace-all routes for one curriculo sub-resource.
func registerCurriculoSection(
	c *gin.RouterGroup,
	resource string,
	create, getByID, update, delete gin.HandlerFunc,
	listByCPF, replaceAll gin.HandlerFunc,
) {
	c.POST("/"+resource, create)
	c.GET("/"+resource+"/:id", getByID)
	c.PUT("/"+resource+"/:id", update)
	c.DELETE("/"+resource+"/:id", delete)
	c.GET("/:cpf/"+resource, listByCPF)
	c.PUT("/:cpf/"+resource, replaceAll)
}

// lookupHandlerRoutes is the common CRUD interface for all lookup handlers.
type lookupHandlerRoutes interface {
	Create(c *gin.Context)
	List(c *gin.Context)
	GetByID(c *gin.Context)
	Update(c *gin.Context)
	Delete(c *gin.Context)
}

// registerLookup registers standard CRUD routes on the given group.
func registerLookup(group *gin.RouterGroup, h lookupHandlerRoutes) {
	group.POST("", h.Create)
	group.GET("", h.List)
	group.GET("/:id", h.GetByID)
	group.PUT("/:id", h.Update)
	group.DELETE("/:id", h.Delete)
}
