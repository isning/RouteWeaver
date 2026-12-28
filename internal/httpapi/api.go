// Package httpapi adapts authenticated admin and tenant operations. All private
// resources derive their owner from the server session, never from request JSON.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"reflect"
	"routeweaver/internal/backup"
	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"routeweaver/internal/ipmeta"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"sync"
	"time"
)

type IDInput struct {
	ID string `path:"id"`
}
type StateBody struct {
	store.State
	Capabilities        []domain.Capability `json:"capabilities"`
	DeploymentAvailable bool                `json:"deploymentAvailable"`
	NodeBoundRoutes     map[string][]string `json:"nodeBoundRoutes,omitempty"`
}
type StateOutput struct{ Body StateBody }
type MessageOutput struct {
	Body struct {
		OK bool `json:"ok"`
	}
}
type SubscriptionListenerStatus struct {
	Address string `json:"address"`
	Scheme  string `json:"scheme" enum:"http,https"`
}

type Options struct {
	XrayGeoData               []domain.Artifact
	SubscriptionListener      *SubscriptionListenerStatus
	SubscriptionPublicOrigin  string
	SubscriptionOnlyDedicated bool
	IPMetadata                interface{ Snapshot() *ipmeta.Database }
	RequestIPMetadataRefresh  func()
	IPMetadataRefreshStatus   func() ipmeta.UpdateStatus
	OIDC                      *OIDCProvider
	TrustedProxyCIDRs         []string
	PublicOrigin              string
	BackupLimits              backup.Limits
	BackupScheduleDir         string
	BackupRestoreDir          string
	BackupRestoreKey          []byte
	AgentDistDir              string
	AdminToken                string
	UIDir                     string
	SecureCookies             bool
	AsyncRollout              bool
}
type server struct {
	trustedProxies           []netip.Prefix
	s                        *store.Store
	registry                 *render.Registry
	opts                     Options
	agentArtifacts           *agentArtifactStore
	mu                       sync.Mutex
	attempts                 map[string]attempt
	subscriptionVerification *subscriptionVerification
	subscriptionTemplates    subscriptionTemplateRegexCache
	wakeup                   *agentWakeupHub
	rolloutMu                sync.Mutex
	rolloutPending           map[string]struct{}
	rolloutCh                chan struct{}
}
type attempt struct {
	Count int
	Until time.Time
}
type principalKey struct{}
type principal struct {
	Account store.Account
	Session store.Session
	Bearer  bool
}

func current(r *http.Request) principal {
	p, _ := r.Context().Value(principalKey{}).(principal)
	return p
}
func New(s *store.Store, registry *render.Registry, token, uiDir string) http.Handler {
	return NewWithOptions(s, registry, Options{AdminToken: token, UIDir: uiDir})
}
func NewWithOptions(s *store.Store, registry *render.Registry, opts Options) http.Handler {
	return newWithOptions(s, registry, opts, nil)
}

// NewWithSubscriptionListener shares verification challenges across the panel and
// a dedicated subscription listener. Existing panel feed URLs are served by default.
func NewWithSubscriptionListener(s *store.Store, registry *render.Registry, opts Options) (panel, subscriptions http.Handler) {
	verification := newSubscriptionVerification()
	return newWithOptions(s, registry, opts, verification), newRouter(s, registry, opts, verification, true)
}

// The private verifier parameter supports in-process TLS fixtures. Production
// always creates the public-DNS-pinned, normal-TLS verifier.
func newWithOptions(s *store.Store, registry *render.Registry, opts Options, verification *subscriptionVerification) http.Handler {
	return newRouter(s, registry, opts, verification, false)
}

