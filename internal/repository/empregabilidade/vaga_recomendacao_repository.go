package empregabilidade

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

// Leituras das vagas recomendadas ao cidadão: as habilidades e competências de
// todas as vagas abertas, as vagas escolhidas no formato público e as vagas em
// que o cidadão já se candidatou.

// vagaAbertaSQL é a vaga aberta a candidaturas, como na listagem pública com
// status publicado_ativo: publicada, ativa e dentro do prazo.
const vagaAbertaSQL = `v.status = ? AND (v.data_limite IS NULL OR v.data_limite > NOW()) AND v.deleted_at IS NULL`

// areaDefinidaSQL tira "Sem área definida" do catálogo de áreas: não conta como
// área em comum entre candidato e vaga (pergunta 6 à PM).
const areaDefinidaSQL = `lower(btrim(a.nome)) NOT IN ?`

var nomesSemAreaDefinida = []string{"sem área definida", "sem area definida"}

// ListHabilidadesVagasAbertas devolve as vagas abertas, da mais recente para a
// mais antiga, com as áreas, os conhecimentos e os comportamentos de cada uma.
func (r *VagaRepository) ListHabilidadesVagasAbertas(ctx context.Context) ([]empregabilidade.VagaAbertaHabilidades, error) {
	db := r.db.WithContext(ctx)
	status := string(empregabilidade.StatusVagaPublicadoAtivo)

	var vagas []struct {
		ID        uuid.UUID
		CreatedAt time.Time
	}
	if err := db.Raw(`SELECT v.id, v.created_at FROM emp_vagas v WHERE `+vagaAbertaSQL+` ORDER BY v.created_at DESC`, status).
		Scan(&vagas).Error; err != nil {
		return nil, fmt.Errorf("erro ao listar as vagas abertas: %w", err)
	}
	if len(vagas) == 0 {
		return []empregabilidade.VagaAbertaHabilidades{}, nil
	}

	out := make([]empregabilidade.VagaAbertaHabilidades, len(vagas))
	porID := make(map[uuid.UUID]*empregabilidade.RequisitosPontuacao, len(vagas))
	for i, v := range vagas {
		out[i] = empregabilidade.VagaAbertaHabilidades{ID: v.ID, CreatedAt: v.CreatedAt}
		porID[v.ID] = &out[i].Requisitos
	}

	var areas []struct {
		IDVaga        uuid.UUID
		IDAreaAtuacao int64
	}
	if err := db.Raw(`SELECT va.id_vaga, va.id_area_atuacao FROM emp_vagas_areas_atuacao va
		JOIN emp_vagas v ON v.id = va.id_vaga
		JOIN emp_areas_atuacao a ON a.id = va.id_area_atuacao
		WHERE `+vagaAbertaSQL+` AND `+areaDefinidaSQL, status, nomesSemAreaDefinida).
		Scan(&areas).Error; err != nil {
		return nil, fmt.Errorf("erro ao ler as áreas de atuação das vagas abertas: %w", err)
	}
	for _, a := range areas {
		if req := porID[a.IDVaga]; req != nil {
			req.AreasAtuacao = append(req.AreasAtuacao, a.IDAreaAtuacao)
		}
	}

	var conhecimentos []struct {
		IDVaga        uuid.UUID
		IDAreaAtuacao int64
		IDHabilidade  int64
	}
	if err := db.Raw(`SELECT vc.id_vaga, vc.id_area_atuacao, vc.id_habilidade FROM emp_vagas_conhecimentos vc
		JOIN emp_vagas v ON v.id = vc.id_vaga
		JOIN emp_areas_atuacao a ON a.id = vc.id_area_atuacao
		WHERE `+vagaAbertaSQL+` AND `+areaDefinidaSQL, status, nomesSemAreaDefinida).
		Scan(&conhecimentos).Error; err != nil {
		return nil, fmt.Errorf("erro ao ler os conhecimentos das vagas abertas: %w", err)
	}
	for _, c := range conhecimentos {
		if req := porID[c.IDVaga]; req != nil {
			req.Conhecimentos = append(req.Conhecimentos, empregabilidade.ConhecimentoArea{IDAreaAtuacao: c.IDAreaAtuacao, IDHabilidade: c.IDHabilidade})
		}
	}

	var comportamentos []struct {
		IDVaga                  uuid.UUID
		IDComportamentoAtitudes int64
	}
	if err := db.Raw(`SELECT vca.id_vaga, vca.id_comportamento_atitudes FROM emp_vagas_comportamento_atitudes vca
		JOIN emp_vagas v ON v.id = vca.id_vaga
		WHERE `+vagaAbertaSQL, status).
		Scan(&comportamentos).Error; err != nil {
		return nil, fmt.Errorf("erro ao ler os comportamentos das vagas abertas: %w", err)
	}
	for _, c := range comportamentos {
		if req := porID[c.IDVaga]; req != nil {
			req.Comportamentos = append(req.Comportamentos, c.IDComportamentoAtitudes)
		}
	}
	return out, nil
}

// ListPublicByIDs devolve as vagas na ordem dos ids, com as mesmas relações da
// listagem pública.
func (r *VagaRepository) ListPublicByIDs(ctx context.Context, ids []uuid.UUID) ([]*empregabilidade.Vaga, error) {
	if len(ids) == 0 {
		return []*empregabilidade.Vaga{}, nil
	}
	var entities []*empregabilidade.Vaga
	if err := r.db.WithContext(ctx).
		Preload("Contratante").
		Preload("RegimeContratacao").
		Preload("ModeloTrabalho").
		Preload("OrgaoParceiro").
		Where("id IN ?", ids).
		Find(&entities).Error; err != nil {
		return nil, fmt.Errorf("erro ao listar vagas: %w", err)
	}
	porID := make(map[uuid.UUID]*empregabilidade.Vaga, len(entities))
	for _, e := range entities {
		porID[e.ID] = e
	}
	ordenadas := make([]*empregabilidade.Vaga, 0, len(entities))
	for _, id := range ids {
		if e, ok := porID[id]; ok {
			ordenadas = append(ordenadas, e)
		}
	}
	return ordenadas, nil
}

// ListVagaIDsCandidatadas devolve as vagas em que o CPF (só dígitos) tem
// candidatura. Candidatura excluída não conta: o cidadão pode se candidatar de
// novo.
func (r *CandidaturaRepository) ListVagaIDsCandidatadas(ctx context.Context, cpf string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := r.db.WithContext(ctx).
		Model(&empregabilidade.Candidatura{}).
		Distinct("id_vaga").
		Where(cpfDigitosCandidatura+" = ?", cpf).
		Pluck("id_vaga", &ids).Error; err != nil {
		return nil, fmt.Errorf("erro ao listar as vagas em que o candidato se candidatou: %w", err)
	}
	return ids, nil
}
