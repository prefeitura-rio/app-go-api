package middlewares

import (
	"context"
	"errors"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-1148: o realm `rio` da Identidade Carioca v2 emite tokens para vários
// clients (superapp, pequenos-cariocas, compstat, 1746-sf, app-eai, contas de
// serviço). O verificador só aceita o `azp` (o client para o qual o token foi
// emitido) que estiver na lista configurada, e o padrão é o `superapp`. Um token
// de outro client, mesmo com assinatura, emissor e validade corretos, é 401.

func verifyWithAZP(t *testing.T, azp interface{}, hasAZP bool, opts ...JWKSOption) (*JWTClaims, error) {
	t.Helper()
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock, opts...)
	c := baseClaims(clock.Now())
	if hasAZP {
		c["azp"] = azp
	} else {
		delete(c, "azp")
	}
	return v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, c, nil))
}

func TestJWKSVerifier_Verify_AuthorizedPartyDefaultsToSuperapp(t *testing.T) {
	claims, err := verifyWithAZP(t, "superapp", true)

	require.NoError(t, err)
	assert.Equal(t, "superapp", claims.AuthorizedParty)
	assert.Equal(t, "111.444.777-35", claims.PreferredUsername)
}

func TestJWKSVerifier_Verify_RejectsTokenOfAnotherClient(t *testing.T) {
	tests := []struct {
		name   string
		azp    interface{}
		hasAZP bool
	}{
		{"app-pic (PREF-791)", "pequenos-cariocas", true},
		{"compstat (PREF-791)", "compstat", true},
		{"portal do CzRM", "1746-sf", true},
		{"app-eai", "app-eai", true},
		{"client padrão account do Keycloak", "account", true},
		{"conta de serviço", "service-account-go", true},
		{"azp ausente", nil, false},
		{"azp vazio", "", true},
		{"azp só com espaços", "   ", true},
		{"azp null", nil, true},
		{"caixa diferente", "Superapp", true},
		{"caixa alta", "SUPERAPP", true},
		{"espaço antes", " superapp", true},
		{"espaço depois", "superapp ", true},
		{"prefixo do client autorizado", "superapp-admin", true},
		{"sufixo do client autorizado", "my-superapp", true},
		{"lista com o client autorizado dentro de uma string", "superapp,compstat", true},
		{"curinga", "*", true},
		{"azp como lista com o client autorizado", []string{"superapp"}, true},
		{"azp como número", 1, true},
		{"azp como objeto", map[string]interface{}{"superapp": true}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := verifyWithAZP(t, tt.azp, tt.hasAZP)

			require.Error(t, err)
			assert.Nil(t, claims)
			assert.True(t, errors.Is(err, ErrInvalidToken), "erro deve ser ErrInvalidToken, foi: %v", err)
			assert.False(t, errors.Is(err, ErrKeysUnavailable))
		})
	}
}

// O `aud` e os papéis do superapp não substituem o `azp`: o token pode citar o
// superapp como audiência ou carregar papéis dele e ter sido emitido para outro client.
func TestJWKSVerifier_Verify_AudienceAndRolesDoNotReplaceAuthorizedParty(t *testing.T) {
	keyA, _, _ := testKeys(t)
	clock := newClock()
	srv := newJWKSServer(t, pubJWK(keyA, "kid-a"))
	v := newTestVerifier(t, srv, clock)

	tests := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{"aud superapp com azp de outro client", func(c map[string]interface{}) { c["aud"] = "superapp"; c["azp"] = "compstat" }},
		{"aud lista com superapp e azp de outro client", func(c map[string]interface{}) {
			c["aud"] = []string{"account", "superapp"}
			c["azp"] = "pequenos-cariocas"
		}},
		{"aud superapp e sem azp", func(c map[string]interface{}) { c["aud"] = "superapp"; delete(c, "azp") }},
		{"resource_access do superapp com azp de outro client", func(c map[string]interface{}) {
			c["azp"] = "1746-sf"
			c["resource_access"] = map[string]interface{}{"superapp": map[string]interface{}{"roles": []string{"go:admin"}}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseClaims(clock.Now())
			tt.mutate(c)

			claims, err := v.Verify(context.Background(), signRS(t, keyA, "kid-a", jose.RS256, c, nil))

			require.Error(t, err)
			assert.Nil(t, claims)
			assert.True(t, errors.Is(err, ErrInvalidToken), "foi: %v", err)
		})
	}
}

