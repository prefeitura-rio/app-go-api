package empregabilidade

import (
	"strings"
	"time"
)

// Pontuação dos candidatos de uma vaga (ranking do Oportunidades Cariocas),
// conforme o documento de mecânica de pontuação (versão de 01/12/2026) e as
// respostas do produto de 27/11/2026. A régua é determinística e tem só os
// pesos 0, 1 e 0,25: cada critério atendido vale 1 — inclusive os de
// vulnerabilidade, que somam em cada campo (situação, gênero e idade) — e cada
// conhecimento ou comportamento em comum com a vaga vale 0,25.

// Critérios da nota, na ordem em que aparecem no detalhamento.
const (
	CriterioSituacao        = "situacao"
	CriterioDisponibilidade = "disponibilidade"
	CriterioVinculo         = "vinculo"
	CriterioGenero          = "genero"
	CriterioIdade           = "idade"
	CriterioPCD             = "pcd"
	CriterioAreaAtuacao     = "area_atuacao"
	CriterioConhecimentos   = "conhecimentos"
	CriterioComportamentos  = "comportamentos"
)

const (
	pesoCriterio      = 1.0
	pesoHabilidade    = 0.25 // cada conhecimento ou comportamento em comum
	idadeMinimaMulher = 40
)

var (
	// Só as situações de vulnerabilidade pontuam; empregado, aposentado,
	// autônomo e profissional liberal valem 0.
	situacoesEspeciais = []string{"Buscando primeiro emprego", "Desempregado(a)", "Informal"}
	// Só estas disponibilidades pontuam; "em até 30 dias" e "sem previsão" valem 0.
	disponibilidadesQuePontuam = []string{"Imediato", "Imediata", "Em até 15 dias"}
	// Gêneros de vulnerabilidade.
	generosEspeciais = []string{"Homem transgênero", "Mulher cisgênero", "Mulher transgênero"}
	// O critério de idade (40 anos ou mais) vale só para mulheres cis e trans.
	generosMulher = []string{"Mulher cisgênero", "Mulher transgênero"}
)

// ConhecimentoArea é um conhecimento (habilidade) dentro de uma área de atuação.
type ConhecimentoArea struct {
	IDAreaAtuacao int64
	IDHabilidade  int64
}

// PerfilPontuacao são os dados do candidato que entram na nota.
type PerfilPontuacao struct {
	Situacao        string
	Disponibilidade string
	// VinculosDesejados são as descrições dos regimes que o candidato aceita.
	VinculosDesejados []string
	Genero            string
	DataNascimento    *time.Time
	// PCD é quem declarou alguma deficiência no cadastro (inclui reabilitado do
	// INSS); quem não informou ou declarou não ter fica falso.
	PCD            bool
	IDAreaAtuacao  *int64
	Conhecimentos  []ConhecimentoArea
	Comportamentos []int64
}

// RequisitosPontuacao são os dados da vaga que entram na nota.
type RequisitosPontuacao struct {
	RegimeContratacao string
	// PreferencialPCD é a vaga preferencial para pessoas com deficiência: o
	// candidato PcD ganha um ponto. Na exclusiva só PcD se candidata, então o
	// critério não diferencia ninguém e fica de fora.
	PreferencialPCD bool
	AreasAtuacao    []int64
	Conhecimentos   []ConhecimentoArea
	Comportamentos  []int64
}

// CriterioPontuado é uma linha do detalhamento da nota.
type CriterioPontuado struct {
	Criterio string  `json:"criterio"`
	Pontos   float64 `json:"pontos"`
}

// PontuacaoCandidato é a nota do candidato na vaga, com o detalhamento.
type PontuacaoCandidato struct {
	Total     float64            `json:"total"`
	Criterios []CriterioPontuado `json:"criterios"`
}

// Pontuar calcula a nota do candidato na vaga. hoje entra como parâmetro para
// a idade não depender do relógio nos testes.
func Pontuar(p PerfilPontuacao, v RequisitosPontuacao, hoje time.Time) PontuacaoCandidato {
	var out PontuacaoCandidato
	somar := func(criterio string, pontos float64) {
		out.Total += pontos
		out.Criterios = append(out.Criterios, CriterioPontuado{Criterio: criterio, Pontos: pontos})
	}

	somar(CriterioSituacao, seAtende(contem(situacoesEspeciais, p.Situacao), pesoCriterio))

	somar(CriterioDisponibilidade, seAtende(contem(disponibilidadesQuePontuam, p.Disponibilidade), pesoCriterio))

	// Só o vínculo exatamente igual ao regime da vaga pontua (MEI não conta
	// para vaga PJ, nem autônomo para freelance).
	somar(CriterioVinculo, seAtende(contem(p.VinculosDesejados, v.RegimeContratacao), pesoCriterio))

	somar(CriterioGenero, seAtende(contem(generosEspeciais, p.Genero), pesoCriterio))

	mulher40 := contem(generosMulher, p.Genero) && p.DataNascimento != nil && idadeEm(*p.DataNascimento, hoje) >= idadeMinimaMulher
	somar(CriterioIdade, seAtende(mulher40, pesoCriterio))

	if v.PreferencialPCD {
		somar(CriterioPCD, seAtende(p.PCD, pesoCriterio))
	}

	somar(CriterioAreaAtuacao, seAtende(p.IDAreaAtuacao != nil && contemID(v.AreasAtuacao, *p.IDAreaAtuacao), pesoCriterio))
	somar(CriterioConhecimentos, pesoHabilidade*float64(contarConhecimentos(p.Conhecimentos, v.Conhecimentos)))
	somar(CriterioComportamentos, pesoHabilidade*float64(contarIDs(p.Comportamentos, v.Comportamentos)))
	return out
}

func seAtende(atende bool, peso float64) float64 {
	if atende {
		return peso
	}
	return 0
}

func contarConhecimentos(candidato, vaga []ConhecimentoArea) int {
	pedidos := make(map[ConhecimentoArea]bool, len(vaga))
	for _, c := range vaga {
		pedidos[c] = true
	}
	n := 0
	vistos := make(map[ConhecimentoArea]bool, len(candidato))
	for _, c := range candidato {
		if pedidos[c] && !vistos[c] {
			vistos[c] = true
			n++
		}
	}
	return n
}

func contarIDs(candidato, vaga []int64) int {
	pedidos := make(map[int64]bool, len(vaga))
	for _, id := range vaga {
		pedidos[id] = true
	}
	n := 0
	vistos := make(map[int64]bool, len(candidato))
	for _, id := range candidato {
		if pedidos[id] && !vistos[id] {
			vistos[id] = true
			n++
		}
	}
	return n
}

func contemID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// contem compara opções de catálogo sem diferenciar maiúsculas, espaços e o
// sufixo "(a)" ("Desempregado(a)" = "Desempregado").
func contem(opcoes []string, valor string) bool {
	alvo := normalizarOpcao(valor)
	if alvo == "" {
		return false
	}
	for _, o := range opcoes {
		if normalizarOpcao(o) == alvo {
			return true
		}
	}
	return false
}

func normalizarOpcao(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "(a)", "")
	return strings.Join(strings.Fields(s), " ")
}

// idadeEm é a idade completa na data hoje.
func idadeEm(nascimento, hoje time.Time) int {
	anos := hoje.Year() - nascimento.Year()
	if hoje.Month() < nascimento.Month() || (hoje.Month() == nascimento.Month() && hoje.Day() < nascimento.Day()) {
		anos--
	}
	return anos
}
