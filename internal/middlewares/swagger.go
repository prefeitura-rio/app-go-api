package middlewares

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/prefeitura-rio/app-go-api/docs" // importação necessária para swagger
)

// swaggerDocFile é o arquivo da especificação servido pelo Swagger UI (ginSwagger.Config.URL padrão).
const swaggerDocFile = "/doc.json"

// DynamicSwaggerHandler retorna um handler para o Swagger UI que usa o host da requisição atual.
//
// O doc.json é gerado a partir de uma cópia local de docs.SwaggerInfo com o host da
// requisição, sem escrever no estado global compartilhado entre requisições concorrentes.
func DynamicSwaggerHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && strings.HasSuffix(c.Request.URL.Path, swaggerDocFile) {
			spec := *docs.SwaggerInfo
			spec.Host = c.Request.Host

			c.Header("Content-Type", "application/json; charset=utf-8")
			c.String(http.StatusOK, spec.ReadDoc())
			return
		}

		// Um webdav.Handler por requisição: o ginSwagger grava o Prefix no handler recebido,
		// e o swaggerFiles.Handler global seria escrito por requisições concorrentes.
		ginSwagger.WrapHandler(swaggerFiles.NewHandler())(c)
	}
}
