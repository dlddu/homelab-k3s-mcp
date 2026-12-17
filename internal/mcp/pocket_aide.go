package mcp

import (
	"context"
	"encoding/json"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

func (h *Handler) pocketAideNotificationSend(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	var title string
	if v, present := obj["title"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errf(-32602, "title must be a string")
		}
		title = s
	}
	var body string
	if v, present := obj["body"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errf(-32602, "body must be a string")
		}
		body = s
	}
	var requester string
	if v, present := obj["requester"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errf(-32602, "requester must be a string")
		}
		requester = s
	}

	if err := pocketaide.ValidateTitle(title); err != nil {
		return toolError(ctx, err), nil
	}
	if err := pocketaide.ValidateRequester(requester); err != nil {
		return toolError(ctx, err), nil
	}
	res, err := h.pocketAide.Notify(ctx, title, body, requester)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{"devices": res.Devices, "sent": res.Sent}), nil
}

func (h *Handler) pocketAideChatPresenceGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	if obj, ok := decodeObject(raw); !ok {
		return nil, errf(-32602, "arguments must be an object")
	} else if len(obj) > 0 {
		// The subject is PocketAide's caller registration, so there is nothing
		// to pass; a caller naming a user is asking for something this tool
		// cannot do, and silently ignoring it would read as if it had.
		return nil, errf(-32602, "pocket_aide_chat_presence_get takes no arguments")
	}

	res, err := h.pocketAide.ChatPresence(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	out := map[string]any{"present": res.Present, "ttl_seconds": res.TTLSeconds}
	if res.LastSeenAt != nil {
		out["last_seen_at"] = *res.LastSeenAt
	} else {
		out["last_seen_at"] = nil
	}
	return successResult(out), nil
}

func (h *Handler) pocketAideChatDiagnosticsGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	if obj, ok := decodeObject(raw); !ok {
		return nil, errf(-32602, "arguments must be an object")
	} else if len(obj) > 0 {
		// As with presence: the subject is PocketAide's caller registration.
		// A caller naming a user, a session or a log is asking for something
		// this tool cannot do, and ignoring the argument would read as if it
		// had been honoured.
		return nil, errf(-32602, "pocket_aide_chat_diagnostics_get takes no arguments")
	}

	res, err := h.pocketAide.ChatDiagnostics(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	events := make([]any, 0, len(res.Events))
	for _, e := range res.Events {
		event := map[string]any{"at": e.At, "kind": e.Kind, "surface": e.Surface}
		for key, value := range map[string]string{
			"bubble_height": e.BubbleHeight,
			"travel":        e.Travel,
			"duration":      e.Duration,
			"reason":        e.Reason,
			"target":        e.Target,
		} {
			if value != "" {
				event[key] = value
			}
		}
		for key, value := range map[string]*bool{
			"streaming": e.Streaming,
			"scrolling": e.Scrolling,
			"ok":        e.Ok,
		} {
			if value != nil {
				event[key] = *value
			}
		}
		events = append(events, event)
	}
	return successResult(map[string]any{
		"events":            events,
		"count":             res.Count,
		"retention_seconds": res.RetentionSeconds,
	}), nil
}

// debugSessionResult shapes one session for the agent reading it.
//
// Every field comes from PocketAide: this server neither classifies an
// observation nor decides a status, and an observation naming something
// PocketAide does not know never reaches here because PocketAide refused it.
// The timestamps are relayed as PocketAide wrote them, so an agent can tell
// "not polled since I asked" from "polled and nothing collected yet" without
// this server having an opinion about either.
func debugSessionResult(s *pocketaide.DebugSession) map[string]any {
	observations := make([]any, 0, len(s.Observations))
	for _, o := range s.Observations {
		observations = append(observations, map[string]any{
			"at":     o.At,
			"aspect": o.Aspect,
			"item":   o.Item,
			"value":  o.Value,
		})
	}
	out := map[string]any{
		"id":           s.ID,
		"requester":    s.Requester,
		"status":       s.Status,
		"aspects":      s.Aspects,
		"created_at":   s.CreatedAt,
		"expires_at":   s.ExpiresAt,
		"observations": observations,
		"dropped":      s.Dropped,
	}
	for key, value := range map[string]*string{
		"polled_at":    s.PolledAt,
		"activated_at": s.ActivatedAt,
	} {
		if value != nil {
			out[key] = *value
		} else {
			out[key] = nil
		}
	}
	return out
}

func (h *Handler) pocketAideDebugSessionCreate(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	var in pocketaide.DebugSessionRequest
	if v, present := obj["requester"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errf(-32602, "requester must be a string")
		}
		in.Requester = s
	}
	if v, present := obj["aspects"]; present && v != nil {
		list, ok := v.([]any)
		if !ok {
			return nil, errf(-32602, "aspects must be an array of strings")
		}
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return nil, errf(-32602, "aspects must be an array of strings")
			}
			in.Aspects = append(in.Aspects, s)
		}
	}
	if v, present := obj["ttl_seconds"]; present && v != nil {
		n, ok := intValue(v)
		if !ok {
			return nil, errf(-32602, "ttl_seconds must be a whole number")
		}
		in.TTLSeconds = int(n)
	}

	if err := pocketaide.ValidateDebugSessionRequest(in); err != nil {
		return toolError(ctx, err), nil
	}
	res, err := h.pocketAide.OpenDebugSession(ctx, in)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(debugSessionResult(res)), nil
}

func (h *Handler) pocketAideDebugSessionGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	var id string
	if v, present := obj["id"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errf(-32602, "id must be a string")
		}
		id = s
	}

	if err := pocketaide.ValidateDebugSessionID(id); err != nil {
		return toolError(ctx, err), nil
	}
	res, err := h.pocketAide.DebugSession(ctx, id)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(debugSessionResult(res)), nil
}
