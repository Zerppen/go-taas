package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

func uploadRequestWithParams(method, target, id, part string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	ctx := context.WithValue(req.Context(), uploadRouteParams{}, map[string]string{
		"id": id, "n": part,
	})
	return req.WithContext(ctx)
}

func TestModelUploadSessionHandlers(t *testing.T) {
	api := &stubUploadAPI{createView: &ModelUploadSessionView{UploadID: "u-1", State: "uploading"}}
	s := &commonServer{modelUploadSession: api}

	rec := httptest.NewRecorder()
	s.uploadSessionCreateHandler(rec,
		httptest.NewRequest(http.MethodPost, "/uploads", strings.NewReader(`{"name":"model"}`)))
	assert.Equal(t, http.StatusCreated, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionCreateHandler(rec,
		httptest.NewRequest(http.MethodPost, "/uploads", strings.NewReader(`{`)))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	rec = httptest.NewRecorder()
	(&commonServer{}).uploadSessionCreateHandler(rec,
		httptest.NewRequest(http.MethodPost, "/uploads", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionGetHandler(rec,
		uploadRequestWithParams(http.MethodGet, "/uploads/u-1", "u-1", "", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionListHandler(rec,
		httptest.NewRequest(http.MethodGet, "/uploads?limit=2", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionPartsHandler(rec,
		uploadRequestWithParams(http.MethodGet, "/uploads/u-1/parts", "u-1", "", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionPartHandler(rec,
		uploadRequestWithParams(http.MethodPut, "/uploads/u-1/parts/2", "u-1", "2", strings.NewReader("x")))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionPartHandler(rec,
		uploadRequestWithParams(http.MethodPut, "/uploads/u-1/parts/x", "u-1", "x", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionCompleteHandler(rec,
		uploadRequestWithParams(http.MethodPost, "/uploads/u-1:complete", "u-1", "", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionInterruptHandler(rec,
		uploadRequestWithParams(http.MethodPost, "/uploads/u-1:interrupt", "u-1", "", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.uploadSessionCancelHandler(rec,
		uploadRequestWithParams(http.MethodDelete, "/uploads/u-1", "u-1", "", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestModelUploadErrorMapping(t *testing.T) {
	code, message := modelUploadError(nil)
	assert.Equal(t, int(apierrors.CodeModelPathInvalid), code)
	assert.Empty(t, message)

	code, message = modelUploadError(apierrors.Newf(apierrors.CodeModelPathInvalid, "bad path"))
	assert.Equal(t, int(apierrors.CodeModelPathInvalid), code)
	assert.Equal(t, "bad path", message)

	code, message = modelUploadError(context.Canceled)
	assert.Equal(t, int(apierrors.CodeModelPathInvalid), code)
	assert.Contains(t, message, "cancelled")

	code, message = modelUploadError(errors.New("other"))
	assert.Equal(t, int(apierrors.CodeModelPathInvalid), code)
	assert.Equal(t, "other", message)
}
