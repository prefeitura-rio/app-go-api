package middlewares

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testIssuer = "https://auth.example.test/auth/realms/cidadao"

var (
	testKeysOnce sync.Once
	testKeyA     *rsa.PrivateKey
	testKeyB     *rsa.PrivateKey
	testKeyEvil  *rsa.PrivateKey
)

func testKeys(t *testing.T) (a, b, evil *rsa.PrivateKey) {
	t.Helper()
	testKeysOnce.Do(func() {
		gen := func() *rsa.PrivateKey {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			return k
		}
		testKeyA, testKeyB, testKeyEvil = gen(), gen(), gen()
	})
	return testKeyA, testKeyB, testKeyEvil
}

// jwksServer serve um JWKS que o teste troca à vontade e conta os acessos.
type jwksServer struct {
	*httptest.Server
	hits   atomic.Int64
	mu     sync.Mutex
	body   []byte
	status int
}

func newJWKSServer(t *testing.T, keys ...jose.JSONWebKey) *jwksServer {
	t.Helper()
	s := &jwksServer{status: http.StatusOK}
	s.setKeys(t, keys...)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.mu.Lock()
		body, status := s.body, s.status
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *jwksServer) setKeys(t *testing.T, keys ...jose.JSONWebKey) {
	t.Helper()
	body, err := json.Marshal(jose.JSONWebKeySet{Keys: keys})
	require.NoError(t, err)
	s.mu.Lock()
	s.body = body
	s.mu.Unlock()
}

func (s *jwksServer) setRaw(body string, status int) {
	s.mu.Lock()
	s.body = []byte(body)
	s.status = status
	s.mu.Unlock()
}

func (s *jwksServer) setStatus(status int) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

func pubJWK(key *rsa.PrivateKey, kid string) jose.JSONWebKey {
	return jose.JSONWebKey{Key: &key.PublicKey, KeyID: kid, Algorithm: "RS256", Use: "sig"}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func baseClaims(now time.Time) map[string]interface{} {
	return map[string]interface{}{
		"iss":                testIssuer,
		"azp":                "superapp",
		"sub":                "user-a",
		"preferred_username": "111.444.777-35",
		"name":               "Cidadão A",
		"email":              "a@example.test",
		"iat":                now.Add(-time.Minute).Unix(),
		"exp":                now.Add(5 * time.Minute).Unix(),
		"resource_access": map[string]interface{}{
			"superapp": map[string]interface{}{"roles": []string{"go:cursos:editor"}},
		},
	}
}

func signRS(t *testing.T, key *rsa.PrivateKey, kid string, alg jose.SignatureAlgorithm, claims map[string]interface{}, opts *jose.SignerOptions) string {
	t.Helper()
	if opts == nil {
		opts = &jose.SignerOptions{}
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: jose.JSONWebKey{Key: key, KeyID: kid}}, opts.WithType("JWT"))
	require.NoError(t, err)
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(t, err)
	return raw
}

func newTestVerifier(t *testing.T, srv *jwksServer, clock *fakeClock, opts ...JWKSOption) *JWKSVerifier {
	t.Helper()
	all := []JWKSOption{WithJWKSClock(clock.Now)}
	all = append(all, opts...)
	v, err := NewJWKSVerifier(testIssuer, srv.URL, all...)
	require.NoError(t, err)
	return v
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
}

func TestJWKSVerifier_Verify_ValidToken(t *testing.T) {
	keyA, _, _ := testKeys(t)
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	clock := newClock()
	v := newTestVerifier(t, srv, clock)

	claims, err := v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil))

	require.NoError(t, err)
	assert.Equal(t, "111.444.777-35", claims.PreferredUsername)
	assert.Equal(t, "user-a", claims.Sub)
	assert.Equal(t, "Cidadão A", claims.Name)
	assert.Equal(t, "a@example.test", claims.Email)
	assert.Equal(t, []string{"go:cursos:editor"}, claims.ResourceAccess["superapp"].Roles)
}

