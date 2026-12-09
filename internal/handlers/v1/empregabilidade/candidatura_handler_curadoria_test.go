package empregabilidade_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	empmodels "github.com/prefeitura-rio/app-go-api/internal/models/empregabilidade"
	empRepository "github.com/prefeitura-rio/app-go-api/internal/repository/empregabilidade"
)

// candidaturaRepoCuradoria conta as gravações de status, para provar que uma
// aprovação barrada não chega ao repositório (DEV-1039).
type candidaturaRepoCuradoria struct {
	mockCandidaturaRepoH
	statusGravados []empmodels.StatusCandidatura
	bulkGravados   []empmodels.StatusCandidatura
}

func (m *candidaturaRepoCuradoria) UpdateStatus(_ context.Context, _ uuid.UUID, status empmodels.StatusCandidatura) error {
	m.statusGravados = append(m.statusGravados, status)
	return nil
}

func (m *candidaturaRepoCuradoria) BulkUpdateStatus(_ context.Context, _ uuid.UUID, cpfs []string, status empmodels.StatusCandidatura) (empRepository.BulkUpdateResult, error) {
	m.bulkGravados = append(m.bulkGravados, status)
	return empRepository.BulkUpdateResult{Updated: len(cpfs)}, nil
}

func novaCandidaturaCuradoria() *candidaturaRepoCuradoria {
	cand := &empmodels.Candidatura{
		ID:     uuid.MustParse(validUUID),
		CPF:    "12345678900",
		IDVaga: uuid.MustParse(validUUID),
		Status: empmodels.StatusCandidaturaEnviada,
	}
	return &candidaturaRepoCuradoria{mockCandidaturaRepoH: mockCandidaturaRepoH{
		entity:    cand,
		listItems: []*empmodels.Candidatura{cand},
	}}
}

func statusJSON(status string) string {
	return `{"status":"` + status + `"}`
}

func bulkJSON(status string) string {
	return `{"cpfs":["12345678900"],"vaga_id":"` + validUUID + `","status":"` + status + `"}`
}

func putCandidatura(repo *candidaturaRepoCuradoria, roles []string, path, body string) *httptest.ResponseRecorder {
	vagaRepo := &mockVagaForCandidaturaH{entity: &empmodels.Vaga{ID: uuid.MustParse(validUUID), Status: empmodels.StatusVagaPublicadoAtivo}}
	r := setupCandidaturaRouterWithRoles(repo, vagaRepo, "11111111111", roles)
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// A decisão da DEV-126 vale para o status aprovado, por qualquer caminho:
// /status e /bulk-status precisam do mesmo perfil que /approve. O 403 vem antes
// de qualquer leitura ou escrita da candidatura.
func TestCandidaturaHandler_StatusAprovada_SemCuradoria_Forbidden(t *testing.T) {
	callers := map[string][]string{
		"editor com curadoria": {"go:empregabilidade:editor_com_curadoria"},
		"editor legado":        {"go:empregabilidade:editor"},
		"sem nenhuma role":     nil,
	}
	rotas := []struct {
		name string
		path string
		body string
	}{
		{"status", "/candidaturas/" + validUUID + "/status", statusJSON("aprovada")},
		{"bulk-status", "/candidaturas/bulk-status", bulkJSON("aprovada")},
	}

	for _, rota := range rotas {
		for name, roles := range callers {
			t.Run(rota.name+" "+name, func(t *testing.T) {
				repo := novaCandidaturaCuradoria()

				w := putCandidatura(repo, roles, rota.path, rota.body)

				if w.Code != http.StatusForbidden {
					t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
				}
				if !strings.Contains(w.Body.String(), middlewares.MsgSemCuradoriaAprovarCandidatura) {
					t.Errorf("expected the curadoria message, got %s", w.Body.String())
				}
				if len(repo.statusGravados)+len(repo.bulkGravados) != 0 {
					t.Errorf("aprovação barrada não pode gravar: status=%v bulk=%v", repo.statusGravados, repo.bulkGravados)
				}
			})
		}
	}
}

// Recusar candidatura continua liberado ao editor com curadoria; também mudar
// status para os valores que não aprovam.
func TestCandidaturaHandler_StatusNaoAprovada_EditorComCuradoria_Allowed(t *testing.T) {
	roles := []string{"go:empregabilidade:editor_com_curadoria"}

	t.Run("status reprovada", func(t *testing.T) {
		repo := novaCandidaturaCuradoria()
		w := putCandidatura(repo, roles, "/candidaturas/"+validUUID+"/status", statusJSON("reprovada"))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if len(repo.statusGravados) != 1 || repo.statusGravados[0] != empmodels.StatusCandidaturaReprovada {
			t.Errorf("expected reprovada gravada, got %v", repo.statusGravados)
		}
	})

	t.Run("bulk-status reprovada", func(t *testing.T) {
		repo := novaCandidaturaCuradoria()
		w := putCandidatura(repo, roles, "/candidaturas/bulk-status", bulkJSON("reprovada"))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if len(repo.bulkGravados) != 1 || repo.bulkGravados[0] != empmodels.StatusCandidaturaReprovada {
			t.Errorf("expected reprovada gravada em lote, got %v", repo.bulkGravados)
		}
	})

	t.Run("reject", func(t *testing.T) {
		repo := novaCandidaturaCuradoria()
		w := putCandidatura(repo, roles, "/candidaturas/"+validUUID+"/reject", "")
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("status inválido segue 400 do service", func(t *testing.T) {
		repo := novaCandidaturaCuradoria()
		w := putCandidatura(repo, roles, "/candidaturas/"+validUUID+"/status", statusJSON("invalid_status"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
	})
}

func TestCandidaturaHandler_StatusAprovada_ComPapelQueAprova_Allowed(t *testing.T) {
	callers := map[string][]string{
		"admin de empregabilidade":              {"go:empregabilidade:admin"},
		"editor sem curadoria":                  {"go:empregabilidade:editor_sem_curadoria"},
		"com curadoria somado ao sem curadoria": {"go:empregabilidade:editor_com_curadoria", "go:empregabilidade:editor_sem_curadoria"},
	}

	for name, roles := range callers {
		t.Run("status "+name, func(t *testing.T) {
			repo := novaCandidaturaCuradoria()
			w := putCandidatura(repo, roles, "/candidaturas/"+validUUID+"/status", statusJSON("aprovada"))
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			if len(repo.statusGravados) != 1 || repo.statusGravados[0] != empmodels.StatusCandidaturaAprovada {
				t.Errorf("expected aprovada gravada, got %v", repo.statusGravados)
			}
		})
		t.Run("bulk-status "+name, func(t *testing.T) {
			repo := novaCandidaturaCuradoria()
			w := putCandidatura(repo, roles, "/candidaturas/bulk-status", bulkJSON("aprovada"))
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			if len(repo.bulkGravados) != 1 || repo.bulkGravados[0] != empmodels.StatusCandidaturaAprovada {
				t.Errorf("expected aprovada gravada em lote, got %v", repo.bulkGravados)
			}
		})
	}
}

func TestCandidaturaHandler_StatusAprovada_Admin_Allowed(t *testing.T) {
	repo := novaCandidaturaCuradoria()
	vagaRepo := &mockVagaForCandidaturaH{entity: &empmodels.Vaga{ID: uuid.MustParse(validUUID), Status: empmodels.StatusVagaPublicadoAtivo}}
	r := setupCandidaturaRouter(repo, vagaRepo, "admin", true)
	req := httptest.NewRequest(http.MethodPut, "/candidaturas/"+validUUID+"/status", strings.NewReader(statusJSON("aprovada")))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}
