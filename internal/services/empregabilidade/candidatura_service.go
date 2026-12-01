package empregabilidade

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/services"
	"github.com/prefeitura-rio/app-go-api/internal/utils"
)

type CandidaturaRepositoryInterface interface {
	Create(ctx context.Context, entity *empregabilidade.Candidatura) (uuid.UUID, error)
	GetByID(ctx context.Context, id uuid.UUID) (*empregabilidade.Candidatura, error)
	Update(ctx context.Context, entity *empregabilidade.Candidatura) error
	Delete(ctx context.Context, id uuid.UUID) error
	List(ctx context.Context, filter empregabilidade.CandidaturaFilter, limit, offset int) ([]*empregabilidade.Candidatura, int, error)
	CheckExistingCandidatura(ctx context.Context, cpf string, vagaID uuid.UUID) (bool, error)
	UpdateStatus(ctx context.Context, id uuid.UUID, status empregabilidade.StatusCandidatura) error
	UpdateEtapa(ctx context.Context, id uuid.UUID, etapaID uuid.UUID) error
	BulkUpdateStatus(ctx context.Context, vagaID uuid.UUID, cpfs []string, status empregabilidade.StatusCandidatura) (empRepository.BulkUpdateResult, error)
	BulkGetByCPFs(ctx context.Context, vagaID uuid.UUID, cpfs []string) ([]*empregabilidade.Candidatura, error)
	BulkUpdateEtapa(ctx context.Context, ids []uuid.UUID, etapaID uuid.UUID) error
	BulkSaveAndUpdateStatusByVagaID(ctx context.Context, vagaID uuid.UUID, newStatus empregabilidade.StatusCandidatura) error
	BulkRestoreStatusByVagaID(ctx context.Context, vagaID uuid.UUID) error
	CountByStatus(ctx context.Context, filter empregabilidade.CandidaturaFilter) (map[empregabilidade.StatusCandidatura]int64, error)
	CountAtualizacoesNaoVistas(ctx context.Context, cpf string) (int64, error)
	MarcarAtualizacoesComoVistas(ctx context.Context, cpf string) error
}

type VagaRepositoryInterface interface {
	GetByID(ctx context.Context, id uuid.UUID) (*empregabilidade.Vaga, error)
}

type CurriculoServiceInterface interface {
	GetCurriculoCompleto(ctx context.Context, cpf string) (*empregabilidade.CurriculoCompleto, error)
}

// OrigemCadastroRegistrarInterface grava no currículo, na primeira candidatura
// própria, como ele chegou à base (pela vaga ou pelo app).
type OrigemCadastroRegistrarInterface interface {
	RegistrarOrigemCadastro(ctx context.Context, cpf string) error
}

type CitizenSnapshotRepoForCandidaturaInterface interface {
	GetByCPF(ctx context.Context, cpf string) (*models.CitizenSnapshot, error)
	GetByCPFs(ctx context.Context, cpfs []string) (map[string]*models.CitizenSnapshot, error)
}

type CitizenDataFetcherForCandidaturaInterface interface {
	SyncCitizenOnDemand(ctx context.Context, cpf string) (*models.CitizenSnapshot, error)
	SyncCitizenForced(ctx context.Context, cpf string) (*models.CitizenSnapshot, error)
	StaleThreshold() time.Duration
}

var validStatusTransitions = map[empregabilidade.StatusCandidatura][]empregabilidade.StatusCandidatura{
	empregabilidade.StatusCandidaturaEnviada: {
		empregabilidade.StatusCandidaturaAprovada,
		empregabilidade.StatusCandidaturaReprovada,
		empregabilidade.StatusCandidaturaVagaCongelada,
		empregabilidade.StatusCandidaturaDescontinuada,
	},
	empregabilidade.StatusCandidaturaAprovada: {
		empregabilidade.StatusCandidaturaEnviada,
		empregabilidade.StatusCandidaturaReprovada,
		empregabilidade.StatusCandidaturaVagaCongelada,
		empregabilidade.StatusCandidaturaDescontinuada,
	},
	empregabilidade.StatusCandidaturaReprovada: {
		empregabilidade.StatusCandidaturaEnviada,
		empregabilidade.StatusCandidaturaAprovada,
		empregabilidade.StatusCandidaturaVagaCongelada,
		empregabilidade.StatusCandidaturaDescontinuada,
	},
	empregabilidade.StatusCandidaturaVagaCongelada: {
		empregabilidade.StatusCandidaturaEnviada,
		empregabilidade.StatusCandidaturaAprovada,
		empregabilidade.StatusCandidaturaReprovada,
		empregabilidade.StatusCandidaturaDescontinuada,
	},
	empregabilidade.StatusCandidaturaDescontinuada: {},
}

