// Package service implements the gRPC services served by the extension service.
package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	envoy_api_v3_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_service_proc_v3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	envoy_type_v3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	om "github.com/openmeterio/openmeter/api/client/go"
	"github.com/swissdatasciencecenter/llm-serving/envoy-extension-service/internal/config"
)

const (
	openMeterTimeout = 5 * time.Second
)

type ExternalProcessorMeteringService struct {
	client *om.ClientWithResponses
	cfg    *config.Config
	envoy_service_proc_v3.UnimplementedExternalProcessorServer
}

func NewExternalProcessorMeteringService(cfg *config.Config) (*ExternalProcessorMeteringService, error) {
	client, err := om.NewAuthClientWithResponses(cfg.OpenMeter.URL, cfg.OpenMeter.ApiSecret)
	if err != nil {
		return nil, err
	}
	return &ExternalProcessorMeteringService{client: client, cfg: cfg}, nil
}

func (s *ExternalProcessorMeteringService) Process(
	srv envoy_service_proc_v3.ExternalProcessor_ProcessServer,
) error {
	ctx := srv.Context()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, err := srv.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return status.Errorf(codes.Unknown, "cannot receive stream request: %v", err)
		}

		resp := &envoy_service_proc_v3.ProcessingResponse{}
		attrs := req.GetAttributes()
		featureKey, ok := featureKeyFromAttrs(attrs)
		if !ok {
			slog.Error("Could not get attributes from request")
			return fmt.Errorf("Could not get attributes from request")
		}

		switch v := req.Request.(type) {
		case *envoy_service_proc_v3.ProcessingRequest_RequestHeaders:
			if s.cfg.Debug {
				slog.Info("got request headers")
			}
			resp = s.handleRequestHeaders(ctx, v.RequestHeaders, featureKey)

		default:
			// we got a request type we don't care about, so we just return the empty response
		}

		if err := srv.Send(resp); err != nil {
			slog.Error("send error", "err", err)
			return err
		}
	}
}

// check customer entitlement and reject requests if no balance is left
func (s *ExternalProcessorMeteringService) handleRequestHeaders(
	ctx context.Context,
	hh *envoy_service_proc_v3.HttpHeaders,
	featureKey string,
) *envoy_service_proc_v3.ProcessingResponse {
	customerId := ""
	if hh != nil {
		for _, hdr := range hh.Headers.GetHeaders() {
			if strings.ToLower(hdr.Key) == "x-customer-id" {
				customerId = string(hdr.RawValue)
				break
			}
		}
	}
	if customerId == "" {
		slog.Error("customer ID header missing")
		return errorResponse(envoy_type_v3.StatusCode_BadRequest, "customer ID header missing")
	}

	if s.cfg.Debug {
		slog.Info("got customer id", "customerId", customerId)
	}

	entCtx, cancel := context.WithTimeout(ctx, openMeterTimeout)
	ent, err := s.client.GetCustomerEntitlementValueWithResponse(entCtx, customerId, featureKey, nil)
	cancel()
	if err != nil {
		slog.Error("couldn't query entitlement", "err", err)
		return errorResponse(envoy_type_v3.StatusCode_InternalServerError, "couldn't query entitlement")
	}
	if ent.StatusCode() == 404 {
		return errorResponse(envoy_type_v3.StatusCode_Forbidden, "no metering entitlement found for user")
	}
	if ent.StatusCode() >= 300 {
		slog.Error("couldn't query entitlement", "status", ent.StatusCode())
		return errorResponse(envoy_type_v3.StatusCode_InternalServerError, "couldn't query entitlement")
	}
	if ent.JSON200 == nil {
		slog.Error("couldn't decode entitlement value")
		return errorResponse(envoy_type_v3.StatusCode_InternalServerError, "couldn't decode entitlement value")
	}
	if !ent.JSON200.HasAccess {
		return errorResponse(envoy_type_v3.StatusCode_Forbidden, "access forbidden")
	}

	resp := continueHeadersRequest()

	// No balance limit configured: nothing to gate on.
	b := ent.JSON200.Balance
	if b == nil {
		return resp
	}
	balance := *b
	total := *ent.JSON200.TotalAvailableGrantAmount

	if balance <= 0.0 {
		return overQuotaResponse(balance, total)
	}
	return resp
}

