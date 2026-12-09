package middlewares

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Curadoria da Empregabilidade (decisão da DEV-126, aplicada na API pela
// DEV-1039): publicar, pausar, retomar, encerrar e reativar vaga, editar e
// excluir vaga já publicada, alterar os tipos PcD, as zonas, os requisitos de
// idioma e as etapas de vaga já publicada (DEV-1041) e aprovar candidatura
// (individual, por status ou em lote) exigem admin total,
// go:empregabilidade:admin ou go:empregabilidade:editor_sem_curadoria. Quem só
// tem go:empregabilidade:editor_com_curadoria (ou o legado
// go:empregabilidade:editor) cria e edita rascunho, envia para aprovação,
// recusa candidatura e muda a etapa da candidatura, mas não faz o que está
// acima. Os papéis somam: um papel que concede prevalece sobre o que restringe.
//
// A regra vale em qualquer ambiente, com ou sem RBAC_ENABLED (como o
// canEditPublished do VagaHandler.Update e CandidaturaGestaoAuthorization): ela
// não depende do escopo de órgão, e o Portal Interno só a aplica no BFF, então
// uma chamada direta à API passaria sem esta barreira.

// Mensagens do 403 de cada ação barrada pela curadoria.
const (
	MsgSemCuradoriaPublicarVaga         = "Apenas administradores, empregabilidade:admin ou editor_sem_curadoria podem publicar, pausar, retomar, encerrar ou reativar vagas"
	MsgSemCuradoriaExcluirVagaPublicada = "Apenas administradores, empregabilidade:admin ou editor_sem_curadoria podem excluir vagas publicadas, pausadas ou encerradas"
	MsgSemCuradoriaAprovarCandidatura   = "Apenas administradores, empregabilidade:admin ou editor_sem_curadoria podem aprovar candidaturas"

	MsgSemCuradoriaEditarVagaPublicada = "Apenas administradores, empregabilidade:admin ou editor_sem_curadoria podem alterar tipos PcD, zonas, idiomas e etapas de vagas publicadas, pausadas ou encerradas"
)

// semRestricaoDeCuradoria reporta se o chamador tem um papel que concede as
// ações de curadoria: admin total, go:empregabilidade:admin ou
// go:empregabilidade:editor_sem_curadoria.
func semRestricaoDeCuradoria(c *gin.Context) bool {
	return IsAdmin(c) ||
		HasRole(c, "go:empregabilidade:admin") ||
		HasRole(c, "go:empregabilidade:editor_sem_curadoria")
}

// CanPublishVaga reporta se o chamador pode publicar, pausar, retomar, encerrar
// e reativar vaga, e também editar e excluir vaga já publicada, pausada ou
// encerrada (mesma lista de EMPREGABILIDADE_VAGA_PUBLISH_ROLES no Portal Interno).
func CanPublishVaga(c *gin.Context) bool {
	return semRestricaoDeCuradoria(c)
}

// CanApproveCandidatura reporta se o chamador pode aprovar candidatura (mesma
// lista de EMPREGABILIDADE_APPROVE_CANDIDATURA_ROLES no Portal Interno).
func CanApproveCandidatura(c *gin.Context) bool {
	return semRestricaoDeCuradoria(c)
}

// VagaPublicacaoAuthorization protege publish, freeze, unfreeze, discontinue e
// reactivate da vaga: só quem CanPublishVaga passa; os demais recebem 403 antes
// de qualquer leitura ou escrita da vaga. Não passa por rbacMiddleware.
func VagaPublicacaoAuthorization() gin.HandlerFunc {
	return exigirCuradoria(CanPublishVaga, MsgSemCuradoriaPublicarVaga)
}

// CandidaturaAprovacaoAuthorization protege PUT /candidaturas/:id/approve: só
// quem CanApproveCandidatura passa. /status e /bulk-status dependem do status do
// corpo e conferem o mesmo predicado no handler. Não passa por rbacMiddleware.
func CandidaturaAprovacaoAuthorization() gin.HandlerFunc {
	return exigirCuradoria(CanApproveCandidatura, MsgSemCuradoriaAprovarCandidatura)
}

// VagaPublicadaCuradoria protege as rotas que alteram elementos da vaga (tipos
// PcD, zonas, requisitos de idioma e etapas): quem não é CanPublishVaga recebe
// 403, antes de qualquer escrita, quando a vaga já foi publicada, pausada ou
// encerrada. Rascunho e vaga em aprovação seguem liberados. É a regra do
// VagaHandler.Update, que também depende do status da vaga (que o gateway
// Heimdall não conhece) e por isso vale em qualquer ambiente: não passa por
// rbacMiddleware. Quem publica passa sem a leitura extra da vaga. Deve vir
// depois de VagaOwnershipCheck, para o escopo de órgão responder antes do
// status.
func VagaPublicadaCuradoria(loader VagaLoaderFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if CanPublishVaga(c) {
			c.Next()
			return
		}

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID inválido"})
			c.Abort()
			return
		}

		info, err := loader(c.Request.Context(), id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Erro ao carregar vaga"})
			c.Abort()
			return
		}
		if info == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Vaga não encontrada"})
			c.Abort()
			return
		}
		if info.Published {
			c.JSON(http.StatusForbidden, gin.H{"error": MsgSemCuradoriaEditarVagaPublicada})
			c.Abort()
			return
		}

		c.Next()
	}
}

func exigirCuradoria(permitido func(*gin.Context) bool, mensagem string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if permitido(c) {
			c.Next()
			return
		}

		c.JSON(http.StatusForbidden, gin.H{"error": mensagem})
		c.Abort()
	}
}
