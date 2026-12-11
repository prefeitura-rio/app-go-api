package e2e_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAPIEndpoints validates various API endpoints
func TestAPIEndpoints(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	tests := []struct {
		name           string
		method         string
		endpoint       string
		expectedStatus int
	}{
		{
			name:           "Health endpoint",
			method:         "GET",
			endpoint:       "/health",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "Swagger docs",
			method:         "GET",
			endpoint:       "/docs/index.html",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "OpenAPI spec",
			method:         "GET",
			endpoint:       "/docs/doc.json",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "API v1 acessibilidades list",
			method:         "GET",
			endpoint:       "/api/v1/acessibilidades",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "API v1 categorias list",
			method:         "GET",
			endpoint:       "/api/v1/categorias",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "API v1 escolaridades list",
			method:         "GET",
			endpoint:       "/api/v1/escolaridades",
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, baseURL+tt.endpoint, nil)
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("Request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tt.expectedStatus {
				t.Errorf("Expected status %d, got %d", tt.expectedStatus, resp.StatusCode)
			}
		})
	}
}

// TestHealthEndpointStructure validates the health endpoint response structure
func TestHealthEndpointStructure(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/health")
	if err != nil {
		t.Fatalf("Health check failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected status 200, got %d", resp.StatusCode)
	}

	var health map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatalf("Failed to decode health response: %v", err)
	}

	// The endpoint answers {"status":"ok"} — see internal/router/router.go
	status, ok := health["status"].(string)
	if !ok {
		t.Fatal("Health response missing 'status' field")
	}
	if status != "ok" {
		t.Errorf("Expected health status \"ok\", got %q", status)
	}
}

// TestCORSHeaders validates CORS headers are set correctly
func TestCORSHeaders(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	req, err := http.NewRequest("OPTIONS", baseURL+"/api/v1/acessibilidades", nil)
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}

	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Access-Control-Request-Method", "GET")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("CORS preflight request failed: %v", err)
	}
	defer resp.Body.Close()

	// Wildcard must never be returned; origins are allowlisted via CORS_ALLOWED_ORIGINS
	allowOrigin := resp.Header.Get("Access-Control-Allow-Origin")
	if allowOrigin == "*" {
		t.Errorf("Wildcard CORS Allow-Origin must not be returned, got: %s", allowOrigin)
	}
}

// TestResponseTime validates API response time is acceptable
func TestResponseTime(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	start := time.Now()
	resp, err := client.Get(baseURL + "/health")
	duration := time.Since(start)

	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	// Response should be under 2 seconds
	if duration > 2*time.Second {
		t.Errorf("Response time too slow: %v (expected < 2s)", duration)
	}

	t.Logf("Response time: %v", duration)
}

// TestSwaggerDocumentation validates Swagger documentation is available
func TestSwaggerDocumentation(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	// Test Swagger UI
	resp, err := client.Get(baseURL + "/docs/index.html")
	if err != nil {
		t.Fatalf("Failed to fetch Swagger UI: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected Swagger UI to return 200, got %d", resp.StatusCode)
	}

	// Test OpenAPI spec
	resp2, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Failed to fetch OpenAPI spec: %v", err)
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		t.Errorf("Expected OpenAPI spec to return 200, got %d", resp2.StatusCode)
	}

	// Validate it's valid JSON
	var spec map[string]interface{}
	if err := json.NewDecoder(resp2.Body).Decode(&spec); err != nil {
		t.Fatalf("OpenAPI spec is not valid JSON: %v", err)
	}

	// Verify it has OpenAPI structure
	if _, ok := spec["openapi"]; !ok {
		if _, ok := spec["swagger"]; !ok {
			t.Error("OpenAPI spec missing version field")
		}
	}
}

// TestBancoCurriculosRequiresAuthorization checks that the banco de currículos
// — listing (with the advanced filters), ficha, histórico de candidaturas,
// associação a vagas and the citizen's choice to show or hide the resume —
// stays closed without credentials on a running environment. Its authorization does not depend on RBAC_ENABLED, so this holds
// in every environment.
func TestBancoCurriculosRequiresAuthorization(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/empregabilidade/banco-curriculos"},
		{http.MethodGet, "/api/v1/empregabilidade/banco-curriculos?pcd=sim&genero=Mulher%20cisg%C3%AAnero"},
		{http.MethodGet, "/api/v1/empregabilidade/banco-curriculos?faixa_etaria=jovem_aprendiz"},
		{http.MethodGet, "/api/v1/empregabilidade/candidaturas?faixa_etaria=maiores_de_18"},
		{http.MethodGet, "/api/v1/empregabilidade/banco-curriculos/11111111111"},
		{http.MethodGet, "/api/v1/empregabilidade/banco-curriculos/11111111111/candidaturas"},
		{http.MethodPost, "/api/v1/empregabilidade/banco-curriculos/11111111111/associacoes"},
		{http.MethodGet, "/api/v1/empregabilidade/curriculo/11111111111/banco-curriculos"},
		{http.MethodPut, "/api/v1/empregabilidade/curriculo/11111111111/banco-curriculos"},
	} {
		t.Run(endpoint.method+" "+endpoint.path, func(t *testing.T) {
			req, err := http.NewRequest(endpoint.method, baseURL+endpoint.path, strings.NewReader(`{"ids_vagas":[]}`))
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("Request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
				t.Errorf("Expected 401 or 403 without credentials, got %d", resp.StatusCode)
			}
		})
	}
}

