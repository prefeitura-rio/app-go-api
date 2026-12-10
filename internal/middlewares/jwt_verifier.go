package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

var (
	// ErrInvalidToken indica um token presente que não pode ser aceito: formato,
	// algoritmo, assinatura, emissor ou validade. A API responde 401.
	ErrInvalidToken = errors.New("token inválido")
	// ErrKeysUnavailable indica que as chaves públicas do emissor não puderam ser
	// obtidas, então o token não pode ser conferido nem recusado. A API responde 503.
	ErrKeysUnavailable = errors.New("chaves de verificação indisponíveis")
)

// TokenVerifier confere um JWT e devolve as claims dele. Um token que não vale
// devolve ErrInvalidToken; chaves inalcançáveis, ErrKeysUnavailable.
type TokenVerifier interface {
	Verify(ctx context.Context, rawToken string) (*JWTClaims, error)
}

const (
	defaultJWKSCacheTTL      = 10 * time.Minute
	defaultJWKSMinRefresh    = 30 * time.Second
	jwksFetchTimeout         = 5 * time.Second
	maxJWKSBodyBytes         = 1 << 20
	jwtClockSkew             = 30 * time.Second
	keycloakJWKSPathFromBase = "/protocol/openid-connect/certs"

	// DefaultAuthorizedParty é o client do Keycloak (claim "azp") do Superapp e do
	// Portal Interno, o único que a API aceita quando nenhuma lista é configurada.
	DefaultAuthorizedParty = "superapp"
)

// allowedJWTAlgorithms só admite assinatura assimétrica. Nunca "none" nem HS*:
// uma chave pública não pode virar segredo de HMAC.
var allowedJWTAlgorithms = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512,
	jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512,
}

// JWKSVerifier confere assinatura, emissor, validade e o client para o qual o
// token foi emitido (azp) de um JWT pelas chaves publicadas no JWKS do Keycloak.
// O endereço do JWKS vem só da configuração: os headers jku, x5u e jwk do token
// são ignorados.
//
// O realm reúne o login de vários aplicativos (superapp, pequenos-cariocas,
// compstat, 1746-sf, app-eai, contas de serviço) e o mesmo CPF aparece em todos:
// só o azp diz para qual deles o token foi emitido, então só os clients da lista
// de authorizedParties valem (DEV-1148).
type JWKSVerifier struct {
	issuer     string
	jwksURL    string
	authorized []string
	client     *http.Client
	ttl        time.Duration
	minRefresh time.Duration
	now        func() time.Time

	// fetchMu serializa as buscas: chamadas concorrentes esperam a primeira.
	fetchMu sync.Mutex

	mu          sync.RWMutex
	keys        []jose.JSONWebKey
	fetchedAt   time.Time // última busca que deu certo
	attemptedAt time.Time // última busca, com ou sem sucesso
	lastErr     error     // erro da última busca (nil se deu certo)
}

// JWKSOption ajusta um JWKSVerifier.
type JWKSOption func(*JWKSVerifier)

// WithJWKSHTTPClient troca o cliente HTTP usado para buscar o JWKS.
func WithJWKSHTTPClient(c *http.Client) JWKSOption {
	return func(v *JWKSVerifier) {
		if c != nil {
			v.client = c
		}
	}
}

// WithJWKSCacheTTL define por quanto tempo o JWKS em cache vale antes de ser buscado de novo.
func WithJWKSCacheTTL(d time.Duration) JWKSOption {
	return func(v *JWKSVerifier) {
		if d > 0 {
			v.ttl = d
		}
	}
}

// WithJWKSMinRefreshInterval define o intervalo mínimo entre duas buscas do JWKS
// (também quando chega um kid desconhecido).
func WithJWKSMinRefreshInterval(d time.Duration) JWKSOption {
	return func(v *JWKSVerifier) {
		if d > 0 {
			v.minRefresh = d
		}
	}
}

// WithAuthorizedParties define os clients do Keycloak (claim "azp") cujos tokens
// a API aceita, comparados exatamente. Itens em branco são ignorados e uma lista
// vazia, nula ou só de itens em branco não faz nada: o verificador continua só com
// o DefaultAuthorizedParty. A checagem do azp nunca é desligada.
func WithAuthorizedParties(parties ...string) JWKSOption {
	return func(v *JWKSVerifier) {
		if cleaned := cleanAuthorizedParties(parties); len(cleaned) > 0 {
			v.authorized = cleaned
		}
	}
}

