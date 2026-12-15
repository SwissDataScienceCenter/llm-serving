package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/config"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/db"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/proto/management"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/proto/management/messages"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const KEY_SIZE = 128

type KeyManagementService struct {
	cfg  *config.Config
	pool *pgxpool.Pool
	management.UnimplementedManagementServiceServer
}

func NewKeyManagementService(cfg *config.Config) (*KeyManagementService, error) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.ConnStr())
	if err != nil {
		return nil, err
	}

	return &KeyManagementService{cfg: cfg, pool: pool}, nil
}

func (k *KeyManagementService) Cleanup() {
	k.pool.Close()
}

func (k *KeyManagementService) ListApiKeys(ctx context.Context, req *messages.ListApiKeysRequest) (*messages.ListApiKeysResponse, error) {
	q := db.New(k.pool)
	user, err := getOrCreateUser(ctx, q)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get or create user account: %v", err)
	}
	userkeys, err := q.GetUserKeys(ctx, user.ID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get keys: %v", err)
	}
	var rk []*messages.Key
	for _, kk := range userkeys {
		var pid *string
		if kk.ProjectID.Valid {
			st := kk.ProjectID.String()
			pid = &st
		}
		rk = append(rk, &messages.Key{
			Id:          kk.ID.String(),
			Description: kk.Description.String,
			ExpiresAt:   timestamppb.New(kk.ExpiresAt.Time),
			CustomerId:  kk.CustomerID,
			ProjectId:   pid,
		})
	}
	resp := messages.ListApiKeysResponse{Keys: rk}
	return &resp, nil
}

func (k *KeyManagementService) CreateKey(ctx context.Context, req *messages.CreateKeyRequest) (*messages.CreateKeyResponse, error) {
	q := db.New(k.pool)
	user, err := getOrCreateUser(ctx, q)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get or create user account: %v", err)
	}
	if req.Description == "" {
		return nil, status.Errorf(codes.InvalidArgument, "Description is required")
	}
	var p pgtype.UUID
	if req.ProjectId != nil {
		err = p.Scan(*req.ProjectId)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "couldn't parse project id: %v", err)
		}
		up, err := q.GetMemberProjects(ctx, user.ID)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "couldn't load member projects: %v", err)
		}
		contains := false
		for _, pi := range up {
			if pi.ProjectID == p {
				contains = true
				break
			}
		}
		if !contains {
			return nil, status.Errorf(codes.PermissionDenied, "User does not have access to this project or it does not exist")
		}
	}
	exp := time.Now().UTC().Add(k.cfg.Auth.DefaultExpiration)
	if req.ExpiresAt != nil {
		exp = req.ExpiresAt.AsTime().UTC()
	}

	key, err := generateApiKey(k.cfg.Auth.KeyPrefix)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't generate api key: %v", err)
	}

	_, err = q.AddApiKey(ctx, db.AddApiKeyParams{
		Apikey:      key,
		Description: pgtype.Text{String: req.Description, Valid: true},
		UserID:      user.ID,
		ProjectID:   p,
		ExpiresAt: pgtype.Timestamptz{
			Time:  exp,
			Valid: true,
		},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, status.Errorf(codes.AlreadyExists, "a key with this description already exists for this user")
		}
		return nil, status.Errorf(codes.Internal, "couldn't create api key: %v", err)
	}
	return &messages.CreateKeyResponse{
		Key: key,
	}, nil
}

