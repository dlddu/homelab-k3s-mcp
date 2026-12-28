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
			"zone":          e.Zone,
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
		"dropped":           res.Dropped,
		"capacity":          res.Capacity,
		"retention_seconds": res.RetentionSeconds,
	}), nil
}

func (h *Handler) pocketAideTaskPinDiagnosticsGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	var page pocketaide.TaskPinDiagnosticsPage
	for key, value := range obj {
		n, isInt := intValue(value)
		switch key {
		case "limit":
			if !isInt || n < 1 || n > 500 {
				return nil, errf(-32602, "limit must be an integer from 1 to 500")
			}
			page.Limit = n
		case "before":
			if !isInt || n < 1 {
				return nil, errf(-32602, "before must be the next_before of an earlier page")
			}
			page.Before = n
		default:
			// Refused rather than ignored: whoever names a user or a device
			// would read the owner's history as an answer about somebody else.
			return nil, errf(-32602, "pocket_aide_task_pin_diagnostics_get takes only limit and before, not %s", key)
		}
	}

	res, err := h.pocketAide.TaskPinDiagnostics(ctx, page)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{
		"events":            res.Events,
		"count":             res.Count,
		"total":             res.Total,
		"next_before":       res.NextBefore,
		"findings":          res.Findings,
		"finding_counts":    res.FindingCounts,
		"capacity":          res.Capacity,
		"retention_seconds": res.RetentionSeconds,
	}), nil
}
