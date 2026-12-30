package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// failingUploadAPI lets the model-upload handlers take every error branch.
type failingUploadAPI struct{ err error }

func (f failingUploadAPI) CreateUploadSession(context.Context, ModelUploadCreateRequest) (*ModelUploadSessionView, error) {
	return nil, f.err
}
func (f failingUploadAPI) GetUploadSession(context.Context, string) (*ModelUploadSessionView, error) {
	return nil, f.err
}
func (f failingUploadAPI) ListUploadSessions(context.Context, int) ([]*ModelUploadSessionView, error) {
	return nil, f.err
}
func (f failingUploadAPI) ListUploadedParts(context.Context, string) ([]int, error) {
	return nil, f.err
}
func (f failingUploadAPI) UploadPart(context.Context, string, int, io.Reader, int64) error {
	return f.err
}
func (f failingUploadAPI) CompleteUploadSession(context.Context, string) (*ModelUploadSessionView, error) {
	return nil, f.err
}
func (f failingUploadAPI) MarkUploadInterrupted(context.Context, string) error {
	return f.err
}
func (f failingUploadAPI) CancelUploadSession(context.Context, string) error {
	return f.err
}

func TestModelUploadSessionHandlersMapErrors(t *testing.T) {
	s := &commonServer{modelUploadSession: failingUploadAPI{err: errors.New("storage down")}}
	reqs := []struct {
		name string
		run  func(*httptest.ResponseRecorder)
	}{
		{"create", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionCreateHandler(rec, httptest.NewRequest(http.MethodPost, "/uploads", strings.NewReader(`{}`)))
		}},
		{"get", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionGetHandler(rec, uploadRequestWithParams(http.MethodGet, "/uploads/u-1", "u-1", "", nil))
		}},
		{"list", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionListHandler(rec, httptest.NewRequest(http.MethodGet, "/uploads?limit=bad", nil))
		}},
		{"parts", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionPartsHandler(rec, uploadRequestWithParams(http.MethodGet, "/uploads/u-1/parts", "u-1", "", nil))
		}},
		{"part", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionPartHandler(rec, uploadRequestWithParams(http.MethodPut, "/uploads/u-1/parts/1", "u-1", "1", strings.NewReader("x")))
		}},
		{"complete", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionCompleteHandler(rec, uploadRequestWithParams(http.MethodPost, "/uploads/u-1:complete", "u-1", "", nil))
		}},
		{"interrupt", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionInterruptHandler(rec, uploadRequestWithParams(http.MethodPost, "/uploads/u-1:interrupt", "u-1", "", nil))
		}},
		{"cancel", func(rec *httptest.ResponseRecorder) {
			s.uploadSessionCancelHandler(rec, uploadRequestWithParams(http.MethodDelete, "/uploads/u-1", "u-1", "", nil))
		}},
	}
	for _, tc := range reqs {
		rec := httptest.NewRecorder()
		tc.run(rec)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, tc.name)
		assert.Contains(t, rec.Body.String(), "storage down", tc.name)
	}
	assert.Empty(t, param(httptest.NewRequest(http.MethodGet, "/", nil), "id"))
}

func TestGatewayErrorHelpers(t *testing.T) {
	key, ok := FVTHeaderMatcher("X-Organization-Id")
	require.True(t, ok)
	assert.Equal(t, "x-organization-id", key)

	md := PathMetadataAnnotator(context.Background(),
		httptest.NewRequest(http.MethodGet, "/api/v1/admin/quotas", nil))
	assert.Equal(t, []string{"/api/v1/admin/quotas"}, md.Get("x-request-path"))

	req := httptest.NewRequest(http.MethodGet, "/models", nil)
	req.Header.Set("X-Forwarded-For", "198.51.100.7, 10.0.0.1")
	req.Header.Set("User-Agent", "console-test")
	md = ClientMetadataAnnotator(context.Background(), req)
	assert.Equal(t, []string{"198.51.100.7"}, md[ClientIPMetadataKey])
	assert.Equal(t, []string{"console-test"}, md[ClientUserAgentMetadataKey])
}

func TestResolvePluginPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugin.wasm")
	require.NoError(t, os.WriteFile(path, []byte("wasm"), 0o600))
	got, err := resolvePluginPath(path)
	require.NoError(t, err)
	assert.Equal(t, path, got)

	_, err = resolvePluginPath(filepath.Join(t.TempDir(), "missing.wasm"))
	require.Error(t, err)
}

func TestImageUploadErrorMapping(t *testing.T) {
	code, message := imageUploadError(apierrors.Newf(apierrors.CodeImageReferenceInvalid, "bad image"))
	assert.Equal(t, int(apierrors.CodeImageReferenceInvalid), code)
	assert.Equal(t, "bad image", message)

	code, message = imageUploadError(context.Canceled)
	assert.Equal(t, int(apierrors.CodeImageReferenceInvalid), code)
	assert.Contains(t, message, "cancelled")

	code, message = imageUploadError(errors.New("disk full"))
	assert.Equal(t, int(apierrors.CodeImageReferenceInvalid), code)
	assert.Equal(t, "disk full", message)
}

func TestImageUploadTaskCancelRejectsBadRequests(t *testing.T) {
	s := &commonServer{imageUploadTasks: &fakeUploadTasks{cancelErr: errors.New("not running")}}
	rec := httptest.NewRecorder()
	s.imageUploadTaskCancelHandler(rec,
		uploadRequestWithParams(http.MethodDelete, "/tasks/", "", "", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "invalid upload task id")

	rec = httptest.NewRecorder()
	s.imageUploadTaskCancelHandler(rec,
		uploadRequestWithParams(http.MethodDelete, "/tasks/t-1", "t-1", "", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "not running")
}
