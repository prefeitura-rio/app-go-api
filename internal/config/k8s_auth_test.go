package config

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Os manifestos k8s/<ambiente>/resources.yaml são a fonte versionada do emissor do
// JWT de cada ambiente (AUTH_JWT_ISSUER, DEV-1119). Um emissor errado recusa todo o
// tráfego autenticado, então o valor é conferido aqui, junto do código que o lê.

const (
	// stagingJWTIssuer é o `iss` dos tokens de staging: o Keycloak da Identidade Carioca
	// v2, o mesmo do `jwt_issuer_url` de staging no infra/superapp e do JWT_ISSUER do
	// cerbos-ext-authz de staging, e para onde o login do Superapp de staging redireciona.
	stagingJWTIssuer = "https://id-staging.rio.gov.br/realms/rio"
)

// manifestEnvVar é uma variável do bloco `env:` do container.
type manifestEnvVar struct {
	Name      string `yaml:"name"`
	Value     string `yaml:"value"`
	ValueFrom any    `yaml:"valueFrom"`
}

// rolloutManifest guarda só o que o teste lê do Rollout do go.
type rolloutManifest struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Name string           `yaml:"name"`
					Env  []manifestEnvVar `yaml:"env"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// goContainerEnv devolve o `env:` do container `go` do Rollout de k8s/<ambiente>/resources.yaml.
func goContainerEnv(t *testing.T, environment string) []manifestEnvVar {
	t.Helper()

	path := filepath.Join("..", "..", "k8s", environment, "resources.yaml")
	f, err := os.Open(path) // #nosec G304 -- caminho fixo do repositório, montado de uma lista fechada
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	dec := yaml.NewDecoder(f)
	for {
		var doc rolloutManifest
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if doc.Kind != "Rollout" {
			continue
		}
		for _, c := range doc.Spec.Template.Spec.Containers {
			if c.Name == "go" {
				return c.Env
			}
		}
	}
	require.FailNow(t, "container go do Rollout não encontrado", path)
	return nil
}

// envValues devolve o valor de cada variável literal e quantas vezes ela aparece.
func envValues(t *testing.T, env []manifestEnvVar, name string) (values []string) {
	t.Helper()
	for _, v := range env {
		if v.Name != name {
			continue
		}
		require.Nil(t, v.ValueFrom, "%s deve ser um valor literal versionado, não valueFrom", name)
		values = append(values, v.Value)
	}
	return values
}

func TestK8sManifests_AuthJWTIssuer_PorAmbiente(t *testing.T) {
	tests := []struct {
		name        string
		environment string
		wantIssuer  string // vazio: o manifesto não define a variável
	}{
		{
			name:        "staging valida o JWT com o emissor da v2",
			environment: "staging",
			wantIssuer:  stagingJWTIssuer,
		},
		{
			// Produção segue na v1 até o cutover do pref.rio e os backends não aceitam
			// v1 e v2 juntos: um emissor aqui, antes da troca, recusaria todo o tráfego
			// autenticado. DEV-1125 liga produção no cutover e muda esta linha.
			name:        "produção só liga a validação no cutover (DEV-1125)",
			environment: "prod",
			wantIssuer:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := goContainerEnv(t, tt.environment)

			issuers := envValues(t, env, "AUTH_JWT_ISSUER")
			if tt.wantIssuer == "" {
				assert.Empty(t, issuers, "AUTH_JWT_ISSUER não deve estar em k8s/%s antes do cutover", tt.environment)
				return
			}
			require.Len(t, issuers, 1, "AUTH_JWT_ISSUER deve aparecer uma vez em k8s/%s/resources.yaml", tt.environment)
			assert.Equal(t, tt.wantIssuer, issuers[0])
		})
	}
}

func TestK8sManifests_AuthJWT_ConfiguracaoUsavel(t *testing.T) {
	for _, environment := range []string{"staging", "prod"} {
		t.Run(environment, func(t *testing.T) {
			env := goContainerEnv(t, environment)

			settings := AuthSettings{}
			if v := envValues(t, env, "AUTH_JWT_ISSUER"); len(v) == 1 {
				settings.JWTIssuer = v[0]
			}
			if v := envValues(t, env, "AUTH_JWKS_URL"); len(v) == 1 {
				settings.JWKSURL = v[0]
			}

			require.NoError(t, settings.Validate())
			if !settings.VerificationEnabled() {
				return
			}

			// O verificador compara o `iss` literalmente: sem espaço, sem barra final,
			// URL https do Keycloak com o realm no caminho.
			assert.Equal(t, strings.TrimSpace(settings.JWTIssuer), settings.JWTIssuer)
			assert.False(t, strings.HasSuffix(settings.JWTIssuer, "/"), "o iss não termina em barra")
			u, err := url.Parse(settings.JWTIssuer)
			require.NoError(t, err)
			assert.Equal(t, "https", u.Scheme)
			assert.NotEmpty(t, u.Host)
			assert.Contains(t, u.Path, "/realms/", "o iss do Keycloak traz o realm")
			assert.Empty(t, u.RawQuery)
			assert.Empty(t, u.Fragment)
		})
	}
}