func TestJWKSVerifier_Verify_RejectsInvalidTokens(t *testing.T) {
	keyA, keyB, evil := testKeys(t)
	clock := newClock()
	now := clock.Now()

	withClaims := func(mutate func(map[string]interface{})) string {
		c := baseClaims(now)
		mutate(c)
		return signRS(t, keyA, "kid-a", jose.RS256, c, nil)
	}

	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: mustMarshalPKIX(t, &keyA.PublicKey)})
	hmacSigner, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: pubPEM}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "kid-a"))
	require.NoError(t, err)
	hs256WithPublicKey, err := jwt.Signed(hmacSigner).Claims(baseClaims(now)).Serialize()
	require.NoError(t, err)

	enc := base64.RawURLEncoding
	algNonePayload, err := json.Marshal(baseClaims(now))
	require.NoError(t, err)
	algNone := enc.EncodeToString([]byte(`{"alg":"none","typ":"JWT","kid":"kid-a"}`)) + "." + enc.EncodeToString(algNonePayload) + "."
	unsignedLikeIstio := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT","kid":"kid-a"}`)) + "." + enc.EncodeToString(algNonePayload) + "." + enc.EncodeToString([]byte("fake-signature"))

	tests := []struct {
		name  string
		token string
	}{
		{"vazio", ""},
		{"não é JWT", "isto-nao-e-um-jwt"},
		{"duas partes", "aaa.bbb"},
		{"quatro partes", "aaa.bbb.ccc.ddd"},
		{"base64 inválido", "!!!.???.***"},
		{"assinatura falsa como a do Istio nos testes", unsignedLikeIstio},
		{"alg none", algNone},
		{"HS256 assinado com a chave pública como segredo", hs256WithPublicKey},
		{"assinado por outra chave com o kid da chave boa", signRS(t, evil, "kid-a", jose.RS256, baseClaims(now), nil)},
		{"assinado por chave que o JWKS não tem, kid desconhecido", signRS(t, keyB, "kid-b", jose.RS256, baseClaims(now), nil)},
		{"sem kid", signRS(t, keyA, "", jose.RS256, baseClaims(now), nil)},
		{"emissor diferente", withClaims(func(c map[string]interface{}) { c["iss"] = "https://evil.example.test/realms/x" })},
		{"sem emissor", withClaims(func(c map[string]interface{}) { delete(c, "iss") })},
		{"emissor com barra a mais", withClaims(func(c map[string]interface{}) { c["iss"] = testIssuer + "/" })},
		{"expirado", withClaims(func(c map[string]interface{}) { c["exp"] = now.Add(-5 * time.Minute).Unix() })},
		{"sem exp", withClaims(func(c map[string]interface{}) { delete(c, "exp") })},
		{"ainda não vale (nbf)", withClaims(func(c map[string]interface{}) { c["nbf"] = now.Add(10 * time.Minute).Unix() })},
		{"emitido no futuro (iat)", withClaims(func(c map[string]interface{}) { c["iat"] = now.Add(10 * time.Minute).Unix() })},
		{"JWK embutido no header assinado pela chave do atacante", signRS(t, evil, "kid-a", jose.RS256, baseClaims(now), &jose.SignerOptions{EmbedJWK: true})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
			v := newTestVerifier(t, srv, clock)

			claims, err := v.Verify(context.Background(), tt.token)

			require.Error(t, err)
			assert.Nil(t, claims)
			assert.True(t, errors.Is(err, ErrInvalidToken), "erro deve ser ErrInvalidToken, foi: %v", err)
			assert.False(t, errors.Is(err, ErrKeysUnavailable))
		})
	}
}

func mustMarshalPKIX(t *testing.T, pub *rsa.PublicKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	return der
}

func TestJWKSVerifier_Verify_IgnoresJKUAndEmbeddedKeys(t *testing.T) {
	keyA, _, evil := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	attacker := newJWKSServer(t, pubJWK(evil, "kid-a"))
	v := newTestVerifier(t, srv, clock)

	// Token assinado pela chave do atacante, com jku apontando o JWKS dele.
	token := signRS(t, evil, "kid-a", jose.RS256, baseClaims(clock.Now()), (&jose.SignerOptions{}).WithHeader("jku", jose.HeaderKey(attacker.URL)))

	_, err := v.Verify(context.Background(), token)

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidToken))
	assert.Zero(t, attacker.hits.Load(), "o jku do token nunca é buscado")
}

