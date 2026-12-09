package middlewares_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	"github.com/stretchr/testify/assert"
)

// VagaPublicadaCuradoria barra, a quem não publica vaga (CanPublishVaga), as
// rotas que alteram elementos de uma vaga já publicada, pausada ou encerrada
// (DEV-1041): a mesma regra do VagaHandler.Update.

const vagaPublicadaTestID = "11111111-1111-4111-8111-111111111111"

type vagaPublicadaRun struct {
	code        int
	reached     bool
	body        string
	loaderCalls int
}

func runVagaPublicadaMiddleware(t *testing.T, loader middlewares.VagaLoaderFunc, role string, roles []string, vagaID string) vagaPublicadaRun {
	t.Helper()
	var out vagaPublicadaRun

	counted := func(ctx context.Context, id uuid.UUID) (*middlewares.VagaOwnershipInfo, error) {
		out.loaderCalls++
		return loader(ctx, id)
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		if role != "" {
			c.Set(middlewares.UserRoleKey, role)
		}
		if roles != nil {
			c.Set(middlewares.UserRolesKey, roles)
		}
		c.Next()
	})
	r.PUT("/vagas/:id/zonas", middlewares.VagaPublicadaCuradoria(counted), func(c *gin.Context) {
		out.reached = true
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/vagas/"+vagaID+"/zonas", nil))
	out.code = w.Code
	out.body = w.Body.String()
	return out
}

func loaderDaVaga(published bool) middlewares.VagaLoaderFunc {
	return func(_ context.Context, _ uuid.UUID) (*middlewares.VagaOwnershipInfo, error) {
		return &middlewares.VagaOwnershipInfo{OrgaoParceiroID: "orgao-a", Published: published}, nil
	}
}

func TestVagaPublicadaCuradoria_VagaPublicada(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range callersCuradoria {
		t.Run(tt.name, func(t *testing.T) {
			got := runVagaPublicadaMiddleware(t, loaderDaVaga(true), tt.role, tt.roles, vagaPublicadaTestID)

			if tt.allowed {
				assert.Equal(t, http.StatusOK, got.code)
				assert.True(t, got.reached)
				assert.Zero(t, got.loaderCalls, "quem publica passa sem a leitura extra da vaga")
				return
			}
			assert.Equal(t, http.StatusForbidden, got.code)
			assert.False(t, got.reached, "chamador barrado não pode chegar ao handler")
			assert.Contains(t, got.body, middlewares.MsgSemCuradoriaEditarVagaPublicada)
		})
	}
}

func TestVagaPublicadaCuradoria_VagaNaoPublicada(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range callersCuradoria {
		t.Run(tt.name, func(t *testing.T) {
			got := runVagaPublicadaMiddleware(t, loaderDaVaga(false), tt.role, tt.roles, vagaPublicadaTestID)

			assert.Equal(t, http.StatusOK, got.code, "rascunho e vaga em aprovação seguem como antes")
			assert.True(t, got.reached)
		})
	}
}

func TestVagaPublicadaCuradoria_FalhasDeLeituraFechadas(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restrito := []string{"go:empregabilidade:editor_com_curadoria"}
	publica := []string{"go:empregabilidade:editor_sem_curadoria"}

	tests := []struct {
		name        string
		loader      middlewares.VagaLoaderFunc
		vagaID      string
		roles       []string
		wantCode    int
		wantReached bool
		wantLoader  int
	}{
		{
			name:     "vaga inexistente para quem não publica",
			loader:   func(context.Context, uuid.UUID) (*middlewares.VagaOwnershipInfo, error) { return nil, nil },
			vagaID:   vagaPublicadaTestID,
			roles:    restrito,
			wantCode: http.StatusNotFound, wantLoader: 1,
		},
		{
			name:     "erro ao carregar a vaga de quem não publica",
			loader:   func(context.Context, uuid.UUID) (*middlewares.VagaOwnershipInfo, error) { return nil, errors.New("db") },
			vagaID:   vagaPublicadaTestID,
			roles:    restrito,
			wantCode: http.StatusInternalServerError, wantLoader: 1,
		},
		{
			name:     "ID inválido para quem não publica",
			loader:   loaderDaVaga(true),
			vagaID:   "nao-e-uuid",
			roles:    restrito,
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "erro ao carregar a vaga não afeta quem publica",
			loader:   func(context.Context, uuid.UUID) (*middlewares.VagaOwnershipInfo, error) { return nil, errors.New("db") },
			vagaID:   vagaPublicadaTestID,
			roles:    publica,
			wantCode: http.StatusOK, wantReached: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runVagaPublicadaMiddleware(t, tt.loader, "USER", tt.roles, tt.vagaID)

			assert.Equal(t, tt.wantCode, got.code, got.body)
			assert.Equal(t, tt.wantReached, got.reached)
			assert.Equal(t, tt.wantLoader, got.loaderCalls)
		})
	}
}
