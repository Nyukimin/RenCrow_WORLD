// Package httpapi is the R07 authenticated HTTP source foundation for WORLD.
//
// Routes and DTOs follow the provisional R07 target table, but they are not an
// adopted cross-module contract. An operator must supply an explicit listen
// address, Store path, scope, and token digests; this package has no default
// port, credential, or browser-facing route.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Nyukimin/RenCrow_WORLD/internal/buildinfo"
	"github.com/Nyukimin/RenCrow_WORLD/internal/idmap"
	"github.com/Nyukimin/RenCrow_WORLD/internal/life"
	"github.com/Nyukimin/RenCrow_WORLD/internal/store"
)

const maxCommandBody = store.MaxCommandBytes + 4096

const (
	homeResourceReconcileAction   = "internal.world.home_resources_reconcile"
	homeResourceReconcileClientID = "\x01world.home_resource_reconcile"
)

type Server struct {
	cfg             Config
	store           *store.Store
	home            *life.HomeController
	handler         http.Handler
	tokens          []tokenEntry
	stopVisitExpiry func()
}

type tokenEntry struct {
	id           string
	publisherID  string
	sha256       string
	scopes       map[string]bool
	lifeActorIDs map[string]bool
	scope        *store.Scope
}

type principal struct {
	id           string
	publisherID  string
	credentialID string
	scopes       map[string]bool
	lifeActorIDs map[string]bool
}

type principalContextKey struct{}

func (p principal) allows(scope string) bool {
	if scope == "" {
		return true
	}
	return p.scopes[scope]
}

// New validates cfg, opens its Store, optionally creates the configured initial
// Timeline, and builds the HTTP handler. It never starts a listener.
func New(cfg Config) (*Server, error) {
	cfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	var home *life.HomeController
	if cfg.HomeLayoutPath != "" {
		layout, err := life.LoadHomeLayout(cfg.HomeLayoutPath)
		if err != nil {
			return nil, fmt.Errorf("load home layout: %w", err)
		}
		home, err = life.NewHomeController(layout, nil)
		if err != nil {
			return nil, fmt.Errorf("initialize home controller: %w", err)
		}
		if cfg.InitialState != nil {
			initial := *cfg.InitialState
			initial.Resources = cloneResourceCapacities(initial.Resources)
			for id, capacity := range home.ResourceCapacities() {
				if current, exists := initial.Resources[id]; exists && current != capacity {
					return nil, fmt.Errorf("home resource %q must have capacity %d", id, capacity)
				}
				initial.Resources[id] = capacity
			}
			cfg.InitialState = &initial
		}
	}
	st, err := store.Open(cfg.StorePath)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, home: home}
	for _, t := range cfg.Tokens {
		scopes := make(map[string]bool, len(t.Scopes))
		for _, sc := range t.Scopes {
			scopes[sc] = true
		}
		lifeActors := make(map[string]bool, len(t.LifeActorIDs))
		for _, actorID := range t.LifeActorIDs {
			lifeActors[actorID] = true
		}
		s.tokens = append(s.tokens, tokenEntry{
			id: t.ID, publisherID: t.PublisherID, sha256: t.SHA256, scopes: scopes, lifeActorIDs: lifeActors, scope: t.Scope,
		})
	}
	if cfg.InitialState != nil {
		if _, _, _, err := st.Snapshot(cfg.Scope); errors.Is(err, store.ErrTimelineNotFound) {
			initial := store.State{Actors: cfg.InitialState.Actors}
			if err := st.CreateTimeline(cfg.Scope, initial, cfg.InitialState.Resources); err != nil {
				_ = st.Close()
				return nil, err
			}
		} else if err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	var homeResourceAdditions map[string]int64
	if home != nil {
		home.Register(st)
		if state, _, _, err := st.Snapshot(cfg.Scope); err == nil {
			for _, token := range cfg.Tokens {
				for _, actorID := range token.LifeActorIDs {
					if _, ok := state.Actors[actorID]; !ok && actorID != life.HomeVisitorID {
						_ = st.Close()
						return nil, fmt.Errorf("life actor %q must exist in the Timeline", actorID)
					}
				}
			}
			homeResourceAdditions, err = missingHomeResources(state, home.ResourceCapacities())
			if err != nil {
				_ = st.Close()
				return nil, err
			}
		} else if !errors.Is(err, store.ErrTimelineNotFound) {
			_ = st.Close()
			return nil, err
		}
	}
	for _, binding := range cfg.CoreProjectionActors {
		if err := st.BindProjectionActor(cfg.Scope, binding.ActorID, binding.ActorInstanceID, nowUTC()); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	if len(homeResourceAdditions) > 0 {
		if err := appendHomeResourceReconciliation(st, cfg.Scope, homeResourceAdditions); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	if cfg.AllowProbeAction {
		st.Register("debug.noop", probeHandler)
	}
	s.handler = securityHeaders(s.routes())
	if home != nil {
		s.stopVisitExpiry = s.startVisitExpiry()
	}
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }
func (s *Server) Close() error {
	if s.stopVisitExpiry != nil {
		s.stopVisitExpiry()
	}
	return s.store.Close()
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.handleLive)
	mux.HandleFunc("GET /health/ready", s.auth("", s.handleReady))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/snapshot", s.auth("read", s.handleSnapshot))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/events", s.auth("read", s.handleEvents))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/receipts/{receipt}", s.auth("read", s.handleReceipt))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/actors/{actor}/assessment", s.auth("read", s.handleAssessment))
	mux.HandleFunc("POST /v1/worlds/{world}/timelines/{timeline}/commands", s.commandAuth(s.handleCommand))
	mux.HandleFunc("POST /v1/worlds/{world}/timelines/{timeline}/command-receipts", s.commandAuth(s.handleCommandReceiptLookup))
	mux.HandleFunc("PUT /v1/worlds/{world}/timelines/{timeline}/core-projections/{actor}/{kind}", s.auth("", s.handleCoreProjection))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/core-projections/{actor}/{kind}", s.auth("", s.handleProjectionHead))
	mux.HandleFunc("POST /v1/worlds/{world}/timelines/{timeline}/core-projections/reconcile", s.auth("projection_reconcile", s.handleProjectionReconcile))
	mux.HandleFunc("GET /v1/worlds/{world}/timelines/{timeline}/stream", s.auth("stream", s.handleStream))
	return mux
}