func TestJWKSVerifier_Verify_AcceptsOnlyAsymmetricAlgorithms(t *testing.T) {
	_, keyB, _ := testKeys(t)
	clock := newClock()
	// O JWKS traz uma chave simétrica com o kid kid-a ao lado de uma RSA boa: a
	// simétrica nunca vale, e um token HS256 nunca passa.
	good, err := json.Marshal(pubJWK(keyB, "kid-b"))
	require.NoError(t, err)
	srv := newJWKSServer(t)
	srv.setRaw(`{"keys":[{"kty":"oct","kid":"kid-a","alg":"HS256","k":"c2VncmVkbw"},`+string(good)+`]}`, http.StatusOK)
	v := newTestVerifier(t, srv, clock)

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte("segredo-com-32-bytes-no-minimo!!")}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "kid-a"))
	require.NoError(t, err)
	token, err := jwt.Signed(signer).Claims(baseClaims(clock.Now())).Serialize()
	require.NoError(t, err)

	_, err = v.Verify(context.Background(), token)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidToken))

	_, err = v.Verify(context.Background(), signRS(t, keyB, "kid-b", jose.RS256, baseClaims(clock.Now()), nil))
	require.NoError(t, err, "a chave RSA do mesmo JWKS segue valendo")
}

func TestJWKSVerifier_Verify_HonorsKeyUseAndAlgorithm(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil)

	tests := []struct {
		name string
		key  jose.JSONWebKey
	}{
		{"chave de cifragem (use=enc)", jose.JSONWebKey{Key: &keyA.PublicKey, KeyID: "kid-a", Algorithm: "RS256", Use: "enc"}},
		{"chave declarada para outro algoritmo", jose.JSONWebKey{Key: &keyA.PublicKey, KeyID: "kid-a", Algorithm: "PS256", Use: "sig"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newJWKSServer(t, tt.key)
			v := newTestVerifier(t, srv, clock)

			_, err := v.Verify(context.Background(), token)

			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidToken))
		})
	}

	t.Run("chave sem use nem alg declarados vale", func(t *testing.T) {
		srv := newJWKSServer(t, jose.JSONWebKey{Key: &keyA.PublicKey, KeyID: "kid-a"})
		v := newTestVerifier(t, srv, clock)

		_, err := v.Verify(context.Background(), token)

		require.NoError(t, err)
	})
}

func TestJWKSVerifier_Verify_ToleratesClockSkewButNotExpiredTokens(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock)
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil) // exp = agora + 5 min

	_, err := v.Verify(context.Background(), token)
	require.NoError(t, err)

	clock.Advance(5*time.Minute + 10*time.Second) // 10 s depois do exp: dentro da tolerância de relógio
	_, err = v.Verify(context.Background(), token)
	require.NoError(t, err)

	clock.Advance(2 * time.Minute) // bem depois
	_, err = v.Verify(context.Background(), token)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidToken))
}

func TestJWKSVerifier_Verify_CachesKeys(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock)
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil)

	for i := 0; i < 5; i++ {
		_, err := v.Verify(context.Background(), token)
		require.NoError(t, err)
	}

	assert.EqualValues(t, 1, srv.hits.Load(), "o JWKS fica em cache entre as verificações")
}

func TestJWKSVerifier_Verify_RefreshesAfterTTL(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock, WithJWKSCacheTTL(10*time.Minute))
	c := baseClaims(clock.Now())
	c["exp"] = clock.Now().Add(time.Hour).Unix()
	token := signRS(t, keyA, "kid-a", jose.RS256, c, nil)

	_, err := v.Verify(context.Background(), token)
	require.NoError(t, err)
	clock.Advance(11 * time.Minute)
	_, err = v.Verify(context.Background(), token)
	require.NoError(t, err)

	assert.EqualValues(t, 2, srv.hits.Load())
}

func TestJWKSVerifier_Verify_PicksUpRotatedKeyAndRateLimitsUnknownKids(t *testing.T) {
	keyA, keyB, evil := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock, WithJWKSMinRefreshInterval(30*time.Second))

	_, err := v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil))
	require.NoError(t, err)
	require.EqualValues(t, 1, srv.hits.Load())

	// kid desconhecido dentro do intervalo mínimo: não busca de novo (um atacante
	// com kids aleatórios não pode transformar a API em um cliente de DoS do Keycloak).
	for i := 0; i < 10; i++ {
		_, err = v.Verify(context.Background(), signRS(t, evil, "kid-x"+string(rune('a'+i)), jose.RS256, baseClaims(clock.Now()), nil))
		require.Error(t, err)
	}
	assert.EqualValues(t, 1, srv.hits.Load(), "kid desconhecido não força busca antes do intervalo mínimo")

	// Rotação: o Keycloak publica a chave nova e o token novo chega depois do intervalo.
	srv.setKeys(t, pubJWK(keyA, "kid-a"), pubJWK(keyB, "kid-b"))
	clock.Advance(31 * time.Second)

	claims, err := v.Verify(context.Background(), signRS(t, keyB, "kid-b", jose.RS256, baseClaims(clock.Now()), nil))
	require.NoError(t, err)
	assert.Equal(t, "user-a", claims.Sub)
	assert.EqualValues(t, 2, srv.hits.Load())
}

