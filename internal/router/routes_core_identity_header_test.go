package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	empHandlers "github.com/prefeitura-rio/app-go-api/internal/handlers/v1/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	empModels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	"github.com/prefeitura-rio/app-go-api/internal/services"
	empServices "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

// DEV-1115: o header X-Auth-Request-Token é controlado pelo cliente e a borda
// do go não o injeta nem o apaga. A identidade (CPF) só pode sair do
// Authorization, o que a borda validou. Estes testes montam o roteador real
// (ExtractUserContext + registerCoreRoutes + InscricaoHandler) com um Heimdall
// falso que só reconhece o token do cidadão A, como o real recusa um JWT sem
// assinatura válida, e um dublê do serviço que registra o CPF que chegaria à
// leitura ou à gravação. Valem com o RBAC ligado e desligado.

const (
	identityCPFA = "11144477735" // cidadão autenticado (A)
	identityCPFB = "52998224725" // vítima (B)
)

// identitySvcStub atende o handler real e registra os CPFs lidos e gravados.
// Qualquer outro método entra em pânico (interface embutida nula).
type identitySvcStub struct {
	services.InscricaoServiceInterface
	mu        sync.Mutex
	reads     []string
	creates   []string
	schedules []string
}

func (s *identitySvcStub) ListByCPF(_ context.Context, cpf string, _ map[string]interface{}, _, _ int) ([]*models.Inscricao, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, cpf)
	return []*models.Inscricao{}, 0, nil
}

func (s *identitySvcStub) EnrichMultipleWithPersonalInfo(_ context.Context, _ []*models.Inscricao) {
}

func (s *identitySvcStub) Create(_ context.Context, inscricao *models.Inscricao) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creates = append(s.creates, inscricao.CPF)
	return nil
}

func (s *identitySvcStub) ChangeSchedule(_ context.Context, _ uuid.UUID, userCPF string, _ *models.ScheduleChangeRequest) (*models.Inscricao, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.schedules = append(s.schedules, userCPF)
	return &models.Inscricao{}, nil
}

func (s *identitySvcStub) snapshot() (reads, creates, schedules []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reads...), append([]string(nil), s.creates...), append([]string(nil), s.schedules...)
}

// heimdallOnlyFor devolve um Heimdall falso que reconhece só o Bearer aceito e
// recusa os demais com 401. Registra os Authorization que recebeu.
type heimdallOnlyFor struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newHeimdallOnlyFor(t *testing.T, acceptedBearer string) *heimdallOnlyFor {
	t.Helper()
	h := &heimdallOnlyFor{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		h.mu.Lock()
		h.seen = append(h.seen, auth)
		h.mu.Unlock()
		if auth != "Bearer "+acceptedBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 1, "cpf": identityCPFA, "roles": []string{}, "groups": []string{}})
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *heimdallOnlyFor) authorizations() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.seen...)
}

func newIdentityRouter(rbacEnabled bool, heimdallURL string, svc *identitySvcStub) *gin.Engine {
	gin.SetMode(gin.TestMode)

	app := createMockApplicationContainer()
	app.InscricaoHandler = v1.NewInscricaoHandler(svc, nil, nil)

	router := gin.New()
	apiV1 := router.Group("/api/v1", middlewares.ExtractUserContext(heimdallURL))
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)
	return router
}

// identityHeaders são os headers que o chamador manda; vazio = não manda.
type identityHeaders struct {
	authorization     string
	xAuthRequestToken string
}