// cleanAuthorizedParties tira os espaços de cada item, descarta os vazios e os
// repetidos e mantém a ordem.
func cleanAuthorizedParties(parties []string) []string {
	cleaned := make([]string, 0, len(parties))
	seen := make(map[string]struct{}, len(parties))
	for _, p := range parties {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		cleaned = append(cleaned, p)
	}
	return cleaned
}

// WithJWKSClock troca o relógio (testes).
func WithJWKSClock(now func() time.Time) JWKSOption {
	return func(v *JWKSVerifier) {
		if now != nil {
			v.now = now
		}
	}
}

// NewJWKSVerifier cria o verificador. issuer é o valor exato esperado no claim
// "iss" (sem a barra final). Sem jwksURL, usa o do Keycloak:
// <issuer>/protocol/openid-connect/certs.
func NewJWKSVerifier(issuer, jwksURL string, opts ...JWKSOption) (*JWKSVerifier, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return nil, errors.New("emissor do JWT (iss) é obrigatório")
	}
	if err := requireHTTPURL(issuer); err != nil {
		return nil, fmt.Errorf("emissor do JWT inválido: %w", err)
	}

	jwksURL = strings.TrimSpace(jwksURL)
	if jwksURL == "" {
		jwksURL = issuer + keycloakJWKSPathFromBase
	}
	if err := requireHTTPURL(jwksURL); err != nil {
		return nil, fmt.Errorf("URL do JWKS inválida: %w", err)
	}

	v := &JWKSVerifier{
		issuer:     issuer,
		jwksURL:    jwksURL,
		authorized: []string{DefaultAuthorizedParty},
		client:     &http.Client{Timeout: jwksFetchTimeout},
		ttl:        defaultJWKSCacheTTL,
		minRefresh: defaultJWKSMinRefresh,
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(v)
	}
	return v, nil
}

func requireHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("deve ser uma URL http(s) com host")
	}
	return nil
}

// AuthorizedParties devolve os clients (azp) cujos tokens o verificador aceita.
func (v *JWKSVerifier) AuthorizedParties() []string {
	return append([]string(nil), v.authorized...)
}

// authorizedParty informa se o azp do token é um dos clients aceitos. Compara
// exatamente: azp ausente ou vazio nunca vale.
func (v *JWKSVerifier) authorizedParty(azp string) bool {
	if azp == "" {
		return false
	}
	for _, allowed := range v.authorized {
		if azp == allowed {
			return true
		}
	}
	return false
}

// Verify confere o token e devolve as claims dele. Os erros trazem só motivos
// fixos: nada do conteúdo do token entra na mensagem (ela vai para o log).
func (v *JWKSVerifier) Verify(ctx context.Context, rawToken string) (*JWTClaims, error) {
	tok, err := jwt.ParseSigned(rawToken, allowedJWTAlgorithms)
	if err != nil {
		return nil, invalidToken("formato ou algoritmo")
	}
	if len(tok.Headers) != 1 {
		return nil, invalidToken("assinaturas")
	}
	header := tok.Headers[0]
	if header.KeyID == "" {
		return nil, invalidToken("kid ausente")
	}

	key, err := v.keyFor(ctx, header.KeyID, header.Algorithm)
	if err != nil {
		return nil, err
	}

	var std jwt.Claims
	var claims JWTClaims
	if err := tok.Claims(key.Key, &std, &claims); err != nil {
		return nil, invalidToken("assinatura")
	}
	if std.Expiry == nil {
		return nil, invalidToken("exp ausente")
	}
	if err := std.ValidateWithLeeway(jwt.Expected{Issuer: v.issuer, Time: v.now()}, jwtClockSkew); err != nil {
		switch {
		case errors.Is(err, jwt.ErrExpired):
			return nil, invalidToken("expirado")
		case errors.Is(err, jwt.ErrInvalidIssuer):
			return nil, invalidToken("emissor")
		default:
			return nil, invalidToken("validade")
		}
	}
	// O token é do emissor e está válido, mas o realm emite tokens para vários
	// aplicativos: só o client autorizado identifica o cidadão nesta API.
	if !v.authorizedParty(claims.AuthorizedParty) {
		return nil, invalidToken("azp não autorizado")
	}
	return &claims, nil
}

func invalidToken(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidToken, reason)
}

