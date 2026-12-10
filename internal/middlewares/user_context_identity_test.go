package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-1115: a identidade só sai do Authorization. O X-Auth-Request-Token é um
// header que o cliente controla (a borda do go não o injeta nem o apaga) e
// nunca pode identificar, nem sobrepor o Authorization que a borda validou.

type identitySeen struct {
	reached bool
	cpf     string
	userID  string
	name    string
	email   string
	role    string
	roles   []string
}

// serveWithUserContext passa a requisição pelo ExtractUserContext e por um
// handler final que registra o que viu.
func serveWithUserContext(t *testing.T, mw gin.HandlerFunc, headers map[string]string) (*httptest.ResponseRecorder, *identitySeen) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	seen := &identitySeen{}

	r := gin.New()
	r.Use(mw)
	r.GET("/probe", func(c *gin.Context) {
		seen.reached = true
		seen.cpf = GetUserCPF(c)
		seen.userID = GetUserID(c)
		seen.name = GetUserName(c)
		seen.email = GetUserEmail(c)
		seen.role = GetUserRole(c)
		seen.roles = GetAllRoles(c)
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, seen
}

func citizenToken(t *testing.T, cpf, sub string, roles ...string) string {
	t.Helper()
	claims := map[string]interface{}{"preferred_username": cpf, "sub": sub, "name": "Nome " + sub, "email": sub + "@example.test"}
	if len(roles) > 0 {
		claims["resource_access"] = map[string]interface{}{"superapp": map[string]interface{}{"roles": roles}}
	}
	return createTestJWT(t, claims)
}

func TestExtractUserContext_IgnoresXAuthRequestToken(t *testing.T) {
	tokenA := citizenToken(t, "111.444.777-35", "user-a")
	forgedB := citizenToken(t, "529.982.247-25", "user-b", "go:admin")

	tests := []struct {
		name        string
		headers     map[string]string
		wantCPF     string
		wantUserID  string
		wantRole    string
		wantHeimdal []string // Authorization recebidos pelo Heimdall
	}{
		{
			name:        "só o X-Auth-Request-Token: anônimo",
			headers:     map[string]string{"X-Auth-Request-Token": forgedB},
			wantHeimdal: nil,
		},
		{
			name:        "só o X-Auth-Request-Token com Bearer: anônimo",
			headers:     map[string]string{"X-Auth-Request-Token": "Bearer " + forgedB},
			wantHeimdal: nil,
		},
		{
			name:        "Authorization de A e X-Auth-Request-Token de B: vale A",
			headers:     map[string]string{"Authorization": "Bearer " + tokenA, "X-Auth-Request-Token": "Bearer " + forgedB},
			wantCPF:     "11144477735",
			wantUserID:  "user-a",
			wantRole:    "USER",
			wantHeimdal: []string{"Bearer " + tokenA},
		},
		{
			name:        "Authorization de A e X-Auth-Request-Token vazio: vale A",
			headers:     map[string]string{"Authorization": "Bearer " + tokenA},
			wantCPF:     "11144477735",
			wantUserID:  "user-a",
			wantRole:    "USER",
			wantHeimdal: []string{"Bearer " + tokenA},
		},
	}

	for _, withHeimdall := range []bool{true, false} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("heimdall=%t/%s", withHeimdall, tt.name), func(t *testing.T) {
				var mu sync.Mutex
				var received []string
				heimdallURL := ""
				if withHeimdall {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						mu.Lock()
						received = append(received, r.Header.Get("Authorization"))
						mu.Unlock()
						_ = json.NewEncoder(w).Encode(HeimdallUserInfo{CPF: "11144477735", Roles: []string{}})
					}))
					defer srv.Close()
					heimdallURL = srv.URL
				}

				w, seen := serveWithUserContext(t, ExtractUserContext(heimdallURL), tt.headers)

				assert.Equal(t, http.StatusNoContent, w.Code)
				assert.True(t, seen.reached)
				assert.Equal(t, tt.wantCPF, seen.cpf)
				assert.Equal(t, tt.wantUserID, seen.userID)
				assert.Equal(t, tt.wantRole, seen.role, "o admin do token forjado não vale")
				if tt.wantCPF == "" {
					assert.Empty(t, seen.name)
					assert.Empty(t, seen.email)
					assert.Empty(t, seen.roles)
				}
				if withHeimdall {
					mu.Lock()
					defer mu.Unlock()
					assert.Equal(t, tt.wantHeimdal, received, "o Heimdall só recebe o Authorization")
				}
			})
		}
	}
}

// stubVerifier devolve claims fixas (diferentes do payload do token, para provar
// de onde a identidade vem) ou o erro configurado, e registra o que recebeu.
type stubVerifier struct {
	mu     sync.Mutex
	claims *JWTClaims
	err    error
	tokens []string
}

func (s *stubVerifier) Verify(_ context.Context, raw string) (*JWTClaims, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = append(s.tokens, raw)
	if s.err != nil {
		return nil, s.err
	}
	return s.claims, nil
}

func (s *stubVerifier) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tokens...)
}

func verifiedClaims() *JWTClaims {
	c := &JWTClaims{PreferredUsername: "111.444.777-35", Sub: "verified-sub", Name: "Verificado", Email: "v@example.test"}
	c.ResourceAccess = map[string]struct {
		Roles []string `json:"roles"`
	}{"superapp": {Roles: []string{"go:admin"}}}
	return c
}

