package empregabilidade

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Exemplo do documento de mecânica de pontuação para recomendação de vagas:
// vaga de Design gráfico com 5 conhecimentos e 7 comportamentos (4,0 pontos) e
// candidato da mesma área com 3 conhecimentos e 5 comportamentos em comum
// (3,0 pontos): 75%, a vaga é recomendada.
const (
	areaDesign    int64 = 11
	areaMarketing int64 = 12
	areaLogistica int64 = 9
)

func conhecimentosDe(area int64, ids ...int64) []ConhecimentoArea {
	out := make([]ConhecimentoArea, len(ids))
	for i, id := range ids {
		out[i] = ConhecimentoArea{IDAreaAtuacao: area, IDHabilidade: id}
	}
	return out
}

func vagaDoExemplo() RequisitosPontuacao {
	return RequisitosPontuacao{
		AreasAtuacao:   []int64{areaDesign},
		Conhecimentos:  conhecimentosDe(areaDesign, 101, 102, 106, 114, 116),
		Comportamentos: []int64{201, 204, 205, 207, 212, 216, 221},
	}
}

func candidatoDoExemplo() PerfilPontuacao {
	area := areaDesign
	return PerfilPontuacao{
		IDAreaAtuacao: &area,
		// 101, 114 e 116 batem com a vaga; 103, 104, 107 e 110 não.
		Conhecimentos: conhecimentosDe(areaDesign, 101, 103, 104, 107, 110, 114, 116),
		// 201, 204, 205, 207 e 221 batem com a vaga; os demais não.
		Comportamentos: []int64{201, 202, 203, 204, 205, 207, 208, 209, 210, 211, 213, 214, 215, 221},
	}
}

func TestCompatibilidadeHabilidades_ExemploDoDocumento(t *testing.T) {
	got := CompatibilidadeHabilidades(candidatoDoExemplo(), vagaDoExemplo(), RegrasRecomendacaoPadrao)

	assert.Equal(t, 3.0, got.PontosCandidato)
	assert.Equal(t, 4.0, got.PontosVaga)
	assert.Equal(t, 75, got.Percentual)
	assert.True(t, got.Recomendada)
}

func TestCompatibilidadeHabilidades_CorteEm75PorCento(t *testing.T) {
	// Tirar um comportamento em comum: 2,75 de 4,0 = 68%.
	p := candidatoDoExemplo()
	p.Comportamentos = []int64{201, 204, 205, 207}

	got := CompatibilidadeHabilidades(p, vagaDoExemplo(), RegrasRecomendacaoPadrao)

	assert.Equal(t, 2.75, got.PontosCandidato)
	assert.Equal(t, 68, got.Percentual)
	assert.False(t, got.Recomendada)
}

func TestCompatibilidadeHabilidades_ItensRepetidosContamUmaVez(t *testing.T) {
	v := vagaDoExemplo()
	v.Comportamentos = append(v.Comportamentos, 201, 204)
	p := candidatoDoExemplo()
	p.Comportamentos = append(p.Comportamentos, 201)

	got := CompatibilidadeHabilidades(p, v, RegrasRecomendacaoPadrao)

	assert.Equal(t, 3.0, got.PontosCandidato)
	assert.Equal(t, 4.0, got.PontosVaga)
}

// Pergunta 1 à PM: a vaga pode ter mais de uma área. A nota é calculada para
// cada área da vaga (1 + os conhecimentos daquela área + os comportamentos) e
// fica a melhor; somar todas as áreas impediria qualquer candidato de chegar a
// 75%, porque o currículo tem uma área só.
func TestCompatibilidadeHabilidades_VagaComDuasAreasUsaAAreaDoCandidato(t *testing.T) {
	v := vagaDoExemplo()
	v.AreasAtuacao = []int64{areaDesign, areaMarketing}
	v.Conhecimentos = append(v.Conhecimentos, conhecimentosDe(areaMarketing, 301, 302, 303, 304, 305)...)
	area := areaDesign
	p := PerfilPontuacao{
		IDAreaAtuacao:  &area,
		Conhecimentos:  v.Conhecimentos[:5],
		Comportamentos: v.Comportamentos,
	}

	got := CompatibilidadeHabilidades(p, v, RegrasRecomendacaoPadrao)

	assert.Equal(t, 4.0, got.PontosCandidato)
	assert.Equal(t, 4.0, got.PontosVaga)
	assert.Equal(t, 100, got.Percentual)
	assert.True(t, got.Recomendada)
}