func newRouter(s *store.Store, registry *render.Registry, opts Options, verification *subscriptionVerification, subscriptionOnly bool) http.Handler {
	origin, err := CanonicalPublicOrigin(opts.PublicOrigin)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fail(w, 500, "invalid server public origin configuration")
		})
	}
	trusted, err := parseTrustedProxies(opts.TrustedProxyCIDRs)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fail(w, 500, "invalid trusted proxy configuration") })
	}
	if opts.OIDC != nil && opts.OIDC.origin != origin {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fail(w, 500, "OIDC public origin mismatch") })
	}
	opts.PublicOrigin = origin
	opts.SecureCookies = opts.SecureCookies || origin != ""
	if verification == nil {
		verification = newSubscriptionVerification()
	}
	h := &server{trustedProxies: trusted, s: s, registry: registry, opts: opts, agentArtifacts: newAgentArtifactStore(), attempts: map[string]attempt{}, subscriptionVerification: verification, wakeup: newAgentWakeupHub(), rolloutPending: map[string]struct{}{}, rolloutCh: make(chan struct{}, 1)}
	if !subscriptionOnly {
		h.flattenLegacyMultiOutputProfiles()
	}
	if opts.AsyncRollout && !subscriptionOnly {
		go h.runAsyncRolloutWorker()
	}
	root := chi.NewRouter()
	root.Use(h.headers)
	serveFeeds := subscriptionOnly || !opts.SubscriptionOnlyDedicated
	if serveFeeds {
		root.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Match custom feeds before Chi rejects HEAD against the UI GET fallback.
				if r.Method == http.MethodHead && r.URL.Path != "/api" &&
					!strings.HasPrefix(r.URL.Path, "/api/") && h.tryCustomSubscriptionFeed(w, r, true) {
					return
				}
				next.ServeHTTP(w, r)
			})
		})
		root.NotFound(h.withCustomSubscriptionFeed(http.NotFound))
	}
	root.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok", "deploymentAvailable": false})
	})
	root.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if e := s.Ready(r.Context()); e != nil {
			fail(w, 503, "database unavailable")
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	if serveFeeds {
		h.registerPublicFeeds(root)
	}
	if subscriptionOnly {
		return root
	}
	root.Route("/api", func(r chi.Router) {
		r.Get("/branding", h.branding)
		r.Get("/app.webmanifest", h.appManifest)
		h.registerAgent(r)
		r.Get("/auth/oidc", h.oidcMetadata)
		r.Post("/auth/oidc/start", h.oidcStart)
		r.Get("/auth/oidc/callback", h.oidcCallback)
		r.Post("/auth/oidc/complete", h.oidcComplete)
		r.Post("/auth/login", h.login)
		r.Post("/auth/accept-invite", h.acceptInvite)
		r.Group(func(r chi.Router) {
			r.Use(h.authenticate)
			h.registerAccountSecurity(r)
			r.Get("/auth/me", h.me)
			r.Post("/auth/logout", h.logout)
			r.Post("/auth/mfa/setup", h.setupMFA)
			r.Post("/auth/mfa/enable", h.enableMFA)
			h.registerTenant(r)
			h.registerTemplates(r)
			h.registerSharedResources(r)
			h.registerNotifications(r)
			r.Group(func(r chi.Router) {
				r.Use(requireAdmin)
				h.registerAdmin(r)
				h.registerBackup(r)
				h.registerNotificationAdmin(r)
				h.registerNetworkMonitors(r)
				config := huma.DefaultConfig("RouteWeaver", "0.2.0")
				config.OpenAPIPath = "/openapi"
				config.DocsPath = "/docs"
				config.SchemasPath = "/schemas"
				config.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", func(t reflect.Type, hint string) string {
					if t == reflect.TypeFor[service.Plan]() || t == reflect.TypeFor[*service.Plan]() {
						return "ServicePlan"
					}
					return huma.DefaultSchemaNamer(t, hint)
				})
				api := humachi.New(r, config)
				huma.Get(api, "/state", func(ctx context.Context, in *struct{}) (*StateOutput, error) {
					st, e := s.State()
					if e != nil {
						return nil, huma.Error500InternalServerError("cannot read state")
					}
					for i := range st.Nodes {
						st.Nodes[i] = redactNodeRecord(st.Nodes[i])
					}
					now := time.Now()
					for i := range st.Users {
						usedBytes, err := h.userWeightedUsageContext(ctx, st.Users[i].ID, now)
						if err != nil {
							return nil, huma.Error500InternalServerError("cannot calculate user usage")
						}
						st.Users[i].UsedBytes = usedBytes
					}
					nodeBoundRoutes := map[string][]string{}
					if pathRaws, err := s.List("forwarding-paths"); err == nil {
						seen := map[string]map[string]bool{}
						addBinding := func(nodeID, pathName string) {
							if nodeID == "" || pathName == "" {
								return
							}
							if seen[nodeID] == nil {
								seen[nodeID] = map[string]bool{}
							}
							if !seen[nodeID][pathName] {
								seen[nodeID][pathName] = true
								nodeBoundRoutes[nodeID] = append(nodeBoundRoutes[nodeID], pathName)
							}
						}
						for _, raw := range pathRaws {
							var fp domain.ForwardingPath
							if json.Unmarshal(raw, &fp) != nil || fp.ID == "" {
								continue
							}
							name := fp.Name
							if name == "" {
								name = fp.ID
							}
							for _, hop := range fp.Hops {
								if hop.ConnectorID != "" {
									addBinding(hop.ConnectorID, name)
								}
								if hop.DefaultAction.Kind == "forward" && hop.DefaultAction.Ref != "" {
									addBinding(hop.DefaultAction.Ref, name)
								}
								for _, rule := range hop.Rules {
									if rule.Action.Kind == "forward" && rule.Action.Ref != "" {
										addBinding(rule.Action.Ref, name)
									}
								}
								for _, bal := range hop.Balancers {
									for _, cid := range bal.ConnectorIDs {
										addBinding(cid, name)
									}
									if bal.FallbackID != "" {
										addBinding(bal.FallbackID, name)
									}
								}
								for _, conn := range hop.Connectors {
									if conn.Via != "" {
										addBinding(conn.Via, name)
									}
								}
							}
						}
					}
					var boundOut map[string][]string
					if len(nodeBoundRoutes) > 0 {
						boundOut = nodeBoundRoutes
					}
					return &StateOutput{Body: StateBody{State: st, Capabilities: registry.Capabilities(), NodeBoundRoutes: boundOut}}, nil
				})
				registerCRUD(api, s, registry)
				registerRender(api, s, registry)
				registerSubscriptions(api, s, registry, h)
				registerAdminOperationSpecs(api)
			})
		})
	})
	if opts.UIDir != "" {
		serve := serveUI(opts.UIDir)
		if serveFeeds {
			serve = h.withCustomSubscriptionFeed(serve)
		} else {
			serve = h.withoutCustomSubscriptionFeed(serve)
		}
		root.Get("/*", serve)
	}
	return root
}
func (h *server) registerPublicFeeds(r chi.Router) {
	r.Get("/feed/verify/{challenge}", h.subscriptionVerification.serveChallenge)
	for _, feed := range []struct {
		path    string
		handler http.HandlerFunc
	}{
		{"/feed/{token}", h.withCustomSubscriptionFeed(h.feed)},
		{"/feed/{token}/bundle", h.withCustomSubscriptionFeed(h.feedBundle)},
		{"/feed/{token}/config", h.withCustomSubscriptionFeed(h.feedConfig)},
		{"/feed/{token}/info", h.withCustomSubscriptionFeed(h.feedInfo)},
		{"/feed/{token}/links", h.withCustomSubscriptionFeed(h.feedLinks)},
		{"/feed/{token}/links-base64", h.withCustomSubscriptionFeed(h.feedEncodedLinks)},
		{"/feed/{token}/xray", h.withCustomSubscriptionFeed(h.feedXray)},
		{"/feed/{token}/mihomo", h.withCustomSubscriptionFeed(h.feedMihomo)},
		{"/feed/{token}/sing-box", h.withCustomSubscriptionFeed(h.feedSingBox)},
		{"/feed/{token}/happ", h.withCustomSubscriptionFeed(h.feedHapp)},
		{"/feed/{token}/surge", h.withCustomSubscriptionFeed(h.feedSurge)},
		{"/feed/{token}/loon", h.withCustomSubscriptionFeed(h.feedLoon)},
		{"/feed/{token}/quanx", h.withCustomSubscriptionFeed(h.feedQuanX)},
		{"/feed/{token}/shadowrocket", h.withCustomSubscriptionFeed(h.feedShadowrocket)},
		{"/feed/{token}/shadowrocket-links", h.withCustomSubscriptionFeed(h.feedShadowrocketLinks)},
	} {
		r.Get(feed.path, feed.handler)
		r.Head(feed.path, feed.handler)
	}
}

