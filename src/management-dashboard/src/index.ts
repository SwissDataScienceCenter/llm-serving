// Management dashboard HTTP server.
//
// - GET `/` renders the dashboard (list keys + projects) server-side.
// - GET `/auth/login` starts the OIDC Code+PKCE flow.
// - GET `/auth/callback` exchanges the code, stores tokens in the session store,
//   and sets the opaque session cookie.
// - POST `/keys` and POST `/keys/:id/revoke` perform gRPC mutations then redirect.
// - POST `/logout` clears the session.
import path from "node:path";

import express, {
  type NextFunction,
  type Request,
  type Response,
} from "express";

import { loadConfig } from "./config";
import { SessionStore } from "./session";
import { Oidc, generatePkce, generateState } from "./auth";
import { createManagementClient } from "./grpc";
import type { Session } from "./session";

// Format a Date as a local YYYY-MM-DD string (for the <input type=date> value).
const localDate = (d: Date): string => {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
};

// Extract a user-facing message from a gRPC/ClientError, falling back to a
// generic one. Prefers the clean `details` over the `path CODE:`-prefixed
// `message` that nice-grpc sets on ClientError.
const errorMessage = (err: unknown): string => {
  if (err && typeof err === "object" && "details" in err) {
    const details = (err as { details?: unknown }).details;
    if (typeof details === "string" && details) {
      return details;
    }
  }
  if (err instanceof Error && err.message) {
    return err.message;
  }
  return "Something went wrong. Please try again.";
};

// In-memory PKCE state/verifier pending between the login redirect and the callback.
const pendingAuth = new Map<string, { verifier: string; expiresAt: number }>();
const PENDING_TTL_MS = 10 * 60 * 1000;

