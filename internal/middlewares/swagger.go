package middlewares

import (
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/prefeitura-rio/app-go-api/docs" // importação necessária para swagger
)

// swaggerFileMatcher é o mesmo casamento que o ginSwagger (v1.6.1) aplica à RequestURI para
// escolher o arquivo servido; o grupo 2 é o arquivo. Mantê-lo igual garante que toda
// requisição que o ginSwagger trataria como doc.json seja servida pela cópia local da spec.
var swaggerFileMatcher = regexp.MustCompile(`(.*)(index\.html|index\.css|swagger-initializer\.js|doc\.json|favicon-16x16\.png|favicon-32x32\.png|/oauth2-redirect\.html|swagger-ui\.css|swagger-ui\.css\.map|swagger-ui\.js|swagger-ui\.js\.map|swagger-ui-bundle\.js|swagger-ui-bundle\.js\.map|swagger-ui-standalone-preset\.js|swagger-ui-standalone-preset\.js\.map)[?|.]*`)

// swaggerUnregisteredInstance é um nome de instância que nunca é registrado no swag: se o
// ginSwagger chegar a servir doc.json, ele falha fechado (500) em vez de ler docs.SwaggerInfo,
// cujo ReadDoc escreve no próprio Spec global.
const swaggerUnregisteredInstance = "app-go-api-dynamic-host-unregistered"

func isSwaggerDocRequest(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet {
		return false
	}
	matches := swaggerFileMatcher.FindStringSubmatch(c.Request.RequestURI)
	return len(matches) == 3 && matches[2] == "doc.json"
}

// DynamicSwaggerHandler retorna um handler para o Swagger UI que usa o host da requisição atual.
//
// O doc.json é gerado a partir de uma cópia local de docs.SwaggerInfo com o host da
// requisição, sem escrever no estado global compartilhado entre requisições concorrentes.
func DynamicSwaggerHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isSwaggerDocRequest(c) {
			spec := *docs.SwaggerInfo
			spec.Host = c.Request.Host

			c.Header("Content-Type", "application/json; charset=utf-8")
			c.String(http.StatusOK, spec.ReadDoc())
			return
		}

		// Um webdav.Handler por requisição: o ginSwagger grava o Prefix no handler recebido,
		// e o swaggerFiles.Handler global seria escrito por requisições concorrentes.
		ginSwagger.WrapHandler(
			swaggerFiles.NewHandler(),
			ginSwagger.InstanceName(swaggerUnregisteredInstance),
		)(c)
	}
}
