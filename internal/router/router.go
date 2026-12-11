package router

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	"github.com/prefeitura-rio/app-go-api/internal/jobs"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/wire"
	"github.com/prefeitura-rio/app-go-api/internal/workers"

	_ "github.com/prefeitura-rio/app-go-api/docs"
)

// noOpHandler substitui os middlewares de autorização quando RBAC_ENABLED=false.
func noOpHandler(c *gin.Context) {
	c.Next()
}

// rbacMiddleware retorna o middleware real quando RBAC está habilitado via
// RBAC_ENABLED; caso contrário retorna noOpHandler. Independente de APP_ENV.
func rbacMiddleware(enabled bool, real gin.HandlerFunc) gin.HandlerFunc {
	if enabled {
		return real
	}
	return noOpHandler
}

// userContextMiddleware monta o ExtractUserContext. Com AUTH_JWT_ISSUER, o JWT do
// Authorization é conferido (assinatura pelo JWKS do Keycloak, emissor, validade e
// o client para o qual foi emitido, o azp: AUTH_JWT_AUTHORIZED_PARTIES, padrão
// superapp) e o Authorization presente e inválido é recusado com 401; sem ele, o
// token só é decodificado, porque a borda o valida (DEV-1115). Configuração
// inválida é erro de partida, não tráfego sem validação.
func userContextMiddleware(cfg *config.AppConfig) (gin.HandlerFunc, error) {
	var opts []middlewares.UserContextOption
	if cfg.Auth.VerificationEnabled() {
		verifier, err := middlewares.NewJWKSVerifier(
			cfg.Auth.JWTIssuer, cfg.Auth.JWKSURL,
			middlewares.WithAuthorizedParties(cfg.Auth.AuthorizedParties...),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to configure JWT verification (AUTH_JWT_ISSUER/AUTH_JWKS_URL): %w", err)
		}
		opts = append(opts, middlewares.WithTokenVerifier(verifier))
		log.Printf("[Router] JWT verification enabled (signature, issuer, expiry and azp are checked; authorized parties: %v)", verifier.AuthorizedParties())
	} else {
		log.Println("[Router] JWT verification disabled (AUTH_JWT_ISSUER empty): the Authorization token is only decoded; the edge validates it")
	}
	return middlewares.ExtractUserContext(cfg.Heimdall.BaseURL, opts...), nil
}

// newEngine cria o engine do Gin com recuperação de panic e log de acesso sem dados
// pessoais (no lugar do gin.Logger de gin.Default, que grava o caminho e a query string
// crus, com o CPF de /enrollments/user/:cpf ou de ?search=) e com a latência por
// template de rota em /metrics (antes do Recovery, para medir também os panics).
func newEngine() *gin.Engine {
	r := gin.New()
	r.Use(middlewares.AccessLogger(gin.DefaultWriter), middlewares.RequestMetrics(), gin.Recovery())
	return r
}

