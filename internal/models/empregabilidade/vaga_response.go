package empregabilidade

import "github.com/prefeitura-rio/app-go-api/internal/models"

// VagaPublicListMeta é a paginação da listagem pública de vagas.
type VagaPublicListMeta struct {
	Page     int `json:"page" example:"1"`
	PageSize int `json:"page_size" example:"10"`
	Total    int `json:"total" example:"109"`
}

// VagaPublicListResponse é a resposta da listagem pública de vagas
// (GET /api/public/empregabilidade/vagas), só para a documentação OpenAPI.
type VagaPublicListResponse struct {
	Data []VagaPublica      `json:"data" extensions:"x-nullable"`
	Meta VagaPublicListMeta `json:"meta"`
}

// OrgaoParceiroPublico é o órgão parceiro da vaga nas rotas públicas
// (/api/public/empregabilidade/vagas…): só a identificação do órgão. O
// diagnóstico da sincronização com a RMI (sync_status, sync_error,
// last_synced_at) e os demais campos do snapshot ficam só na gestão.
type OrgaoParceiroPublico struct {
	ID      int     `json:"id" example:"14"`
	OrgaoID string  `json:"orgao_id" example:"1100"`
	CdUA    string  `json:"cd_ua" example:"1100"`
	Name    string  `json:"name" example:"Secretaria Municipal de Trabalho"`
	Sigla   *string `json:"sigla,omitempty" example:"SMTE"`
}

// NewOrgaoParceiroPublico monta o órgão parceiro público a partir do snapshot;
// sem snapshot, devolve nil.
func NewOrgaoParceiroPublico(snapshot *models.OrgaoSnapshot) *OrgaoParceiroPublico {
	if snapshot == nil {
		return nil
	}
	return &OrgaoParceiroPublico{
		ID:      snapshot.ID,
		OrgaoID: snapshot.OrgaoID,
		CdUA:    snapshot.CdUA,
		Name:    snapshot.Name,
		Sigla:   snapshot.Sigla,
	}
}

// VagaPublica é a vaga nas rotas públicas: os campos da Vaga, com
// orgao_parceiro trocado por OrgaoParceiroPublico.
type VagaPublica struct {
	*Vaga
	OrgaoParceiro *OrgaoParceiroPublico `json:"orgao_parceiro,omitempty"`
}

// NewVagaPublica monta a vaga pública; sem vaga, devolve nil.
func NewVagaPublica(vaga *Vaga) *VagaPublica {
	if vaga == nil {
		return nil
	}
	return &VagaPublica{Vaga: vaga, OrgaoParceiro: NewOrgaoParceiroPublico(vaga.OrgaoParceiro)}
}

// NewVagasPublicas monta a lista pública, na mesma ordem; lista nil segue nil.
func NewVagasPublicas(vagas []*Vaga) []*VagaPublica {
	if vagas == nil {
		return nil
	}
	publicas := make([]*VagaPublica, 0, len(vagas))
	for _, vaga := range vagas {
		if vaga != nil {
			publicas = append(publicas, NewVagaPublica(vaga))
		}
	}
	return publicas
}