async function main(): Promise<void> {
  const config = loadConfig();
  const store = new SessionStore();
  const oidc = new Oidc(config, store);
  await oidc.init();

  const client = createManagementClient(config.grpcAddress, async (session) =>
    oidc.refresh(session),
  );

  const app = express();
  app.use(express.urlencoded({ extended: false }));
  app.set("view engine", "ejs");
  app.set("views", path.join(__dirname, "views"));

  // Read a single cookie by name from the raw Cookie header (Express does not
  // parse cookies without cookie-parser).
  const readCookie = (req: Request, name: string): string | undefined => {
    const header = req.headers.cookie;
    if (!header) return undefined;
    for (const part of header.split(";")) {
      const eq = part.indexOf("=");
      if (eq === -1) continue;
      const key = part.slice(0, eq).trim();
      if (key === name) {
        return decodeURIComponent(part.slice(eq + 1).trim());
      }
    }
    return undefined;
  };

  // Resolve the session for the current request from the cookie, refreshing the
  // access token if it is close to expiry.
  const resolveSession = async (
    req: Request,
  ): Promise<{ sessionId: string; session: Session } | null> => {
    const sessionId = readCookie(req, config.cookieName);
    if (!sessionId) return null;
    let session = store.get(sessionId);
    if (!session) return null;
    if (
      oidc.isAccessTokenExpiringSoon(session, config.accessTokenSkewSeconds)
    ) {
      await oidc.refresh(session).catch((err) => {
        // Refresh failed (e.g. refresh token expired); force re-login.
        console.error("token refresh failed:", err);
        store.delete(sessionId);
        return;
      });
      session = store.get(sessionId);
    }
    return session ? { sessionId, session } : null;
  };

  // Authentication guard for page routes.
  const requireSession = async (
    req: Request,
    res: Response,
    next: NextFunction,
  ) => {
    const auth = await resolveSession(req);
    if (!auth) {
      return res.redirect("/auth/login");
    }
    res.locals.user = { name: auth.session.name, email: auth.session.email };
    res.locals.auth = auth;
    next();
  };

  app.get("/health", (req, res) => {
    res.json({ status: "ok" });
  });

  app.get("/auth/login", async (req, res) => {
    const state = generateState();
    const { verifier, challenge } = generatePkce();
    pendingAuth.set(state, {
      verifier,
      expiresAt: Date.now() + PENDING_TTL_MS,
    });
    const url = await oidc.authorizationUrl(state, challenge);
    res.redirect(url);
  });

  app.get("/auth/callback", async (req, res) => {
    const { code, state, error } = req.query as Record<string, string>;
    const pending = state ? pendingAuth.get(state) : undefined;
    if (error || !code || !state || !pending) {
      return res.redirect("/auth/login");
    }
    pendingAuth.delete(state);
    if (pending.expiresAt < Date.now()) {
      return res.redirect("/auth/login");
    }
    try {
      const { sessionId, session } = await oidc.exchangeCode(
        code,
        pending.verifier,
        state,
        state,
      );
      res.cookie(config.cookieName, sessionId, {
        httpOnly: true,
        sameSite: "lax",
        secure: true,
        path: "/",
        maxAge: session.expiresAt - Date.now(),
      });
      res.redirect("/");
    } catch (err) {
      console.error("code exchange failed:", err);
      res.redirect("/auth/login");
    }
  });

  // Load keys + projects and render the dashboard.
  const renderDashboard = async (req: Request, res: Response) => {
    const session = (res.locals.auth as { session: Session }).session;
    const listKeys = client.listApiKeys({}, { session });
    const listProjects = client.listProjects({}, { session });
    const [keysResp, projectsResp] = await Promise.all([
      listKeys,
      listProjects,
    ]);
    const keys = keysResp.keys ?? [];
    const projects = projectsResp.projects ?? [];
    // Read and clear the one-shot flash message.
    const flash = session.flash;
    delete session.flash;
    res.render("dashboard", {
      user: { name: session.name, email: session.email },
      keys,
      projects,
      flash,
      defaultExpiresAt: localDate(
        new Date(
          Date.now() + config.defaultExpirationDays * 24 * 60 * 60 * 1000,
        ),
      ),
    });
  };

  app.get("/", requireSession, async (req, res, next) => {
    try {
      await renderDashboard(req, res);
    } catch (err) {
      next(err);
    }
  });

  app.post("/keys", requireSession, async (req, res, next) => {
    const session = (res.locals.auth as { session: Session }).session;
    const { description, expires_at, project_id } = req.body;
    const expiresAt = expires_at
      ? new Date(`${expires_at}T00:00:00`)
      : undefined;
    const request: Record<string, unknown> = { description: description ?? "" };
    if (expiresAt) request.expiresAt = expiresAt;
    if (project_id) request.projectId = project_id;
    try {
      const response = await client.createKey(request as any, { session });
      // Show the newly created key once, since the API never returns it again.
      session.flash = {
        type: "success",
        message: "Key created",
        key: response.key,
      };
      return res.redirect("/");
    } catch (err) {
      console.error("create key failed:", err);
      session.flash = { type: "error", message: errorMessage(err) };
      return res.redirect("/");
    }
  });

  app.post("/keys/:id/revoke", requireSession, async (req, res, next) => {
    const session = (res.locals.auth as { session: Session }).session;
    try {
      await client.revokeKey({ id: req.params.id }, { session });
      session.flash = { type: "success", message: "Key revoked" };
      return res.redirect("/");
    } catch (err) {
      console.error("revoke key failed:", err);
      session.flash = { type: "error", message: errorMessage(err) };
      return res.redirect("/");
    }
  });

  app.post("/logout", requireSession, async (req, res) => {
    const { sessionId } = res.locals.auth as { sessionId: string };
    store.delete(sessionId);
    res.clearCookie(config.cookieName);
    res.redirect("/");
  });

  app.use((err: Error, req: Request, res: Response, _next: NextFunction) => {
    console.error("unhandled error:", err);
    res.status(500).send("Internal server error");
  });

  app.listen(config.port, () => {
    console.log(`management dashboard listening on :${config.port}`);
  });
}

main().catch((err) => {
  console.error("fatal:", err);
  process.exit(1);
});
