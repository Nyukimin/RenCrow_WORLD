package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Nyukimin/RenCrow_WORLD/internal/life"
	"github.com/Nyukimin/RenCrow_WORLD/internal/store"
)

type commandRequest struct {
	Action           string          `json:"action"`
	TimelineEpoch    string          `json:"timeline_epoch"`
	Payload          json.RawMessage `json:"payload"`
	ExpectedStateSeq *uint64         `json:"expected_state_seq"`
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	cmd, p, ok := s.decodeAuthorizedCommand(w, r)
	if !ok {
		return
	}
	result, err := s.store.Append(store.Command{
		Scope:            s.cfg.Scope,
		ClientID:         p.publisherID,
		IdempotencyKey:   cmd.IdempotencyKey,
		ExpectedStateSeq: cmd.ExpectedStateSeq,
		Action:           cmd.Action,
		Payload:          cmd.Payload,
		RecordedAt:       nowUTC(),
	})
	switch {
	case err == nil:
	case errors.Is(err, store.ErrIdempotencyConflict):
		writeAPIError(w, http.StatusConflict, "idempotency_conflict", "the idempotency key was already used with another body")
		return
	case errors.Is(err, store.ErrLimitExceeded):
		writeAPIError(w, http.StatusRequestEntityTooLarge, "command_too_large", "the command exceeds the configured limit")
		return
	case errors.Is(err, store.ErrInvalidCommand):
		writeAPIError(w, http.StatusBadRequest, "invalid_command", "the command is invalid")
		return
	case errors.Is(err, store.ErrTimelineNotFound):
		writeAPIError(w, http.StatusServiceUnavailable, "not_ready", "the timeline is not available")
		return
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "the command could not be committed")
		return
	}

	writeCommandReceipt(w, result.Receipt, result.Duplicate)
}

// handleCommandReceiptLookup verifies a prior command receipt without dispatching
// the command or changing the Store.
func (s *Server) handleCommandReceiptLookup(w http.ResponseWriter, r *http.Request) {
	cmd, p, ok := s.decodeAuthorizedCommand(w, r)
	if !ok {
		return
	}
	cmd.Scope, cmd.ClientID = s.cfg.Scope, p.publisherID
	receipt, err := s.store.LookupCommandReceipt(cmd)
	if errors.Is(err, store.ErrReceiptNotFound) {
		writeAPIError(w, http.StatusNotFound, "receipt_not_found", "the matching command receipt does not exist")
		return
	}
	if errors.Is(err, store.ErrLimitExceeded) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "command_too_large", "the command exceeds the configured limit")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "the command receipt could not be read")
		return
	}
	writeCommandReceipt(w, receipt, true)
}

func (s *Server) decodeAuthorizedCommand(w http.ResponseWriter, r *http.Request) (store.Command, principal, bool) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" && !strings.HasPrefix(contentType, "application/json") {
		writeAPIError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "commands require application/json")
		return store.Command{}, principal{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCommandBody)
	var req commandRequest
	if err := decodeSingleJSON(r, &req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "command_too_large", "the command body exceeds the limit")
		} else {
			writeAPIError(w, http.StatusBadRequest, "invalid_json", "the command body is not one valid JSON object")
		}
		return store.Command{}, principal{}, false
	}
	if !validOpaque(req.Action, 128) {
		writeAPIError(w, http.StatusBadRequest, "invalid_action", "action is required and must be an exact opaque value")
		return store.Command{}, principal{}, false
	}
	if !validOpaque(req.TimelineEpoch, 256) {
		writeAPIError(w, http.StatusBadRequest, "missing_timeline_epoch", "timeline_epoch is required and must be an exact opaque value")
		return store.Command{}, principal{}, false
	}
	if req.TimelineEpoch != s.cfg.Scope.TimelineEpoch {
		writeAPIError(w, http.StatusConflict, "timeline_epoch_mismatch", "timeline_epoch does not match this server epoch")
		return store.Command{}, principal{}, false
	}
	key := r.Header.Get("Idempotency-Key")
	if !validOpaque(key, 128) {
		writeAPIError(w, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key is required and must be an exact opaque value")
		return store.Command{}, principal{}, false
	}
	payload := req.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	if !json.Valid(payload) || !utf8.Valid(payload) {
		writeAPIError(w, http.StatusBadRequest, "invalid_payload", "payload must be valid UTF-8 JSON")
		return store.Command{}, principal{}, false
	}
	p, ok := r.Context().Value(principalContextKey{}).(principal)
	if !ok {
		var apiErr *apiError
		p, apiErr = s.authenticate(r)
		if apiErr != nil {
			writeAPIError(w, apiErr.status, apiErr.code, apiErr.message)
			return store.Command{}, principal{}, false
		}
	}
	if !authorizeCommand(w, p, req.Action, payload) {
		return store.Command{}, principal{}, false
	}
	return store.Command{IdempotencyKey: key, ExpectedStateSeq: req.ExpectedStateSeq, Action: req.Action, Payload: payload}, p, true
}

func authorizeCommand(w http.ResponseWriter, p principal, action string, payload json.RawMessage) bool {
	if action == life.ActionHomeVisitAdmit || action == life.ActionHomeVisitDepart {
		if !p.allows("visit") {
			writeAPIError(w, http.StatusForbidden, "forbidden", "the credential does not allow home visitor admission")
			return false
		}
	} else if action == life.ActionHomeVisitExpire {
		writeAPIError(w, http.StatusForbidden, "forbidden", "visit expiration is internal")
		return false
	} else if life.IsHomeAction(action) {
		if !p.allows("life") {
			writeAPIError(w, http.StatusForbidden, "forbidden", "the credential does not allow life commands")
			return false
		}
		actorID, err := life.HomeCommandActorID(action, payload)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_life_command", "life command payload must name one exact actor")
			return false
		}
		if !p.lifeActorIDs[actorID] {
			writeAPIError(w, http.StatusForbidden, "actor_forbidden", "the credential is not authorized for this Actor")
			return false
		}
	} else {
		if strings.HasPrefix(action, "life.home.") {
			writeAPIError(w, http.StatusForbidden, "unknown_life_action", "the life action is outside the closed command vocabulary")
			return false
		}
		if !p.allows("write") {
			writeAPIError(w, http.StatusForbidden, "forbidden", "the credential does not allow standard commands")
			return false
		}
	}
	return true
}

func writeCommandReceipt(w http.ResponseWriter, receipt store.Receipt, duplicate bool) {
	status := http.StatusOK
	if receipt.Status == "rejected" {
		status = http.StatusConflict
		if receipt.Reason == "unknown_action" || receipt.Reason == "handler_error" {
			status = http.StatusUnprocessableEntity
		}
	}
	writeJSON(w, status, receiptBody{SchemaVersion: SchemaVersion, Receipt: toReceiptDTO(receipt), Duplicate: duplicate})
}

func validOpaque(value string, maxLen int) bool {
	if value == "" || len(value) > maxLen || !utf8.ValidString(value) || strings.TrimSpace(value) != value || hasControl(value) {
		return false
	}
	return true
}
