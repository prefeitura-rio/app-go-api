package router

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prefeitura-rio/app-go-api/internal/config"
	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
)

// DEV-1148: o realm da Identidade Carioca emite tokens para vários clients com o
// mesmo CPF. Estes testes montam o roteador real (userContextMiddleware com
// AUTH_JWT_ISSUER + registerCoreRoutes + InscricaoHandler) e um dublê do serviço
// que registra o CPF que seria lido ou gravado: o token válido de outro client
// recebe 401 e nada é lido nem gravado; o do superapp segue funcionando.

func newAZPRouter(t *testing.T, mw gin.HandlerFunc, rbacEnabled bool, svc *identitySvcStub) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	app := createMockApplicationContainer()
	app.InscricaoHandler = v1.NewInscricaoHandler(svc, nil, nil)

	router := gin.New()
	apiV1 := router.Group("/api/v1", mw)
	cfg := &config.AppConfig{App: config.AppSettings{RBACEnabled: rbacEnabled}}
	registerCoreRoutes(apiV1, router.Group("/api/public"), app, cfg)
	return router
}

func TestUserContextMiddleware_AuthorizedParty_OtherClientNeverReadsNorWritesOnRealRoutes(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := wiringJWKS(t, key, "kid-1")
	future := time.Now().Add(10 * time.Minute)
	enrollmentID := uuid.New().String()
	scheduleBody := `{"schedule_id":"` + uuid.New().String() + `"}`

	for _, mode := range rbacModes() {
		t.Run(mode.name, func(t *testing.T) {
			mw, err := userContextMiddleware(&config.AppConfig{Auth: config.AuthSettings{JWTIssuer: wiringIssuer, JWKSURL: jwks.URL}})
			require.NoError(t, err)

			// Mesmo CPF (o de A), mesma chave, mesmo emissor e mesma validade: só o azp muda.
			for _, azp := range []string{"pequenos-cariocas", "compstat", "1746-sf", "app-eai", "account", ""} {
				t.Run("azp="+azp, func(t *testing.T) {
					svc := &identitySvcStub{}
					router := newAZPRouter(t, mw, mode.enabled, svc)
					hdr := identityHeaders{authorization: "Bearer " + wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFA, azp, future)}

					w := doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFA, "", hdr)
					assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
					assert.Contains(t, w.Header().Get("WWW-Authenticate"), "invalid_token")

					w = doIdentityRequest(router, http.MethodPost, "/api/v1/courses/1/enrollments", `{}`, hdr)
					assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())

					w = doIdentityRequest(router, http.MethodPut, "/api/v1/enrollments/"+enrollmentID+"/schedule", scheduleBody, hdr)
					assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())

					reads, creates, schedules := svc.snapshot()
					assert.Empty(t, reads, "o token de outro client não lê nada")
					assert.Empty(t, creates, "o token de outro client não grava nada")
					assert.Empty(t, schedules, "o token de outro client não altera nada")
				})
			}

			t.Run("azp=superapp", func(t *testing.T) {
				svc := &identitySvcStub{}
				router := newAZPRouter(t, mw, mode.enabled, svc)
				hdr := identityHeaders{authorization: "Bearer " + wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFA, "superapp", future)}

				w := doIdentityRequest(router, http.MethodGet, "/api/v1/enrollments/user/"+identityCPFA, "", hdr)
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

				w = doIdentityRequest(router, http.MethodPost, "/api/v1/courses/1/enrollments", `{}`, hdr)
				assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())

				w = doIdentityRequest(router, http.MethodPut, "/api/v1/enrollments/"+enrollmentID+"/schedule", scheduleBody, hdr)
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

				reads, creates, schedules := svc.snapshot()
				assert.Equal(t, []string{identityCPFA}, reads)
				assert.Equal(t, []string{identityCPFA}, creates)
				assert.Equal(t, []string{identityCPFA}, schedules)
			})
		})
	}
}

// Sem Authorization a rota segue anônima (como antes), e o X-Auth-Request-Token
// de um token válido de outro client também não identifica ninguém.
func TestUserContextMiddleware_AuthorizedParty_AnonymousAndXAuthRequestTokenStayAnonymous(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := wiringJWKS(t, key, "kid-1")
	mw, err := userContextMiddleware(&config.AppConfig{Auth: config.AuthSettings{JWTIssuer: wiringIssuer, JWKSURL: jwks.URL}})
	require.NoError(t, err)
	other := wiringSignedTokenFor(t, key, "kid-1", wiringIssuer, identityCPFB, "compstat", time.Now().Add(10*time.Minute))

	for _, mode := range rbacModes() {
		t.Run(mode.name, func(t *testing.T) {
			svc := &identitySvcStub{}
			router := newAZPRouter(t, mw, mode.enabled, svc)

			w := doIdentityRequest(router, http.MethodPost, "/api/v1/courses/1/enrollments", `{}`, identityHeaders{xAuthRequestToken: "Bearer " + other})

			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
			reads, creates, schedules := svc.snapshot()
			assert.Empty(t, reads)
			assert.Empty(t, creates)
			assert.Empty(t, schedules)
		})
	}
}
