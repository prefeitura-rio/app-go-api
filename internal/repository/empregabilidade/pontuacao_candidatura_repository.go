package empregabilidade

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

// Leituras do ranking de candidatos da vaga: as candidaturas que entram na
// ordenação e os dados de vaga e de currículo que viram a nota.

// lotePontuacao limita os CPFs de cada consulta do perfil, para a lista de
// parâmetros do IN ficar longe do limite do Postgres em vagas muito grandes.
const lotePontuacao = 1000

// RefCandidaturaRanking é o mínimo de cada candidatura para ordenar por nota.
type RefCandidaturaRanking struct {
	ID        uuid.UUID
	CPF       string // só dígitos
	CreatedAt time.Time
}

// ListRefsParaRanking devolve todas as candidaturas do filtro (sem paginação),
// com o CPF só com dígitos.
func (r *CandidaturaRepository) ListRefsParaRanking(ctx context.Context, filter empregabilidade.CandidaturaFilter) ([]RefCandidaturaRanking, error) {
	var refs []RefCandidaturaRanking
	db := aplicarFiltroCandidatura(r.db.WithContext(ctx).Model(&empregabilidade.Candidatura{}), filter)
	if err := db.Select("id, " + cpfDigitosCandidatura + " AS cpf, created_at").Scan(&refs).Error; err != nil {
		return nil, fmt.Errorf("erro ao listar candidaturas para o ranking: %w", err)
	}
	return refs, nil
}

// ListByIDs devolve as candidaturas na ordem dos ids, com as mesmas relações da listagem.
func (r *CandidaturaRepository) ListByIDs(ctx context.Context, ids []uuid.UUID) ([]*empregabilidade.Candidatura, error) {
	if len(ids) == 0 {
		return []*empregabilidade.Candidatura{}, nil
	}
	var entities []*empregabilidade.Candidatura
	if err := r.db.WithContext(ctx).
		Preload("Vaga").
		Preload("Vaga.Contratante").
		Preload("Vaga.Etapas").
		Preload("Vaga.InformacoesComplementares").
		Preload("EtapaAtual").
		Where("id IN ?", ids).
		Find(&entities).Error; err != nil {
		return nil, fmt.Errorf("erro ao listar candidaturas: %w", err)
	}
	porID := make(map[uuid.UUID]*empregabilidade.Candidatura, len(entities))
	for _, e := range entities {
		porID[e.ID] = e
	}
	ordenadas := make([]*empregabilidade.Candidatura, 0, len(entities))
	for _, id := range ids {
		if e, ok := porID[id]; ok {
			ordenadas = append(ordenadas, e)
		}
	}
	return ordenadas, nil
}

// RequisitosPontuacao lê da vaga o regime de contratação e as habilidades e
// competências pedidas.
func (r *CandidaturaRepository) RequisitosPontuacao(ctx context.Context, vagaID uuid.UUID) (empregabilidade.RequisitosPontuacao, error) {
	var req empregabilidade.RequisitosPontuacao
	db := r.db.WithContext(ctx)

	var vaga []struct {
		Regime   string
		OpcaoPCD string
	}
	if err := db.Raw(`SELECT COALESCE(rc.descricao, '') AS regime, COALESCE(v.opcao_pcd, '') AS opcao_pcd FROM emp_vagas v
		LEFT JOIN emp_regimes_contratacao rc ON rc.id = v.id_regime_contratacao
		WHERE v.id = ?`, vagaID).Scan(&vaga).Error; err != nil {
		return req, fmt.Errorf("erro ao ler o regime da vaga: %w", err)
	}
	if len(vaga) > 0 {
		req.RegimeContratacao = vaga[0].Regime
		req.PreferencialPCD = empregabilidade.OpcaoPCD(vaga[0].OpcaoPCD) == empregabilidade.OpcaoPCDPreferencial
	}

	if err := db.Raw(`SELECT id_area_atuacao FROM emp_vagas_areas_atuacao WHERE id_vaga = ?`, vagaID).
		Scan(&req.AreasAtuacao).Error; err != nil {
		return req, fmt.Errorf("erro ao ler as áreas de atuação da vaga: %w", err)
	}

	var conhecimentos []struct {
		IDAreaAtuacao int64
		IDHabilidade  int64
	}
	if err := db.Raw(`SELECT id_area_atuacao, id_habilidade FROM emp_vagas_conhecimentos WHERE id_vaga = ?`, vagaID).
		Scan(&conhecimentos).Error; err != nil {
		return req, fmt.Errorf("erro ao ler os conhecimentos da vaga: %w", err)
	}
	for _, c := range conhecimentos {
		req.Conhecimentos = append(req.Conhecimentos, empregabilidade.ConhecimentoArea{IDAreaAtuacao: c.IDAreaAtuacao, IDHabilidade: c.IDHabilidade})
	}

	if err := db.Raw(`SELECT id_comportamento_atitudes FROM emp_vagas_comportamento_atitudes WHERE id_vaga = ?`, vagaID).
		Scan(&req.Comportamentos).Error; err != nil {
		return req, fmt.Errorf("erro ao ler os comportamentos da vaga: %w", err)
	}
	return req, nil
}

// PerfisPontuacao lê do currículo e do cadastro os dados que entram na nota de
// cada CPF (só dígitos). CPF sem nenhum dado fica fora do mapa.
func (r *CandidaturaRepository) PerfisPontuacao(ctx context.Context, cpfs []string) (map[string]*empregabilidade.PerfilPontuacao, error) {
	perfis := make(map[string]*empregabilidade.PerfilPontuacao, len(cpfs))
	for inicio := 0; inicio < len(cpfs); inicio += lotePontuacao {
		fim := inicio + lotePontuacao
		if fim > len(cpfs) {
			fim = len(cpfs)
		}
		if err := r.carregarPerfis(ctx, cpfs[inicio:fim], perfis); err != nil {
			return nil, err
		}
	}
	return perfis, nil
}