func canTransitionCandidatura(from, to empregabilidade.StatusCandidatura) bool {
	allowed, ok := validStatusTransitions[from]
	if !ok {
		return false
	}
	for _, s := range allowed {
		if s == to {
			return true
		}
	}
	return false
}

type CandidaturaService struct {
	repo                     CandidaturaRepositoryInterface
	vagaRepo                 VagaRepositoryInterface
	curriculoService         CurriculoServiceInterface
	citizenSnapshotRepo      CitizenSnapshotRepoForCandidaturaInterface // pode ser nil
	citizenDataFetcher       CitizenDataFetcherForCandidaturaInterface  // pode ser nil
	emailNotificationService services.EmailNotifier
	origemCadastro           OrigemCadastroRegistrarInterface // pode ser nil

	// Ranking de candidatos da vaga (ver SetRanking); rankingRepo nil desliga.
	rankingRepo RankingCandidaturaRepositoryInterface
	agora       func() time.Time
}

func NewCandidaturaService(
	repo CandidaturaRepositoryInterface,
	vagaRepo VagaRepositoryInterface,
	curriculoService CurriculoServiceInterface,
	citizenSnapshotRepo CitizenSnapshotRepoForCandidaturaInterface,
	citizenDataFetcher CitizenDataFetcherForCandidaturaInterface,
	emailNotificationService services.EmailNotifier,
) *CandidaturaService {
	return &CandidaturaService{
		repo:                     repo,
		vagaRepo:                 vagaRepo,
		curriculoService:         curriculoService,
		citizenSnapshotRepo:      citizenSnapshotRepo,
		citizenDataFetcher:       citizenDataFetcher,
		emailNotificationService: emailNotificationService,
	}
}

// SetCitizenDataFetcher allows late-binding of the citizen data fetcher, e.g. after
// the citizen sync worker has been started by the application bootstrap.
func (s *CandidaturaService) SetCitizenDataFetcher(fetcher CitizenDataFetcherForCandidaturaInterface) {
	s.citizenDataFetcher = fetcher
}

// SetEmailNotifier replaces the email notifier after construction, e.g. to swap in
// the queued EmailWorker once it has been started by the application bootstrap.
func (s *CandidaturaService) SetEmailNotifier(notifier services.EmailNotifier) {
	s.emailNotificationService = notifier
}

// SetOrigemCadastroRegistrar liga o registro da origem do cadastro no currículo.
func (s *CandidaturaService) SetOrigemCadastroRegistrar(registrar OrigemCadastroRegistrarInterface) {
	s.origemCadastro = registrar
}

func (s *CandidaturaService) Create(ctx context.Context, entity *empregabilidade.Candidatura) (uuid.UUID, error) {
	return s.criar(ctx, entity, true)
}

// CreateSemNotificacao registra a candidatura sem enviar o e-mail de
// "candidatura enviada". É o caminho da associação feita pelo banco de
// currículos: a pessoa não se candidatou, e o aviso próprio da associação
// ainda vai ser criado.
func (s *CandidaturaService) CreateSemNotificacao(ctx context.Context, entity *empregabilidade.Candidatura) (uuid.UUID, error) {
	return s.criar(ctx, entity, false)
}

