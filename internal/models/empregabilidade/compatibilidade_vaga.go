package empregabilidade

import (
	"time"

	"github.com/google/uuid"
)

// Compatibilidade entre o currículo e a vaga para as vagas recomendadas ao
// cidadão logado, conforme o documento "Mecânica de pontuação para
// recomendação de vagas" (dezembro de 2026). Só entram as habilidades e
// competências: a área de atuação em comum vale 1 e cada conhecimento ou
// comportamento em comum vale 0,25, com os mesmos pesos e comparações do
// ranking de candidatos (Pontuar). A nota da vaga é a soma do que ela pede; a
// vaga é recomendada quando a nota do candidato chega a 75% dela.
//
// A conta é feita em quartos de ponto (área = 4, item = 1) para o corte de 75%
// não depender de arredondamento de ponto flutuante.

const (
	quartosArea       = 4
	quartosHabilidade = 1
)

// RegrasRecomendacao são as decisões de produto da recomendação. Cada campo
// responde a uma pergunta levada à PM em 10/12/2026.
type RegrasRecomendacao struct {
	// PercentualMinimo é o corte da recomendação (a nota do candidato sobre a
	// nota da vaga, em %).
	PercentualMinimo int
	// ExigirAreaEmComum (pergunta 2): sem a área de atuação em comum, a vaga
	// não é recomendada, mesmo que os comportamentos passem do corte.
	ExigirAreaEmComum bool
}

// RegrasRecomendacaoPadrao são as regras em uso.
var RegrasRecomendacaoPadrao = RegrasRecomendacao{
	PercentualMinimo:  75,
	ExigirAreaEmComum: true,
}

// VagaAbertaHabilidades é uma vaga aberta a candidaturas com o que ela pede
// em habilidades e competências.
type VagaAbertaHabilidades struct {
	ID         uuid.UUID
	CreatedAt  time.Time
	Requisitos RequisitosPontuacao
}

// CompatibilidadeVaga é a comparação de um currículo com uma vaga.
type CompatibilidadeVaga struct {
	PontosCandidato float64
	PontosVaga      float64
	// Percentual é a nota do candidato sobre a da vaga, arredondado para baixo.
	Percentual  int
	Recomendada bool
}

// TemHabilidades diz se o currículo tem alguma habilidade ou competência
// preenchida; sem nenhuma, nenhuma vaga pode ser recomendada.
func (p PerfilPontuacao) TemHabilidades() bool {
	return p.IDAreaAtuacao != nil || len(p.Conhecimentos) > 0 || len(p.Comportamentos) > 0
}

// CompatibilidadeHabilidades compara as habilidades e competências do
// candidato com as da vaga.
//
// Pergunta 1 à PM: a vaga pode ter mais de uma área de atuação, e o currículo
// tem uma só. A nota é calculada para cada área da vaga (a área, os
// conhecimentos dela e os comportamentos da vaga) e fica a de maior
// percentual. Com ExigirAreaEmComum, só conta a área do candidato.
//
// Pergunta 3 à PM: a vaga sem nenhuma habilidade ou competência soma 0 e nunca
// é recomendada.
func CompatibilidadeHabilidades(p PerfilPontuacao, v RequisitosPontuacao, regras RegrasRecomendacao) CompatibilidadeVaga {
	comportamentosVaga := contarDistintos(v.Comportamentos)
	comportamentosEmComum := contarIDs(p.Comportamentos, v.Comportamentos)

	areaEmComum := p.IDAreaAtuacao != nil && contemID(v.AreasAtuacao, *p.IDAreaAtuacao)
	if regras.ExigirAreaEmComum && !areaEmComum {
		return CompatibilidadeVaga{}
	}

	var notas []notaQuartos
	switch {
	case areaEmComum && regras.ExigirAreaEmComum:
		notas = append(notas, notaNaArea(p, v, *p.IDAreaAtuacao, comportamentosEmComum, comportamentosVaga))
	case len(v.AreasAtuacao) == 0:
		notas = append(notas, notaQuartos{candidato: comportamentosEmComum * quartosHabilidade, vaga: comportamentosVaga * quartosHabilidade})
	default:
		for _, area := range v.AreasAtuacao {
			notas = append(notas, notaNaArea(p, v, area, comportamentosEmComum, comportamentosVaga))
		}
	}

	melhor := notas[0]
	for _, n := range notas[1:] {
		// n.candidato/n.vaga > melhor.candidato/melhor.vaga, sem divisão.
		if n.candidato*melhor.vaga > melhor.candidato*n.vaga {
			melhor = n
		}
	}

	out := CompatibilidadeVaga{
		PontosCandidato: float64(melhor.candidato) / quartosArea,
		PontosVaga:      float64(melhor.vaga) / quartosArea,
	}
	if melhor.vaga == 0 {
		return out
	}
	out.Percentual = melhor.candidato * 100 / melhor.vaga
	out.Recomendada = melhor.candidato*100 >= regras.PercentualMinimo*melhor.vaga
	return out
}

// notaQuartos é a nota do candidato e a da vaga, em quartos de ponto.
type notaQuartos struct{ candidato, vaga int }

// notaNaArea é a nota, em quartos, do candidato e da vaga numa das áreas da
// vaga. A nota da vaga não pode ser zero: a área sozinha já vale 4.
func notaNaArea(p PerfilPontuacao, v RequisitosPontuacao, area int64, comportamentosEmComum, comportamentosVaga int) notaQuartos {
	var conhecimentosDaArea []ConhecimentoArea
	for _, c := range v.Conhecimentos {
		if c.IDAreaAtuacao == area {
			conhecimentosDaArea = append(conhecimentosDaArea, c)
		}
	}

	candidato := (contarConhecimentos(p.Conhecimentos, conhecimentosDaArea) + comportamentosEmComum) * quartosHabilidade
	if p.IDAreaAtuacao != nil && *p.IDAreaAtuacao == area {
		candidato += quartosArea
	}
	vaga := quartosArea + (contarDistintosConhecimentos(conhecimentosDaArea)+comportamentosVaga)*quartosHabilidade
	return notaQuartos{candidato: candidato, vaga: vaga}
}

func contarDistintos(ids []int64) int {
	vistos := make(map[int64]bool, len(ids))
	for _, id := range ids {
		vistos[id] = true
	}
	return len(vistos)
}

func contarDistintosConhecimentos(cs []ConhecimentoArea) int {
	vistos := make(map[ConhecimentoArea]bool, len(cs))
	for _, c := range cs {
		vistos[c] = true
	}
	return len(vistos)
}

// VagaRecomendada é a vaga pública recomendada ao cidadão, com o percentual de
// compatibilidade das habilidades e competências.
type VagaRecomendada struct {
	*VagaPublica
	Compatibilidade int `json:"compatibilidade" example:"75"`
}

// VagasRecomendadasResponse é a resposta de GET /vagas/recomendadas.
type VagasRecomendadasResponse struct {
	Data []*VagaRecomendada `json:"data"`
	// CurriculoSemHabilidades é o currículo sem nenhuma habilidade ou
	// competência preenchida: nenhuma vaga pode ser recomendada.
	CurriculoSemHabilidades bool `json:"curriculo_sem_habilidades"`
}
