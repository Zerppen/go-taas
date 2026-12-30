package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/mq"
)

func TestComponentAdaptersAndClose(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	redisClient := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	mqClient := mq.NewFake()
	c := &components{db: db, redis: redisClient, mq: mqClient}

	require.NotNil(t, c.DB())
	assert.Same(t, db, c.DB().GormDB())
	require.NotNil(t, c.Redis())
	assert.Same(t, redisClient, c.Redis().Client())
	require.NotNil(t, c.MQ())
	assert.Same(t, mqClient, c.MQ().Client())
	require.NoError(t, c.MQ().Publish(context.Background(), "test.subject", []byte(`{}`), nil))

	c.Close()
	c.Close() // a second close is harmless

	empty := newComponents(nil, Options{})
	require.NotNil(t, empty)
	assert.Nil(t, empty.DB())
	assert.Nil(t, empty.Redis())
	assert.Nil(t, empty.MQ())
	empty.Close()

	disabled := newComponents(&config.Configuration{}, Options{})
	require.NotNil(t, disabled)
	disabled.Close()
}

type fakeServingCatalog struct {
	routes map[string]string
	err    error
}

type fakeServingService struct {
	routes map[string]string
}

func (f *fakeServingService) AttachToServer(*grpc.Server) {}
func (f *fakeServingService) ServiceName() string         { return "fake-serving" }
func (f *fakeServingService) ServingModelRoutes(context.Context) (map[string]string, error) {
	return f.routes, nil
}

func TestInitServingModelsRegistersCatalog(t *testing.T) {
	s := &commonServer{
		services:   []Service{&fakeServingService{routes: map[string]string{"qwen": "svc-a"}}},
		monitorMux: http.NewServeMux(),
	}
	s.initServingModels(func(h http.HandlerFunc) http.HandlerFunc { return h })
	rec := httptest.NewRecorder()
	s.monitorMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, servingModelsPath, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	s.SetSessionRolesResolver(nil)
}

func (f fakeServingCatalog) ServingModelRoutes(context.Context) (map[string]string, error) {
	return f.routes, f.err
}

func TestServingModelsHandler(t *testing.T) {
	s := &commonServer{}
	handler := s.servingModelsHandler(fakeServingCatalog{
		routes: map[string]string{"qwen": "svc-a"},
	})
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, servingModelsPath, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"qwen":"svc-a"`)

	rec = httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, servingModelsPath, nil))
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)

	rec = httptest.NewRecorder()
	s.servingModelsHandler(fakeServingCatalog{err: errors.New("db down")}).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, servingModelsPath, nil))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestRegistrationHelpersCoverEmptyAndConfiguredPaths(_ *testing.T) {
	s := &commonServer{gatewayMux: runtime.NewServeMux()}
	s.registerServiceHTTPRoutes()
	s.registerUploadRoute()
	s.registerImageUploadTaskRoutes()

	s.SetImageUpload(func(context.Context, ImageUploadRequest) (*ImageUploadResult, error) {
		return &ImageUploadResult{}, nil
	})
	s.SetImageUploadTasks(&fakeUploadTasks{})
	s.registerUploadRoute()
	s.registerImageUploadTaskRoutes()

	s.initGateway()

	s.grpcServer = grpc.NewServer()
	s.components = &components{}
	s.shutdown()
}