func (s *CandidaturaService) criar(ctx context.Context, entity *empregabilidade.Candidatura, notificar bool) (uuid.UUID, error) {
	// A etapa e a vaga aninhadas no corpo não valem: o GORM as gravaria e
	// copiaria os ids delas para id_etapa_atual/id_vaga, contornando as
	// validações abaixo. Só os ids informados são validados e gravados.
	entity.EtapaAtual = nil
	entity.Vaga = nil
	// id, deleted_at e os instantes são da API e do banco, nunca do corpo:
	// o cliente não escolhe o id nem cria a candidatura já removida.
	entity.LimparCamposDoServidor()

	vaga, err := s.vagaRepo.GetByID(ctx, entity.IDVaga)
	if err != nil {
		return uuid.Nil, err
	}
	if vaga == nil {
		return uuid.Nil, apperrors.NotFound("vaga não encontrada")
	}

	vaga.UpdateStatusBasedOnExpiration()

	if vaga.Status != empregabilidade.StatusVagaPublicadoAtivo {
		if vaga.Status == empregabilidade.StatusVagaPublicadoExpirado {
			return uuid.Nil, apperrors.Validation("vaga expirada, não aceita mais candidaturas")
		}
		return uuid.Nil, apperrors.Validation("vaga não está ativa para candidaturas")
	}

	// A etapa inicial, quando informada, tem de ser da própria vaga: a FK só
	// garante que a etapa existe, não que é desta vaga.
	if entity.IDEtapaAtual != nil && !etapaDaVaga(vaga, *entity.IDEtapaAtual) {
		return uuid.Nil, apperrors.Validation("etapa não pertence à vaga desta candidatura")
	}

	exists, err := s.repo.CheckExistingCandidatura(ctx, entity.CPF, entity.IDVaga)
	if err != nil {
		return uuid.Nil, err
	}
	if exists {
		return uuid.Nil, apperrors.Conflict("candidatura já existe para esta vaga")
	}

	curriculo, err := s.curriculoService.GetCurriculoCompleto(ctx, entity.CPF)
	if err == nil {
		entity.CurriculoSnapshot = curriculo
	}

	// Sync citizen data from RMI on-demand so the official contact (telefone,
	// endereco) is available downstream via personal_info — parity with
	// InscricaoService. The citizen has just confirmed these fields in the app,
	// so this is the freshest they will ever be. We force a fresh sync here
	// to bypass any local cache TTL. Non-fatal: a failure here must not block
	// the application itself.
	if s.citizenDataFetcher != nil && entity.CPF != "" {
		if _, err := s.citizenDataFetcher.SyncCitizenForced(ctx, entity.CPF); err != nil {
			log.Printf("[CandidaturaService] falha ao sincronizar dados do cidadão para CPF %s: %v", maskCPF(entity.CPF), err)
		}
	}

	entity.Status = empregabilidade.StatusCandidaturaEnviada
	// Candidatura nova não tem status anterior: o descongelamento da vaga
	// restauraria o que viesse do corpo.
	entity.StatusAnterior = nil
	// Candidatura nova começa sem evento visto.
	entity.UltimoEventoVisto = nil

	id, err := s.repo.Create(comOrigemDaCriacao(ctx, entity.Origem), entity)
	if err != nil {
		return uuid.Nil, err
	}

	// Attach vaga (with Contratante/OrgaoParceiro) before enqueueing the confirmation
	// email — SendCandidaturaEnviadaEmail reads candidatura.Vaga for company/órgão.
	entity.ID = id
	entity.Vaga = vaga

	s.registrarOrigemCadastro(ctx, entity)

	if !notificar {
		return id, nil
	}

	candidaturaForEmail := *entity
	//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
	go func() {
		if err := s.emailNotificationService.SendCandidaturaEnviadaEmail(context.Background(), &candidaturaForEmail); err != nil {
			log.Printf("[CandidaturaService] falha ao enviar email de candidatura enviada: %v", err)
		}
	}()

	return id, nil
}

// etapaDaVaga diz se etapaID é uma das etapas da vaga.
func etapaDaVaga(vaga *empregabilidade.Vaga, etapaID uuid.UUID) bool {
	for i := range vaga.Etapas {
		if vaga.Etapas[i].ID == etapaID {
			return true
		}
	}
	return false
}

// comOrigemDaCriacao atribui o evento candidatura_criada do histórico: a
// candidatura enviada pelo app é do candidato; o cadastro pela secretaria e a
// associação pelo banco de currículos são do operador. Uma origem já declarada
// no contexto é mantida.
func comOrigemDaCriacao(ctx context.Context, origem *empregabilidade.OrigemCandidatura) context.Context {
	if _, ok := empregabilidade.OrigemEventoDoContexto(ctx); ok {
		return ctx
	}
	ator := empregabilidade.AtorOperador
	if origem == nil || *origem == empregabilidade.OrigemCandidaturaPortalCidadao {
		ator = empregabilidade.AtorCandidato
	}
	return empregabilidade.ComOrigemEvento(ctx, empregabilidade.OrigemEventoCandidatura{Ator: ator})
}

