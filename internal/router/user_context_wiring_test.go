package router

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
)

// DEV-1115: AUTH_JWT_ISSUER liga a validação do JWT (assinatura, emissor e
// validade) no ExtractUserContext do roteador; sem ele, o comportamento anterior
// (só decodifica o Authorization) continua.

const wiringIssuer = "https://auth.example.test/auth/realms/cidadao"

func wiringJWKS(t *testing.T, key *rsa.PrivateKey, kid string) *httptest.Server {
	t.Helper()
	body, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: kid, Algorithm: "RS256", Use: "sig"}}})
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// wiringSignedToken assina um token emitido para o client do Superapp (azp = superapp).
func wiringSignedToken(t *testing.T, key *rsa.PrivateKey, kid, issuer, cpf string, expiry time.Time) string {
	t.Helper()
	return wiringSignedTokenFor(t, key, kid, issuer, cpf, "superapp", expiry)
}

// wiringSignedTokenFor assina um token emitido para o client azp; azp vazio deixa a claim de fora.
func wiringSignedTokenFor(t *testing.T, key *rsa.PrivateKey, kid, issuer, cpf, azp string, expiry time.Time) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: kid}}, (&jose.SignerOptions{}).WithType("JWT"))
	require.NoError(t, err)
	claims := map[string]interface{}{
		"iss": issuer, "sub": "user-a", "preferred_username": cpf, "exp": expiry.Unix(),
	}
	if azp != "" {
		claims["azp"] = azp
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(t, err)
	return raw
}

func serveUserContext(t *testing.T, mw gin.HandlerFunc, authorization string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var cpf string
	r := gin.New()
	r.Use(mw)
	r.GET("/probe", func(c *gin.Context) {
		cpf = middlewares.GetUserCPF(c)
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, cpf
}

func TestUserContextMiddleware_WithoutIssuerOnlyDecodes(t *testing.T) {
	mw, err := userContextMiddleware(&config.AppConfig{})
	require.NoError(t, err)

	// Token sem assinatura válida: a borda é quem valida, a API só decodifica.
	w, cpf := serveUserContext(t, mw, "Bearer "+unsignedJWT(t, identityCPFA, nil))

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, identityCPFA, cpf)
}

func TestUserContextMiddleware_WithIssuerVerifiesToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	evil, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := wiringJWKS(t, key, "kid-1")
	mw, err := userContextMiddleware(&config.AppConfig{Auth: config.AuthSettings{JWTIssuer: wiringIssuer, JWKSURL: jwks.URL}})
	require.NoError(t, err)
	future := time.Now().Add(10 * time.Minute)

	t.Run("token válido identifica", func(t *testing.T) {
		w, cpf := serveUserContext(t, mw, "Bearer "+wiringSignedToken(t, key, "kid-1", wiringIssuer, identityCPFA, future))
		assert.Equal(t, http.StatusNoContent, w.Code)
		assert.Equal(t, identityCPFA, cpf)
	})

	rejected := map[string]string{
		"JWT sem assinatura válida":       "Bearer " + unsignedJWT(t, identityCPFB, nil),
		"assinado por outra chave":        "Bearer " + wiringSignedToken(t, evil, "kid-1", wiringIssuer, identityCPFB, future),
		"emissor diferente":               "Bearer " + wiringSignedToken(t, key, "kid-1", "https://evil.example.test", identityCPFB, future),
		"expirado":                        "Bearer " + wiringSignedToken(t, key, "kid-1", wiringIssuer, identityCPFB, time.Now().Add(-time.Hour)),
		"emitido para outro client (azp)": "Bearer " + wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFB, "compstat", future),
		"sem azp":                         "Bearer " + wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFB, "", future),
		"não é JWT":                       "Bearer lixo",
		"esquema que não é Bearer":        "Basic dXNlcjpwYXNz",
		"Authorization sem token algum":   "Bearer ",
	}
	for name, header := range rejected {
		t.Run(name, func(t *testing.T) {
			w, cpf := serveUserContext(t, mw, header)
			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
			assert.Empty(t, cpf)
		})
	}
}

func TestUserContextMiddleware_InvalidConfigFailsAtStartup(t *testing.T) {
	for name, auth := range map[string]config.AuthSettings{
		"emissor sem esquema": {JWTIssuer: "auth.example.test/realms/x"},
		"JWKS inválido":       {JWTIssuer: wiringIssuer, JWKSURL: "file:///etc/passwd"},
	} {
		t.Run(name, func(t *testing.T) {
			mw, err := userContextMiddleware(&config.AppConfig{Auth: auth})
			assert.Error(t, err)
			assert.Nil(t, mw)
		})
	}
}

// DEV-1148: AUTH_JWT_AUTHORIZED_PARTIES define os clients (azp) aceitos; o padrão é o
// superapp e lista vazia ou em branco nunca desliga a checagem.
func TestUserContextMiddleware_AuthorizedParties(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := wiringJWKS(t, key, "kid-1")
	future := time.Now().Add(10 * time.Minute)

	tests := []struct {
		name    string
		parties []string
		azp     string
		want    int
	}{
		{"padrão aceita o superapp", nil, "superapp", http.StatusNoContent},
		{"padrão recusa pequenos-cariocas", nil, "pequenos-cariocas", http.StatusUnauthorized},
		{"padrão recusa compstat", nil, "compstat", http.StatusUnauthorized},
		{"padrão recusa 1746-sf", nil, "1746-sf", http.StatusUnauthorized},
		{"padrão recusa app-eai", nil, "app-eai", http.StatusUnauthorized},
		{"padrão recusa token sem azp", nil, "", http.StatusUnauthorized},
		{"lista vazia não desliga a checagem", []string{}, "compstat", http.StatusUnauthorized},
		{"lista em branco não desliga a checagem", []string{"", "  "}, "compstat", http.StatusUnauthorized},
		{"lista em branco mantém o superapp", []string{"", "  "}, "superapp", http.StatusNoContent},
		{"lista configurada aceita o client dela", []string{"superapp", "portal-interno"}, "portal-interno", http.StatusNoContent},
		{"lista configurada recusa outro client", []string{"superapp", "portal-interno"}, "compstat", http.StatusUnauthorized},
		{"lista configurada sem o superapp recusa o superapp", []string{"portal-interno"}, "superapp", http.StatusUnauthorized},
		{"lista configurada recusa token sem azp", []string{"superapp", "portal-interno"}, "", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mw, err := userContextMiddleware(&config.AppConfig{Auth: config.AuthSettings{JWTIssuer: wiringIssuer, JWKSURL: jwks.URL, AuthorizedParties: tt.parties}})
			require.NoError(t, err)

			w, cpf := serveUserContext(t, mw, "Bearer "+wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFA, tt.azp, future))

			assert.Equal(t, tt.want, w.Code, w.Body.String())
			if tt.want == http.StatusNoContent {
				assert.Equal(t, identityCPFA, cpf)
			} else {
				assert.Empty(t, cpf, "a identidade do token de outro client não entra no contexto")
			}
		})
	}
}