// O mesmo conhecimento em outra área não conta: candidato e vaga marcam o
// conhecimento dentro de uma área, como no ranking de candidatos.
func TestCompatibilidadeHabilidades_ConhecimentoDeOutraAreaNaoConta(t *testing.T) {
	v := vagaDoExemplo()
	p := candidatoDoExemplo()
	p.Conhecimentos = conhecimentosDe(areaMarketing, 101, 114, 116)

	got := CompatibilidadeHabilidades(p, v, RegrasRecomendacaoPadrao)

	assert.Equal(t, 2.25, got.PontosCandidato)
}

// Pergunta 2 à PM: sem área em comum, a vaga não é recomendada, mesmo que os
// comportamentos sozinhos passem de 75%.
func TestCompatibilidadeHabilidades_SemAreaEmComumNaoRecomenda(t *testing.T) {
	v := RequisitosPontuacao{
		AreasAtuacao:   []int64{areaDesign},
		Comportamentos: []int64{201, 202, 203, 204, 205, 206, 207, 208, 209, 210, 211, 212},
	}
	area := areaLogistica
	p := PerfilPontuacao{IDAreaAtuacao: &area, Comportamentos: v.Comportamentos}

	got := CompatibilidadeHabilidades(p, v, RegrasRecomendacaoPadrao)
	assert.False(t, got.Recomendada)

	semExigencia := RegrasRecomendacaoPadrao
	semExigencia.ExigirAreaEmComum = false
	got = CompatibilidadeHabilidades(p, v, semExigencia)
	assert.Equal(t, 3.0, got.PontosCandidato)
	assert.Equal(t, 4.0, got.PontosVaga)
	assert.True(t, got.Recomendada)
}

func TestCompatibilidadeHabilidades_CandidatoSemAreaNaoRecomenda(t *testing.T) {
	p := candidatoDoExemplo()
	p.IDAreaAtuacao = nil

	got := CompatibilidadeHabilidades(p, vagaDoExemplo(), RegrasRecomendacaoPadrao)

	assert.False(t, got.Recomendada)
}

// Sem a exigência de área, uma vaga sem área nenhuma é pontuada só pelos
// comportamentos.
func TestCompatibilidadeHabilidades_VagaSemAreaSemExigencia(t *testing.T) {
	v := RequisitosPontuacao{Comportamentos: []int64{201, 202, 203, 204}}
	p := PerfilPontuacao{Comportamentos: []int64{201, 202, 203}}
	regras := RegrasRecomendacaoPadrao
	regras.ExigirAreaEmComum = false

	got := CompatibilidadeHabilidades(p, v, regras)

	assert.Equal(t, 0.75, got.PontosCandidato)
	assert.Equal(t, 1.0, got.PontosVaga)
	assert.True(t, got.Recomendada)
}

// Pergunta 3 à PM: vaga sem habilidades e competências soma 0 e nunca é
// recomendada (não há percentual sobre zero).
func TestCompatibilidadeHabilidades_VagaSemHabilidadesNuncaRecomenda(t *testing.T) {
	regras := RegrasRecomendacaoPadrao
	regras.ExigirAreaEmComum = false

	got := CompatibilidadeHabilidades(candidatoDoExemplo(), RequisitosPontuacao{}, regras)

	assert.Equal(t, 0.0, got.PontosVaga)
	assert.Equal(t, 0, got.Percentual)
	assert.False(t, got.Recomendada)
}

// Uma vaga só com a área dá 100% para qualquer candidato daquela área.
func TestCompatibilidadeHabilidades_VagaSoComAArea(t *testing.T) {
	v := RequisitosPontuacao{AreasAtuacao: []int64{areaDesign}}
	area := areaDesign

	got := CompatibilidadeHabilidades(PerfilPontuacao{IDAreaAtuacao: &area}, v, RegrasRecomendacaoPadrao)

	assert.Equal(t, 100, got.Percentual)
	assert.True(t, got.Recomendada)
}

func TestPerfilPontuacao_TemHabilidades(t *testing.T) {
	area := areaDesign
	assert.False(t, PerfilPontuacao{}.TemHabilidades())
	assert.False(t, PerfilPontuacao{Situacao: "Desempregado(a)"}.TemHabilidades())
	assert.True(t, PerfilPontuacao{IDAreaAtuacao: &area}.TemHabilidades())
	assert.True(t, PerfilPontuacao{Comportamentos: []int64{1}}.TemHabilidades())
	assert.True(t, PerfilPontuacao{Conhecimentos: conhecimentosDe(areaDesign, 1)}.TemHabilidades())
}