// keyFor acha a chave de assinatura do kid, buscando o JWKS quando o cache está
// vazio ou vencido, e de novo (no máximo uma vez por minRefresh) quando o kid é
// desconhecido, que é o que uma rotação de chaves do Keycloak parece.
func (v *JWKSVerifier) keyFor(ctx context.Context, kid, alg string) (*jose.JSONWebKey, error) {
	keys, fetchedAt := v.snapshot()
	if len(keys) == 0 || v.now().Sub(fetchedAt) > v.ttl {
		if err := v.refresh(ctx, refreshStale); err != nil {
			// Sem nenhuma chave não há o que conferir. Com chaves vencidas em
			// cache, segue com elas: o Keycloak oscilar não derruba a API.
			if keys, _ = v.snapshot(); len(keys) == 0 {
				return nil, err
			}
		}
		keys, _ = v.snapshot()
	}
	if key := selectSigningKey(keys, kid, alg); key != nil {
		return key, nil
	}

	if err := v.refresh(ctx, refreshUnknownKid); err != nil {
		if keys, _ = v.snapshot(); len(keys) == 0 {
			return nil, err
		}
	}
	keys, _ = v.snapshot()
	if key := selectSigningKey(keys, kid, alg); key != nil {
		return key, nil
	}
	return nil, invalidToken("kid desconhecido")
}

func selectSigningKey(keys []jose.JSONWebKey, kid, alg string) *jose.JSONWebKey {
	for i := range keys {
		k := &keys[i]
		if k.KeyID != kid {
			continue
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Algorithm != "" && k.Algorithm != alg {
			continue
		}
		return k
	}
	return nil
}

func (v *JWKSVerifier) snapshot() ([]jose.JSONWebKey, time.Time) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.keys, v.fetchedAt
}

type refreshReason int

const (
	refreshStale refreshReason = iota
	refreshUnknownKid
)

// refresh busca o JWKS, uma busca por vez. Quem espera a fila confere antes se
// outra chamada já atualizou, e nenhuma busca acontece antes de minRefresh
// desde a anterior, para que tokens com kid aleatório não façam a API martelar
// o Keycloak.
func (v *JWKSVerifier) refresh(ctx context.Context, reason refreshReason) error {
	v.fetchMu.Lock()
	defer v.fetchMu.Unlock()

	now := v.now()
	v.mu.RLock()
	haveKeys := len(v.keys) > 0
	fetchedAt, attemptedAt, lastErr := v.fetchedAt, v.attemptedAt, v.lastErr
	v.mu.RUnlock()

	if reason == refreshStale && haveKeys && now.Sub(fetchedAt) <= v.ttl {
		return nil // outra chamada atualizou enquanto esta esperava
	}
	if !attemptedAt.IsZero() && now.Sub(attemptedAt) < v.minRefresh {
		if !haveKeys && lastErr != nil {
			return lastErr
		}
		return nil
	}

	keys, err := v.fetch(ctx)

	v.mu.Lock()
	defer v.mu.Unlock()
	v.attemptedAt = now
	if err != nil {
		v.lastErr = err
		return err
	}
	v.lastErr = nil
	v.keys = keys
	v.fetchedAt = now
	return nil
}

func (v *JWKSVerifier) fetch(ctx context.Context) ([]jose.JSONWebKey, error) {
	// Uma requisição cancelada não pode envenenar a busca das que esperam.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jwksFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.jwksURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: requisição", ErrKeysUnavailable)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: busca do JWKS falhou", ErrKeysUnavailable)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: JWKS respondeu %d", ErrKeysUnavailable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJWKSBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: leitura do JWKS", ErrKeysUnavailable)
	}
	if len(body) > maxJWKSBodyBytes {
		return nil, fmt.Errorf("%w: JWKS grande demais", ErrKeysUnavailable)
	}

	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: JWKS ilegível", ErrKeysUnavailable)
	}

	keys := make([]jose.JSONWebKey, 0, len(doc.Keys))
	for _, raw := range doc.Keys {
		var k jose.JSONWebKey
		// Chave de tipo desconhecido ou inválida é ignorada; as outras valem.
		if err := k.UnmarshalJSON(raw); err != nil || !k.Valid() || !k.IsPublic() {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: JWKS sem chave de assinatura utilizável", ErrKeysUnavailable)
	}
	return keys, nil
}