// TestBancoCurriculosFichaContract checks the running API publishes the ficha
// contract the admin consumes: the citizen data (e-mail, raça, PCD), the last
// update date required by the perfil detalhado card, the situação e
// interesses section of the resume, the histórico de candidaturas and the
// associação a vagas. It guards against changing
// the model without regenerating the Swagger docs, which is what the frontend
// client is generated from.
func TestBancoCurriculosFichaContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 for the OpenAPI spec, got %d", resp.StatusCode)
	}

	var spec struct {
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	// A ficha lê também o currículo completo e, dentro dele, a situação e os
	// interesses do cidadão, com as descrições já resolvidas pela API.
	contrato := []struct {
		definition string
		fields     []string
	}{
		{"empregabilidade.BancoCurriculoDetalhe", []string{
			"cpf", "nome", "nome_social", "data_inclusao", "data_atualizacao",
			"profissao", "escolaridade", "bairro", "celular", "email", "genero",
			"raca", "deficiencia", "idade", "curriculo",
		}},
		{"empregabilidade.CurriculoCompleto", []string{"situacao_interesses"}},
		{"empregabilidade.CurriculoSituacaoInteresses", []string{
			"situacao", "disponibilidade", "tempo_procurando_emprego",
			"ids_tipos_vinculo_preferencia",
		}},
		{"empregabilidade.SituacaoAtual", []string{"descricao"}},
		{"empregabilidade.Disponibilidade", []string{"descricao"}},
		// Histórico de candidaturas da ficha.
		{"empregabilidade.BancoCurriculoCandidaturaListResponse", []string{"data", "meta"}},
		{"empregabilidade.BancoCurriculoCandidatura", []string{"id", "status", "data_candidatura", "origem", "vaga"}},
		// Associação a vagas: resultado por vaga e o 422 com o que falta no currículo.
		{"empregabilidade.AssociarVagasRequest", []string{"ids_vagas"}},
		{"empregabilidade.AssociarVagasResponse", []string{"resultados"}},
		{"empregabilidade.AssociacaoVaga", []string{"id_vaga", "titulo", "resultado", "motivos", "id_candidatura"}},
		{"empregabilidade.AssociacaoRecusadaResponse", []string{"error", "pendencias"}},
		// A lista de candidatos da vaga mostra a origem da candidatura.
		{"empregabilidade.Candidatura", []string{"origem"}},
	}

	for _, item := range contrato {
		definition, ok := spec.Definitions[item.definition]
		if !ok {
			t.Errorf("OpenAPI spec missing %s", item.definition)
			continue
		}
		for _, field := range item.fields {
			if _, ok := definition.Properties[field]; !ok {
				t.Errorf("Ficha contract missing field %s.%s", item.definition, field)
			}
		}
	}
}

// TestParticipacaoBancoContract checks the running API publishes the contract
// the citizen app uses for the banco de currículos card: the status (whether the
// resume exists, what is missing for the minimum, when it was updated and
// whether recruiters can see it) and the request that shows or hides it.
func TestParticipacaoBancoContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 for the OpenAPI spec, got %d", resp.StatusCode)
	}

	var spec struct {
		Paths       map[string]map[string]json.RawMessage `json:"paths"`
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	path := spec.Paths["/api/v1/empregabilidade/curriculo/{cpf}/banco-curriculos"]
	for _, method := range []string{"get", "put"} {
		if _, ok := path[method]; !ok {
			t.Errorf("OpenAPI spec missing %s /api/v1/empregabilidade/curriculo/{cpf}/banco-curriculos", strings.ToUpper(method))
		}
	}

	contrato := []struct {
		definition string
		fields     []string
	}{
		{"empregabilidade.ParticipacaoBancoStatus", []string{
			"tem_curriculo", "curriculo_completo", "pendencias",
			"curriculo_atualizado_em", "disponivel", "disponivel_alterado_em",
			"origem_cadastro",
		}},
		{"empregabilidade.AtualizarParticipacaoBancoRequest", []string{"disponivel"}},
		// O 422 ao ativar o banco sem o currículo mínimo diz o que falta.
		{"empregabilidade.ParticipacaoBancoRecusadaResponse", []string{"error", "pendencias"}},
	}

	for _, item := range contrato {
		definition, ok := spec.Definitions[item.definition]
		if !ok {
			t.Errorf("OpenAPI spec missing %s", item.definition)
			continue
		}
		for _, field := range item.fields {
			if _, ok := definition.Properties[field]; !ok {
				t.Errorf("Participação contract missing field %s.%s", item.definition, field)
			}
		}
	}
}