func (s *Server) auth(scope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, apiErr := s.authenticate(r)
		if apiErr != nil {
			writeAPIError(w, apiErr.status, apiErr.code, apiErr.message)
			return
		}
		if !p.allows(scope) {
			writeAPIError(w, http.StatusForbidden, "forbidden", "the credential does not allow this operation")
			return
		}
		if rawWorld := r.PathValue("world"); rawWorld != "" {
			world, err := idmap.Decode(rawWorld)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid_scope_id", "the world path is not a valid transport ID")
				return
			}
			if world != s.cfg.Scope.WorldID {
				writeAPIError(w, http.StatusForbidden, "scope_mismatch", "the request scope does not match this server")
				return
			}
		}
		if rawTimeline := r.PathValue("timeline"); rawTimeline != "" {
			timeline, err := idmap.Decode(rawTimeline)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid_scope_id", "the timeline path is not a valid transport ID")
				return
			}
			if timeline != s.cfg.Scope.TimelineID {
				writeAPIError(w, http.StatusForbidden, "scope_mismatch", "the request scope does not match this server")
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalContextKey{}, p)))
	}
}

func (s *Server) commandAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.auth("", func(w http.ResponseWriter, r *http.Request) {
		p, ok := r.Context().Value(principalContextKey{}).(principal)
		if !ok || (!p.allows("write") && !p.allows("life") && !p.allows("visit")) {
			writeAPIError(w, http.StatusForbidden, "forbidden", "the credential does not allow commands")
			return
		}
		next(w, r)
	})
}

func cloneResourceCapacities(resources map[string]int64) map[string]int64 {
	cloned := make(map[string]int64, len(resources))
	for id, capacity := range resources {
		cloned[id] = capacity
	}
	return cloned
}

func missingHomeResources(state store.State, capacities map[string]int64) (map[string]int64, error) {
	missing := make(map[string]int64)
	for id, capacity := range capacities {
		if existing, ok := state.Resources[id]; ok {
			if existing.Capacity != capacity {
				return nil, fmt.Errorf("home resource %q must have capacity %d", id, capacity)
			}
			continue
		}
		missing[id] = capacity
	}
	return missing, nil
}

func appendHomeResourceReconciliation(st *store.Store, scope store.Scope, additions map[string]int64) error {
	if len(additions) == 0 {
		return nil
	}
	payload, err := json.Marshal(struct {
		Resources map[string]int64 `json:"resources"`
	}{Resources: additions})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(payload)
	key := "home-resource-reconcile/" + hex.EncodeToString(digest[:])
	handler := func(state store.State, _ json.RawMessage) (store.Outcome, error) {
		for id, capacity := range additions {
			if _, exists := state.Resources[id]; exists {
				return store.Outcome{}, fmt.Errorf("home resource %q appeared during reconciliation", id)
			}
			state.Resources[id] = store.ResourceState{Capacity: capacity}
		}
		return store.Outcome{
			State:  state,
			Events: []store.EventDraft{{Kind: "home.resources_reconciled", Payload: payload}},
		}, nil
	}
	result, err := st.AppendWithHandler(store.Command{
		Scope: scope, ClientID: homeResourceReconcileClientID,
		IdempotencyKey: key, Action: homeResourceReconcileAction,
		Payload: payload, RecordedAt: nowUTC(),
	}, handler)
	if err != nil {
		return fmt.Errorf("reconcile home resources: %w", err)
	}
	if result.Receipt.Status != "committed" {
		return fmt.Errorf("reconcile home resources: %s", result.Receipt.Reason)
	}
	return nil
}