func TestJWKSVerifier_Verify_JWKSUnavailable(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	srv.setStatus(http.StatusInternalServerError)
	v := newTestVerifier(t, srv, clock, WithJWKSMinRefreshInterval(time.Second))
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil)

	// Sem cache e com o JWKS fora, não dá para validar: indisponível, não "inválido".
	_, err := v.Verify(context.Background(), token)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrKeysUnavailable))
	assert.False(t, errors.Is(err, ErrInvalidToken))

	// O JWKS volta: o verificador se recupera.
	srv.setStatus(http.StatusOK)
	clock.Advance(2 * time.Second)
	_, err = v.Verify(context.Background(), token)
	require.NoError(t, err)

	// Com o cache preenchido e o JWKS fora de novo, as chaves conhecidas seguem valendo.
	srv.setStatus(http.StatusInternalServerError)
	clock.Advance(11 * time.Minute) // passa o TTL padrão
	c := baseClaims(clock.Now())
	_, err = v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, c, nil))
	require.NoError(t, err, "chaves em cache continuam valendo quando o Keycloak oscila")
}

func TestJWKSVerifier_Verify_MalformedJWKSResponses(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil)

	tests := []struct {
		name string
		body string
	}{
		{"não é JSON", "<html>erro</html>"},
		{"JWKS vazio", `{"keys":[]}`},
		{"só chave de tipo desconhecido", `{"keys":[{"kty":"XYZ","kid":"kid-a"}]}`},
		{"corpo acima do limite", `{"keys":[],"x":"` + strings.Repeat("a", 2<<20) + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newJWKSServer(t)
			srv.setRaw(tt.body, http.StatusOK)
			v := newTestVerifier(t, srv, clock)

			_, err := v.Verify(context.Background(), token)

			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrKeysUnavailable), "foi: %v", err)
		})
	}
}

func TestJWKSVerifier_Verify_SkipsUnsupportedKeysButUsesTheRest(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	good, err := json.Marshal(pubJWK(keyA, "kid-a"))
	require.NoError(t, err)
	srv := newJWKSServer(t)
	srv.setRaw(`{"keys":[{"kty":"XYZ","kid":"kid-x"},`+string(good)+`]}`, http.StatusOK)
	v := newTestVerifier(t, srv, clock)

	_, err = v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil))

	require.NoError(t, err)
}

func TestJWKSVerifier_Verify_ConcurrentCallsFetchOnce(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock)
	token := signRS(t, keyA, "kid-a", jose.RS256, baseClaims(clock.Now()), nil)

	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.Verify(context.Background(), token)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		assert.NoError(t, err)
	}
	assert.EqualValues(t, 1, srv.hits.Load())
}

func TestNewJWKSVerifier(t *testing.T) {
	t.Run("deriva a URL do JWKS do emissor do Keycloak", func(t *testing.T) {
		v, err := NewJWKSVerifier("https://auth.example.test/auth/realms/cidadao/", "")
		require.NoError(t, err)
		assert.Equal(t, "https://auth.example.test/auth/realms/cidadao/protocol/openid-connect/certs", v.jwksURL)
		assert.Equal(t, "https://auth.example.test/auth/realms/cidadao", v.issuer, "o emissor é comparado sem barra final")
	})

	t.Run("usa a URL do JWKS informada", func(t *testing.T) {
		v, err := NewJWKSVerifier(testIssuer, "https://keys.example.test/certs")
		require.NoError(t, err)
		assert.Equal(t, "https://keys.example.test/certs", v.jwksURL)
	})

	tests := []struct {
		name    string
		issuer  string
		jwksURL string
	}{
		{"sem emissor", "", "https://keys.example.test/certs"},
		{"emissor sem esquema", "auth.example.test/realms/x", ""},
		{"emissor com esquema inválido", "ftp://auth.example.test/realms/x", ""},
		{"JWKS com esquema inválido", testIssuer, "file:///etc/passwd"},
		{"JWKS sem host", testIssuer, "https:///certs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := NewJWKSVerifier(tt.issuer, tt.jwksURL)
			assert.Error(t, err)
			assert.Nil(t, v)
		})
	}
}
