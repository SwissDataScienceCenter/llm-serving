package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/config"
	"google.golang.org/grpc/metadata"
)

type AuthFunc func(ctx context.Context) (context.Context, error)

type claimsKey struct{}

type JWTValidator struct {
	JwksUrl   string
	Algorithm jwt.SigningMethod
	Issuer    string
	Keyfunc   jwt.Keyfunc
}

type ProjectClaim struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CustomerId string `json:"customer_id"`
}

type Claims struct {
	Subject    string
	Name       string
	Email      string
	CustomerId string
	Projects   []ProjectClaim
}

func NewJWTValidator(cfg *config.Config) (*JWTValidator, error) {
	alg := jwt.GetSigningMethod(cfg.Auth.JWKS.Algorithm)
	if alg == nil {
		return nil, fmt.Errorf("couldn't parse jwks algorithm")
	}

	jwks, err := keyfunc.NewDefault([]string{cfg.Auth.JWKS.Url})
	if err != nil {
		return nil, fmt.Errorf("failed to create keyfunc: %w", err)
	}

	return &JWTValidator{
		JwksUrl:   cfg.Auth.JWKS.Url,
		Algorithm: alg,
		Issuer:    cfg.Auth.JWKS.IssuerUrl,
		Keyfunc:   jwks.Keyfunc,
	}, nil
}
func (svc *JWTValidator) parseToken(token string) (*jwt.Token, error) {
	return jwt.Parse(
		token,
		svc.Keyfunc,
		jwt.WithValidMethods([]string{svc.Algorithm.Alg()}),
		jwt.WithIssuer(svc.Issuer),
	)
}

func (svc *JWTValidator) validate(tokenString string) (*Claims, error) {
	token, err := svc.parseToken(tokenString)
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("no claims in token")
	}

	sub, err := claims.GetSubject()
	if err != nil {
		return nil, err
	}
	var name string
	if name, ok = claims["name"].(string); !ok || name == "" {
		return nil, fmt.Errorf("no name in claims")
	}
	var email string
	if email, ok = claims["email"].(string); !ok || email == "" {
		return nil, fmt.Errorf("no email in claims")
	}
	var customer_id string
	if customer_id, ok = claims["customer_id"].(string); !ok || customer_id == "" {
		return nil, fmt.Errorf("no customer_id in claims")
	}
	projects, err := projectsFromClaims(claims)
	if err != nil {
		return nil, fmt.Errorf("couldn't load project data from claims")
	}

	return &Claims{Subject: sub, Name: name, Email: email, CustomerId: customer_id, Projects: projects}, nil
}

func (svc *JWTValidator) AuthFunc() AuthFunc {
	return func(ctx context.Context) (context.Context, error) {
		tokenString, err := extractToken(ctx)
		if err != nil {
			return nil, err
		}
		claims, err := svc.validate(tokenString)
		if err != nil {
			return ctx, err
		}

		ctx = context.WithValue(ctx, claimsKey{}, *claims)

		return ctx, nil
	}
}

func extractToken(ctx context.Context) (string, error) {
	var token string
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", fmt.Errorf("couldn't get metadata from request")
	}
	authMetaData := md.Get("authorization")
	if len(authMetaData) == 0 {
		return "", fmt.Errorf("no authorization header found in request")
	} else {
		token = strings.TrimPrefix(authMetaData[0], "Bearer ")
	}
	if token == "" {
		return token, fmt.Errorf("no Bearer token found in authorization header")
	}

	return token, nil
}

func projectsFromClaims(claims jwt.MapClaims) ([]ProjectClaim, error) {
	raw, ok := claims["projects"]
	if !ok {
		return nil, nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var projects []ProjectClaim
	if err := json.Unmarshal(buf, &projects); err != nil {
		return nil, err
	}
	return projects, nil
}

func GetClaims(ctx context.Context) (*Claims, error) {
	claims, ok := ctx.Value(claimsKey{}).(Claims)
	if !ok {
		return nil, fmt.Errorf("couldn't find claims in context")
	}
	return &claims, nil
}
