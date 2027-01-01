package svc

import (
	"context"

	"github.com/wujunhui99/agents_im/service/credit/internal/config"
	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
	"github.com/wujunhui99/agents_im/service/credit/internal/handler"
)

// ServiceContext owns the long-lived dependencies of the credit service.
type ServiceContext struct {
	Config  config.Config
	Store   *credit.PostgresStore
	Service *credit.Service
	Handler *handler.Handler
}

// NewServiceContext opens PostgreSQL and wires the domain/HTTP layers.
func NewServiceContext(ctx context.Context, cfg config.Config) (*ServiceContext, error) {
	store, err := credit.NewPostgresStore(ctx, cfg.DataSource, cfg.Schema)
	if err != nil {
		return nil, err
	}
	service := credit.NewService(store)
	authenticator := handler.NewAuthenticator(handler.AuthConfig{
		JWTSecret:       cfg.Auth.AccessSecret,
		JWTAccessExpire: cfg.Auth.AccessExpire,
		AdminToken:      cfg.Admin.Token,
		InternalToken:   cfg.Internal.Token,
	})
	return &ServiceContext{
		Config:  cfg,
		Store:   store,
		Service: service,
		Handler: handler.NewHandler(service, authenticator),
	}, nil
}

// Close releases the database pool.
func (s *ServiceContext) Close() {
	if s != nil && s.Store != nil {
		s.Store.Close()
	}
}
