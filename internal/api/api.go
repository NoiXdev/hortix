// Package api is the hub's REST API. Every operation lives under /api/v1,
// answers errors as RFC 9457 problem JSON and is described by the OpenAPI
// document at /api/openapi.json. Browsers authenticate with the session
// cookie; every state-changing browser request must be same-origin.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/web"
)

// prefix is the path every operation is registered under.
const prefix = "/api/v1"

// Registry is the part of the agent stream registry the API uses.
type Registry interface {
	Online(agentID uuid.UUID) bool
	Push(agentID uuid.UUID, m *agentpb.HubMessage) error
}

// Pusher pushes effective policies to agents after a change.
type Pusher interface {
	PushAgent(ctx context.Context, agentID uuid.UUID) error
	PushAll(ctx context.Context) error
}

// AgentKeyLog logs how the config file's encryption.agents entries match
// the hosts after a host took or gave up a name.
type AgentKeyLog interface {
	NameTaken(ctx context.Context, agentID uuid.UUID)
	NameVacated(ctx context.Context, name string)
}

// HubKeyAPI is the hub's own age key as the API exposes it.
type HubKeyAPI interface {
	// Recipients returns every recipient archives are encrypted to.
	Recipients(ctx context.Context) ([]string, error)
	// RevealOnce returns the private key the first time; then it fails with
	// hubkey.ErrAlreadyShown, or hubkey.ErrNotKept when it is not kept.
	RevealOnce(ctx context.Context) (string, error)
}

// Notifier is the notification service as the API uses it.
type Notifier interface {
	// SendTest sends a test notification now; a failed send is a
	// *notify.SendError, an unknown channel catalog.ErrNotFound.
	SendTest(ctx context.Context, channelID string) error
	// LastDelivery is the channel's newest attempted delivery, nil before
	// any.
	LastDelivery(ctx context.Context, channelID string) (*notify.Delivery, error)
	// DropAgent ends the pending notifications of a revoked agent.
	DropAgent(ctx context.Context, agentID uuid.UUID) (int, error)
}

// Deps are the collaborators of the API.
type Deps struct {
	Auth     *auth.Service
	Setup    *auth.Setup
	Enroll   *enroll.Service
	Catalog  *catalog.Catalog
	Runs     *runs.Service
	Notify   Notifier
	Registry Registry
	Pusher   Pusher
	HubKey   HubKeyAPI
	// AgentKeys, when set, logs after a rename whether the new name now
	// gets or makes ambiguous a config entry of encryption.agents.
	AgentKeys AgentKeyLog
	Restores  Restores
	// Reload re-reads the config file and returns the reconcile warnings.
	// Its error is shown to the caller as a 422 listing its lines, so it
	// must hold config errors only, which are secret-free.
	Reload func(ctx context.Context) ([]string, error)
	// CAPin returns the SHA-256 of the hub CA, put into enrollment tokens.
	CAPin func() [32]byte
	// PublicURL is the address browsers use; an https URL makes the
	// session cookie Secure, and its origin is trusted for mutations.
	PublicURL string
	// HubURL is the hub's public gRPC address that enrollment commands use;
	// "" when not configured.
	HubURL string
	// ConfigPath is the hub's config file, "" when it runs without one; the
	// UI names it on config-managed items.
	ConfigPath string
	Version    string
	Now        func() time.Time
	// Metrics and Health, when set, are served at GET /metrics and
	// /health; they do their own bearer-token check and are mounted before
	// the web UI, so they never answer with the SPA.
	Metrics, Health http.Handler
	// Log receives internal errors; nil discards.
	Log *slog.Logger
}

// access is who may call an operation.
type access int

const (
	public access = iota
	viewer
	admin
)

// Limits and timeouts of the server.
const (
	// hashSlots is how many password hash or verify operations run at once.
	hashSlots = 4
	// hashSlotWait is how long a password operation waits for a slot.
	hashSlotWait = 5 * time.Second
	// pushTimeout bounds a policy push started after a mutation.
	pushTimeout = 2 * time.Minute
)

// server holds the API's state. The function fields are seams for tests.
type server struct {
	d   Deps
	api huma.API
	h   http.Handler
	log *slog.Logger

	hashSlots   chan struct{}
	slotWait    time.Duration
	pushTimeout time.Duration

	login         func(ctx context.Context, username, pw string) (auth.LoginResult, error)
	completeSetup func(ctx context.Context, token, username, pw string) error
}

// New returns the API handler.
func New(d Deps) http.Handler { return newServer(d).h }

func newServer(d Deps) *server {
	s := &server{
		d:             d,
		log:           d.Log,
		hashSlots:     make(chan struct{}, hashSlots),
		slotWait:      hashSlotWait,
		pushTimeout:   pushTimeout,
		login:         d.Auth.Login,
		completeSetup: d.Setup.Complete,
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}

	r := chi.NewRouter()
	cfg := huma.DefaultConfig("Hortix API", d.Version)
	cfg.OpenAPIPath = "/api/openapi"
	cfg.SchemasPath = "/api/schemas"
	cfg.DocsPath = ""
	cfg.Transformers = append(cfg.Transformers, redactErrorValues)
	s.api = humachi.New(r, cfg)
	s.registerRoutes()
	if d.Metrics != nil {
		r.Method(http.MethodGet, "/metrics", d.Metrics)
	}
	if d.Health != nil {
		r.Method(http.MethodGet, "/health", d.Health)
	}
	// Every path no operation matched goes to the web UI, which serves its
	// files and app routes and still 404s unknown paths under /api.
	r.NotFound(web.Handler().ServeHTTP)
	s.h = s.crossOrigin(r)
	return s
}

