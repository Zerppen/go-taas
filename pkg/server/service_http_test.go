package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type httpRouteTestService struct {
	handler http.Handler
}

func (s *httpRouteTestService) AttachToServer(*grpc.Server) {}
func (s *httpRouteTestService) ServiceName() string         { return "http-route-test" }
func (s *httpRouteTestService) HTTPRoutes() []HTTPRoute {
	return []HTTPRoute{{
		Method:  http.MethodPost,
		Path:    "/api/v1/billing/payment-callbacks/{channel}",
		Handler: s.handler,
	}}
}

func TestRegisterServiceHTTPRoutes(t *testing.T) {
	mux := runtime.NewServeMux()
	svc := &httpRouteTestService{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}
	require.NoError(t, RegisterServiceHTTPRoutes(mux, svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/billing/payment-callbacks/stripe-main", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// A GET is not a callback.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/billing/payment-callbacks/stripe-main", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.NotEqual(t, http.StatusOK, rec.Code)
}

func TestRegisterServiceHTTPRoutesSkipsServicesWithoutRoutes(t *testing.T) {
	mux := runtime.NewServeMux()
	require.NoError(t, RegisterServiceHTTPRoutes(mux, &stubService{}))
}