func TestExtractUserContext_WithVerifier_UsesVerifiedClaims(t *testing.T) {
	verifier := &stubVerifier{claims: verifiedClaims()}
	// O payload do token diz outra pessoa: só valem as claims que o verificador devolveu.
	token := citizenToken(t, "529.982.247-25", "payload-sub")

	for _, prefix := range []string{"Bearer ", "bearer ", ""} {
		verifier.tokens = nil
		w, seen := serveWithUserContext(t, ExtractUserContext("", WithTokenVerifier(verifier)), map[string]string{"Authorization": prefix + token})

		assert.Equal(t, http.StatusNoContent, w.Code)
		assert.Equal(t, "11144477735", seen.cpf)
		assert.Equal(t, "verified-sub", seen.userID)
		assert.Equal(t, "Verificado", seen.name)
		assert.Equal(t, "v@example.test", seen.email)
		assert.Equal(t, "ADMIN", seen.role)
		assert.Equal(t, []string{token}, verifier.received(), "o verificador recebe só o JWT, sem o esquema")
	}
}

func TestExtractUserContext_WithVerifier_RejectsInvalidTokenFailClosed(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{"token inválido", fmt.Errorf("%w: assinatura", ErrInvalidToken), http.StatusUnauthorized, "Token de autenticação inválido ou expirado"},
		{"chaves indisponíveis", fmt.Errorf("%w: JWKS respondeu 500", ErrKeysUnavailable), http.StatusServiceUnavailable, "Serviço de autenticação indisponível"},
		{"erro inesperado do verificador", errors.New("boom"), http.StatusUnauthorized, "Token de autenticação inválido ou expirado"},
	}
	headers := []map[string]string{
		{"Authorization": "Bearer " + citizenToken(t, "529.982.247-25", "user-b")},
		{"Authorization": "Bearer "},
		{"Authorization": "Basic dXNlcjpwYXNz"},
		{"Authorization": "lixo"},
		// X-Auth-Request-Token forjado ao lado de um Authorization que não vale: nada passa.
		{"Authorization": "Bearer invalido", "X-Auth-Request-Token": "Bearer " + citizenToken(t, "529.982.247-25", "user-b")},
	}

	for _, tt := range tests {
		for i, h := range headers {
			t.Run(fmt.Sprintf("%s/cabecalhos-%d", tt.name, i), func(t *testing.T) {
				verifier := &stubVerifier{err: tt.err}

				w, seen := serveWithUserContext(t, ExtractUserContext("", WithTokenVerifier(verifier)), h)

				assert.Equal(t, tt.wantStatus, w.Code)
				assert.False(t, seen.reached, "a requisição não chega ao handler")
				var body map[string]string
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				assert.Equal(t, tt.wantError, body["error"])
				if tt.wantStatus == http.StatusUnauthorized {
					assert.Contains(t, w.Header().Get("WWW-Authenticate"), "Bearer")
				}
			})
		}
	}
}

func TestExtractUserContext_WithVerifier_NoAuthorizationStaysAnonymous(t *testing.T) {
	forgedB := citizenToken(t, "529.982.247-25", "user-b")

	for _, headers := range []map[string]string{
		{},
		{"X-Auth-Request-Token": forgedB},
		{"X-Auth-Request-Token": "Bearer " + forgedB},
	} {
		verifier := &stubVerifier{err: ErrInvalidToken}

		w, seen := serveWithUserContext(t, ExtractUserContext("", WithTokenVerifier(verifier)), headers)

		assert.Equal(t, http.StatusNoContent, w.Code, "sem Authorization a rota pública segue anônima")
		assert.True(t, seen.reached)
		assert.Empty(t, seen.cpf)
		assert.Empty(t, seen.role)
		assert.Empty(t, verifier.received(), "o header do cliente nunca vai ao verificador")
	}
}

func TestExtractUserContext_WithVerifier_HeimdallStillResolvesRoles(t *testing.T) {
	var mu sync.Mutex
	var received []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get("Authorization"))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(HeimdallUserInfo{Roles: []string{"go:cursos:editor"}, Groups: []string{"go:orgao:7"}})
	}))
	defer srv.Close()
	verifier := &stubVerifier{claims: verifiedClaims()}
	token := citizenToken(t, "111.444.777-35", "user-a")

	w, seen := serveWithUserContext(t, ExtractUserContext(srv.URL, WithTokenVerifier(verifier)), map[string]string{"Authorization": "Bearer " + token})

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, "11144477735", seen.cpf)
	assert.Equal(t, []string{"go:cursos:editor"}, seen.roles)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"Bearer " + token}, received)
}

func TestExtractUserContext_WithoutVerifier_KeepsDecodingAuthorizationOnly(t *testing.T) {
	// Sem verificador configurado (padrão), o Authorization segue sendo só decodificado:
	// quem o validou foi a borda. Token que não é JWT segue anônimo, sem 401.
	w, seen := serveWithUserContext(t, ExtractUserContext(""), map[string]string{"Authorization": "Bearer nao-e-jwt"})

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.True(t, seen.reached)
	assert.Empty(t, seen.cpf)
}