// registrarOrigemCadastro grava a origem do currículo na primeira candidatura
// própria. A associação feita pelo recrutador não conta: a pessoa não se
// candidatou. Uma falha aqui não desfaz a candidatura.
func (s *CandidaturaService) registrarOrigemCadastro(ctx context.Context, entity *empregabilidade.Candidatura) {
	if s.origemCadastro == nil {
		return
	}
	if entity.Origem != nil && *entity.Origem == empregabilidade.OrigemCandidaturaBancoCurriculos {
		return
	}
	if err := s.origemCadastro.RegistrarOrigemCadastro(ctx, entity.CPF); err != nil {
		log.Printf("[CandidaturaService] falha ao registrar origem do cadastro para CPF %s: %v", maskCPF(entity.CPF), err)
	}
}

func (s *CandidaturaService) GetByID(ctx context.Context, id uuid.UUID) (*empregabilidade.Candidatura, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *CandidaturaService) Update(ctx context.Context, entity *empregabilidade.Candidatura) error {
	existing, err := s.repo.GetByID(ctx, entity.ID)
	if err != nil {
		return err
	}
	if existing == nil {
		return apperrors.NotFound("candidatura não encontrada")
	}

	entity.Status = existing.Status
	entity.CPF = existing.CPF
	entity.IDVaga = existing.IDVaga
	entity.IDEtapaAtual = existing.IDEtapaAtual
	entity.CurriculoSnapshot = existing.CurriculoSnapshot
	entity.Origem = existing.Origem
	entity.AssociadoPorCPF = existing.AssociadoPorCPF
	entity.UltimoEventoVisto = existing.UltimoEventoVisto

	return s.repo.Update(ctx, entity)
}

func (s *CandidaturaService) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.Delete(ctx, id)
}

// GetVagaOrgaoParceiroID devolve o órgão parceiro da vaga, ou NotFound quando
// ela não existe.
func (s *CandidaturaService) GetVagaOrgaoParceiroID(ctx context.Context, vagaID uuid.UUID) (string, error) {
	vaga, err := s.vagaRepo.GetByID(ctx, vagaID)
	if err != nil {
		return "", err
	}
	if vaga == nil {
		return "", apperrors.NotFound("vaga não encontrada")
	}
	return vaga.IDOrgaoParceiro, nil
}

func (s *CandidaturaService) List(ctx context.Context, filter empregabilidade.CandidaturaFilter, page, pageSize int) ([]*empregabilidade.Candidatura, int, error) {
	offset := (page - 1) * pageSize
	return s.repo.List(ctx, filter, pageSize, offset)
}

func (s *CandidaturaService) CountByStatus(ctx context.Context, filter empregabilidade.CandidaturaFilter) (map[empregabilidade.StatusCandidatura]int64, error) {
	return s.repo.CountByStatus(ctx, filter)
}

// CountAtualizacoesNaoVistas conta as candidaturas do CPF com mudança de status
// ou de etapa (no histórico) depois da última vez que o candidato viu a lista.
func (s *CandidaturaService) CountAtualizacoesNaoVistas(ctx context.Context, cpf string) (int64, error) {
	return s.repo.CountAtualizacoesNaoVistas(ctx, cpf)
}

// MarcarAtualizacoesComoVistas zera a contagem de atualizações do CPF.
func (s *CandidaturaService) MarcarAtualizacoesComoVistas(ctx context.Context, cpf string) error {
	return s.repo.MarcarAtualizacoesComoVistas(ctx, cpf)
}

func (s *CandidaturaService) UpdateStatus(ctx context.Context, id uuid.UUID, status empregabilidade.StatusCandidatura) error {
	if !status.IsValid() {
		return apperrors.Validation("status inválido")
	}
	existing, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if existing == nil {
		return apperrors.NotFound("candidatura não encontrada")
	}
	if !canTransitionCandidatura(existing.Status, status) {
		return apperrors.Conflict(fmt.Sprintf("transição de status inválida: %s → %s", existing.Status, status))
	}

	if err = s.repo.UpdateStatus(ctx, id, status); err != nil {
		return err
	}

	switch status {
	case empregabilidade.StatusCandidaturaAprovada:
		//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
		go func() {
			if err := s.emailNotificationService.SendCandidaturaAprovadaEmail(context.Background(), existing); err != nil {
				log.Printf("[CandidaturaService] falha ao enviar email de candidatura aprovada: %v", err)
			}
		}()
	case empregabilidade.StatusCandidaturaReprovada:
		//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
		go func() {
			if err := s.emailNotificationService.SendCandidaturaReprovadaEmail(context.Background(), existing); err != nil {
				log.Printf("[CandidaturaService] falha ao enviar email de candidatura reprovada: %v", err)
			}
		}()
	}

	return nil
}

