package empregabilidade_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
)

// recordingTermosUsoRepo guarda os CPFs que chegaram ao AcceptTerms, para provar
// o que foi (ou não foi) gravado.
type recordingTermosUsoRepo struct {
	entity      *empmodels.TermosUso
	acceptCalls []string
}

func (m *recordingTermosUsoRepo) GetByCPF(_ context.Context, _ string) (*empmodels.TermosUso, error) {
	return m.entity, nil
}

func (m *recordingTermosUsoRepo) Upsert(_ context.Context, _ *empmodels.TermosUso) error {
	return nil
}

func (m *recordingTermosUsoRepo) AcceptTerms(_ context.Context, cpf string) error {
	m.acceptCalls = append(m.acceptCalls, cpf)
	return nil
}

// CPFs sintéticos.
const (
	cpfDonoTermos   = "11111111111"
	cpfOutroTermos  = "22222222222"
	cpfOutroMascara = "222.222.222-22"
)

// O aceite dos termos é o consentimento do cidadão: nem o admin grava o de outra pessoa.
func TestTermosUsoHandler_AcceptTerms_AdminNaoAceitaPorOutroCPF(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		path string
	}{
		{"cpf do caminho só com dígitos", "/termos/" + cpfOutroTermos + "/accept"},
		{"cpf do caminho com máscara", "/termos/" + cpfOutroMascara + "/accept"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingTermosUsoRepo{}
			r := setupTermosUsoRouter(repo, cpfDonoTermos, true)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, tt.path, nil))

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Empty(t, repo.acceptCalls, "o admin não pode gravar o aceite de outro CPF")
		})
	}
}

func TestTermosUsoHandler_AcceptTerms_UsuarioComumNaoAceitaPorOutroCPF(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &recordingTermosUsoRepo{}
	r := setupTermosUsoRouter(repo, cpfDonoTermos, false)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/termos/"+cpfOutroTermos+"/accept", nil))

	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Empty(t, repo.acceptCalls)
}

// Dono do CPF: com ou sem máscara no caminho (e no token), o aceite é gravado só com dígitos.
func TestTermosUsoHandler_AcceptTerms_DonoGravaSoDigitos(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		tokenCPF string
		isAdmin  bool
		path     string
	}{
		{"dono, caminho sem máscara", cpfDonoTermos, false, "/termos/11111111111/accept"},
		{"dono, caminho com máscara", cpfDonoTermos, false, "/termos/111.111.111-11/accept"},
		{"dono com máscara no token, caminho sem máscara", "111.111.111-11", false, "/termos/11111111111/accept"},
		{"admin aceitando o próprio CPF, caminho com máscara", cpfDonoTermos, true, "/termos/111.111.111-11/accept"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingTermosUsoRepo{}
			r := setupTermosUsoRouter(repo, tt.tokenCPF, tt.isAdmin)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, tt.path, nil))

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, []string{cpfDonoTermos}, repo.acceptCalls)
		})
	}
}

func TestTermosUsoHandler_AcceptTerms_SemCPFNoTokenDa401(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name    string
		isAdmin bool
	}{
		{"usuário sem CPF", false},
		{"admin sem CPF", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingTermosUsoRepo{}
			r := setupTermosUsoRouter(repo, "", tt.isAdmin)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/termos/"+cpfOutroTermos+"/accept", nil))

			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
			assert.Empty(t, repo.acceptCalls)
		})
	}
}

// As leituras continuam liberadas para o admin.
func TestTermosUsoHandler_Leituras_AdminLeOutroCPF(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		path string
	}{
		{"has accepted", "/termos/" + cpfOutroTermos},
		{"details", "/termos/" + cpfOutroTermos + "/details"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingTermosUsoRepo{entity: &empmodels.TermosUso{CPF: cpfOutroTermos}}
			r := setupTermosUsoRouter(repo, cpfDonoTermos, true)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))

			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
		})
	}
}
