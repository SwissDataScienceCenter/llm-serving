package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	envoy_api_v3_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_service_auth_v3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/config"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/db"
	"google.golang.org/genproto/googleapis/rpc/code"
	"google.golang.org/genproto/googleapis/rpc/status"
)

type CustomAuthService struct {
	cfg          *config.Config
	pool         *pgxpool.Pool
	jwtValidator *JWTValidator
	envoy_service_auth_v3.UnimplementedAuthorizationServer
}

func NewAuthService(cfg *config.Config) (*CustomAuthService, error) {
	ctx := context.Background()
	connStr := fmt.Sprintf(
		"host=%s port=%d dbname=%s user=%s password=%s sslmode=disable",
		cfg.Auth.DB.Host,
		cfg.Auth.DB.Port,
		cfg.Auth.DB.DBName,
		cfg.Auth.DB.User,
		cfg.Auth.DB.Password,
	)
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		return nil, err
	}
	v, err := NewJWTValidator(cfg)
	if err != nil {
		return nil, err
	}

	return &CustomAuthService{cfg: cfg, pool: pool, jwtValidator: v}, nil
}

func (a *CustomAuthService) Cleanup() {
	a.pool.Close()
}

// Envoy auth check endpoint
func (a *CustomAuthService) Check(
	ctx context.Context,
	req *envoy_service_auth_v3.CheckRequest,
) (*envoy_service_auth_v3.CheckResponse, error) {
	authorization := req.Attributes.Request.Http.Headers["authorization"]
	if a.cfg.Debug {
		slog.Info("Got authorization header", "authorization", authorization)
	}
	extracted := strings.Fields(authorization)

	if len(extracted) == 2 && extracted[0] == "Bearer" {
		if strings.HasPrefix(extracted[1], "sdsc-") {
			return a.handleApiKey(ctx, extracted[1]), nil
		} else {
			return a.handleJWT(extracted[1]), nil
		}
	}

	return unauthResponse("missing or invalid authorization"), nil
}

// Check api key in DB
func (a *CustomAuthService) handleApiKey(ctx context.Context, key string) *envoy_service_auth_v3.CheckResponse {
	q := db.New(a.pool)
	k, err := q.GetKey(ctx, key)
	if err != nil {
		return unauthResponse("unknown key")
	}

	if k.ExpiresAt.Time.Before(time.Now()) {
		return unauthResponse("key expired")

	}

	customer_id := k.UserCustomerID
	if k.ProjectCustomerID.Valid {
		customer_id = k.ProjectCustomerID.String
	}

	return okResponse(k.Sub, k.Name, k.Email, customer_id)
}

// Validate JWT and extract customer ID
func (a *CustomAuthService) handleJWT(jwt string) *envoy_service_auth_v3.CheckResponse {
	claims, err := a.jwtValidator.validate(jwt)
	if err != nil {
		return unauthResponse(err.Error())
	}

	return okResponse(claims.Subject, claims.Name, claims.Email, claims.CustomerId)
}

func okResponse(sub, name, email, customer_id string) *envoy_service_auth_v3.CheckResponse {
	return &envoy_service_auth_v3.CheckResponse{
		Status: &status.Status{
			Code: int32(code.Code_OK),
		},
		HttpResponse: &envoy_service_auth_v3.CheckResponse_OkResponse{
			OkResponse: &envoy_service_auth_v3.OkHttpResponse{
				Headers: []*envoy_api_v3_core.HeaderValueOption{
					{
						Header: &envoy_api_v3_core.HeaderValue{
							Key:   "x-sub",
							Value: sub,
						},
					},
					{
						Header: &envoy_api_v3_core.HeaderValue{
							Key:   "x-name",
							Value: name,
						},
					},
					{
						Header: &envoy_api_v3_core.HeaderValue{
							Key:   "x-email",
							Value: email,
						},
					},
					{
						Header: &envoy_api_v3_core.HeaderValue{
							Key:   "x-customer-id",
							Value: customer_id,
						},
					},
				},
			},
		},
	}
}
func unauthResponse(reason string) *envoy_service_auth_v3.CheckResponse {
	return &envoy_service_auth_v3.CheckResponse{
		Status: &status.Status{
			Code: int32(code.Code_UNAUTHENTICATED),
		},
		HttpResponse: &envoy_service_auth_v3.CheckResponse_DeniedResponse{
			DeniedResponse: &envoy_service_auth_v3.DeniedHttpResponse{
				Body: reason,
			},
		},
	}

}