func (r *CandidaturaRepository) carregarPerfis(ctx context.Context, cpfs []string, perfis map[string]*empregabilidade.PerfilPontuacao) error {
	db := r.db.WithContext(ctx)
	perfil := func(cpf string) *empregabilidade.PerfilPontuacao {
		p, ok := perfis[cpf]
		if !ok {
			p = &empregabilidade.PerfilPontuacao{}
			perfis[cpf] = p
		}
		return p
	}

	var situacoes []struct {
		CPF             string
		Situacao        string
		Disponibilidade string
	}
	if err := db.Raw(`SELECT si.cpf, COALESCE(sa.descricao, '') AS situacao, COALESCE(d.descricao, '') AS disponibilidade
		FROM emp_curriculo_situacao_interesses si
		LEFT JOIN emp_situacoes_atual sa ON sa.id = si.id_situacao
		LEFT JOIN emp_disponibilidades d ON d.id = si.id_disponibilidade
		WHERE si.cpf IN ?`, cpfs).Scan(&situacoes).Error; err != nil {
		return fmt.Errorf("erro ao ler situação e interesses: %w", err)
	}
	for _, s := range situacoes {
		p := perfil(s.CPF)
		p.Situacao, p.Disponibilidade = s.Situacao, s.Disponibilidade
	}

	// O vínculo desejado guarda ids do catálogo de regimes de contratação, o
	// mesmo do regime da vaga; um valor que não seja lista JSON é ignorado.
	var vinculos []struct {
		CPF       string
		Descricao string
	}
	if err := db.Raw(`SELECT si.cpf, rc.descricao
		FROM emp_curriculo_situacao_interesses si
		CROSS JOIN LATERAL jsonb_array_elements_text(
			CASE WHEN jsonb_typeof(si.ids_tipos_vinculo_preferencia) = 'array'
				THEN si.ids_tipos_vinculo_preferencia ELSE '[]'::jsonb END
		) AS v(id)
		JOIN emp_regimes_contratacao rc ON rc.id::text = v.id
		WHERE si.cpf IN ?`, cpfs).Scan(&vinculos).Error; err != nil {
		return fmt.Errorf("erro ao ler os vínculos desejados: %w", err)
	}
	for _, v := range vinculos {
		p := perfil(v.CPF)
		p.VinculosDesejados = append(p.VinculosDesejados, v.Descricao)
	}

	// Gênero autodeclarado e nascimento vêm do cadastro (sem fallback para o
	// sexo). PcD segue a regra do filtro avançado: declarou alguma deficiência
	// (inclusive reabilitado do INSS) e não uma das respostas de quem não tem.
	var cadastros []struct {
		CPF            string
		Genero         string
		DataNascimento *time.Time
		PCD            bool
	}
	if err := db.Raw(`SELECT cpf, COALESCE(genero, '') AS genero, data_nascimento,
		COALESCE(NULLIF(trim(deficiencia), '') IS NOT NULL AND lower(trim(deficiencia)) NOT IN ?, false) AS pcd
		FROM citizen_snapshots WHERE cpf IN ?`, semDeficiencia, cpfs).Scan(&cadastros).Error; err != nil {
		return fmt.Errorf("erro ao ler o cadastro dos candidatos: %w", err)
	}
	for _, c := range cadastros {
		p := perfil(c.CPF)
		p.Genero, p.DataNascimento, p.PCD = c.Genero, c.DataNascimento, c.PCD
	}

	var areas []struct {
		CPF           string
		IDAreaAtuacao int64
	}
	if err := db.Raw(`SELECT trim(cpf) AS cpf, id_area_atuacao FROM emp_curriculo_area_atuacao WHERE cpf IN ?`, cpfs).
		Scan(&areas).Error; err != nil {
		return fmt.Errorf("erro ao ler a área de atuação: %w", err)
	}
	for _, a := range areas {
		id := a.IDAreaAtuacao
		perfil(a.CPF).IDAreaAtuacao = &id
	}

	var conhecimentos []struct {
		CPF           string
		IDAreaAtuacao int64
		IDHabilidade  int64
	}
	if err := db.Raw(`SELECT trim(c.cpf) AS cpf, aah.id_area_atuacao, aah.id_habilidade
		FROM emp_curriculo_area_atuacao_habilidade c
		JOIN area_atuacao_habilidade aah ON aah.id = c.id_area_atuacao_habilidade
		WHERE c.cpf IN ?`, cpfs).Scan(&conhecimentos).Error; err != nil {
		return fmt.Errorf("erro ao ler os conhecimentos: %w", err)
	}
	for _, c := range conhecimentos {
		p := perfil(c.CPF)
		p.Conhecimentos = append(p.Conhecimentos, empregabilidade.ConhecimentoArea{IDAreaAtuacao: c.IDAreaAtuacao, IDHabilidade: c.IDHabilidade})
	}

	var comportamentos []struct {
		CPF                     string
		IDComportamentoAtitudes int64
	}
	if err := db.Raw(`SELECT trim(cpf) AS cpf, id_comportamento_atitudes FROM emp_curriculo_comportamento_atitudes WHERE cpf IN ?`, cpfs).
		Scan(&comportamentos).Error; err != nil {
		return fmt.Errorf("erro ao ler os comportamentos: %w", err)
	}
	for _, c := range comportamentos {
		p := perfil(c.CPF)
		p.Comportamentos = append(p.Comportamentos, c.IDComportamentoAtitudes)
	}
	return nil
}