func (s *CandidaturaService) UpdateEtapa(ctx context.Context, id uuid.UUID, etapaID uuid.UUID) error {
	candidatura, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if candidatura == nil {
		return apperrors.NotFound("candidatura não encontrada")
	}

	vaga, err := s.vagaRepo.GetByID(ctx, candidatura.IDVaga)
	if err != nil {
		return err
	}
	if vaga == nil {
		return apperrors.NotFound("vaga não encontrada")
	}

	var nextEtapa *empregabilidade.Etapa
	for i := range vaga.Etapas {
		if vaga.Etapas[i].ID == etapaID {
			nextEtapa = &vaga.Etapas[i]
			break
		}
	}
	if nextEtapa == nil {
		return apperrors.Validation("etapa não pertence à vaga desta candidatura")
	}

	var currentEtapa *empregabilidade.Etapa
	if candidatura.IDEtapaAtual != nil {
		for i := range vaga.Etapas {
			if vaga.Etapas[i].ID == *candidatura.IDEtapaAtual {
				currentEtapa = &vaga.Etapas[i]
				break
			}
		}
	}

	// Skip email when etapa did not change
	etapaChanged := candidatura.IDEtapaAtual == nil || *candidatura.IDEtapaAtual != etapaID

	if err := s.repo.UpdateEtapa(ctx, id, etapaID); err != nil {
		return err
	}

	if etapaChanged && shouldSendProximaEtapaEmail(candidatura.Status, currentEtapa, nextEtapa) {
		candidaturaForEmail := *candidatura
		candidaturaForEmail.Vaga = vaga
		candidaturaForEmail.EtapaAtual = nextEtapa
		etapaNome := nextEtapa.Titulo
		//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
		go func() {
			if err := s.emailNotificationService.SendCandidaturaProximaEtapaEmail(context.Background(), &candidaturaForEmail, etapaNome); err != nil {
				log.Printf("[CandidaturaService] falha ao enviar email de próxima etapa: %v", err)
			}
		}()
	}

	return nil
}

func shouldSendProximaEtapaEmail(status empregabilidade.StatusCandidatura, currentEtapa, nextEtapa *empregabilidade.Etapa) bool {
	if status == empregabilidade.StatusCandidaturaAprovada ||
		status == empregabilidade.StatusCandidaturaReprovada {
		return false
	}
	if nextEtapa == nil {
		return false
	}
	// First etapa assignment counts as advancement.
	if currentEtapa == nil {
		return true
	}
	return nextEtapa.Ordem > currentEtapa.Ordem
}

func (s *CandidaturaService) Approve(ctx context.Context, id uuid.UUID) error {
	existing, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if existing == nil {
		return apperrors.NotFound("candidatura não encontrada")
	}
	if !canTransitionCandidatura(existing.Status, empregabilidade.StatusCandidaturaAprovada) {
		return apperrors.Conflict(fmt.Sprintf("candidatura não pode ser aprovada no status atual: %s", existing.Status))
	}

	if err = s.repo.UpdateStatus(ctx, id, empregabilidade.StatusCandidaturaAprovada); err != nil {
		return err
	}

	//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
	go func() {
		if err := s.emailNotificationService.SendCandidaturaAprovadaEmail(context.Background(), existing); err != nil {
			log.Printf("[CandidaturaService] falha ao enviar email de candidatura aprovada: %v", err)
		}
	}()

	return nil
}

type BulkUpdateStatusResult struct {
	Updated    int
	FailedCPFs []string
}

