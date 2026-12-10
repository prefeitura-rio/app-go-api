package providers

import (
	"github.com/prefeitura-rio/app-go-api/internal/auth"
	"github.com/prefeitura-rio/app-go-api/internal/clients"
	"github.com/prefeitura-rio/app-go-api/internal/repository"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/services"
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

// ProvideEmpRegimeContratacaoService creates empregabilidade RegimeContratacaoService
func ProvideEmpRegimeContratacaoService(repo *empRepository.RegimeContratacaoRepository) *empServices.RegimeContratacaoService {
	return empServices.NewRegimeContratacaoService(repo)
}

// ProvideEmpModeloTrabalhoService creates empregabilidade ModeloTrabalhoService
func ProvideEmpModeloTrabalhoService(repo *empRepository.ModeloTrabalhoRepository) *empServices.ModeloTrabalhoService {
	return empServices.NewModeloTrabalhoService(repo)
}

// ProvideEmpTipoPCDService creates empregabilidade TipoPCDService
func ProvideEmpTipoPCDService(repo *empRepository.TipoPCDRepository) *empServices.TipoPCDService {
	return empServices.NewTipoPCDService(repo)
}

// ProvideEmpIdiomaService creates empregabilidade IdiomaService
func ProvideEmpIdiomaService(repo *empRepository.IdiomaRepository) *empServices.IdiomaService {
	return empServices.NewIdiomaService(repo)
}

// ProvideEmpNivelIdiomaService creates empregabilidade NivelIdiomaService
func ProvideEmpNivelIdiomaService(repo *empRepository.NivelIdiomaRepository) *empServices.NivelIdiomaService {
	return empServices.NewNivelIdiomaService(repo)
}

// ProvideEmpEscolaridadeService creates empregabilidade EscolaridadeService
func ProvideEmpEscolaridadeService(repo *empRepository.EscolaridadeRepository) *empServices.EscolaridadeService {
	return empServices.NewEscolaridadeService(repo)
}

// ProvideEmpTipoConquistaService creates empregabilidade TipoConquistaService
func ProvideEmpTipoConquistaService(repo *empRepository.TipoConquistaRepository) *empServices.TipoConquistaService {
	return empServices.NewTipoConquistaService(repo)
}

// ProvideEmpSituacaoAtualService creates empregabilidade SituacaoAtualService
func ProvideEmpSituacaoAtualService(repo *empRepository.SituacaoAtualRepository) *empServices.SituacaoAtualService {
	return empServices.NewSituacaoAtualService(repo)
}

// ProvideEmpDisponibilidadeService creates empregabilidade DisponibilidadeService
func ProvideEmpDisponibilidadeService(repo *empRepository.DisponibilidadeRepository) *empServices.DisponibilidadeService {
	return empServices.NewDisponibilidadeService(repo)
}

// ProvideEmpEmpresaService creates empregabilidade EmpresaService
func ProvideEmpEmpresaService(repo *empRepository.EmpresaRepository) *empServices.EmpresaService {
	return empServices.NewEmpresaService(repo)
}

// ProvideEmpVagaService creates empregabilidade VagaService
func ProvideEmpVagaService(
	vagaRepo *empRepository.VagaRepository,
	empresaRepo *empRepository.EmpresaRepository,
	candidaturaRepo *empRepository.CandidaturaRepository,
) *empServices.VagaService {
	service := empServices.NewVagaService(vagaRepo, empresaRepo, candidaturaRepo)
	service.SetRecomendacao(vagaRepo, candidaturaRepo)
	return service
}

// ProvideEmpEtapaService creates empregabilidade EtapaService
func ProvideEmpEtapaService(repo *empRepository.EtapaRepository) *empServices.EtapaService {
	return empServices.NewEtapaService(repo)
}

// ProvideEmpCurriculoService creates empregabilidade CurriculoService
func ProvideEmpCurriculoService(repo *empRepository.CurriculoRepository) *empServices.CurriculoService {
	return empServices.NewCurriculoService(repo)
}

// ProvideEmpBancoCurriculoService creates empregabilidade BancoCurriculoService.
// The citizen data fetcher is set in the router, where the citizen sync worker starts.
func ProvideEmpBancoCurriculoService(
	curriculoRepo *empRepository.CurriculoRepository,
	curriculoService *empServices.CurriculoService,
	citizenSnapshotRepo *repository.CitizenSnapshotRepository,
) *empServices.BancoCurriculoService {
	return empServices.NewBancoCurriculoService(curriculoRepo, curriculoService, citizenSnapshotRepo)
}

// ProvideEmpParticipacaoBancoService creates the service behind the citizen's
// banco de currículos toggle in the app.
func ProvideEmpParticipacaoBancoService(
	curriculoRepo *empRepository.CurriculoRepository,
	curriculoService *empServices.CurriculoService,
	termosUsoService *empServices.TermosUsoService,
) *empServices.ParticipacaoBancoService {
	return empServices.NewParticipacaoBancoService(curriculoRepo, curriculoService, termosUsoService)
}

// ProvideEmpAssociacaoCandidatoService creates the service that associates
// candidates from the banco de currículos to vagas.
func ProvideEmpAssociacaoCandidatoService(
	curriculoRepo *empRepository.CurriculoRepository,
	curriculoService *empServices.CurriculoService,
	termosUsoService *empServices.TermosUsoService,
	vagaRepo *empRepository.VagaRepository,
	candidaturaService *empServices.CandidaturaService,
	escolaridadeService *empServices.EscolaridadeService,
	idiomaService *empServices.IdiomaService,
	nivelIdiomaService *empServices.NivelIdiomaService,
	citizenSnapshotRepo *repository.CitizenSnapshotRepository,
) *empServices.AssociacaoCandidatoService {
	return empServices.NewAssociacaoCandidatoService(
		curriculoRepo, curriculoService, curriculoRepo, termosUsoService, vagaRepo,
		candidaturaService, escolaridadeService, idiomaService, nivelIdiomaService, citizenSnapshotRepo,
	)
}

// ProvideEmpCandidaturaService creates empregabilidade CandidaturaService.
// citizenSnapshotRepo and citizenDataFetcher are passed from the core domain.
// citizenDataFetcher may be nil when citizen sync is disabled.
func ProvideEmpCandidaturaService(
	candidaturaRepo *empRepository.CandidaturaRepository,
	vagaRepo *empRepository.VagaRepository,
	curriculoService *empServices.CurriculoService,
	curriculoRepo *empRepository.CurriculoRepository,
	citizenSnapshotRepo *repository.CitizenSnapshotRepository,
	emailNotifier services.EmailNotifier,
) *empServices.CandidaturaService {
	// citizenDataFetcher is nil; citizen sync worker is started separately in the router
	service := empServices.NewCandidaturaService(candidaturaRepo, vagaRepo, curriculoService, citizenSnapshotRepo, nil, emailNotifier)
	service.SetOrigemCadastroRegistrar(curriculoRepo)
	service.SetRanking(candidaturaRepo)
	return service
}

// ProvideEmpOnboardingService creates empregabilidade OnboardingService
func ProvideEmpOnboardingService(repo *empRepository.OnboardingRepository) *empServices.OnboardingService {
	return empServices.NewOnboardingService(repo)
}

// ProvideEmpTermosUsoService creates empregabilidade TermosUsoService
func ProvideEmpTermosUsoService(repo *empRepository.TermosUsoRepository) *empServices.TermosUsoService {
	return empServices.NewTermosUsoService(repo)
}

// ProvideEmpZonaService creates empregabilidade ZonaService
func ProvideEmpZonaService(repo *empRepository.ZonaRepository) *empServices.ZonaService {
	return empServices.NewZonaService(repo)
}

// ProvideEmpCandidaturaBloqueioService creates empregabilidade CandidaturaBloqueioService
func ProvideEmpCandidaturaBloqueioService(repo *empRepository.CandidaturaBloqueioRepository, vagaRepo *empRepository.VagaRepository) *empServices.CandidaturaBloqueioService {
	return empServices.NewCandidaturaBloqueioService(repo, vagaRepo)
}

// ProvideEmpCNPJConsultaService creates empregabilidade CNPJConsultaService.
// Returns nil when the token manager is not configured (Keycloak not set up).
func ProvideEmpCNPJConsultaService(rmiClient *clients.RMIClient, tokenManager *auth.ServiceAccountTokenManager) *empServices.CNPJConsultaService {
	if tokenManager == nil {
		return nil
	}
	return empServices.NewCNPJConsultaService(rmiClient, tokenManager)
}

func ProvideEmpHabilidadeService(repo *empRepository.HabilidadeRepository) *empServices.HabilidadeService {
	return empServices.NewHabilidadeServiceWithInterface(repo)
}

func ProvideEmpComportamentoAtitudesService(repo *empRepository.ComportamentoAtitudesRepository) *empServices.ComportamentoAtitudesService {
	return empServices.NewComportamentoAtitudesService(repo)
}
