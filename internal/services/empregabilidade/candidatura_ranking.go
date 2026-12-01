package empregabilidade

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
)

// RankingCandidaturaRepositoryInterface são as leituras do ranking de candidatos da vaga.
type RankingCandidaturaRepositoryInterface interface {
	ListRefsParaRanking(ctx context.Context, filter empregabilidade.CandidaturaFilter) ([]empRepository.RefCandidaturaRanking, error)
	ListByIDs(ctx context.Context, ids []uuid.UUID) ([]*empregabilidade.Candidatura, error)
	RequisitosPontuacao(ctx context.Context, vagaID uuid.UUID) (empregabilidade.RequisitosPontuacao, error)
	PerfisPontuacao(ctx context.Context, cpfs []string) (map[string]*empregabilidade.PerfilPontuacao, error)
}

// MsgRankingExigeVaga é o erro da ordenação por pontuação sem o filtro de vaga:
// a nota compara o candidato com os requisitos de uma vaga.
const MsgRankingExigeVaga = "a ordenação por pontuação exige o filtro por vaga (vagaId)"

// SetRanking liga a ordenação por pontuação.
func (s *CandidaturaService) SetRanking(repo RankingCandidaturaRepositoryInterface) {
	s.rankingRepo = repo
	s.agora = time.Now
}

// ListOrdenadaPorPontuacao lista as candidaturas da vaga da maior para a menor
// nota. A nota é calculada na leitura para todas as candidaturas do filtro e só
// a página pedida é carregada por inteiro. No empate, a candidatura mais antiga
// vem primeiro.
func (s *CandidaturaService) ListOrdenadaPorPontuacao(ctx context.Context, filter empregabilidade.CandidaturaFilter, page, pageSize int) ([]*empregabilidade.Candidatura, int, error) {
	if filter.VagaID == nil {
		return nil, 0, apperrors.Validation(MsgRankingExigeVaga)
	}
	if s.rankingRepo == nil {
		return nil, 0, apperrors.Unavailable("ordenação por pontuação indisponível")
	}

	refs, err := s.rankingRepo.ListRefsParaRanking(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	if len(refs) == 0 {
		return []*empregabilidade.Candidatura{}, 0, nil
	}

	requisitos, err := s.rankingRepo.RequisitosPontuacao(ctx, *filter.VagaID)
	if err != nil {
		return nil, 0, err
	}

	cpfs := make([]string, 0, len(refs))
	vistos := make(map[string]bool, len(refs))
	for _, r := range refs {
		if !vistos[r.CPF] {
			vistos[r.CPF] = true
			cpfs = append(cpfs, r.CPF)
		}
	}
	perfis, err := s.rankingRepo.PerfisPontuacao(ctx, cpfs)
	if err != nil {
		return nil, 0, err
	}

	hoje := s.agora()
	type pontuada struct {
		ref  empRepository.RefCandidaturaRanking
		nota empregabilidade.PontuacaoCandidato
	}
	pontuadas := make([]pontuada, len(refs))
	for i, r := range refs {
		var perfil empregabilidade.PerfilPontuacao
		if p := perfis[r.CPF]; p != nil {
			perfil = *p
		}
		pontuadas[i] = pontuada{ref: r, nota: empregabilidade.Pontuar(perfil, requisitos, hoje)}
	}

	sort.SliceStable(pontuadas, func(i, j int) bool {
		a, b := pontuadas[i], pontuadas[j]
		if a.nota.Total != b.nota.Total {
			return a.nota.Total > b.nota.Total
		}
		if !a.ref.CreatedAt.Equal(b.ref.CreatedAt) {
			return a.ref.CreatedAt.Before(b.ref.CreatedAt)
		}
		return a.ref.ID.String() < b.ref.ID.String()
	})

	total := len(pontuadas)
	inicio := (page - 1) * pageSize
	if inicio >= total {
		return []*empregabilidade.Candidatura{}, total, nil
	}
	fim := inicio + pageSize
	if fim > total {
		fim = total
	}
	pagina := pontuadas[inicio:fim]

	ids := make([]uuid.UUID, len(pagina))
	notas := make(map[uuid.UUID]empregabilidade.PontuacaoCandidato, len(pagina))
	for i, p := range pagina {
		ids[i] = p.ref.ID
		notas[p.ref.ID] = p.nota
	}
	entities, err := s.rankingRepo.ListByIDs(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entities {
		nota := notas[e.ID]
		e.Pontuacao = &nota
	}
	return entities, total, nil
}