func doIdentityRequest(router *gin.Engine, method, path, body string, h identityHeaders) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.authorization != "" {
		req.Header.Set("Authorization", h.authorization)
	}
	if h.xAuthRequestToken != "" {
		req.Header.Set("X-Auth-Request-Token", h.xAuthRequestToken)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// A autentica com o Authorization; o X-Auth-Request-Token forjado carrega o CPF
// de B (JWT sem assinatura). Nenhuma rota de dono pode agir como B.
func TestRegisterCoreRoutes_IdentityHeader_ForgedXAuthRequestTokenDoesNotOverrideAuthorization(t *testing.T) {
	tokenA := unsignedJWT(t, identityCPFA, nil)
	forgedB := unsignedJWT(t, identityCPFB, nil)
	enrollmentID := uuid.New().String()
	scheduleBody := `{"schedule_id":"` + uuid.New().String() + `"}`

	for _, mode := range rbacModes() {
		t.Run(mode.name, func(t *testing.T) {
			heimdall := newHeimdallOnlyFor(t, tokenA)
			svc := &identitySvcStub{}
			router := newIdentityRouter(mode.enabled, heimdall.URL, svc)
			hdr := identityHeaders{authorization: "Bearer " + tokenA, xAuthRequestToken: "Bearer " + forgedB}

			// Leitura do CPF de B: 403, sem chegar ao serviço.
			w := doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFB, "", hdr)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			reads, creates, schedules := svc.snapshot()
			assert.Empty(t, reads, "o CPF de B não pode ser lido")

			// O CPF de A, o dono do Authorization, continua legível.
			w = doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFA, "", hdr)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			reads, _, _ = svc.snapshot()
			assert.Equal(t, []string{identityCPFA}, reads)

			// Inscrição: grava no CPF de A, nunca no de B.
			w = doIdentityRequest(router, http.MethodPost, "/api/v1/courses/1/enrollments", `{}`, hdr)
			assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			_, creates, _ = svc.snapshot()
			assert.Equal(t, []string{identityCPFA}, creates, "a inscrição é do dono do Authorization")

			// Troca de turma: o serviço recebe o CPF de A.
			w = doIdentityRequest(router, http.MethodPut, "/api/v1/enrollments/"+enrollmentID+"/schedule", scheduleBody, hdr)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			_, _, schedules = svc.snapshot()
			assert.Equal(t, []string{identityCPFA}, schedules)

			// O token forjado nunca chega ao Heimdall.
			for _, auth := range heimdall.authorizations() {
				assert.Equal(t, "Bearer "+tokenA, auth, "só o Authorization vai ao Heimdall")
			}
		})
	}
}

// Só o X-Auth-Request-Token, sem Authorization: o chamador é anônimo. Nenhuma
// rota de dono lê nem grava.
func TestRegisterCoreRoutes_IdentityHeader_XAuthRequestTokenAloneIsAnonymous(t *testing.T) {
	forgedB := unsignedJWT(t, identityCPFB, nil)
	enrollmentID := uuid.New().String()
	scheduleBody := `{"schedule_id":"` + uuid.New().String() + `"}`

	for _, mode := range rbacModes() {
		for _, form := range []struct{ name, value string }{{"JWT cru", forgedB}, {"com Bearer", "Bearer " + forgedB}} {
			value := form.value
			t.Run(mode.name+"/"+form.name, func(t *testing.T) {
				heimdall := newHeimdallOnlyFor(t, unsignedJWT(t, identityCPFA, nil))
				svc := &identitySvcStub{}
				router := newIdentityRouter(mode.enabled, heimdall.URL, svc)
				hdr := identityHeaders{xAuthRequestToken: value}

				w := doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFB, "", hdr)
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

				w = doIdentityRequest(router, http.MethodPost, "/api/v1/courses/1/enrollments", `{}`, hdr)
				assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())

				w = doIdentityRequest(router, http.MethodPut, "/api/v1/enrollments/"+enrollmentID+"/schedule", scheduleBody, hdr)
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

				reads, creates, schedules := svc.snapshot()
				assert.Empty(t, reads)
				assert.Empty(t, creates)
				assert.Empty(t, schedules)
				assert.Empty(t, heimdall.authorizations(), "sem Authorization, o Heimdall nem é consultado")
			})
		}
	}
}

// Só o Authorization de A: o CPF de A é legível e o de B, não.
func TestRegisterCoreRoutes_IdentityHeader_AuthorizationAlone(t *testing.T) {
	tokenA := unsignedJWT(t, identityCPFA, nil)

	for _, mode := range rbacModes() {
		t.Run(mode.name, func(t *testing.T) {
			heimdall := newHeimdallOnlyFor(t, tokenA)
			svc := &identitySvcStub{}
			router := newIdentityRouter(mode.enabled, heimdall.URL, svc)
			hdr := identityHeaders{authorization: "Bearer " + tokenA}

			w := doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFA, "", hdr)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

			w = doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFB, "", hdr)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

			reads, _, _ := svc.snapshot()
			assert.Equal(t, []string{identityCPFA}, reads)
		})
	}
}