// SetupRouter initializes the Gin engine with all routes using Wire-managed dependencies.
// ctx controls the lifetime of all background workers started here.
func SetupRouter(ctx context.Context, cfg *config.AppConfig) (*gin.Engine, error) {
	userContext, err := userContextMiddleware(cfg)
	if err != nil {
		return nil, err
	}

	app, err := wire.InitializeApplication(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize application container: %w", err)
	}

	r := newEngine()

	if cfg.Tracing.Enabled {
		r.Use(otelgin.Middleware(cfg.Tracing.ServiceName))
	}
	r.Use(middlewares.TimeoutMiddleware(time.Duration(cfg.Server.RequestTimeout) * time.Second))
	r.Use(middlewares.CorsMiddleware())

	r.GET("/docs/*any", middlewares.DynamicSwaggerHandler())
	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	registerMetricsRoute(r, app.RedisClient)

	// r.GET("/docs/*any", middlewares.DynamicSwaggerHandler())
	// r.GET("/health", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })

	// Citizen sync worker (optional, requires Keycloak)
	if cfg.CitizenSync.Enabled && app.TokenManager != nil {
		w := workers.NewCitizenSyncWorker(app.RMIClient, app.CitizenSnapshotRepo, app.TokenManager, &cfg.CitizenSync)
		app.InscricaoService.SetCitizenDataFetcher(w)
		app.EmpCandidaturaService.SetCitizenDataFetcher(w)
		app.EmpBancoCurriculoService.SetCitizenDataFetcher(w)
		app.EmpAssociacaoCandidatoService.SetCitizenDataFetcher(w)
		go func() {
			if err := w.Start(ctx); err != nil && err != context.Canceled {
				log.Printf("[Router] Citizen sync worker stopped: %v", err)
			}
		}()
		log.Println("[Router] Citizen sync worker initialized and started successfully")
	} else if cfg.CitizenSync.Enabled {
		log.Println("[Router] Citizen sync worker disabled - Keycloak not configured")
	} else {
		log.Println("[Router] Citizen sync worker disabled (CITIZEN_SYNC_ENABLED=false)")
	}

	go func() {
		if err := app.EmailWorker.Start(ctx); err != nil && err != context.Canceled {
			log.Printf("[Router] Email worker stopped: %v", err)
		}
	}()
	log.Println("[Router] Email worker started")

	if cfg.ClassReminder.Enabled {
		// Use EmailNotificationService (sync) so failed/skipped sends release the Redis dedup claim.
		classReminderWorker := workers.NewClassReminderWorker(
			app.InscricaoRepo,
			app.EmailNotificationService,
			app.RedisClient,
			&cfg.ClassReminder,
		)
		go func() {
			if err := classReminderWorker.Start(ctx); err != nil && err != context.Canceled {
				log.Printf("[Router] Class reminder worker stopped: %v", err)
			}
		}()
		log.Println("[Router] Class reminder worker started")
	} else {
		log.Println("[Router] Class reminder worker disabled (CLASS_REMINDER_ENABLED=false)")
	}

	jobs.InitializeJobProcessor(app.DB, app.JobRepo, app.InscricaoRepo, app.CursoRepo)
	jobs.GlobalJobProcessor.SetHeartbeatInterval(cfg.Jobs.HeartbeatInterval)
	// Close as failed the import jobs whose pod stopped in the middle (deploy,
	// restart, OOM, scale down) instead of leaving them "processing" forever.
	go jobs.GlobalJobProcessor.RunStaleJobReaper(ctx, cfg.Jobs.ReaperInterval, cfg.Jobs.StaleAfter)
	log.Printf("[Router] Stale job reaper started (interval: %v, stale after: %v)", cfg.Jobs.ReaperInterval, cfg.Jobs.StaleAfter)

	apiV1 := r.Group("/api/v1")
	apiV1.Use(userContext)

	// Resolve secretaria orgao_ids via CPF-Secretaria mapping in app-rmi.
	// Only enabled when both TokenManager and RMIClient are available.
	if app.TokenManager != nil && app.RMIClient != nil && app.OrgaoSnapshotRepo != nil {
		resolver := func(ctx context.Context, cpf string) ([]string, error) {
			token, err := app.TokenManager.GetToken(ctx)
			if err != nil {
				return nil, err
			}
			cdUAs, err := app.RMIClient.GetCPFSecretarias(ctx, token, cpf)
			if err != nil {
				log.Printf("[SecretariaResolver] erro ao buscar secretarias para CPF: %v", err)
				return nil, err
			}
			if len(cdUAs) == 0 {
				return nil, nil
			}
			// Snapshot orgao_ids cover legacy resources; cd_uas cover secretarias
			// that OrgaoSyncWorker has not snapshotted yet (no curso/emprego/MEI).
			snapshotIDs, err := app.OrgaoSnapshotRepo.GetOrgaoIDsByCdUAs(ctx, cdUAs)
			if err != nil {
				return nil, err
			}
			return mergeSecretariaOrgaoIDs(snapshotIDs, cdUAs), nil
		}

		if cfg.App.RBACEnabled {
			apiV1.Use(middlewares.ExtractSecretariaOrgaoIDs(resolver))
		}
	}

	apiPublic := r.Group("/api/public")

	registerCoreRoutes(apiV1, apiPublic, app, cfg)
	registerEmpregabilidadeRoutes(apiV1, apiPublic, app, cfg)

	return r, nil
}
