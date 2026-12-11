package empregabilidade

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/apperrors"
	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

type fakeRecomendacaoVagas struct {
	abertas   []empregabilidade.VagaAbertaHabilidades
	errAbert  error
	pedidas   []uuid.UUID
	semVaga   map[uuid.UUID]bool
	errPublic error
}

func (f *fakeRecomendacaoVagas) ListHabilidadesVagasAbertas(context.Context) ([]empregabilidade.VagaAbertaHabilidades, error) {
	return f.abertas, f.errAbert
}

func (f *fakeRecomendacaoVagas) ListPublicByIDs(_ context.Context, ids []uuid.UUID) ([]*empregabilidade.Vaga, error) {
	f.pedidas = ids
	if f.errPublic != nil {
		return nil, f.errPublic
	}
	out := make([]*empregabilidade.Vaga, 0, len(ids))
	for _, id := range ids {
		if !f.semVaga[id] {
			out = append(out, &empregabilidade.Vaga{ID: id, Titulo: "Vaga " + id.String()[:4]})
		}
	}
	return out, nil
}

type fakePerfilRecomendacao struct {
	perfis       map[string]*empregabilidade.PerfilPontuacao
	cpfsPedidos  []string
	candidatadas []uuid.UUID
	errPerfis    error
	errCand      error
}

func (f *fakePerfilRecomendacao) PerfisPontuacao(_ context.Context, cpfs []string) (map[string]*empregabilidade.PerfilPontuacao, error) {
	f.cpfsPedidos = cpfs
	return f.perfis, f.errPerfis
}

func (f *fakePerfilRecomendacao) ListVagaIDsCandidatadas(context.Context, string) ([]uuid.UUID, error) {
	return f.candidatadas, f.errCand
}

const (
	cpfRecomendacao       = "12345678900"
	areaRecomendacao      = int64(11)
	outraAreaRecomendacao = int64(9)
)

func perfilRecomendacao() *empregabilidade.PerfilPontuacao {
	area := areaRecomendacao
	return &empregabilidade.PerfilPontuacao{
		IDAreaAtuacao:  &area,
		Comportamentos: []int64{1, 2, 3},
	}
}

// vagaAberta pede a área 11 e os comportamentos dados; com o perfil acima, a
// compatibilidade é (4 + em comum) / (4 + pedidos).
func vagaAberta(criada time.Time, comportamentos ...int64) empregabilidade.VagaAbertaHabilidades {
	return empregabilidade.VagaAbertaHabilidades{
		ID:        uuid.New(),
		CreatedAt: criada,
		Requisitos: empregabilidade.RequisitosPontuacao{
			AreasAtuacao:   []int64{areaRecomendacao},
			Comportamentos: comportamentos,
		},
	}
}

func novoServicoRecomendacao(v *fakeRecomendacaoVagas, p *fakePerfilRecomendacao) *VagaService {
	s := NewVagaServiceWithInterfaces(nil, nil, nil)
	s.SetRecomendacao(v, p)
	return s
}

func TestVagaService_ListRecomendadas_FiltraOrdenaELimita(t *testing.T) {
	dia := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.UTC) }

	cem := vagaAberta(dia(1), 1, 2)                           // 6/6 = 100%
	setentaESeteRecente := vagaAberta(dia(5), 1, 2, 3, 9, 10) // 7/9 = 77%
	setentaESeteAntiga := vagaAberta(dia(2), 1, 2, 3, 9, 10)  // 7/9 = 77%, mais antiga
	abaixo := vagaAberta(dia(6), 1, 9, 10, 11)                // 5/8 = 62%
	outraArea := empregabilidade.VagaAbertaHabilidades{
		ID:         uuid.New(),
		CreatedAt:  dia(7),
		Requisitos: empregabilidade.RequisitosPontuacao{AreasAtuacao: []int64{outraAreaRecomendacao}, Comportamentos: []int64{1, 2, 3}},
	}
	jaCandidatou := vagaAberta(dia(8), 1, 2, 3)
	aberta := vagaAberta(dia(9), 1, 2, 3)

	vagas := &fakeRecomendacaoVagas{abertas: []empregabilidade.VagaAbertaHabilidades{
		aberta, jaCandidatou, outraArea, abaixo, setentaESeteRecente, setentaESeteAntiga, cem,
	}}
	perfis := &fakePerfilRecomendacao{
		perfis:       map[string]*empregabilidade.PerfilPontuacao{cpfRecomendacao: perfilRecomendacao()},
		candidatadas: []uuid.UUID{jaCandidatou.ID},
	}
	s := novoServicoRecomendacao(vagas, perfis)

	got, err := s.ListRecomendadas(context.Background(), "123.456.789-00", &aberta.ID, 10)
	require.NoError(t, err)

	assert.Equal(t, []string{cpfRecomendacao}, perfis.cpfsPedidos)
	assert.False(t, got.CurriculoSemHabilidades)
	assert.Equal(t, []uuid.UUID{cem.ID, setentaESeteRecente.ID, setentaESeteAntiga.ID}, vagas.pedidas)
	require.Len(t, got.Data, 3)
	assert.Equal(t, cem.ID, got.Data[0].ID)
	assert.Equal(t, 100, got.Data[0].Compatibilidade)
	assert.Equal(t, setentaESeteRecente.ID, got.Data[1].ID)
	assert.Equal(t, 77, got.Data[1].Compatibilidade)
	assert.Equal(t, setentaESeteAntiga.ID, got.Data[2].ID)

	limitado, err := s.ListRecomendadas(context.Background(), cpfRecomendacao, &aberta.ID, 2)
	require.NoError(t, err)
	require.Len(t, limitado.Data, 2)
	assert.Equal(t, []uuid.UUID{cem.ID, setentaESeteRecente.ID}, vagas.pedidas)
}