func (s *CandidaturaService) BulkUpdateStatus(ctx context.Context, vagaID uuid.UUID, cpfs []string, status empregabilidade.StatusCandidatura) (BulkUpdateStatusResult, error) {
	if !status.IsValid() {
		return BulkUpdateStatusResult{}, apperrors.Validation("status inválido")
	}
	if len(cpfs) == 0 {
		return BulkUpdateStatusResult{}, apperrors.Validation("lista de CPFs não pode ser vazia")
	}

	candidaturas, err := s.repo.BulkGetByCPFs(ctx, vagaID, cpfs)
	if err != nil {
		return BulkUpdateStatusResult{}, err
	}

	existingByCPF := make(map[string]*empregabilidade.Candidatura, len(candidaturas))
	for _, c := range candidaturas {
		existingByCPF[c.CPF] = c
	}

	var allowedCPFs []string
	var failedCPFs []string
	for _, cpf := range cpfs {
		c, found := existingByCPF[cpf]
		if !found || !canTransitionCandidatura(c.Status, status) {
			failedCPFs = append(failedCPFs, cpf)
			continue
		}
		allowedCPFs = append(allowedCPFs, cpf)
	}

	if len(allowedCPFs) == 0 {
		return BulkUpdateStatusResult{FailedCPFs: failedCPFs}, nil
	}

	repoResult, err := s.repo.BulkUpdateStatus(ctx, vagaID, allowedCPFs, status)
	if err != nil {
		return BulkUpdateStatusResult{}, err
	}

	failedAtRepo := make(map[string]struct{}, len(repoResult.FailedCPFs))
	for _, cpf := range repoResult.FailedCPFs {
		failedAtRepo[cpf] = struct{}{}
	}

	//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
	go func() {
		for _, cpf := range allowedCPFs {
			if _, failed := failedAtRepo[cpf]; failed {
				continue
			}
			c := existingByCPF[cpf]
			var sendErr error
			switch status {
			case empregabilidade.StatusCandidaturaAprovada:
				sendErr = s.emailNotificationService.SendCandidaturaAprovadaEmail(context.Background(), c)
			case empregabilidade.StatusCandidaturaReprovada:
				sendErr = s.emailNotificationService.SendCandidaturaReprovadaEmail(context.Background(), c)
			}
			if sendErr != nil {
				log.Printf("[CandidaturaService] falha ao enviar email bulk para CPF %s: %v", utils.MaskCPFForLog(cpf), sendErr)
			}
		}
	}()

	return BulkUpdateStatusResult{
		Updated:    repoResult.Updated,
		FailedCPFs: append(failedCPFs, repoResult.FailedCPFs...),
	}, nil
}

type BulkUpdateEtapaResult struct {
	Updated    int
	FailedCPFs []string
}