// candidaturaIdentityRepo registra os CPFs que as rotas de dono das candidaturas
// leriam e marcariam como vistos.
type candidaturaIdentityRepo struct {
	*candidaturaRepoStub
	mu     sync.Mutex
	listed []string
	seen   []string
}

func (r *candidaturaIdentityRepo) List(ctx context.Context, filter empModels.CandidaturaFilter, page, pageSize int) ([]*empModels.Candidatura, int, error) {
	r.mu.Lock()
	r.listed = append(r.listed, filter.CPF)
	r.mu.Unlock()
	return r.candidaturaRepoStub.List(ctx, filter, page, pageSize)
}

func (r *candidaturaIdentityRepo) MarcarAtualizacoesComoVistas(ctx context.Context, cpf string) error {
	r.mu.Lock()
	r.seen = append(r.seen, cpf)
	r.mu.Unlock()
	return r.candidaturaRepoStub.MarcarAtualizacoesComoVistas(ctx, cpf)
}

func (r *candidaturaIdentityRepo) snapshot() (listed, seen []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.listed...), append([]string(nil), r.seen...)
}

// As rotas de dono da empregabilidade seguem a mesma regra: o X-Auth-Request-Token
// forjado não faz o chamador ler nem mexer nas candidaturas de outro CPF.
func TestRegisterEmpregabilidadeRoutes_IdentityHeader_CandidaturasOwnerRoutes(t *testing.T) {
	tokenA := unsignedJWT(t, identityCPFA, nil)
	forgedB := unsignedJWT(t, identityCPFB, nil)
	const base = "/api/v1/empregabilidade/candidaturas/usuario/"

	newRouter := func(rbac bool, heimdallURL string, repo *candidaturaIdentityRepo) *gin.Engine {
		app := createMockAppContainer()
		app.EmpCandidaturaHandler = empHandlers.NewCandidaturaHandler(
			empServices.NewCandidaturaService(repo, candidaturaVagaRepoStub{repo: repo.candidaturaRepoStub}, nil, nil, nil, nil),
		)
		router := gin.New()
		apiV1 := router.Group("/api/v1", middlewares.ExtractUserContext(heimdallURL))
		cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbac}}
		registerEmpregabilidadeRoutes(apiV1, router.Group("/api/public"), app, cfg)
		return router
	}

	for _, mode := range rbacModes() {
		t.Run(mode.name+"/Authorization de A com X-Auth-Request-Token forjado de B", func(t *testing.T) {
			heimdall := newHeimdallOnlyFor(t, tokenA)
			repo := &candidaturaIdentityRepo{candidaturaRepoStub: &candidaturaRepoStub{}}
			router := newRouter(mode.enabled, heimdall.URL, repo)
			hdr := identityHeaders{authorization: "Bearer " + tokenA, xAuthRequestToken: "Bearer " + forgedB}

			w := doIdentityRequest(router, http.MethodGet, base+identityCPFB, "", hdr)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			w = doIdentityRequest(router, http.MethodPut, base+identityCPFB+"/visualizar", "", hdr)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			listed, seen := repo.snapshot()
			assert.Empty(t, listed, "as candidaturas de B não podem ser lidas")
			assert.Empty(t, seen, "as atualizações de B não podem ser marcadas como vistas")

			w = doIdentityRequest(router, http.MethodGet, base+identityCPFA, "", hdr)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			w = doIdentityRequest(router, http.MethodPut, base+identityCPFA+"/visualizar", "", hdr)
			assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
			listed, seen = repo.snapshot()
			assert.Equal(t, []string{identityCPFA}, listed)
			assert.Equal(t, []string{identityCPFA}, seen)
		})

		t.Run(mode.name+"/só o X-Auth-Request-Token forjado de B", func(t *testing.T) {
			heimdall := newHeimdallOnlyFor(t, tokenA)
			repo := &candidaturaIdentityRepo{candidaturaRepoStub: &candidaturaRepoStub{}}
			router := newRouter(mode.enabled, heimdall.URL, repo)
			hdr := identityHeaders{xAuthRequestToken: "Bearer " + forgedB}

			w := doIdentityRequest(router, http.MethodGet, base+identityCPFB, "", hdr)
			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
			w = doIdentityRequest(router, http.MethodPut, base+identityCPFB+"/visualizar", "", hdr)
			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
			listed, seen := repo.snapshot()
			assert.Empty(t, listed)
			assert.Empty(t, seen)
		})
	}
}
