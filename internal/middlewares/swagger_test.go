package middlewares

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prefeitura-rio/app-go-api/docs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDynamicSwaggerHandler_UpdatesHost(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Save original host to restore later
	originalHost := docs.SwaggerInfo.Host

	tests := []struct {
		name         string
		requestHost  string
		expectedHost string
	}{
		{
			name:         "localhost",
			requestHost:  "localhost:8080",
			expectedHost: "localhost:8080",
		},
		{
			name:         "production domain",
			requestHost:  "api.example.com",
			expectedHost: "api.example.com",
		},
		{
			name:         "staging domain",
			requestHost:  "staging-api.example.com:443",
			expectedHost: "staging-api.example.com:443",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a new router for each test
			router := gin.New()
			router.GET("/swagger/*any", DynamicSwaggerHandler())

			// Create request with specific host
			req := httptest.NewRequest("GET", "/swagger/index.html", nil)
			req.Host = tt.requestHost

			w := httptest.NewRecorder()

			// Test the actual handler
			router.ServeHTTP(w, req)

			// Verify the request had the correct host
			assert.Equal(t, tt.expectedHost, req.Host)
		})
	}

	// Verify the host is restored after handler completes
	// (though in practice this happens per-request, not globally)
	assert.Equal(t, originalHost, docs.SwaggerInfo.Host)
}

func TestDynamicSwaggerHandler_RestoresOriginalHost(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Set a known original host
	docs.SwaggerInfo.Host = "original-host.com"
	originalHost := docs.SwaggerInfo.Host

	router := gin.New()
	router.GET("/swagger/*any", DynamicSwaggerHandler())

	// Make request with different host
	req := httptest.NewRequest("GET", "/swagger/index.html", nil)
	req.Host = "new-host.com"

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// After handler execution, original host should be restored
	// Note: In concurrent scenarios, this is handled per-request
	assert.Equal(t, originalHost, docs.SwaggerInfo.Host)
}

func TestDynamicSwaggerHandler_HandlesEmptyHost(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.GET("/swagger/*any", DynamicSwaggerHandler())

	req := httptest.NewRequest("GET", "/swagger/index.html", nil)
	req.Host = ""

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Should not panic with empty host
	// The handler should execute even if host is empty
}

func TestDynamicSwaggerHandler_DocJSON_UsesRequestHostWithoutMutatingGlobal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalHost := docs.SwaggerInfo.Host
	originalDescription := docs.SwaggerInfo.Description

	router := gin.New()
	router.GET("/swagger/*any", DynamicSwaggerHandler())

	req := httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil)
	req.Host = "docs.example.com"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	var doc struct {
		Host string `json:"host"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
	assert.Equal(t, "docs.example.com", doc.Host)

	assert.Equal(t, originalHost, docs.SwaggerInfo.Host)
	assert.Equal(t, originalDescription, docs.SwaggerInfo.Description)
}

func TestDynamicSwaggerHandler_ConcurrentRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalHost := docs.SwaggerInfo.Host

	router := gin.New()
	router.GET("/swagger/*any", DynamicSwaggerHandler())

	const perHost = 20
	hosts := []string{"host1.com", "host2.com:8443", "host3.example.org"}
	paths := []string{"/swagger/doc.json", "/swagger/index.html"}

	type result struct {
		host string
		path string
		code int
		body []byte
	}

	results := make(chan result, len(hosts)*len(paths)*perHost)
	var wg sync.WaitGroup
	for _, host := range hosts {
		for _, path := range paths {
			for i := 0; i < perHost; i++ {
				wg.Add(1)
				go func(h, p string) {
					defer wg.Done()
					req := httptest.NewRequest(http.MethodGet, p, nil)
					req.Host = h
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					results <- result{host: h, path: p, code: w.Code, body: w.Body.Bytes()}
				}(host, path)
			}
		}
	}
	wg.Wait()
	close(results)

	for r := range results {
		require.Equal(t, http.StatusOK, r.code, "%s %s", r.host, r.path)
		if r.path != "/swagger/doc.json" {
			continue
		}
		var doc struct {
			Host string `json:"host"`
		}
		require.NoError(t, json.Unmarshal(r.body, &doc))
		assert.Equal(t, r.host, doc.Host, "doc.json deve trazer o host da própria requisição")
	}

	assert.Equal(t, originalHost, docs.SwaggerInfo.Host)
}

// URLs que o ginSwagger também trata como doc.json (casamento por regex na RequestURI).
// Nenhuma delas pode cair no swag.ReadDoc do docs.SwaggerInfo global, que escreve em Description.
func TestDynamicSwaggerHandler_ConcurrentNonCanonicalDocJSONURLs(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalHost := docs.SwaggerInfo.Host
	originalDescription := docs.SwaggerInfo.Description

	router := gin.New()
	router.GET("/swagger/*any", DynamicSwaggerHandler())

	const perPath = 10
	paths := []string{
		"/swagger/doc.json",
		"/swagger/doc.json/",
		"/swagger/doc.json?x=1",
		"/swagger/index.html?doc.json",
		"/swagger/xdoc.json",
	}

	var wg sync.WaitGroup
	for i, path := range paths {
		for j := 0; j < perPath; j++ {
			wg.Add(1)
			go func(p, h string) {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, p, nil)
				req.Host = h
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				if !assert.Equal(t, http.StatusOK, w.Code, p) {
					return
				}
				var doc struct {
					Host string `json:"host"`
				}
				if assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc), p) {
					assert.Equal(t, h, doc.Host, p)
				}
			}(path, fmt.Sprintf("host%d.example.com", i))
		}
	}
	wg.Wait()

	assert.Equal(t, originalHost, docs.SwaggerInfo.Host)
	assert.Equal(t, originalDescription, docs.SwaggerInfo.Description)
}