func (s *CandidaturaService) BulkUpdateEtapa(ctx context.Context, vagaID uuid.UUID, cpfs []string, etapaID uuid.UUID) (BulkUpdateEtapaResult, error) {
	if len(cpfs) == 0 {
		return BulkUpdateEtapaResult{}, apperrors.Validation("lista de CPFs não pode ser vazia")
	}

	vaga, err := s.vagaRepo.GetByID(ctx, vagaID)
	if err != nil {
		return BulkUpdateEtapaResult{}, err
	}
	if vaga == nil {
		return BulkUpdateEtapaResult{}, apperrors.NotFound("vaga não encontrada")
	}

	etapaValida := false
	var nextEtapa *empregabilidade.Etapa
	for i := range vaga.Etapas {
		if vaga.Etapas[i].ID == etapaID {
			etapaValida = true
			nextEtapa = &vaga.Etapas[i]
			break
		}
	}
	if !etapaValida {
		return BulkUpdateEtapaResult{}, apperrors.Validation("etapa não pertence à vaga")
	}

	candidaturas, err := s.repo.BulkGetByCPFs(ctx, vagaID, cpfs)
	if err != nil {
		return BulkUpdateEtapaResult{}, err
	}

	foundCPFs := make(map[string]*empregabilidade.Candidatura, len(candidaturas))
	for _, c := range candidaturas {
		foundCPFs[c.CPF] = c
	}

	var result BulkUpdateEtapaResult
	var updateIDs []uuid.UUID
	var toNotify []*empregabilidade.Candidatura

	// Coletar CPFs não encontrados
	for _, cpf := range cpfs {
		if _, found := foundCPFs[cpf]; !found {
			result.FailedCPFs = append(result.FailedCPFs, cpf)
		}
	}

	// Verificar que todos os candidatos encontrados estão na mesma etapa atual
	if len(candidaturas) > 0 {
		primeiraEtapa := candidaturas[0].IDEtapaAtual
		var currentEtapa *empregabilidade.Etapa
		if primeiraEtapa != nil {
			for i := range vaga.Etapas {
				if vaga.Etapas[i].ID == *primeiraEtapa {
					currentEtapa = &vaga.Etapas[i]
					break
				}
			}
		}

		for _, c := range candidaturas {
			mesmaEtapa := false
			if primeiraEtapa == nil && c.IDEtapaAtual == nil {
				mesmaEtapa = true
			} else if primeiraEtapa != nil && c.IDEtapaAtual != nil && *primeiraEtapa == *c.IDEtapaAtual {
				mesmaEtapa = true
			}
			if !mesmaEtapa {
				return BulkUpdateEtapaResult{}, apperrors.Conflict("todos os candidatos precisam estar na mesma etapa para atualização em massa")
			}
			updateIDs = append(updateIDs, c.ID)

			etapaChanged := c.IDEtapaAtual == nil || *c.IDEtapaAtual != etapaID
			if etapaChanged && shouldSendProximaEtapaEmail(c.Status, currentEtapa, nextEtapa) {
				cloned := *c
				cloned.Vaga = vaga
				cloned.EtapaAtual = nextEtapa
				toNotify = append(toNotify, &cloned)
			}
		}
	}

	if len(updateIDs) == 0 {
		return result, nil
	}

	if err := s.repo.BulkUpdateEtapa(ctx, updateIDs, etapaID); err != nil {
		return BulkUpdateEtapaResult{}, err
	}

	if len(toNotify) > 0 && nextEtapa != nil {
		etapaNome := nextEtapa.Titulo
		//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
		go func() {
			for _, c := range toNotify {
				if err := s.emailNotificationService.SendCandidaturaProximaEtapaEmail(context.Background(), c, etapaNome); err != nil {
					log.Printf("[CandidaturaService] falha ao enviar email de próxima etapa em lote (CPF %s): %v", utils.MaskCPFForLog(c.CPF), err)
				}
			}
		}()
	}

	result.Updated = len(updateIDs)
	return result, nil
}

func (s *CandidaturaService) Reject(ctx context.Context, id uuid.UUID) error {
	existing, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if existing == nil {
		return apperrors.NotFound("candidatura não encontrada")
	}
	if !canTransitionCandidatura(existing.Status, empregabilidade.StatusCandidaturaReprovada) {
		return apperrors.Conflict(fmt.Sprintf("candidatura não pode ser reprovada no status atual: %s", existing.Status))
	}

	if err = s.repo.UpdateStatus(ctx, id, empregabilidade.StatusCandidaturaReprovada); err != nil {
		return err
	}

	//nolint:gosec // G118: side-effect async; must outlive request-scoped ctx
	go func() {
		if err := s.emailNotificationService.SendCandidaturaReprovadaEmail(context.Background(), existing); err != nil {
			log.Printf("[CandidaturaService] falha ao enviar email de candidatura reprovada: %v", err)
		}
	}()

	return nil
}

// EnrichRespostasWithTitulo popula o campo Titulo em cada RespostaInfoComplementar
// a partir das InformacoesComplementares da Vaga associada à candidatura.
func (s *CandidaturaService) EnrichRespostasWithTitulo(c *empregabilidade.Candidatura) {
	if c == nil || c.Vaga == nil || len(c.RespostasInfoComplementares) == 0 {
		return
	}

	tituloByID := make(map[uuid.UUID]string, len(c.Vaga.InformacoesComplementares))
	for _, info := range c.Vaga.InformacoesComplementares {
		tituloByID[info.ID] = info.Titulo
	}

	for i := range c.RespostasInfoComplementares {
		c.RespostasInfoComplementares[i].Titulo = tituloByID[c.RespostasInfoComplementares[i].IDInfo]
	}
}

// EnrichRespostasWithTituloMultiple popula Titulo em RespostasInfoComplementares de múltiplas candidaturas.
func (s *CandidaturaService) EnrichRespostasWithTituloMultiple(candidaturas []*empregabilidade.Candidatura) {
	for _, c := range candidaturas {
		s.EnrichRespostasWithTitulo(c)
	}
}

