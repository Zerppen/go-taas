// Platform billing defaults and organization provisioning, end to end
// through the gateway: the platform default mode is editable and a newly
// created organization opens its account in that mode.

package fvt

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/grpcmiddleware"
	"github.com/go-taas/go-taas/pkg/server"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
	runtimev1 "github.com/go-taas/go-taas/proto/taas/runtime/v1"
	tenancyv1 "github.com/go-taas/go-taas/proto/taas/tenancy/v1"
	"github.com/go-taas/go-taas/services/billing"
	runtimesvc "github.com/go-taas/go-taas/services/runtime"
	"github.com/go-taas/go-taas/services/tenancy"
)

type platformBillingFvtEnv struct {
	db *gorm.DB
	gw *httptest.Server
}

func newPlatformBillingFvtEnv(t *testing.T) *platformBillingFvtEnv {
	t.Helper()
	cfg := &config.Configuration{}
	cfg.Billing.Currency = "USD"
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(&config.Configuration{}) })

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "platform-billing.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, tenancy.MigrateSchemaForFVT(db))
	require.NoError(t, billing.MigrateSchemaForFVT(db))
	require.NoError(t, runtimesvc.MigrateSchemaForFVT(db))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	runtimeSvc := runtimesvc.NewForFVT(db, nil)
	roles := fakeRoles{roles: []string{tenancy.RolePlatformAdmin}}
	tenancySvc := tenancy.NewForFVT(db)
	tenancySvc.SetSessionRolesResolver(roles)
	runtimeSvc.SetPlatformAdminGuard(tenancySvc)
	billingSvc := billing.NewForFVT(db, nil)
	billingSvc.SetPlatformBillingModeProvider(runtimeSvc)
	tenancySvc.SetBillingAccountProvisioner(billingSvc)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcSrv := grpc.NewServer(grpc.ChainUnaryInterceptor(
		fvtRolesInterceptor(),
		grpcmiddleware.UnaryServerInterceptor(),
	))
	t.Cleanup(grpcSrv.Stop)
	tenancyv1.RegisterTenancyServiceServer(grpcSrv, tenancySvc)
	billingv1.RegisterBillingServiceServer(grpcSrv, billingSvc)
	runtimev1.RegisterRuntimeServiceServer(grpcSrv, runtimeSvc)
	go func() { _ = grpcSrv.Serve(ln) }()

	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	mux := runtime.NewServeMux(runtime.WithIncomingHeaderMatcher(server.FVTHeaderMatcher))
	require.NoError(t, tenancyv1.RegisterTenancyServiceHandler(context.Background(), mux, conn))
	require.NoError(t, billingv1.RegisterBillingServiceHandler(context.Background(), mux, conn))
	require.NoError(t, runtimev1.RegisterRuntimeServiceHandler(context.Background(), mux, conn))
	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return &platformBillingFvtEnv{db: db, gw: gw}
}

func (e *platformBillingFvtEnv) call(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, e.gw.URL+path, reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.gw.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestFVTPlatformBillingDefaultProvisionsNewOrganizations covers the
// platform default and the organization-creation hook together.
func TestFVTPlatformBillingDefaultProvisionsNewOrganizations(t *testing.T) {
	env := newPlatformBillingFvtEnv(t)

	// The installation starts in prepaid.
	code, body := env.call(t, http.MethodGet, "/api/v1/admin/platform-billing-settings", nil)
	require.Equal(t, http.StatusOK, code, "get: %v", body)
	assert.Equal(t, "prepaid", body["defaultBillingMode"])

	// Switch the default to postpaid.
	code, body = env.call(t, http.MethodPut, "/api/v1/admin/platform-billing-settings",
		map[string]any{"defaultBillingMode": "postpaid"})
	require.Equal(t, http.StatusOK, code, "put: %v", body)
	assert.Equal(t, "postpaid", body["defaultBillingMode"])

	// A new organization opens its account in postpaid mode.
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/tenancy/organizations", map[string]any{
		"organizationId": "org-billing-post",
		"displayName":    "Postpaid Org",
	})
	require.Equal(t, http.StatusOK, code, "create org: %v", body)
	var mode string
	require.NoError(t, env.db.Table("accounts").Where("organization_id = ?", "org-billing-post").
		Pluck("mode", &mode).Error)
	assert.Equal(t, billing.AccountModePostpaid, mode)

	// Invalid values are rejected without changing the saved default.
	code, _ = env.call(t, http.MethodPut, "/api/v1/admin/platform-billing-settings",
		map[string]any{"defaultBillingMode": "hybrid"})
	assert.NotEqual(t, http.StatusOK, code)
	_, body = env.call(t, http.MethodGet, "/api/v1/admin/platform-billing-settings", nil)
	assert.Equal(t, "postpaid", body["defaultBillingMode"], "a rejected update leaves the default intact")

	// Back to prepaid: the next organization opens a prepaid account.
	code, body = env.call(t, http.MethodPut, "/api/v1/admin/platform-billing-settings",
		map[string]any{"defaultBillingMode": "prepaid"})
	require.Equal(t, http.StatusOK, code, "put prepaid: %v", body)
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/tenancy/organizations", map[string]any{
		"organizationId": "org-billing-pre",
		"displayName":    "Prepaid Org",
	})
	require.Equal(t, http.StatusOK, code, "create prepaid org: %v", body)
	mode = ""
	require.NoError(t, env.db.Table("accounts").Where("organization_id = ?", "org-billing-pre").
		Pluck("mode", &mode).Error)
	assert.Equal(t, billing.AccountModePrepaid, mode)
}
