package v1_test

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	v1 "github.com/prefeitura-rio/app-go-api/internal/handlers/v1"
)

// countingReader conta quantos bytes do corpo da requisição o handler leu.
type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

type repeatByteReader byte

func (b repeatByteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

// streamingMultipartBody gera, sem materializar em memória, um multipart/form-data
// com um único campo "file" de fileSize bytes.
func streamingMultipartBody(t *testing.T, filename string, fileSize int64) (io.Reader, string) {
	t.Helper()
	head := new(bytes.Buffer)
	writer := multipart.NewWriter(head)
	if _, err := writer.CreateFormFile("file", filename); err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	tail := "\r\n--" + writer.Boundary() + "--\r\n"
	body := io.MultiReader(
		bytes.NewReader(head.Bytes()),
		io.LimitReader(repeatByteReader('a'), fileSize),
		bytes.NewReader([]byte(tail)),
	)
	return body, writer.FormDataContentType()
}

func newImportRouter() (*gin.Engine, *MockJobService) {
	gin.SetMode(gin.TestMode)
	mockJobService := new(MockJobService)
	handler := v1.NewInscricaoHandler(new(MockInscricaoService), mockJobService, new(MockCursoRepository))
	r := gin.New()
	r.POST("/api/v1/courses/:courseId/enrollments/import", handler.Import)
	return r, mockJobService
}

func TestInscricaoHandler_Import_OversizedUpload_StopsReadingAtLimit(t *testing.T) {
	r, mockJobService := newImportRouter()

	const uploadSize = int64(64 << 20) // 64MB: acima do limite e do MaxMultipartMemory padrão (32MB)
	body, contentType := streamingMultipartBody(t, "enrollments.csv", uploadSize)
	counter := &countingReader{r: body}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", counter)
	req.ContentLength = -1 // sem Content-Length: o limite precisa valer durante a leitura
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
	assert.Contains(t, w.Body.String(), "Arquivo muito grande")
	// O handler não pode consumir o upload inteiro: lê no máximo o limite do corpo
	// (arquivo de 10MB + margem do envelope multipart) mais um buffer de leitura.
	assert.LessOrEqual(t, counter.n.Load(), int64(12<<20), "bytes lidos do corpo")
	mockJobService.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestInscricaoHandler_Import_OversizedContentLength_RejectedWithoutReading(t *testing.T) {
	r, mockJobService := newImportRouter()

	const uploadSize = int64(64 << 20)
	body, contentType := streamingMultipartBody(t, "enrollments.csv", uploadSize)
	counter := &countingReader{r: body}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", counter)
	req.ContentLength = uploadSize + 512
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
	assert.Contains(t, w.Body.String(), "Arquivo muito grande")
	assert.Equal(t, int64(0), counter.n.Load(), "nenhum byte do corpo deve ser lido")
	mockJobService.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestInscricaoHandler_Import_FileJustAbove10MBWithinBodyMargin_Rejected(t *testing.T) {
	r, mockJobService := newImportRouter()

	body, contentType := streamingMultipartBody(t, "enrollments.csv", int64(10<<20)+512*1024)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
	assert.Contains(t, w.Body.String(), "Arquivo muito grande")
	mockJobService.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestInscricaoHandler_Import_FileExactly10MB_PassesSizeValidation(t *testing.T) {
	r, mockJobService := newImportRouter()
	mockJobService.On("Create", mock.Anything, mock.AnythingOfType("*models.Job")).
		Return(errors.New("database error"))

	body, contentType := streamingMultipartBody(t, "enrollments.csv", int64(10<<20))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/courses/1/enrollments/import", body)
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	// Passou da validação de tamanho e chegou à criação do job (que falha no mock).
	assert.Equal(t, http.StatusInternalServerError, w.Code, "body: %s", w.Body.String())
	assert.Contains(t, w.Body.String(), "Erro ao criar job")
	mockJobService.AssertExpectations(t)
}
