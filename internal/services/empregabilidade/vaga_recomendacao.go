package empregabilidade

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

// Vagas recomendadas ao cidadão logado: as vagas abertas cujas habilidades e
// competências o currículo atende em pelo menos 75% (ver
// empregabilidade.CompatibilidadeHabilidades).

const (
	// LimitePadraoVagasRecomendadas é quantas vagas a recomendação devolve
	// quando o pedido não diz (pergunta 5 à PM).
	LimitePadraoVagasRecomendadas = 10
	// LimiteMaximoVagasRecomendadas é o máximo que um pedido pode levar.
	LimiteMaximoVagasRecomendadas = 20
)

// RecomendacaoVagaRepoInterface são as leituras de vagas da recomendação.
type RecomendacaoVagaRepoInterface interface {
	ListHabilidadesVagasAbertas(ctx context.Context) ([]empregabilidade.VagaAbertaHabilidades, error)
	ListPublicByIDs(ctx context.Context, ids []uuid.UUID) ([]*empregabilidade.Vaga, error)
}

// PerfilRecomendacaoRepoInterface são as leituras do candidato na recomendação.
type PerfilRecomendacaoRepoInterface interface {
	PerfisPontuacao(ctx context.Context, cpfs []string) (map[string]*empregabilidade.PerfilPontuacao, error)
	ListVagaIDsCandidatadas(ctx context.Context, cpf string) ([]uuid.UUID, error)
}

// SetRecomendacao liga as vagas recomendadas.
func (s *VagaService) SetRecomendacao(vagas RecomendacaoVagaRepoInterface, perfis PerfilRecomendacaoRepoInterface) {
	s.recomendacaoVagas = vagas
	s.recomendacaoPerfis = perfis
}

// ListRecomendadas devolve até limite vagas abertas recomendadas ao CPF, da
// maior para a menor compatibilidade; no empate, a vaga mais recente vem
// primeiro. Ficam de fora as vagas em que o CPF já se candidatou e excluir (a
// vaga que o cidadão está vendo).
func (s *VagaService) ListRecomendadas(ctx context.Context, cpf string, excluir *uuid.UUID, limite int) (*empregabilidade.VagasRecomendadasResponse, error) {
	if s.recomendacaoVagas == nil || s.recomendacaoPerfis == nil {
		return nil, apperrors.Unavailable("recomendação de vagas indisponível")
	}
	cpf = soDigitos(cpf)
	if cpf == "" {
		return nil, apperrors.Validation("CPF do usuário não informado")
	}
	if limite < 1 || limite > LimiteMaximoVagasRecomendadas {
		limite = LimitePadraoVagasRecomendadas
	}
	vazia := &empregabilidade.VagasRecomendadasResponse{Data: []*empregabilidade.VagaRecomendada{}}

	perfis, err := s.recomendacaoPerfis.PerfisPontuacao(ctx, []string{cpf})
	if err != nil {
		return nil, err
	}
	perfil := perfis[cpf]
	if perfil == nil || !perfil.TemHabilidades() {
		vazia.CurriculoSemHabilidades = true
		return vazia, nil
	}

	candidatadas, err := s.recomendacaoPerfis.ListVagaIDsCandidatadas(ctx, cpf)
	if err != nil {
		return nil, err
	}
	fora := make(map[uuid.UUID]bool, len(candidatadas)+1)
	for _, id := range candidatadas {
		fora[id] = true
	}
	if excluir != nil {
		fora[*excluir] = true
	}

	abertas, err := s.recomendacaoVagas.ListHabilidadesVagasAbertas(ctx)
	if err != nil {
		return nil, err
	}

	type recomendada struct {
		vaga empregabilidade.VagaAbertaHabilidades
		nota empregabilidade.CompatibilidadeVaga
	}
	var recomendadas []recomendada
	for _, v := range abertas {
		if fora[v.ID] {
			continue
		}
		nota := empregabilidade.CompatibilidadeHabilidades(*perfil, v.Requisitos, empregabilidade.RegrasRecomendacaoPadrao)
		if nota.Recomendada {
			recomendadas = append(recomendadas, recomendada{vaga: v, nota: nota})
		}
	}
	if len(recomendadas) == 0 {
		return vazia, nil
	}

	sort.SliceStable(recomendadas, func(i, j int) bool {
		a, b := recomendadas[i], recomendadas[j]
		// a.candidato/a.vaga > b.candidato/b.vaga, sem divisão; as notas são
		// múltiplos de 0,25, então o produto é exato.
		pa, pb := a.nota.PontosCandidato*b.nota.PontosVaga, b.nota.PontosCandidato*a.nota.PontosVaga
		if pa != pb {
			return pa > pb
		}
		if !a.vaga.CreatedAt.Equal(b.vaga.CreatedAt) {
			return a.vaga.CreatedAt.After(b.vaga.CreatedAt)
		}
		return a.vaga.ID.String() < b.vaga.ID.String()
	})
	if len(recomendadas) > limite {
		recomendadas = recomendadas[:limite]
	}

	ids := make([]uuid.UUID, len(recomendadas))
	percentuais := make(map[uuid.UUID]int, len(recomendadas))
	for i, r := range recomendadas {
		ids[i] = r.vaga.ID
		percentuais[r.vaga.ID] = r.nota.Percentual
	}
	vagas, err := s.recomendacaoVagas.ListPublicByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, v := range vagas {
		vazia.Data = append(vazia.Data, &empregabilidade.VagaRecomendada{
			VagaPublica:     empregabilidade.NewVagaPublica(v),
			Compatibilidade: percentuais[v.ID],
		})
	}
	return vazia, nil
}

func soDigitos(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}
