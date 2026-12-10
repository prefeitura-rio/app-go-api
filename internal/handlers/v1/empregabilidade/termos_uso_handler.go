package empregabilidade

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prefeitura-rio/app-go-api/internal/handlers/v1/response"
	"github.com/prefeitura-rio/app-go-api/internal/middlewares"
	services "github.com/prefeitura-rio/app-go-api/internal/services/empregabilidade"
)

type TermosUsoHandler struct {
	service *services.TermosUsoService
}

func NewTermosUsoHandler(service *services.TermosUsoService) *TermosUsoHandler {
	return &TermosUsoHandler{service: service}
}

func checkTermosOwnership(c *gin.Context) bool {
	cpf := c.Param("cpf")
	if middlewares.IsAdmin(c) {
		return true
	}
	userCPF := middlewares.GetUserCPF(c)
	if userCPF == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Usuário não identificado"})
		return false
	}
	if userCPF != cpf {
		c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado: você só pode acessar seus próprios dados"})
		return false
	}
	return true
}

// checkTermosAcceptOwnership libera o aceite só para o dono do CPF. O aceite dos
// termos é o consentimento do cidadão (compartilha o currículo com os recrutadores
// e o torna associável a vagas), então nem o admin grava o de outra pessoa, como na
// participação no banco de currículos. Os CPFs são comparados só pelos dígitos.
func checkTermosAcceptOwnership(c *gin.Context, cpf string) bool {
	userCPF := cpfSomenteDigitos(middlewares.GetUserCPF(c))
	if userCPF == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Usuário não identificado"})
		return false
	}
	if userCPF != cpf {
		c.JSON(http.StatusForbidden, gin.H{"error": "Acesso negado: o aceite dos termos de uso só pode ser registrado pelo próprio cidadão"})
		return false
	}
	return true
}

// @Summary      Verificar aceite dos termos
// @Description  Verifica se o usuário aceitou os termos de uso
// @Tags         empregabilidade-termos-uso
// @Produce      json
// @Param        cpf   path      string  true  "CPF do usuário"
// @Success      200   {object}  map[string]bool
// @Failure      403   {object}  map[string]string
// @Failure      500   {object}  map[string]string
// @Router       /api/v1/empregabilidade/termos-uso/{cpf} [get]
func (h *TermosUsoHandler) HasAcceptedTerms(c *gin.Context) {
	if !checkTermosOwnership(c) {
		return
	}
	cpf := c.Param("cpf")

	hasAccepted, err := h.service.HasAcceptedTerms(c.Request.Context(), cpf)
	if err != nil {
		response.RespondError(c, err, "Erro ao verificar aceite dos termos de uso")
		return
	}

	c.JSON(http.StatusOK, gin.H{"has_accepted": hasAccepted})
}

// @Summary      Aceitar termos de uso
// @Description  Registra o aceite dos termos de uso. O aceite é o consentimento do cidadão: só o próprio dono do CPF (comparado só pelos dígitos) o registra, nem o admin grava o de outra pessoa (403). O CPF é gravado só com dígitos.
// @Tags         empregabilidade-termos-uso
// @Produce      json
// @Param        cpf   path      string  true  "CPF do usuário"
// @Success      200   {object}  map[string]string
// @Failure      401   {object}  map[string]string
// @Failure      403   {object}  map[string]string
// @Failure      500   {object}  map[string]string
// @Router       /api/v1/empregabilidade/termos-uso/{cpf}/accept [put]
func (h *TermosUsoHandler) AcceptTerms(c *gin.Context) {
	cpf := cpfSomenteDigitos(c.Param("cpf"))
	if !checkTermosAcceptOwnership(c, cpf) {
		return
	}

	if err := h.service.AcceptTerms(c.Request.Context(), cpf); err != nil {
		response.RespondError(c, err, "Erro ao registrar aceite dos termos de uso")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Termos de uso aceitos com sucesso"})
}

// @Summary      Buscar detalhes dos termos
// @Description  Retorna os detalhes do aceite dos termos de uso
// @Tags         empregabilidade-termos-uso
// @Produce      json
// @Param        cpf   path      string  true  "CPF do usuário"
// @Success      200   {object}  empregabilidade.TermosUso
// @Failure      403   {object}  map[string]string
// @Failure      404   {object}  map[string]string
// @Failure      500   {object}  map[string]string
// @Router       /api/v1/empregabilidade/termos-uso/{cpf}/details [get]
func (h *TermosUsoHandler) GetDetails(c *gin.Context) {
	if !checkTermosOwnership(c) {
		return
	}
	cpf := c.Param("cpf")

	termos, err := h.service.GetByCPF(c.Request.Context(), cpf)
	if err != nil {
		response.RespondError(c, err, "Erro ao buscar termos de uso")
		return
	}

	if termos == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Termos de uso não encontrados"})
		return
	}

	c.JSON(http.StatusOK, termos)
}
