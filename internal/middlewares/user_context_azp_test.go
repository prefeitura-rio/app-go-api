package middlewares

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-1148: com o verificador real (JWKS), um token válido emitido para outro
// client do realm não identifica ninguém: 401 antes do handler e antes do Heimdall.

func TestExtractUserContext_WithJWKSVerifier_AuthorizedPartyGate(t *testing.T) {
	keyA, _, _ := testKeys(t)

	tests := []struct {
		name       string
		azp        interface{}
		hasAZP     bool
		opts       []JWKSOption
		wantStatus int
	}{
		{"superapp (padrão)", "superapp", true, nil, http.StatusNoContent},
		{"client da lista configurada", "portal-interno", true, []JWKSOption{WithAuthorizedParties("superapp", "portal-interno")}, http.StatusNoContent},
		{"pequenos-cariocas", "pequenos-cariocas", true, nil, http.StatusUnauthorized},
		{"compstat", "compstat", true, nil, http.StatusUnauthorized},
		{"1746-sf", "1746-sf", true, nil, http.StatusUnauthorized},
		{"app-eai", "app-eai", true, nil, http.StatusUnauthorized},
		{"azp ausente", nil, false, nil, http.StatusUnauthorized},
		{"azp vazio", "", true, nil, http.StatusUnauthorized},
		{"lista configurada vazia não desliga a checagem", "compstat", true, []JWKSOption{WithAuthorizedParties()}, http.StatusUnauthorized},
		{"lista configurada em branco não desliga a checagem", "compstat", true, []JWKSOption{WithAuthorizedParties("", " ")}, http.StatusUnauthorized},
		{"client fora da lista configurada", "compstat", true, []JWKSOption{WithAuthorizedParties("superapp", "portal-interno")}, http.StatusUnauthorized},
	}

	for _, withHeimdall := range []bool{true, false} {
		for _, tt := range tests {
			name := tt.name
			if withHeimdall {
				name = "heimdall/" + name
			} else {
				name = "jwt/" + name
			}
			t.Run(name, func(t *testing.T) {
				clock := newClock()
				srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
				verifier := newTestVerifier(t, srv, clock, tt.opts...)
				claims := baseClaims(clock.Now())
				if tt.hasAZP {
					claims["azp"] = tt.azp
				} else {
					delete(claims, "azp")
				}
				claims["resource_access"] = map[string]interface{}{"superapp": map[string]interface{}{"roles": []string{"go:admin"}}}
				token := signRS(t, keyA, "kid-a", jose.RS256, claims, nil)

				var mu sync.Mutex
				var heimdallCalls int
				heimdallURL := ""
				if withHeimdall {
					h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						mu.Lock()
						heimdallCalls++
						mu.Unlock()
						_ = json.NewEncoder(w).Encode(HeimdallUserInfo{CPF: "11144477735", Roles: []string{"go:cursos:editor"}})
					}))
					defer h.Close()
					heimdallURL = h.URL
				}

				w, seen := serveWithUserContext(t, ExtractUserContext(heimdallURL, WithTokenVerifier(verifier)), map[string]string{"Authorization": "Bearer " + token})

				require.Equal(t, tt.wantStatus, w.Code, w.Body.String())
				mu.Lock()
				defer mu.Unlock()
				if tt.wantStatus == http.StatusUnauthorized {
					var body map[string]string
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
					assert.Equal(t, "Token de autenticação inválido ou expirado", body["error"])
					assert.Contains(t, w.Header().Get("WWW-Authenticate"), "invalid_token")
					assert.False(t, seen.reached, "a requisição não chega ao handler")
					assert.Empty(t, seen.cpf, "a identidade do token de outro client nunca entra no contexto")
					assert.Empty(t, seen.role)
					assert.Zero(t, heimdallCalls, "o Heimdall não recebe o token de outro client")
					return
				}
				assert.True(t, seen.reached)
				assert.Equal(t, "11144477735", seen.cpf)
				if withHeimdall {
					assert.Equal(t, 1, heimdallCalls)
				}
			})
		}
	}
}