func (s *Server) authenticate(r *http.Request) (principal, *apiError) {
	header := r.Header.Get("Authorization")
	scheme, raw, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " \t") {
		return principal{}, &apiError{status: http.StatusUnauthorized, code: "unauthorized", message: "a bearer token is required"}
	}
	sum := sha256.Sum256([]byte(raw))
	want := hex.EncodeToString(sum[:])
	for _, t := range s.tokens {
		if subtle.ConstantTimeCompare([]byte(want), []byte(t.sha256)) != 1 {
			continue
		}
		if t.scope != nil && *t.scope != s.cfg.Scope {
			return principal{}, &apiError{status: http.StatusForbidden, code: "scope_mismatch", message: "the credential is bound to another scope"}
		}
		return principal{
			id: t.id, publisherID: t.publisherID, credentialID: t.id, scopes: t.scopes, lifeActorIDs: t.lifeActorIDs,
		}, nil
	}
	return principal{}, &apiError{status: http.StatusUnauthorized, code: "unauthorized", message: "a bearer token is required"}
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	writeHealthJSON(w, r, http.StatusOK, map[string]any{
		"schema_version": SchemaVersion, "status": "live", "live": true,
		"store_ready": false, "logical_ready": false, "reconciled": false, "spatial_ready": false,
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	_, seq, hash, err := s.store.Snapshot(s.cfg.Scope)
	if errors.Is(err, store.ErrTimelineNotFound) {
		writeHealthJSON(w, r, http.StatusServiceUnavailable, map[string]any{
			"schema_version": SchemaVersion,
			"status":         "not_ready",
			"code":           "timeline_not_found",
			"live":           true,
			"store_ready":    true,
			"logical_ready":  false,
			"reconciled":     false,
			"spatial_ready":  false,
		})
		return
	}
	if err != nil {
		writeHealthAPIError(w, r, http.StatusServiceUnavailable, "store_unavailable", "the store is unavailable")
		return
	}
	reconciled, supersededBy, err := s.store.EpochStatus(s.cfg.Scope)
	if err != nil {
		writeHealthAPIError(w, r, http.StatusServiceUnavailable, "store_unavailable", "the store is unavailable")
		return
	}
	if supersededBy != "" {
		writeHealthJSON(w, r, http.StatusServiceUnavailable, map[string]any{
			"schema_version": SchemaVersion,
			"status":         "not_ready",
			"code":           "epoch_superseded",
			"superseded_by":  supersededBy,
			"live":           true,
			"store_ready":    true,
			"logical_ready":  false,
			"reconciled":     false,
			"spatial_ready":  false,
		})
		return
	}
	if !reconciled {
		writeHealthJSON(w, r, http.StatusServiceUnavailable, map[string]any{
			"schema_version": SchemaVersion,
			"status":         "not_ready",
			"code":           "epoch_not_reconciled",
			"live":           true,
			"store_ready":    true,
			"logical_ready":  false,
			"reconciled":     false,
			"spatial_ready":  false,
		})
		return
	}
	writeHealthJSON(w, r, http.StatusOK, map[string]any{
		"schema_version": SchemaVersion,
		"status":         "ready",
		"world_id":       s.cfg.Scope.WorldID,
		"timeline_id":    s.cfg.Scope.TimelineID,
		"timeline_epoch": s.cfg.Scope.TimelineEpoch,
		"state_seq":      seq,
		"state_hash":     hash,
		"live":           true,
		"store_ready":    true,
		"logical_ready":  true,
		"reconciled":     true,
		"spatial_ready":  false,
	})
}

type apiError struct {
	status  int
	code    string
	message string
}

type errorBody struct {
	SchemaVersion int                 `json:"schema_version"`
	Error         errorDTO            `json:"error"`
	Build         *buildinfo.Identity `json:"build,omitempty"`
}

type errorDTO struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{
		SchemaVersion: SchemaVersion,
		Error:         errorDTO{Code: code, Message: message},
	})
}

func writeHealthAPIError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	body := errorBody{SchemaVersion: SchemaVersion, Error: errorDTO{Code: code, Message: message}}
	if r.URL.RawQuery == "include_build=1" {
		identity := buildinfo.Snapshot()
		body.Build = &identity
	}
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeHealthJSON(w http.ResponseWriter, r *http.Request, status int, value map[string]any) {
	if r.URL.RawQuery == "include_build=1" {
		value["build"] = buildinfo.Snapshot()
	}
	writeJSON(w, status, value)
}

func decodeSingleJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request contains more than one JSON value")
		}
		return err
	}
	return nil
}

func probeHandler(state store.State, payload json.RawMessage) (store.Outcome, error) {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	return store.Outcome{
		State:  state,
		Events: []store.EventDraft{{Kind: "debug.noop", Payload: payload}},
	}, nil
}

func nowUTC() time.Time { return time.Now().UTC() }