// O erro vai para o log: traz só um motivo fixo, nunca o valor do azp nem o CPF do token.
func TestJWKSVerifier_Verify_AuthorizedPartyErrorLeaksNothingFromTheToken(t *testing.T) {
	_, err := verifyWithAZP(t, "client-secreto-do-atacante", true)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "client-secreto-do-atacante")
	assert.NotContains(t, err.Error(), "111.444.777-35")
	assert.Contains(t, err.Error(), "azp")
}

func TestJWKSVerifier_Verify_AuthorizedPartiesOption(t *testing.T) {
	tests := []struct {
		name    string
		parties []string
		azp     string
		wantOK  bool
	}{
		{"lista com dois clients: o primeiro vale", []string{"superapp", "portal-interno"}, "superapp", true},
		{"lista com dois clients: o segundo vale", []string{"superapp", "portal-interno"}, "portal-interno", true},
		{"lista com dois clients: outro não vale", []string{"superapp", "portal-interno"}, "compstat", false},
		{"lista sem o superapp: o superapp deixa de valer", []string{"portal-interno"}, "superapp", false},
		{"lista sem o superapp: o client da lista vale", []string{"portal-interno"}, "portal-interno", true},
		{"espaços ao redor do item da lista são ignorados", []string{"  portal-interno  "}, "portal-interno", true},
		{"item vazio ao lado de um client", []string{"", "portal-interno"}, "portal-interno", true},
		{"item vazio não autoriza azp vazio", []string{"", "portal-interno"}, "", false},
		// Lista vazia ou em branco nunca desliga a checagem: cai no padrão (superapp).
		{"lista vazia: padrão superapp vale", []string{}, "superapp", true},
		{"lista vazia: outro client não vale", []string{}, "compstat", false},
		{"lista vazia: azp vazio não vale", []string{}, "", false},
		{"lista só de itens em branco: padrão superapp vale", []string{"", "   "}, "superapp", true},
		{"lista só de itens em branco: outro client não vale", []string{"", "   "}, "compstat", false},
		{"lista só de itens em branco: azp vazio não vale", []string{"", "   "}, "", false},
		{"lista nula: outro client não vale", nil, "compstat", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := verifyWithAZP(t, tt.azp, true, WithAuthorizedParties(tt.parties...))

			if tt.wantOK {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidToken), "foi: %v", err)
		})
	}
}

func TestJWKSVerifier_Verify_MissingAuthorizedPartyIsRejectedEvenWithAnExplicitList(t *testing.T) {
	_, err := verifyWithAZP(t, nil, false, WithAuthorizedParties("superapp", "portal-interno"))

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidToken))
}

func TestNewJWKSVerifier_AuthorizedPartiesDefault(t *testing.T) {
	v, err := NewJWKSVerifier(testIssuer, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"superapp"}, v.AuthorizedParties())

	v, err = NewJWKSVerifier(testIssuer, "", WithAuthorizedParties("a", "b"))
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, v.AuthorizedParties())

	for _, empty := range [][]string{nil, {}, {""}, {" ", "\t"}} {
		v, err = NewJWKSVerifier(testIssuer, "", WithAuthorizedParties(empty...))
		require.NoError(t, err)
		assert.Equal(t, []string{"superapp"}, v.AuthorizedParties(), "lista %q não pode desligar a checagem", empty)
	}
}