func (h *server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		bodyLimit := int64(2 << 20)
		if r.URL.Path == "/api/me/resources/import" {
			bodyLimit = 12 << 20
		}
		if strings.HasPrefix(r.URL.Path, "/api/me/profiles/import/") {
			// The decoded profile is capped at 16 MiB; JSON escaping can expand
			// its request representation, so leave bounded envelope headroom.
			bodyLimit = 34 << 20
		}
		if r.URL.Path == "/api/admin/backups/preview" || r.URL.Path == "/api/admin/backups/restore" {
			bodyLimit = 23 << 20
			if isMultipartFormData(r) {
				bodyLimit = backup.MaxStreamBytes + (64 << 10)
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			if !validMutationOrigin(r, h.opts.PublicOrigin) {
				fail(w, 403, "cross-origin mutation rejected")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (h *server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal{}
		header := r.Header.Get("Authorization")
		if strings.HasPrefix(header, "Bearer ") && len(h.opts.AdminToken) >= 32 && subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(header, "Bearer ")), []byte(h.opts.AdminToken)) == 1 {
			p.Account = store.Account{ID: "operator", Name: "Operator", Role: "admin"}
			p.Bearer = true
			if actAs := strings.TrimSpace(r.Header.Get("X-RouteWeaver-Owner")); actAs != "" && actAs != "operator" {
				var target store.Account
				if err := h.s.Get("accounts", actAs, &target); err != nil {
					fail(w, 404, "unknown X-RouteWeaver-Owner account")
					return
				}
				p.Account = target
			}
		} else {
			cookie, e := r.Cookie("routeweaver_session")
			if e != nil {
				h.authFailure(w, r, "authentication required")
				return
			}
			a, s, e := h.s.ResolveSession(cookie.Value, time.Now())
			if e != nil {
				h.authFailure(w, r, "session invalid or expired")
				return
			}
			if a.PasswordChangeRequired && !passwordResetRoute(r.URL.Path) {
				fail(w, 403, "password change required before continuing")
				return
			}
			p.Account = a
			p.Session = s
			if r.Method != "GET" && r.Method != "HEAD" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.CSRFToken)) != 1 {
				fail(w, 403, "CSRF token required")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

// The existing session bootstrap can advertise a public sign-in option without
// adding requests to recovery/login screens. Never attach provider configuration.
func (h *server) authFailure(w http.ResponseWriter, r *http.Request, message string) {
	if r.Method == http.MethodGet && r.URL.Path == "/api/auth/me" && h.opts.OIDC != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"detail": message, "oidc": map[string]any{"enabled": true, "label": h.opts.OIDC.label}})
		return
	}
	fail(w, http.StatusUnauthorized, message)
}