func (k *KeyManagementService) RevokeKey(ctx context.Context, req *messages.RevokeKeyRequest) (*messages.RevokeKeyResponse, error) {
	q := db.New(k.pool)
	user, err := getOrCreateUser(ctx, q)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get or create user account: %v", err)
	}
	var id pgtype.UUID
	err = id.Scan(req.Id)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "couldn't parse key id: %v", err)
	}
	key, err := q.GetKeyById(ctx, id)
	if err != nil {
		return nil, status.Errorf(codes.NotFound, "couldn't load api key: %v", err)
	}

	if key.UserID != user.ID {
		return nil, status.Errorf(codes.PermissionDenied, "you do not have access to this key")
	}

	err = q.UpdateKey(ctx, db.UpdateKeyParams{
		ID:          key.ID,
		Description: key.Description,
		ExpiresAt: pgtype.Timestamptz{
			Time:  time.Now().UTC(),
			Valid: true,
		},
	})
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't revoke key: %v", err)
	}

	return &messages.RevokeKeyResponse{}, nil
}

func (k *KeyManagementService) ListProjects(ctx context.Context, req *messages.ListProjectsRequest) (*messages.ListProjectsResponse, error) {

	q := db.New(k.pool)
	user, err := getOrCreateUser(ctx, q)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get or create user account: %v", err)
	}
	projects, err := q.GetMemberProjects(ctx, user.ID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get projects: %v", err)
	}
	var p []*messages.Project
	for _, pp := range projects {
		p = append(p, &messages.Project{
			Id:         pp.ProjectID.String(),
			Name:       pp.Name,
			CustomerId: pp.CustomerID,
		})
	}
	resp := messages.ListProjectsResponse{Projects: p}
	return &resp, nil

}

func getOrCreateUser(ctx context.Context, q *db.Queries) (*db.UserAccount, error) {
	claims, err := GetClaims(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "couldn't get claims from jwt: %v", err)
	}
	u, err := q.UpsertUser(ctx, db.UpsertUserParams{
		Sub:        claims.Subject,
		Name:       claims.Name,
		Email:      claims.Email,
		CustomerID: claims.CustomerId,
		Role:       db.UserRoleUser,
	})
	if err != nil {
		return nil, err
	}
	err = syncProjects(ctx, &u, claims, q)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func syncProjects(ctx context.Context, u *db.UserAccount, claims *Claims, q *db.Queries) error {

	userProjects, err := q.GetMemberProjects(ctx, u.ID)
	if err != nil {
		return status.Errorf(codes.Internal, "couldn't query user projects: %v", err)
	}
	existingLinks := make(map[pgtype.UUID]struct{}, len(userProjects))
	for _, u := range userProjects {
		existingLinks[u.ProjectID] = struct{}{}
	}

	for _, p := range claims.Projects {
		dbp, err := q.UpsertProject(ctx, db.UpsertProjectParams{
			SourceID:   p.ID,
			Name:       p.Name,
			CustomerID: p.CustomerId,
		})
		if err != nil {
			return status.Errorf(codes.Internal, "couldn't upsert new project: %v", err)
		}

		if _, found := existingLinks[dbp.ID]; !found {
			// add user as project member
			err := q.AddProjectMember(ctx, db.AddProjectMemberParams{
				ProjectID: dbp.ID,
				UserID:    u.ID,
			})
			if err != nil {
				return status.Errorf(codes.Internal, "couldn't link user to project: %v", err)
			}
		} else {
			delete(existingLinks, dbp.ID)
		}
	}

	// remove leftover links that don't extist anymore
	for k := range existingLinks {
		err := q.RemoveProjectMember(ctx, db.RemoveProjectMemberParams{
			UserID:    u.ID,
			ProjectID: k,
		})
		if err != nil {
			return status.Errorf(codes.Internal, "couldn't delete user project link: %v", err)
		}
	}

	return nil

}

func generateApiKey(prefix string) (string, error) {
	ts := time.Now().Unix()
	tsb := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		tsb[i] = byte(ts)
		ts >>= 8
	}
	buf := make([]byte, KEY_SIZE)
	copy(buf, tsb)
	_, err := rand.Read(buf[len(tsb):])
	if err != nil {
		return "", err
	}
	key := hex.EncodeToString(buf)
	return fmt.Sprintf("%s%s", prefix, key), nil
}