// needsRefresh informa se um snapshot deve ser re-sincronizado do RMI: ou ele
// ainda não existe, ou está mais velho que o stale threshold do worker de sync.
// Retorna false quando não há fetcher configurado, pois não há como atualizar.
func (s *CandidaturaService) needsRefresh(snapshot *models.CitizenSnapshot) bool {
	if s.citizenDataFetcher == nil {
		return false
	}
	if snapshot == nil {
		return true
	}
	return time.Since(snapshot.LastSyncedAt) >= s.citizenDataFetcher.StaleThreshold()
}

func maskCPF(cpf string) string {
	if len(cpf) != 11 {
		return "***"
	}
	return cpf[:3] + "******" + cpf[9:]
}

// EnrichWithPersonalInfo popula PersonalInfo de uma candidatura a partir do citizen_snapshot.
func (s *CandidaturaService) EnrichWithPersonalInfo(ctx context.Context, c *empregabilidade.Candidatura, force ...bool) {
	if s.citizenSnapshotRepo == nil || c == nil || c.CPF == "" {
		return
	}

	forceRefresh := len(force) > 0 && force[0]

	snapshot, err := s.citizenSnapshotRepo.GetByCPF(ctx, c.CPF)
	if err != nil {
		log.Printf("[CandidaturaService] Failed to get citizen snapshot for CPF %s: %v", maskCPF(c.CPF), err)
		return
	}

	if forceRefresh && s.citizenDataFetcher != nil {
		refreshed, err := s.citizenDataFetcher.SyncCitizenForced(ctx, c.CPF)
		if err != nil {
			log.Printf("[CandidaturaService] Forced sync failed for CPF %s: %v", maskCPF(c.CPF), err)
		} else if refreshed != nil {
			snapshot = refreshed
		}
	} else if s.needsRefresh(snapshot) {
		refreshed, err := s.citizenDataFetcher.SyncCitizenOnDemand(ctx, c.CPF)
		if err != nil {
			log.Printf("[CandidaturaService] On-demand sync failed for CPF %s: %v", maskCPF(c.CPF), err)
		} else if refreshed != nil {
			snapshot = refreshed
		}
	}

	if snapshot != nil {
		c.PersonalInfo = snapshot.ToPersonalInfo()
	}
}

// EnrichMultipleWithPersonalInfo popula PersonalInfo de múltiplas candidaturas em batch.
func (s *CandidaturaService) EnrichMultipleWithPersonalInfo(ctx context.Context, candidaturas []*empregabilidade.Candidatura, force ...bool) {
	if s.citizenSnapshotRepo == nil || len(candidaturas) == 0 {
		return
	}

	forceRefresh := len(force) > 0 && force[0]

	// Collect unique CPFs
	cpfSet := make(map[string]struct{})
	for _, c := range candidaturas {
		if c.CPF != "" {
			cpfSet[c.CPF] = struct{}{}
		}
	}

	cpfs := make([]string, 0, len(cpfSet))
	for cpf := range cpfSet {
		cpfs = append(cpfs, cpf)
	}

	if len(cpfs) == 0 {
		return
	}

	snapshotMap, err := s.citizenSnapshotRepo.GetByCPFs(ctx, cpfs)
	if err != nil {
		log.Printf("[CandidaturaService] Failed to get citizen snapshots: %v", err)
		return
	}

	if s.citizenDataFetcher != nil {
		for _, cpf := range cpfs {
			if forceRefresh {
				snapshot, err := s.citizenDataFetcher.SyncCitizenForced(ctx, cpf)
				if err != nil {
					log.Printf("[CandidaturaService] Forced sync failed for CPF %s: %v", maskCPF(cpf), err)
					continue
				}
				if snapshot != nil {
					snapshotMap[cpf] = snapshot
				}
			} else {
				if !s.needsRefresh(snapshotMap[cpf]) {
					continue
				}
				snapshot, err := s.citizenDataFetcher.SyncCitizenOnDemand(ctx, cpf)
				if err != nil {
					log.Printf("[CandidaturaService] On-demand sync failed for CPF %s: %v", maskCPF(cpf), err)
					continue
				}
				if snapshot != nil {
					snapshotMap[cpf] = snapshot
				}
			}
		}
	}

	for _, c := range candidaturas {
		if snapshot, ok := snapshotMap[c.CPF]; ok && snapshot != nil {
			c.PersonalInfo = snapshot.ToPersonalInfo()
		}
	}
}
