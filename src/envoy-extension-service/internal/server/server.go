// Package server wires and registers all gRPC services.
package server

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	envoy_service_auth_v3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	envoy_service_proc_v3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"

	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/config"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/proto/management"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/service"
)

// New returns a gRPC server with all extension services registered.
func New(cfg *config.Config) (*grpc.Server, func(), error) {
	var gs *grpc.Server
	if cfg.Auth.Enabled {
		v, err := service.NewJWTValidator(cfg)
		if err != nil {
			return nil, nil, err
		}
		authInteceptor := AuthUnaryServerInterceptor(v)
		gs = grpc.NewServer(grpc.UnaryInterceptor(authInteceptor))
	} else {
		gs = grpc.NewServer()
	}
	var cleanups []func()

	// gRPC health service, used by load balancers / readiness probes.
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(gs, hs)

	meteringSvc, err := service.NewExternalProcessorMeteringService(cfg)
	if err != nil {
		return nil, nil, err
	}
	envoy_service_proc_v3.RegisterExternalProcessorServer(gs, meteringSvc)

	if cfg.Auth.Enabled {
		authSvc, err := service.NewAuthService(cfg)
		if err != nil {
			return nil, nil, err
		}
		envoy_service_auth_v3.RegisterAuthorizationServer(gs, authSvc)
		cleanups = append(cleanups, authSvc.Cleanup)

		managementSvc, err := service.NewKeyManagementService(cfg)
		if err != nil {
			return nil, nil, err
		}
		management.RegisterManagementServiceServer(gs, managementSvc)
		cleanups = append(cleanups, managementSvc.Cleanup)
	}

	return gs, func() { runCleanups(cleanups) }, nil
}

func runCleanups(fs []func()) {
	for _, f := range fs {
		f()
	}
}

func AuthUnaryServerInterceptor(validator *service.JWTValidator) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		var err error

		if strings.HasPrefix(info.FullMethod, fmt.Sprintf("/%s", management.ManagementService_ServiceDesc.ServiceName)) {
			// only perform auth on management endpoints
			ctx, err = validator.AuthFunc()(ctx)
			if err != nil {
				return nil, err
			}
		}

		return handler(ctx, req)
	}
}
