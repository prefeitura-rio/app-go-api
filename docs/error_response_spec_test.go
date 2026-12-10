package docs_test

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DEV-1106: o corpo de erro das rotas é {"error": ...} (response.ErrorResponse,
// e response.ErrorWithField onde o handler devolve o campo). Só as rotas de
// typesense respondem {message, code} (models.ErrorResponse). O contrato
// publicado precisa dizer isso, senão os clientes gerados (o orval do
// portal-interno) leem `message` e perdem o motivo da recusa.

const typesensePathPrefix = "/api/v1/typesense/"

// errorSchemaRefs lista, por operação ("MÉTODO path"), o schema referenciado em
// cada resposta de erro (4xx e 5xx) que declara um corpo: código → nome do schema.
func errorSchemaRefs(t *testing.T, s specDoc) map[string]map[string]string {
	t.Helper()
	out := map[string]map[string]string{}
	for path, rawItem := range asMap(t, s.raw["paths"], "paths") {
		for method, rawOp := range asMap(t, rawItem, path) {
			if !httpMethods[method] {
				continue
			}
			op := asMap(t, rawOp, method+" "+path)
			responses, _ := op["responses"].(map[string]any)
			for code, rawResp := range responses {
				status, err := strconv.Atoi(code)
				if err != nil || status < 400 {
					continue
				}
				resp := asMap(t, rawResp, fmt.Sprintf("%s %s %s", method, path, code))
				var schema any
				if s.openapi {
					content, _ := resp["content"].(map[string]any)
					media, _ := content["application/json"].(map[string]any)
					schema = media["schema"]
				} else {
					schema = resp["schema"]
				}
				schemaMap, ok := schema.(map[string]any)
				if !ok {
					continue
				}
				if _, hasRef := schemaMap["$ref"]; !hasRef {
					if _, hasAllOf := schemaMap["allOf"]; !hasAllOf {
						continue
					}
				}
				key := strings.ToUpper(method) + " " + path
				if out[key] == nil {
					out[key] = map[string]string{}
				}
				out[key][code] = refName(t, schemaMap)
			}
		}
	}
	return out
}

// Fora do typesense nenhuma resposta de erro aponta para models.ErrorResponse
// ({message, code}), que nenhum handler dessas rotas devolve; as rotas de
// typesense seguem com ele, que é o que o handleError delas responde.
func TestSpec_ErrorResponses_OnlyTypesenseUsesMessageAndCode(t *testing.T) {
	for name, load := range specLoaders() {
		t.Run(name, func(t *testing.T) {
			refs := errorSchemaRefs(t, load(t))

			var wrong []string
			typesenseOps := 0
			for op, byCode := range refs {
				path := op[strings.Index(op, " ")+1:]
				isTypesense := strings.HasPrefix(path, typesensePathPrefix)
				if isTypesense {
					typesenseOps++
				}
				for code, ref := range byCode {
					switch {
					case isTypesense && ref != "models.ErrorResponse":
						wrong = append(wrong, fmt.Sprintf("%s %s: %s (esperado models.ErrorResponse)", op, code, ref))
					case !isTypesense && ref == "models.ErrorResponse":
						wrong = append(wrong, fmt.Sprintf("%s %s: models.ErrorResponse (a API responde {\"error\": ...})", op, code))
					}
				}
			}
			sort.Strings(wrong)
			assert.Empty(t, wrong, "respostas de erro com o schema errado")
			assert.Equal(t, 4, typesenseOps, "as 4 operações de typesense documentam o erro")
		})
	}
}

// Os schemas de erro descrevem o corpo real: {error} (e field, onde o handler o
// devolve) para as rotas, {message, code} para o typesense.
func TestSpec_ErrorSchemas_DescribeRealBodies(t *testing.T) {
	for name, load := range specLoaders() {
		t.Run(name, func(t *testing.T) {
			s := load(t)

			apiError := asMap(t, s.definition(t, "response.ErrorResponse")["properties"], "response.ErrorResponse.properties")
			assert.Equal(t, "string", asMap(t, apiError["error"], "error")["type"])
			assert.NotContains(t, apiError, "message")

			withField := asMap(t, s.definition(t, "response.ErrorWithField")["properties"], "response.ErrorWithField.properties")
			assert.Contains(t, withField, "error")
			assert.Contains(t, withField, "field")

			typesense := asMap(t, s.definition(t, "models.ErrorResponse")["properties"], "models.ErrorResponse.properties")
			assert.Contains(t, typesense, "message")
			assert.Contains(t, typesense, "code")
		})
	}
}

// Amostra de rotas de cursos, empregos, MEI e catálogos que respondem
// {"error": ...}. As de empregos devolvem também o campo da constraint violada
// (o handler monta o corpo com "field"), por isso apontam para ErrorWithField.
func TestSpec_ErrorResponses_RoutesThatReplyErrorKey(t *testing.T) {
	want := []struct {
		op     string
		codes  map[string]string
		reason string
	}{
		{"GET /api/public/courses/{courseId}", map[string]string{"400": "response.ErrorResponse", "404": "response.ErrorResponse"}, "detalhe público de curso"},
		{"POST /api/v1/courses", map[string]string{"400": "response.ErrorResponse"}, "criação de curso"},
		{"POST /api/v1/empregos", map[string]string{"400": "response.ErrorWithField", "500": "response.ErrorWithField"}, "o handler devolve o campo"},
		{"PUT /api/v1/empregos/{id}", map[string]string{"400": "response.ErrorWithField", "500": "response.ErrorWithField"}, "o handler devolve o campo"},
		{"GET /api/v1/empregos/{id}", map[string]string{"404": "response.ErrorResponse"}, "detalhe de emprego"},
		{"GET /api/v1/acessibilidades/{id}", map[string]string{"400": "response.ErrorResponse", "404": "response.ErrorResponse"}, "catálogo"},
		{"POST /api/v1/oportunidades-mei", map[string]string{"400": "response.ErrorResponse"}, "MEI"},
	}
	for name, load := range specLoaders() {
		t.Run(name, func(t *testing.T) {
			refs := errorSchemaRefs(t, load(t))
			for _, w := range want {
				got, ok := refs[w.op]
				require.True(t, ok, "%s (%s) sem resposta de erro com corpo", w.op, w.reason)
				for code, ref := range w.codes {
					assert.Equal(t, ref, got[code], "%s %s (%s)", w.op, code, w.reason)
				}
			}
		})
	}
}
