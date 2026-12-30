package server

import (
	"fmt"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"

	"github.com/go-taas/go-taas/pkg/logger"
)

// RegisterServiceHTTPRoutes mounts one service's raw HTTP routes on a gateway
// mux. It is shared by the server and by in-process verification tests that
// build their own gateway.
func RegisterServiceHTTPRoutes(mux *runtime.ServeMux, svc Service) error {
	withRoutes, ok := svc.(ServiceWithHTTPRoutes)
	if !ok {
		return nil
	}
	for _, route := range withRoutes.HTTPRoutes() {
		route := route
		if route.Handler == nil || route.Method == "" || route.Path == "" {
			return fmt.Errorf("register HTTP route for %s: incomplete route", svc.ServiceName())
		}
		if err := mux.HandlePath(route.Method, route.Path, func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
			route.Handler.ServeHTTP(w, r)
		}); err != nil {
			return fmt.Errorf("register HTTP route %s %s for %s: %w", route.Method, route.Path, svc.ServiceName(), err)
		}
	}
	return nil
}

// registerServiceHTTPRoutes wires every registered service's raw HTTP routes.
func (s *commonServer) registerServiceHTTPRoutes() {
	for _, svc := range s.services {
		if err := RegisterServiceHTTPRoutes(s.gatewayMux, svc); err != nil {
			logger.S().Fatalf("%v", err)
		}
	}
}