// registerRoutes registers every operation. Later route sets add one call.
func (s *server) registerRoutes() {
	s.sessionRoutes()
	s.tokenRoutes()
	s.agentRoutes()
	s.jobRoutes()
	s.runRoutes()
	s.systemRoutes()
	s.targetRoutes()
	s.policyRoutes()
	s.channelRoutes()
	s.credentialRoutes()
	s.userRoutes()
	s.restoreRoutes()
}

// route registers one operation under prefix. Every operation states who may
// call it here, where it is registered; handler errors that are not huma
// status errors are logged and answered with a generic 500.
func route[I, O any](s *server, who access, op huma.Operation, h func(context.Context, *I) (*O, error)) {
	switch who {
	case viewer:
		op.Middlewares = append(op.Middlewares, s.require(auth.RoleViewer))
	case admin:
		op.Middlewares = append(op.Middlewares, s.require(auth.RoleAdmin))
	case public:
	default:
		panic("api: unknown access for " + op.OperationID)
	}
	op.Path = prefix + op.Path
	op.Tags = append(op.Tags, strings.Split(strings.TrimPrefix(op.Path, prefix+"/"), "/")[0])
	huma.Register(s.api, op, func(ctx context.Context, in *I) (*O, error) {
		out, err := h(ctx, in)
		if err == nil {
			return out, nil
		}
		var se huma.StatusError
		if errors.As(err, &se) {
			return nil, err
		}
		return nil, s.internal(ctx, op.OperationID, err)
	})
}

// keepCookie is the operation metadata key of an operation that sets the
// session cookie itself, so require must not refresh it.
const keepCookie = "hortix.keepCookie"

// require adapts auth.Service.Require to a huma operation middleware and
// answers its refusals as problem JSON. When Require slid the session's
// expiry, the session cookie is re-issued with a fresh Max-Age, so the
// browser keeps it for as long as the server does.
func (s *server) require(role auth.Role) func(huma.Context, func(huma.Context)) {
	mw := s.d.Auth.Require(role)
	return func(ctx huma.Context, next func(huma.Context)) {
		r, _ := humachi.Unwrap(ctx)
		admitted := false
		refused := &refusal{header: http.Header{}}
		mw(http.HandlerFunc(func(_ http.ResponseWriter, ar *http.Request) {
			admitted = true
			if auth.SessionRenewed(ar.Context()) && ctx.Operation().Metadata[keepCookie] != true {
				if c, err := ar.Cookie(auth.SessionCookie); err == nil {
					refreshed := s.sessionCookie(c.Value, int(sessionMaxAge.Seconds()), ctx.TLS() != nil)
					ctx.AppendHeader("Set-Cookie", refreshed.String())
				}
			}
			next(huma.WithContext(ctx, ar.Context()))
		})).ServeHTTP(refused, r)
		if admitted {
			return
		}
		detail := "internal error"
		switch refused.status {
		case http.StatusUnauthorized:
			detail = "authentication required"
		case http.StatusForbidden:
			detail = "forbidden"
		}
		_ = huma.WriteErr(s.api, ctx, refused.status, detail)
	}
}

// refusal records the status auth.Require answers with and drops its body;
// the API answers in its own error format instead.
type refusal struct {
	header http.Header
	status int
}

func (r *refusal) Header() http.Header         { return r.header }
func (r *refusal) Write(b []byte) (int, error) { return len(b), nil }
func (r *refusal) WriteHeader(status int)      { r.status = status }

// crossOrigin refuses cross-origin browser requests that change state.
// Same-origin requests and requests without Sec-Fetch-Site and Origin (every
// non-browser client) pass; so does the origin of PublicURL.
func (s *server) crossOrigin(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	if origin := originOf(s.d.PublicURL); origin != "" {
		if err := cop.AddTrustedOrigin(origin); err != nil {
			s.log.Warn("public URL is not a valid trusted origin", "url", s.d.PublicURL, "err", err)
		}
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"cross-origin request refused"}`))
	}))
	return cop.Handler(next)
}

// originOf returns scheme://host of a URL, or "" when it has neither.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// actor is the username of the request's user.
func actor(ctx context.Context) string {
	u, _ := auth.UserFrom(ctx)
	return u.Username
}

// audit records a completed mutation. The mutation already happened, so a
// failure is logged rather than returned. detail must never hold secrets.
func (s *server) audit(ctx context.Context, who, action, object string, detail any) {
	if err := s.d.Auth.Audit(ctx, who, action, object, detail); err != nil {
		s.log.ErrorContext(ctx, "write audit entry", "action", action, "err", err)
	}
}

// pushAsync runs a policy push after a committed mutation. It outlives the
// request, bounded by pushTimeout; a failure is logged, since the mutation
// stands and agents get their policy on the next push or reconnect.
func (s *server) pushAsync(ctx context.Context, after string, push func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.pushTimeout)
	go func() {
		defer cancel()
		if err := push(ctx); err != nil {
			s.log.ErrorContext(ctx, "push policy", "after", after, "err", err)
		}
	}()
}

// mutated records the audit row of a committed catalog mutation and pushes
// the changed policy to every agent. detail must never hold secrets.
func (s *server) mutated(ctx context.Context, action, object string, detail any) {
	s.audit(ctx, actor(ctx), action, object, detail)
	s.pushAsync(ctx, action, s.d.Pusher.PushAll)
}

// pushAgentAsync pushes the agent's policy after a mutation.
func (s *server) pushAgentAsync(ctx context.Context, after string, agentID uuid.UUID) {
	s.pushAsync(ctx, after, func(ctx context.Context) error { return s.d.Pusher.PushAgent(ctx, agentID) })
}