func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if current(r).Account.Role != "admin" {
			fail(w, 403, "administrator permission required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"detail": message})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		fail(w, 400, "invalid JSON request")
		return false
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		fail(w, 400, "request must contain one JSON value")
		return false
	}
	return true
}
func isMultipartFormData(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

func decodeOptional(w http.ResponseWriter, r *http.Request, v any) (bool, bool) {
	if r.Body == nil {
		return false, true
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		if errors.Is(e, io.EOF) {
			return false, true
		}
		fail(w, 400, "invalid JSON request")
		return false, false
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		fail(w, 400, "request must contain one JSON value")
		return false, false
	}
	return true, true
}

type clientValidationError struct{ err error }

func (e clientValidationError) Error() string { return e.err.Error() }
func (e clientValidationError) Unwrap() error { return e.err }

func badRequestError(err error) error {
	if err == nil {
		return nil
	}
	return clientValidationError{err: err}
}

func isExplicitClientError(e error) bool {
	var cve clientValidationError
	if errors.As(e, &cve) {
		return true
	}
	var missing *domain.MissingActionReferenceError
	if errors.As(e, &missing) {
		return true
	}
	if errors.Is(e, store.ErrInvalidInput) ||
		errors.Is(e, store.ErrInvalidNodeInput) ||
		errors.Is(e, store.ErrInvalidUserInput) ||
		errors.Is(e, store.ErrInvalidCapacityLimits) ||
		errors.Is(e, store.ErrInvalidSecurityAction) ||
		errors.Is(e, store.ErrPolicyEditPreconditionRequired) ||
		errors.Is(e, diagnostics.ErrInvalid) ||
		errors.Is(e, diagnostics.ErrNotStarted) {
		return true
	}
	msg := e.Error()
	for _, prefix := range []string{
		"policy change blocked:",
		"guarded editing supports exactly one",
		"exactly one service, group or entitlement change required",
		"invalid entitlement limits",
		"expiry must follow service start",
		"invalid route override",
		"invalid service plan",
		"unknown service",
		"group identity, name and service required",
		"unknown group service",
		"invalid member",
		"unknown group member",
		"unknown authorization route",
		"unsupported policy edit target",
		"invalid service id",
		"invalid group id",
		"invalid entitlement id",
		"cycle ",
		"invalid entitlement policy update",
		"invalid terminal discovery scope",
		"invalid terminal evidence cursor",
		"service ID is required",
		"user limit ",
		"unsupported user limit field",
		"select at least one user",
		"at most ",
		"该账号已有用量或重置记录",
		"invalid measured usage",
		"conflicting meter replay",
		"weighted usage overflow",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	if inner := errors.Unwrap(e); inner != nil {
		return isExplicitClientError(inner)
	}
	return false
}

func storeError(w http.ResponseWriter, e error) {
	if errors.Is(e, store.ErrConflict) ||
		errors.Is(e, store.ErrNodeExists) ||
		errors.Is(e, store.ErrUserExists) ||
		errors.Is(e, store.ErrUsernameUnavailable) {
		fail(w, 409, e.Error())
	} else if errors.Is(e, store.ErrAccountProtected) {
		fail(w, 403, e.Error())
	} else if errors.Is(e, store.ErrCredentials) {
		fail(w, 401, e.Error())
	} else if errors.Is(e, store.ErrNotFound) {
		fail(w, 404, "not found")
	} else if isExplicitClientError(e) {
		fail(w, 400, e.Error())
	} else {
		fail(w, 500, "internal server error")
	}
}

func passwordResetRoute(path string) bool {
	return path == "/api/auth/me" || path == "/api/auth/password" || path == "/api/auth/logout" || path == "/api/auth/sessions" || strings.HasPrefix(path, "/api/auth/sessions/")
}
