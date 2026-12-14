// gRPC client for the management service, with an authentication interceptor.
//
// The interceptor attaches the OIDC access token as `authorization: Bearer ...`
// metadata on every call. When the server responds with UNAUTHENTICATED
// (expired access token), the interceptor refreshes the token via the session's
// refresh token and retries the call once.
import {
  createChannel,
  createClientFactory,
  type CallOptions,
  type ClientMiddleware,
  Metadata,
  Status,
} from "nice-grpc";
import { ClientError } from "nice-grpc-common";

import {
  ManagementServiceClient,
  ManagementServiceDefinition,
} from "./generated/management/management_service";
import type { Session } from "./session";

/**
 * Call options extended with the session whose token should be used. A
 * `Session` is required: the client is only usable inside an authenticated
 * request context.
 */
export type AuthCallOptions = CallOptions & { session: Session };

/**
 * Builds a management service client whose calls are authenticated against a
 * session passed per-call via {@link AuthCallOptions}. The interceptor attaches
 * the session's access token as metadata and, on UNAUTHENTICATED, refreshes the
 * token via `refresh` and retries once.
 *
 * @param address gRPC endpoint, e.g. `extension-service:9002`.
 * @param refresh refreshes the session's access token from its refresh token.
 */
export function createManagementClient(
  address: string,
  refresh: (session: Session) => Promise<void>,
): ManagementServiceClient<AuthCallOptions> {
  const authMiddleware: ClientMiddleware<AuthCallOptions, AuthCallOptions> =
    async function* authMiddleware(call, options) {
      const { session, ...rest } = options;

      if (!session) {
        throw new ClientError(
          call.method.path,
          Status.UNAUTHENTICATED,
          "no session in call options",
        );
      }

      const callWithToken = (token: string) =>
        call.next(call.request, {
          ...rest,
          metadata: Metadata(options.metadata).set(
            "authorization",
            `Bearer ${token}`,
          ),
        });

      try {
        return yield* callWithToken(session.accessToken);
      } catch (error) {
        // If the access token was rejected, refresh once and retry.
        if (
          error instanceof ClientError &&
          error.code === Status.UNAUTHENTICATED
        ) {
          await refresh(session);
          return yield* callWithToken(session.accessToken);
        }
        throw error;
      }
    };

  const factory = createClientFactory().use(authMiddleware);
  return factory.create(ManagementServiceDefinition, createChannel(address));
}

export { Status, ClientError };