func continueHeadersRequest() *envoy_service_proc_v3.ProcessingResponse {
	return &envoy_service_proc_v3.ProcessingResponse{
		Response: &envoy_service_proc_v3.ProcessingResponse_RequestHeaders{
			RequestHeaders: &envoy_service_proc_v3.HeadersResponse{
				Response: &envoy_service_proc_v3.CommonResponse{
					Status: envoy_service_proc_v3.CommonResponse_CONTINUE,
				},
			},
		},
	}
}

func overQuotaResponse(balance, total float64) *envoy_service_proc_v3.ProcessingResponse {
	return &envoy_service_proc_v3.ProcessingResponse{
		Response: &envoy_service_proc_v3.ProcessingResponse_ImmediateResponse{
			ImmediateResponse: &envoy_service_proc_v3.ImmediateResponse{
				Status: &envoy_type_v3.HttpStatus{
					Code: envoy_type_v3.StatusCode_TooManyRequests,
				},
				Headers: &envoy_service_proc_v3.HeaderMutation{
					SetHeaders: []*envoy_api_v3_core.HeaderValueOption{
						{
							Header: &envoy_api_v3_core.HeaderValue{
								Key:      "x-ratelimit-limit-tokens",
								RawValue: []byte(strconv.FormatFloat(total, 'f', 2, 32)),
							},
							AppendAction: envoy_api_v3_core.HeaderValueOption_OVERWRITE_IF_EXISTS,
						},
						{
							Header: &envoy_api_v3_core.HeaderValue{
								Key:      "x-ratelimit-remaining-tokens",
								RawValue: []byte(strconv.FormatFloat(balance, 'f', 2, 32)),
							},
							AppendAction: envoy_api_v3_core.HeaderValueOption_OVERWRITE_IF_EXISTS,
						},
					},
				},
				Body: []byte("over quota"),
			},
		},
	}
}

func errorResponse(code envoy_type_v3.StatusCode, msg string) *envoy_service_proc_v3.ProcessingResponse {
	resp := &envoy_service_proc_v3.ProcessingResponse{
		Response: &envoy_service_proc_v3.ProcessingResponse_ImmediateResponse{
			ImmediateResponse: &envoy_service_proc_v3.ImmediateResponse{
				Status: &envoy_type_v3.HttpStatus{
					Code: code,
				},
				Body: []byte(msg),
			},
		},
	}
	return resp
}

func featureKeyFromAttrs(attrs map[string]*structpb.Struct) (string, bool) {
	meta, ok := attrs["xds.route_metadata"]
	if !ok {
		slog.Error("Could not get attributes from request")
		return "", false
	}

	m := meta.AsMap()
	fm, ok := m["filter_metadata"].(map[string]any)
	if !ok {
		slog.Error("Could not get filter_metadata from attributes")
		return "", false
	}
	eg, ok := fm["envoy-gateway"].(map[string]any)
	if !ok {
		slog.Error("Could not get envoy-gateway from filter_metadata")
		return "", false
	}
	resources, ok := eg["resources"].([]any)
	if !ok {
		slog.Error("Could not get resources from envoy-gateway")
		return "", false
	}
	if len(resources) == 0 {
		slog.Error("No resources in request")
		return "", false
	}
	res, ok := resources[0].(map[string]any)
	if !ok {
		slog.Error("Could not get resources map")
		return "", false
	}
	ann, ok := res["annotations"].(map[string]any)
	if !ok {
		slog.Error("Could not get annotations on resource")
		return "", false
	}
	id, ok := ann["feature_key"].(string)
	return id, true

}
