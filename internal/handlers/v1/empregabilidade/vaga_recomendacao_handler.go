package empregabilidade

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/prefeitura-rio/app-go-api/internal/handlers/v1/response"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
)

// @Summary      Listar vagas recomendadas ao cidadão
// @Description  Vagas abertas recomendadas ao usuário do token, pela compatibilidade entre as habilidades e competências do currículo e as da vaga: área de atuação em comum vale 1 e cada conhecimento ou comportamento em comum vale 0,25; a vaga entra quando a nota do candidato chega a 75% da nota da vaga. Exige a área de atuação em comum. Ordem: maior compatibilidade primeiro; no empate, a vaga mais recente. Ficam de fora as vagas em que o usuário já se candidatou e a informada em excluir_vaga_id. curriculo_sem_habilidades é true quando o currículo não tem nenhuma habilidade ou competência (data vem vazio).
// @Tags         empregabilidade-vagas
// @Produce      json
// @Security     BearerAuth
// @Param        excluir_vaga_id  query     string  false  "ID da vaga que o usuário está vendo, para ficar fora da lista"
// @Param        limite           query     int     false  "Quantas vagas devolver (default: 10, máx: 20)"
// @Success      200              {object}  empregabilidade.VagasRecomendadasResponse
// @Failure      400              {object}  map[string]string
// @Failure      401              {object}  map[string]string
// @Failure      500              {object}  map[string]string
// @Failure      503              {object}  map[string]string
// @Router       /api/v1/empregabilidade/vagas/recomendadas [get]
func (h *VagaHandler) Recomendadas(c *gin.Context) {
	cpf := middlewares.GetUserCPF(c)
	if cpf == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Usuário não identificado"})
		return
	}

	var excluir *uuid.UUID
	if raw := c.Query("excluir_vaga_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "excluir_vaga_id inválido"})
			return
		}
		excluir = &id
	}

	limite := 0
	if raw := c.Query("limite"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limite inválido"})
			return
		}
		limite = n
	}

	out, err := h.service.ListRecomendadas(c.Request.Context(), cpf, excluir, limite)
	if err != nil {
		response.RespondError(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}
