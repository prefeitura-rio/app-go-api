package empregabilidade

import (
	"math"
	"testing"
	"time"
)

var hojePontuacao = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func nascidoEm(ano, mes, dia int) *time.Time {
	t := time.Date(ano, time.Month(mes), dia, 0, 0, 0, 0, time.UTC)
	return &t
}

func idArea(id int64) *int64 { return &id }

func pontosDo(t *testing.T, p PontuacaoCandidato, criterio string) float64 {
	t.Helper()
	for _, c := range p.Criterios {
		if c.Criterio == criterio {
			return c.Pontos
		}
	}
	t.Fatalf("critério %q fora do detalhamento: %+v", criterio, p.Criterios)
	return 0
}

func temCriterio(p PontuacaoCandidato, criterio string) bool {
	for _, c := range p.Criterios {
		if c.Criterio == criterio {
			return true
		}
	}
	return false
}

func quase(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// vagaExemplo pede CLT, a área 10 com três conhecimentos e dois comportamentos.
var vagaExemplo = RequisitosPontuacao{
	RegimeContratacao: "CLT",
	AreasAtuacao:      []int64{10, 20},
	Conhecimentos: []ConhecimentoArea{
		{IDAreaAtuacao: 10, IDHabilidade: 1},
		{IDAreaAtuacao: 10, IDHabilidade: 2},
		{IDAreaAtuacao: 10, IDHabilidade: 3},
		{IDAreaAtuacao: 20, IDHabilidade: 4},
	},
	Comportamentos: []int64{100, 200},
}

func TestPontuar_CriteriosObjetivos(t *testing.T) {
	t.Run("candidato com tudo em comum", func(t *testing.T) {
		p := Pontuar(PerfilPontuacao{
			Situacao:          "Empregado(a)",
			Disponibilidade:   "Imediato",
			VinculosDesejados: []string{"PJ", "clt"},
			Genero:            "Homem cisgênero",
			IDAreaAtuacao:     idArea(10),
			Conhecimentos: []ConhecimentoArea{
				{IDAreaAtuacao: 10, IDHabilidade: 1},
				{IDAreaAtuacao: 10, IDHabilidade: 2},
				{IDAreaAtuacao: 10, IDHabilidade: 3},
				{IDAreaAtuacao: 10, IDHabilidade: 3}, // repetido não conta duas vezes
			},
			Comportamentos: []int64{100, 200, 300},
		}, vagaExemplo, hojePontuacao)

		// situação empregado 0 + disponibilidade 1 + vínculo 1 + área 1 + 3×0,25 + 2×0,25
		if !quase(p.Total, 4.25) {
			t.Fatalf("total = %v, esperado 4.25 (%+v)", p.Total, p.Criterios)
		}
	})

	t.Run("currículo vazio fica com zero", func(t *testing.T) {
		p := Pontuar(PerfilPontuacao{}, vagaExemplo, hojePontuacao)
		if p.Total != 0 {
			t.Fatalf("total = %v, esperado 0 (%+v)", p.Total, p.Criterios)
		}
	})

	t.Run("só a situação de vulnerabilidade pontua, com 1", func(t *testing.T) {
		for _, s := range []string{"Buscando primeiro emprego", "Desempregado(a)", "desempregado", "Informal"} {
			if got := pontosDo(t, Pontuar(PerfilPontuacao{Situacao: s}, vagaExemplo, hojePontuacao), CriterioSituacao); got != 1 {
				t.Errorf("situação %q = %v, esperado 1", s, got)
			}
		}
		for _, s := range []string{"Empregado(a)", "Aposentado(a)", "Autônomo", "Profissional liberal", ""} {
			if got := pontosDo(t, Pontuar(PerfilPontuacao{Situacao: s}, vagaExemplo, hojePontuacao), CriterioSituacao); got != 0 {
				t.Errorf("situação %q = %v, esperado 0", s, got)
			}
		}
	})

	t.Run("disponibilidade só pontua até 15 dias", func(t *testing.T) {
		casos := map[string]float64{
			"Imediato":       1,
			"Imediata":       1,
			"Em até 15 dias": 1,
			"Em até 30 dias": 0,
			"Sem previsão":   0,
		}
		for d, esperado := range casos {
			if got := pontosDo(t, Pontuar(PerfilPontuacao{Disponibilidade: d}, vagaExemplo, hojePontuacao), CriterioDisponibilidade); got != esperado {
				t.Errorf("disponibilidade %q = %v, esperado %v", d, got, esperado)
			}
		}
	})

	t.Run("área fora da vaga não pontua e conhecimento de outra área não conta", func(t *testing.T) {
		p := Pontuar(PerfilPontuacao{
			IDAreaAtuacao: idArea(30),
			Conhecimentos: []ConhecimentoArea{{IDAreaAtuacao: 30, IDHabilidade: 1}},
		}, vagaExemplo, hojePontuacao)
		if p.Total != 0 {
			t.Fatalf("total = %v, esperado 0 (%+v)", p.Total, p.Criterios)
		}
	})
}

// Só o vínculo exatamente igual ao regime da vaga pontua (resposta do produto,
// 27/11/2026): MEI não conta para vaga PJ, nem autônomo para freelance.
func TestPontuar_VinculoSoIgual(t *testing.T) {
	casos := []struct {
		regime    string
		desejados []string
		esperado  float64
	}{
		{"PJ", []string{"MEI"}, 0},
		{"Freelance", []string{"Autônomo", "MEI"}, 0},
		{"PJ", []string{"MEI", "PJ"}, 1},
		{"Temporário", []string{"temporário"}, 1},
		{"", []string{"CLT"}, 0},
	}
	for _, c := range casos {
		p := Pontuar(PerfilPontuacao{VinculosDesejados: c.desejados}, RequisitosPontuacao{RegimeContratacao: c.regime}, hojePontuacao)
		if got := pontosDo(t, p, CriterioVinculo); got != c.esperado {
			t.Errorf("vaga %q, candidato %v = %v, esperado %v", c.regime, c.desejados, got, c.esperado)
		}
	}
}

// Gênero: homem trans, mulher cis e mulher trans valem 1. Idade 40+: só mulher
// cis ou trans, mais 1 (documento de 01/12/2026). Somam em cada campo.
func TestPontuar_GeneroIdade(t *testing.T) {
	t.Run("mulher cis de 45 anos desempregada (exemplo da pauta)", func(t *testing.T) {
		p := Pontuar(PerfilPontuacao{
			Situacao:        "Desempregado(a)",
			Disponibilidade: "Imediato",
			Genero:          "Mulher cisgênero",
			DataNascimento:  nascidoEm(1981, 1, 10),
		}, vagaExemplo, hojePontuacao)
		// situação 1 + disponibilidade 1 + gênero 1 + idade 1
		if p.Total != 4 {
			t.Fatalf("total = %v, esperado 4 (%+v)", p.Total, p.Criterios)
		}
	})

	t.Run("gêneros que pontuam", func(t *testing.T) {
		casos := map[string]float64{
			"Homem transgênero":    1,
			"Mulher cisgênero":     1,
			"Mulher transgênero":   1,
			"Homem cisgênero":      0,
			"Não binário":          0,
			"Outro":                0,
			"Prefiro não informar": 0,
			"":                     0,
		}
		for g, esperado := range casos {
			if got := pontosDo(t, Pontuar(PerfilPontuacao{Genero: g}, vagaExemplo, hojePontuacao), CriterioGenero); got != esperado {
				t.Errorf("gênero %q = %v, esperado %v", g, got, esperado)
			}
		}
	})

	t.Run("idade conta a partir do aniversário de 40 anos", func(t *testing.T) {
		vespera := PerfilPontuacao{Genero: "Mulher transgênero", DataNascimento: nascidoEm(1986, 11, 27)}
		if got := pontosDo(t, Pontuar(vespera, vagaExemplo, hojePontuacao), CriterioIdade); got != 0 {
			t.Errorf("39 anos = %v, esperado 0", got)
		}
		aniversario := PerfilPontuacao{Genero: "Mulher transgênero", DataNascimento: nascidoEm(1986, 11, 26)}
		if got := pontosDo(t, Pontuar(aniversario, vagaExemplo, hojePontuacao), CriterioIdade); got != 1 {
			t.Errorf("40 anos = %v, esperado 1", got)
		}
	})

	t.Run("homem trans pontua no gênero mas não na idade", func(t *testing.T) {
		p := Pontuar(PerfilPontuacao{Genero: "Homem transgênero", DataNascimento: nascidoEm(1970, 1, 1)}, vagaExemplo, hojePontuacao)
		if pontosDo(t, p, CriterioGenero) != 1 || pontosDo(t, p, CriterioIdade) != 0 {
			t.Fatalf("detalhamento inesperado: %+v", p.Criterios)
		}
	})

	t.Run("sem data de nascimento não pontua na idade", func(t *testing.T) {
		if got := pontosDo(t, Pontuar(PerfilPontuacao{Genero: "Mulher cisgênero"}, vagaExemplo, hojePontuacao), CriterioIdade); got != 0 {
			t.Fatalf("idade = %v, esperado 0", got)
		}
	})
}

// Vaga preferencial PcD: o candidato PcD ganha 1 ponto (resposta do produto,
// 27/11/2026). Nas outras vagas o critério nem aparece no detalhamento.
func TestPontuar_PCD(t *testing.T) {
	preferencial := RequisitosPontuacao{RegimeContratacao: "CLT", PreferencialPCD: true}

	if got := pontosDo(t, Pontuar(PerfilPontuacao{PCD: true}, preferencial, hojePontuacao), CriterioPCD); got != 1 {
		t.Errorf("PcD em vaga preferencial = %v, esperado 1", got)
	}
	if got := pontosDo(t, Pontuar(PerfilPontuacao{}, preferencial, hojePontuacao), CriterioPCD); got != 0 {
		t.Errorf("sem deficiência em vaga preferencial = %v, esperado 0", got)
	}
	if p := Pontuar(PerfilPontuacao{PCD: true}, RequisitosPontuacao{RegimeContratacao: "CLT"}, hojePontuacao); temCriterio(p, CriterioPCD) || p.Total != 0 {
		t.Errorf("vaga aberta não deveria ter critério PcD: %+v", p)
	}
}

// Habilidades somam 0,25 por item em comum; o que falta não desconta e o que
// o candidato tem a mais não conta (board do produto).
func TestPontuar_HabilidadesSomaDireta(t *testing.T) {
	p := Pontuar(PerfilPontuacao{
		Conhecimentos:  []ConhecimentoArea{{IDAreaAtuacao: 10, IDHabilidade: 1}, {IDAreaAtuacao: 10, IDHabilidade: 2}, {IDAreaAtuacao: 10, IDHabilidade: 9}},
		Comportamentos: []int64{100, 999},
	}, vagaExemplo, hojePontuacao)
	if got := pontosDo(t, p, CriterioConhecimentos); !quase(got, 0.5) {
		t.Errorf("conhecimentos = %v, esperado 0.5", got)
	}
	if got := pontosDo(t, p, CriterioComportamentos); !quase(got, 0.25) {
		t.Errorf("comportamentos = %v, esperado 0.25", got)
	}
}

func TestPontuar_VagaSemHabilidades(t *testing.T) {
	// Vaga criada antes do cadastro de habilidades: ninguém pontua nelas.
	p := Pontuar(PerfilPontuacao{
		IDAreaAtuacao:  idArea(10),
		Conhecimentos:  []ConhecimentoArea{{IDAreaAtuacao: 10, IDHabilidade: 1}},
		Comportamentos: []int64{100},
	}, RequisitosPontuacao{RegimeContratacao: "CLT"}, hojePontuacao)
	if p.Total != 0 {
		t.Fatalf("total = %v, esperado 0 (%+v)", p.Total, p.Criterios)
	}
}