func TestVagaService_ListRecomendadas_SemExcluirEntraAVagaAberta(t *testing.T) {
	v := vagaAberta(time.Now(), 1, 2, 3)
	s := novoServicoRecomendacao(
		&fakeRecomendacaoVagas{abertas: []empregabilidade.VagaAbertaHabilidades{v}},
		&fakePerfilRecomendacao{perfis: map[string]*empregabilidade.PerfilPontuacao{cpfRecomendacao: perfilRecomendacao()}},
	)

	got, err := s.ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
	require.NoError(t, err)
	require.Len(t, got.Data, 1)
	assert.Equal(t, v.ID, got.Data[0].ID)
}

// Pergunta 4 à PM: o front decide o que mostrar a quem não tem habilidades no
// currículo; a resposta avisa em vez de só voltar vazia.
func TestVagaService_ListRecomendadas_CurriculoSemHabilidades(t *testing.T) {
	for name, perfis := range map[string]map[string]*empregabilidade.PerfilPontuacao{
		"sem currículo":           {},
		"currículo sem H&C":       {cpfRecomendacao: {Situacao: "Desempregado(a)"}},
		"mapa nil do repositório": nil,
	} {
		t.Run(name, func(t *testing.T) {
			vagas := &fakeRecomendacaoVagas{errAbert: assert.AnError}
			s := novoServicoRecomendacao(vagas, &fakePerfilRecomendacao{perfis: perfis})

			got, err := s.ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
			require.NoError(t, err)
			assert.True(t, got.CurriculoSemHabilidades)
			assert.NotNil(t, got.Data)
			assert.Empty(t, got.Data)
		})
	}
}

func TestVagaService_ListRecomendadas_NenhumaRecomendadaNaoBuscaVagas(t *testing.T) {
	vagas := &fakeRecomendacaoVagas{abertas: []empregabilidade.VagaAbertaHabilidades{vagaAberta(time.Now(), 7, 8, 9, 10)}}
	s := novoServicoRecomendacao(vagas, &fakePerfilRecomendacao{
		perfis: map[string]*empregabilidade.PerfilPontuacao{cpfRecomendacao: perfilRecomendacao()},
	})

	got, err := s.ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
	require.NoError(t, err)
	assert.NotNil(t, got.Data)
	assert.Empty(t, got.Data)
	assert.Nil(t, vagas.pedidas)
}

func TestVagaService_ListRecomendadas_VagaQueSumiuFicaDeFora(t *testing.T) {
	a := vagaAberta(time.Now(), 1, 2, 3)
	b := vagaAberta(time.Now().Add(-time.Hour), 1, 2, 3)
	vagas := &fakeRecomendacaoVagas{
		abertas: []empregabilidade.VagaAbertaHabilidades{a, b},
		semVaga: map[uuid.UUID]bool{a.ID: true},
	}
	s := novoServicoRecomendacao(vagas, &fakePerfilRecomendacao{
		perfis: map[string]*empregabilidade.PerfilPontuacao{cpfRecomendacao: perfilRecomendacao()},
	})

	got, err := s.ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
	require.NoError(t, err)
	require.Len(t, got.Data, 1)
	assert.Equal(t, b.ID, got.Data[0].ID)
}

func TestVagaService_ListRecomendadas_Erros(t *testing.T) {
	perfilOK := map[string]*empregabilidade.PerfilPontuacao{cpfRecomendacao: perfilRecomendacao()}
	abertas := []empregabilidade.VagaAbertaHabilidades{vagaAberta(time.Now(), 1, 2, 3)}

	t.Run("sem repositórios", func(t *testing.T) {
		_, err := NewVagaServiceWithInterfaces(nil, nil, nil).ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
		assert.True(t, apperrors.IsKind(err, apperrors.KindUnavailable))
	})

	t.Run("CPF vazio", func(t *testing.T) {
		s := novoServicoRecomendacao(&fakeRecomendacaoVagas{}, &fakePerfilRecomendacao{})
		_, err := s.ListRecomendadas(context.Background(), " .- ", nil, 10)
		assert.True(t, apperrors.IsKind(err, apperrors.KindInvalid))
	})

	casos := map[string]struct {
		vagas  *fakeRecomendacaoVagas
		perfis *fakePerfilRecomendacao
	}{
		"perfil":       {&fakeRecomendacaoVagas{abertas: abertas}, &fakePerfilRecomendacao{errPerfis: assert.AnError}},
		"candidaturas": {&fakeRecomendacaoVagas{abertas: abertas}, &fakePerfilRecomendacao{perfis: perfilOK, errCand: assert.AnError}},
		"vagas":        {&fakeRecomendacaoVagas{errAbert: assert.AnError}, &fakePerfilRecomendacao{perfis: perfilOK}},
		"vagas públicas": {
			&fakeRecomendacaoVagas{abertas: abertas, errPublic: assert.AnError},
			&fakePerfilRecomendacao{perfis: perfilOK},
		},
	}
	for name, c := range casos {
		t.Run(name, func(t *testing.T) {
			_, err := novoServicoRecomendacao(c.vagas, c.perfis).ListRecomendadas(context.Background(), cpfRecomendacao, nil, 10)
			assert.ErrorIs(t, err, assert.AnError)
		})
	}
}
