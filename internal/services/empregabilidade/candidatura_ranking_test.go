package empregabilidade_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
	services "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

type rankingRepoFake struct {
	refs       []empRepository.RefCandidaturaRanking
	requisitos empregabilidade.RequisitosPontuacao
	perfis     map[string]*empregabilidade.PerfilPontuacao
	pedidos    [][]uuid.UUID // ids pedidos a ListByIDs
}

func (f *rankingRepoFake) ListRefsParaRanking(context.Context, empregabilidade.CandidaturaFilter) ([]empRepository.RefCandidaturaRanking, error) {
	return f.refs, nil
}

func (f *rankingRepoFake) ListByIDs(_ context.Context, ids []uuid.UUID) ([]*empregabilidade.Candidatura, error) {
	f.pedidos = append(f.pedidos, ids)
	out := make([]*empregabilidade.Candidatura, len(ids))
	for i, id := range ids {
		out[i] = &empregabilidade.Candidatura{ID: id}
	}
	return out, nil
}

func (f *rankingRepoFake) RequisitosPontuacao(context.Context, uuid.UUID) (empregabilidade.RequisitosPontuacao, error) {
	return f.requisitos, nil
}

func (f *rankingRepoFake) PerfisPontuacao(context.Context, []string) (map[string]*empregabilidade.PerfilPontuacao, error) {
	return f.perfis, nil
}

func refRanking(cpf string, criada time.Time) empRepository.RefCandidaturaRanking {
	return empRepository.RefCandidaturaRanking{ID: uuid.New(), CPF: cpf, CreatedAt: criada}
}

func servicoRanking(repo *rankingRepoFake) *services.CandidaturaService {
	s := services.NewCandidaturaService(nil, nil, nil, nil, nil, nil)
	s.SetRanking(repo)
	return s
}

func TestListOrdenadaPorPontuacao(t *testing.T) {
	vagaID := uuid.New()
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	// a: empregado (0); b: empregado com disponibilidade, vínculo e área (3);
	// c: desempregado (1), mais antigo que d; d: desempregado (1); e: sem
	// currículo (0), empatado com a e mais novo.
	a := refRanking("11111111111", base)
	b := refRanking("22222222222", base.Add(time.Hour))
	c := refRanking("33333333333", base.Add(2*time.Hour))
	d := refRanking("44444444444", base.Add(3*time.Hour))
	e := refRanking("55555555555", base.Add(4*time.Hour))
	area := int64(10)

	repo := &rankingRepoFake{
		refs:       []empRepository.RefCandidaturaRanking{a, b, c, d, e},
		requisitos: empregabilidade.RequisitosPontuacao{RegimeContratacao: "CLT", AreasAtuacao: []int64{10}},
		perfis: map[string]*empregabilidade.PerfilPontuacao{
			a.CPF: {Situacao: "Empregado(a)"},
			b.CPF: {Situacao: "Empregado(a)", Disponibilidade: "Imediato", VinculosDesejados: []string{"CLT"}, IDAreaAtuacao: &area},
			c.CPF: {Situacao: "Desempregado(a)"},
			d.CPF: {Situacao: "Desempregado(a)"},
		},
	}
	s := servicoRanking(repo)
	filtro := empregabilidade.CandidaturaFilter{VagaID: &vagaID}

	t.Run("ordena pela nota e desempata pela candidatura mais antiga", func(t *testing.T) {
		got, total, err := s.ListOrdenadaPorPontuacao(context.Background(), filtro, 1, 10)
		if err != nil {
			t.Fatalf("erro: %v", err)
		}
		if total != 5 {
			t.Fatalf("total = %d, esperado 5", total)
		}
		esperado := []uuid.UUID{b.ID, c.ID, d.ID, a.ID, e.ID}
		for i, id := range esperado {
			if got[i].ID != id {
				t.Fatalf("posição %d = %s, esperado %s", i, got[i].ID, id)
			}
		}
		if got[0].Pontuacao == nil || got[0].Pontuacao.Total != 3 {
			t.Fatalf("nota do primeiro = %+v, esperado 3", got[0].Pontuacao)
		}
		if got[4].Pontuacao == nil || got[4].Pontuacao.Total != 0 {
			t.Fatalf("candidato sem currículo deveria ter nota 0, veio %+v", got[4].Pontuacao)
		}
	})

	t.Run("pagina depois de ordenar e só carrega a página", func(t *testing.T) {
		repo.pedidos = nil
		got, total, err := s.ListOrdenadaPorPontuacao(context.Background(), filtro, 2, 2)
		if err != nil {
			t.Fatalf("erro: %v", err)
		}
		if total != 5 || len(got) != 2 || got[0].ID != d.ID || got[1].ID != a.ID {
			t.Fatalf("página 2 = %v (total %d), esperado [d a]", idsCandidaturas(got), total)
		}
		if len(repo.pedidos) != 1 || len(repo.pedidos[0]) != 2 {
			t.Fatalf("ListByIDs deveria receber só os 2 ids da página, recebeu %v", repo.pedidos)
		}
	})

	t.Run("página além do fim vem vazia com o total", func(t *testing.T) {
		got, total, err := s.ListOrdenadaPorPontuacao(context.Background(), filtro, 4, 2)
		if err != nil || len(got) != 0 || total != 5 {
			t.Fatalf("got %v, total %d, err %v", idsCandidaturas(got), total, err)
		}
	})

	t.Run("exige a vaga", func(t *testing.T) {
		_, _, err := s.ListOrdenadaPorPontuacao(context.Background(), empregabilidade.CandidaturaFilter{}, 1, 10)
		if !apperrors.IsKind(err, apperrors.KindInvalid) {
			t.Fatalf("erro = %v, esperado validação", err)
		}
	})
}

func TestListOrdenadaPorPontuacao_SemRankingConfigurado(t *testing.T) {
	vagaID := uuid.New()
	s := services.NewCandidaturaService(nil, nil, nil, nil, nil, nil)
	_, _, err := s.ListOrdenadaPorPontuacao(context.Background(), empregabilidade.CandidaturaFilter{VagaID: &vagaID}, 1, 10)
	if !apperrors.IsKind(err, apperrors.KindUnavailable) {
		t.Fatalf("erro = %v, esperado indisponível", err)
	}
}

func idsCandidaturas(cs []*empregabilidade.Candidatura) []uuid.UUID {
	out := make([]uuid.UUID, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}