// TestCandidaturasAtualizacoesRequiresAuthorization checks that marking the
// citizen's candidatura updates as seen stays closed without credentials: only
// the citizen marks their own updates.
func TestCandidaturasAtualizacoesRequiresAuthorization(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	req, err := http.NewRequest(http.MethodPut, baseURL+"/api/v1/empregabilidade/candidaturas/usuario/11111111111/visualizar", nil)
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		t.Errorf("Expected 401 or 403 without credentials, got %d", resp.StatusCode)
	}
}

// TestCandidaturasAtualizacoesContract checks the running API publishes what
// the citizen app uses for the "N atualizações" on the Minhas candidaturas
// card: the endpoint that marks the updates as seen. The count itself (from
// the candidatura history) comes in the listing by CPF, whose response is not
// a typed definition in the spec, and the last seen event stays internal.
func TestCandidaturasAtualizacoesContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 for the OpenAPI spec, got %d", resp.StatusCode)
	}

	var spec struct {
		Paths       map[string]map[string]json.RawMessage `json:"paths"`
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	const visualizar = "/api/v1/empregabilidade/candidaturas/usuario/{cpf}/visualizar"
	if _, ok := spec.Paths[visualizar]["put"]; !ok {
		t.Errorf("OpenAPI spec missing PUT %s", visualizar)
	}
}

// getBaseURL retrieves the base URL from environment variable
func getBaseURL(t *testing.T) string {
	baseURL := os.Getenv("TEST_BASE_URL")
	if baseURL == "" {
		t.Skip("TEST_BASE_URL not set, skipping E2E test")
	}
	return baseURL
}

