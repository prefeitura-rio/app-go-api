package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useAPI aponta a ferramenta para um servidor de teste com o token dado. Os
// testes mexem em variáveis globais da ferramenta, então não rodam em paralelo.
func useAPI(t *testing.T, token string, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	prevURL, prevToken, prevCategorias := apiURL, apiToken, categoriaMap
	apiURL, apiToken, categoriaMap = srv.URL, token, map[string]int{}
	t.Cleanup(func() {
		srv.Close()
		apiURL, apiToken, categoriaMap = prevURL, prevToken, prevCategorias
	})
}

const draftCreatedBody = `{"success":true,"data":{"id":42},"message":"Rascunho salvo com sucesso"}`

func TestSendToAPI_SendsBearerToken(t *testing.T) {
	var gotAuth, gotLegacy, gotContentType, gotPath string
	useAPI(t, "jwt.do.importador", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotLegacy = r.Header.Get("X-Auth-Request-Token")
		gotContentType = r.Header.Get("Content-Type")
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(draftCreatedBody))
	})

	id, err := sendToAPI([]byte(`{"title":"Curso"}`))

	require.NoError(t, err)
	assert.Equal(t, 42, id)
	assert.Equal(t, "/api/v1/courses/draft", gotPath)
	assert.Equal(t, "Bearer jwt.do.importador", gotAuth)
	assert.Empty(t, gotLegacy, "o servidor só lê Authorization; X-Auth-Request-Token do cliente nunca vale")
	assert.Equal(t, "application/json", gotContentType)
}

func TestSendToAPI_NoToken_SendsNoAuthorization(t *testing.T) {
	var gotAuth string
	useAPI(t, "", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(draftCreatedBody))
	})

	_, err := sendToAPI([]byte(`{}`))

	require.NoError(t, err)
	assert.Empty(t, gotAuth)
}

func TestSendToAPI_AuthRejected_ReturnsClearError(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantInMsg  []string
		wantStatus int
	}{
		{
			name:       "403 sem perfil de Cursos",
			status:     http.StatusForbidden,
			body:       `{"error":"Sem permissão para criar rascunho"}`,
			wantInMsg:  []string{"403", "Sem permissão para criar rascunho", "perfil de Cursos", "Casa Civil", "Editor", tokenEnvVar},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "403 com órgão fora do escopo do Editor",
			status:     http.StatusForbidden,
			body:       `{"error":"Acesso negado: orgão do curso não pertence à sua secretaria"}`,
			wantInMsg:  []string{"403", "orgão do curso não pertence à sua secretaria", "orgao_id"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "403 com corpo que não é JSON",
			status:     http.StatusForbidden,
			body:       "RBAC: access denied\n",
			wantInMsg:  []string{"403", "RBAC: access denied", tokenEnvVar},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "401 com token inválido ou expirado",
			status:     http.StatusUnauthorized,
			body:       `{"error":"token inválido"}`,
			wantInMsg:  []string{"401", "token inválido", "expirou", tokenEnvVar},
			wantStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useAPI(t, "segredo-do-importador", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			id, err := sendToAPI([]byte(`{}`))

			require.Error(t, err)
			assert.Zero(t, id)
			var authErr *authError
			require.True(t, errors.As(err, &authErr), "esperava *authError, veio %T", err)
			assert.Equal(t, tt.wantStatus, authErr.Status)
			for _, want := range tt.wantInMsg {
				assert.Contains(t, err.Error(), want)
			}
			assert.NotContains(t, err.Error(), "segredo-do-importador", "o token nunca aparece na mensagem")
		})
	}
}

func TestSendToAPI_OtherErrorStatus_StaysGeneric(t *testing.T) {
	useAPI(t, "jwt", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"Erro ao criar rascunho"}`))
	})

	_, err := sendToAPI([]byte(`{}`))

	require.Error(t, err)
	var authErr *authError
	assert.False(t, errors.As(err, &authErr))
	assert.Contains(t, err.Error(), "API retornou 500")
	assert.Contains(t, err.Error(), "Erro ao criar rascunho")
}

func TestLoadAPIToken(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		want    string
		wantErr string
	}{
		{name: "token simples", env: "aaa.bbb.ccc", want: "aaa.bbb.ccc"},
		{name: "apara espaços e quebra de linha", env: "  aaa.bbb.ccc\n", want: "aaa.bbb.ccc"},
		{name: "aceita o prefixo Bearer colado junto", env: "Bearer aaa.bbb.ccc", want: "aaa.bbb.ccc"},
		{name: "prefixo bearer em minúsculas", env: "bearer aaa.bbb.ccc", want: "aaa.bbb.ccc"},
		{name: "vazio", env: "", wantErr: "não definida"},
		{name: "só espaços", env: " \n\t ", wantErr: "não definida"},
		{name: "só o prefixo Bearer", env: "Bearer ", wantErr: "não definida"},
		{name: "espaço no meio", env: "aaa bbb", wantErr: "inválida"},
		{name: "quebra de linha no meio", env: "aaa.bbb\nX-Injetado: 1", wantErr: "inválida"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadAPIToken(func(key string) string {
				assert.Equal(t, "IMPORT_COURSES_TOKEN", key)
				return tt.env
			})

			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Contains(t, err.Error(), tokenEnvVar)
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestProcessGroup_Forbidden_ReportsClearErrorInResult(t *testing.T) {
	useAPI(t, "jwt", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"Sem permissão para criar rascunho"}`))
	})
	group := &CourseGroup{
		Title:    "Curso de Teste",
		Records:  [][]string{{"Curso de Teste", "Presencial"}},
		Lines:    []int{2},
		ColIndex: buildColumnIndex([]string{"titulo", "modalidade"}),
	}

	result := processGroup(group)

	assert.False(t, result.Success)
	assert.Zero(t, result.CourseID)
	assert.Equal(t, 2, result.Line)
	assert.Contains(t, result.Error, "403")
	assert.Contains(t, result.Error, "Sem permissão para criar rascunho")
	assert.Contains(t, result.Error, tokenEnvVar)
}

func TestLoadCategorias_SendsBearerToken(t *testing.T) {
	var gotAuth, gotPath string
	useAPI(t, "jwt.do.importador", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"id":7,"nome":"Tecnologia"}]}`))
	})

	require.NoError(t, loadCategorias())

	assert.Equal(t, "/api/v1/categorias", gotPath)
	assert.Equal(t, "Bearer jwt.do.importador", gotAuth)
	assert.Equal(t, map[string]int{"Tecnologia": 7}, categoriaMap)
}

func TestGetOrCreateCategoria_SendsBearerToken(t *testing.T) {
	var gotAuth, gotMethod, gotBody string
	useAPI(t, "jwt.do.importador", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"id":9}}`))
	})

	id, err := getOrCreateCategoria("Saúde")

	require.NoError(t, err)
	assert.Equal(t, 9, id)
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "Bearer jwt.do.importador", gotAuth)
	assert.JSONEq(t, `{"nome":"Saúde"}`, gotBody)
}
