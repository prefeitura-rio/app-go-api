package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/services"
)

// GET /api/v1/enrollments/user/:cpf lista as inscrições de um CPF (com os dados
// pessoais do snapshot do cidadão). Só admin total e go:cursos:casa_civil leem o
// CPF de outra pessoa; os demais só leem o CPF do próprio token. Token sem CPF
// (sem preferred_username) falha fechado: 403, sem leitura (DEV-1108). A
// checagem é do handler e vale com RBAC_ENABLED ligado ou desligado.

const (
	userEnrollmentsOwnerCPF          = "11144477735"
	userEnrollmentsOwnerCPFFormatted = "111.444.777-35"
	userEnrollmentsOtherCPF          = "52998224725"
	userEnrollmentsOtherCPFFormatted = "529.982.247-25"
)

// userEnrollmentsSvcStub atende o handler real e registra os CPFs que chegariam
// ao banco. Qualquer outro método entra em pânico (interface embutida nula).
type userEnrollmentsSvcStub struct {
	services.InscricaoServiceInterface
	mu   sync.Mutex
	cpfs []string
}

func (s *userEnrollmentsSvcStub) ListByCPF(_ context.Context, cpf string, _ map[string]interface{}, _, _ int) ([]*models.Inscricao, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cpfs = append(s.cpfs, cpf)
	return []*models.Inscricao{}, 0, nil
}

func (s *userEnrollmentsSvcStub) EnrichMultipleWithPersonalInfo(_ context.Context, _ []*models.Inscricao) {
}

func (s *userEnrollmentsSvcStub) read() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cpfs...)
}

// unsignedJWT monta um JWT sem assinatura (o Istio já validou o token; a API só
// decodifica o payload). Um preferred_username vazio fica fora do payload, como
// num token sem esse claim.
func unsignedJWT(t *testing.T, preferredUsername string, roles []string) string {
	t.Helper()
	claims := map[string]interface{}{"sub": "user-1"}
	if preferredUsername != "" {
		claims["preferred_username"] = preferredUsername
	}
	if roles != nil {
		claims["resource_access"] = map[string]interface{}{"superapp": map[string]interface{}{"roles": roles}}
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("payload do JWT: %v", err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"none"}`)) + "." + enc.EncodeToString(payload) + ".sig"
}

// getUserEnrollments monta o roteador real (ExtractUserContext + registerCoreRoutes)
// e faz o GET com o token dado (vazio = sem header de autenticação).
func getUserEnrollments(t *testing.T, rbacEnabled bool, token, path string, svc *userEnrollmentsSvcStub) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	app := createMockApplicationContainer()
	app.InscricaoHandler = v1.NewInscricaoHandler(svc, nil, nil)

	router := gin.New()
	apiV1 := router.Group("/api/v1", middlewares.ExtractUserContext(""))
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func rbacModes() []struct {
	name    string
	enabled bool
} {
	return []struct {
		name    string
		enabled bool
	}{{"RBAC ligado", true}, {"RBAC desligado", false}}
}

func TestRegisterCoreRoutes_EnrollmentsByUser_DeniesWithoutReading(t *testing.T) {
	tests := []struct {
		name     string
		username string
		roles    []string
		path     string
	}{
		{"token sem CPF e sem role, CPF alheio", "", nil, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"token sem CPF, CPF alheio formatado", "", nil, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPFFormatted},
		{"token sem CPF e com role de outro módulo", "", []string{"go:empregabilidade:admin"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"token sem CPF e com role de editor de cursos", "", []string{"go:cursos:editor"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"cidadão lendo CPF de outro cidadão", userEnrollmentsOwnerCPF, nil, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"cidadão com CPF formatado no token lendo CPF alheio", userEnrollmentsOwnerCPFFormatted, nil, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"cidadão lendo CPF alheio formatado", userEnrollmentsOwnerCPF, nil, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPFFormatted},
		{"editor de cursos com CPF lendo CPF alheio", userEnrollmentsOwnerCPF, []string{"go:cursos:editor"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF},
		{"cidadão com caractere extra no CPF do caminho", userEnrollmentsOwnerCPF, nil, "/api/v1/enrollments/user/" + userEnrollmentsOwnerCPF + "x"},
	}

	for _, mode := range rbacModes() {
		for _, tt := range tests {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				svc := &userEnrollmentsSvcStub{}

				w := getUserEnrollments(t, mode.enabled, unsignedJWT(t, tt.username, tt.roles), tt.path, svc)

				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Empty(t, svc.read(), "chamador barrado não pode chegar à leitura das inscrições")
			})
		}
	}
}

func TestRegisterCoreRoutes_EnrollmentsByUser_DeniesRequestWithoutToken(t *testing.T) {
	for _, mode := range rbacModes() {
		t.Run(mode.name, func(t *testing.T) {
			svc := &userEnrollmentsSvcStub{}

			w := getUserEnrollments(t, mode.enabled, "", "/api/v1/enrollments/user/"+userEnrollmentsOtherCPF, svc)

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Empty(t, svc.read())
		})
	}
}

func TestRegisterCoreRoutes_EnrollmentsByUser_AllowsOwnerAndStaff(t *testing.T) {
	tests := []struct {
		name     string
		username string
		roles    []string
		path     string
		wantCPF  string
	}{
		{"cidadão lendo o próprio CPF", userEnrollmentsOwnerCPF, nil, "/api/v1/enrollments/user/" + userEnrollmentsOwnerCPF, userEnrollmentsOwnerCPF},
		{"cidadão lendo o próprio CPF formatado", userEnrollmentsOwnerCPF, nil, "/api/v1/enrollments/user/" + userEnrollmentsOwnerCPFFormatted, userEnrollmentsOwnerCPF},
		{"cidadão com CPF formatado no token", userEnrollmentsOwnerCPFFormatted, nil, "/api/v1/enrollments/user/" + userEnrollmentsOwnerCPF, userEnrollmentsOwnerCPF},
		{"editor de cursos lendo o próprio CPF", userEnrollmentsOwnerCPF, []string{"go:cursos:editor"}, "/api/v1/enrollments/user/" + userEnrollmentsOwnerCPF, userEnrollmentsOwnerCPF},
		{"admin total sem CPF no token", "", []string{"go:admin"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF, userEnrollmentsOtherCPF},
		{"admin total com CPF próprio, CPF alheio", userEnrollmentsOwnerCPF, []string{"go:admin"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF, userEnrollmentsOtherCPF},
		{"casa civil sem CPF no token", "", []string{"go:cursos:casa_civil"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF, userEnrollmentsOtherCPF},
		{"casa civil com CPF próprio, CPF alheio", userEnrollmentsOwnerCPF, []string{"go:cursos:casa_civil"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPF, userEnrollmentsOtherCPF},
		{"casa civil, CPF alheio formatado", userEnrollmentsOwnerCPF, []string{"go:cursos:casa_civil"}, "/api/v1/enrollments/user/" + userEnrollmentsOtherCPFFormatted, userEnrollmentsOtherCPF},
	}

	for _, mode := range rbacModes() {
		for _, tt := range tests {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				svc := &userEnrollmentsSvcStub{}

				w := getUserEnrollments(t, mode.enabled, unsignedJWT(t, tt.username, tt.roles), tt.path, svc)

				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, []string{tt.wantCPF}, svc.read(), "a leitura usa o CPF só com dígitos")
			})
		}
	}
}