// TestCandidatosFiltroAvancadoContract checks the running API publishes the
// advanced candidate filters, the same on the banco de currículos listing and
// on the candidates of a vaga, which the admin sends as query parameters. The
// age filter has only the fixed options of the vaga's age criterion
// (faixa_etaria: maiores_de_18 or jovem_aprendiz); the free minimum and
// maximum age were removed to avoid ageism.
func TestCandidatosFiltroAvancadoContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name string   `json:"name"`
				In   string   `json:"in"`
				Enum []string `json:"enum"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	filtros := []string{
		"genero", "faixa_etaria", "tempo_experiencia", "experiencia_carteira",
		"escolaridade", "id_idioma", "id_nivel_idioma", "bairro", "pcd",
	}
	for _, path := range []string{
		"/api/v1/empregabilidade/banco-curriculos",
		"/api/v1/empregabilidade/candidaturas",
	} {
		operation, ok := spec.Paths[path]["get"]
		if !ok {
			t.Errorf("OpenAPI spec missing GET %s", path)
			continue
		}
		publicados := map[string][]string{}
		for _, p := range operation.Parameters {
			if p.In == "query" {
				publicados[p.Name] = p.Enum
			}
		}
		for _, filtro := range filtros {
			if _, ok := publicados[filtro]; !ok {
				t.Errorf("GET %s missing query parameter %s", path, filtro)
			}
		}
		for _, removido := range []string{"idade_min", "idade_max"} {
			if _, ok := publicados[removido]; ok {
				t.Errorf("GET %s still publishes the free age parameter %s", path, removido)
			}
		}
		if faixas := strings.Join(publicados["faixa_etaria"], ","); faixas != "maiores_de_18,jovem_aprendiz" {
			t.Errorf("GET %s faixa_etaria options = %q, want maiores_de_18,jovem_aprendiz", path, faixas)
		}
	}
}

// TestRankingCandidatosRequiresAuthorization checks that the candidates of a
// vaga ordered by score (ranking) stay closed without credentials: the score
// details carry data from the candidate's resume.
func TestRankingCandidatosRequiresAuthorization(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/api/v1/empregabilidade/candidaturas?vagaId=00000000-0000-0000-0000-000000000000&ordenar=pontuacao")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		t.Errorf("Expected 401 or 403 without credentials, got %d", resp.StatusCode)
	}
}

// TestRankingCandidatosContract checks the running API publishes the ranking
// contract the admin uses on the candidates of a vaga: the ordenar parameter
// (recentes or pontuacao) and the score with its details on each candidatura.
func TestRankingCandidatosContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name string   `json:"name"`
				In   string   `json:"in"`
				Enum []string `json:"enum"`
			} `json:"parameters"`
		} `json:"paths"`
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	operation, ok := spec.Paths["/api/v1/empregabilidade/candidaturas"]["get"]
	if !ok {
		t.Fatal("OpenAPI spec missing GET /api/v1/empregabilidade/candidaturas")
	}
	var ordenar []string
	encontrado := false
	for _, p := range operation.Parameters {
		if p.In == "query" && p.Name == "ordenar" {
			ordenar, encontrado = p.Enum, true
		}
	}
	if !encontrado {
		t.Error("GET /api/v1/empregabilidade/candidaturas missing query parameter ordenar")
	} else if got := strings.Join(ordenar, ","); got != "recentes,pontuacao" {
		t.Errorf("ordenar options = %q, want recentes,pontuacao", got)
	}

	for _, item := range []struct {
		definition string
		fields     []string
	}{
		{"empregabilidade.Candidatura", []string{"pontuacao"}},
		{"empregabilidade.PontuacaoCandidato", []string{"total", "criterios"}},
		{"empregabilidade.CriterioPontuado", []string{"criterio", "pontos"}},
	} {
		definition, ok := spec.Definitions[item.definition]
		if !ok {
			t.Errorf("OpenAPI spec missing %s", item.definition)
			continue
		}
		for _, field := range item.fields {
			if _, ok := definition.Properties[field]; !ok {
				t.Errorf("Ranking contract missing field %s.%s", item.definition, field)
			}
		}
	}
}

// TestVagasRecomendadasRequiresAuthorization checks that the vagas recommended
// to the citizen stay closed without credentials: the list is computed from the
// citizen's resume, identified by the CPF in the token.
func TestVagasRecomendadasRequiresAuthorization(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	for _, path := range []string{
		"/api/v1/empregabilidade/vagas/recomendadas",
		"/api/v1/empregabilidade/vagas/recomendadas?excluir_vaga_id=00000000-0000-0000-0000-000000000000&limite=5",
	} {
		t.Run(path, func(t *testing.T) {
			resp, err := client.Get(baseURL + path)
			if err != nil {
				t.Fatalf("Request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
				t.Errorf("Expected 401 or 403 without credentials, got %d", resp.StatusCode)
			}
		})
	}
}

// TestVagasRecomendadasContract checks the running API publishes what the
// citizen app uses for the recommended vagas section on the vaga page: the
// endpoint with the vaga to leave out and the limit, each vaga with its
// compatibility, and the flag that asks the citizen to complete the resume.
func TestVagasRecomendadasContract(t *testing.T) {
	baseURL := getBaseURL(t)
	client := &http.Client{Timeout: 10 * time.Second}

	resp, err := client.Get(baseURL + "/docs/doc.json")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 for the OpenAPI spec, got %d", resp.StatusCode)
	}

	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name string `json:"name"`
				In   string `json:"in"`
			} `json:"parameters"`
		} `json:"paths"`
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatalf("Failed to decode OpenAPI spec: %v", err)
	}

	const recomendadas = "/api/v1/empregabilidade/vagas/recomendadas"
	operation, ok := spec.Paths[recomendadas]["get"]
	if !ok {
		t.Fatalf("OpenAPI spec missing GET %s", recomendadas)
	}
	publicados := map[string]bool{}
	for _, p := range operation.Parameters {
		if p.In == "query" {
			publicados[p.Name] = true
		}
	}
	for _, parametro := range []string{"excluir_vaga_id", "limite"} {
		if !publicados[parametro] {
			t.Errorf("GET %s missing query parameter %s", recomendadas, parametro)
		}
	}

	contrato := []struct {
		definition string
		fields     []string
	}{
		{"empregabilidade.VagasRecomendadasResponse", []string{"data", "curriculo_sem_habilidades"}},
		// O card da vaga usa os mesmos campos da listagem pública, mais a compatibilidade.
		{"empregabilidade.VagaRecomendada", []string{
			"id", "slug", "titulo", "contratante", "modelo_trabalho", "regime_contratacao",
			"bairro", "data_limite", "compatibilidade",
		}},
	}
	for _, item := range contrato {
		definition, ok := spec.Definitions[item.definition]
		if !ok {
			t.Errorf("OpenAPI spec missing %s", item.definition)
			continue
		}
		for _, field := range item.fields {
			if _, ok := definition.Properties[field]; !ok {
				t.Errorf("Vagas recomendadas contract missing field %s.%s", item.definition, field)
			}
		}
	}
}
