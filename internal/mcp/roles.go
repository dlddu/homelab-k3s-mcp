package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/dlddu/homelab-k3s-mcp/internal/agentoffice"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// AgentOffice keeps the roles and decides what a role session may call.
type AgentOffice interface {
	Access(ctx context.Context, session string, tools []agentoffice.Tool) (agentoffice.Access, error)
	Read(ctx context.Context, req agentoffice.ReadRequest) (map[string]any, error)
	Start(ctx context.Context, req agentoffice.StartRequest) (map[string]any, error)
	Change(ctx context.Context, req agentoffice.ChangeRequest) (map[string]any, error)
	GiveTask(ctx context.Context, req agentoffice.TaskRequest) (map[string]any, error)
	Tasks(ctx context.Context, req agentoffice.TaskQuery) (map[string]any, error)
}

// WithAgentOffice installs the service behind the role_* tools. Without one
// they answer that they are not configured and no session is a role session.
func WithAgentOffice(office AgentOffice) Option {
	return func(h *Handler) {
		if office != nil {
			h.office = office
			h.plainSessions = &sync.Map{}
		}
	}
}

// roleCaller tells the owner from a session. The session id comes from the
// header the session's sidecar sets; it is believed only next to the API key,
// which the sidecar holds and the workload beside it cannot read. Any other
// caller could write whatever session it likes there.
func roleCaller(ctx context.Context) (agentoffice.Caller, error) {
	id, session := tenancy.IdentityFrom(ctx), sessionIDFrom(ctx)
	kind, _, _ := strings.Cut(id.Key, ":")
	switch {
	case kind == "jwt", id == tenancy.Anonymous && session == "":
		return agentoffice.Caller{Owner: true, Identity: id.Key}, nil
	case kind == "api_key" || id == tenancy.Anonymous:
		if session == "" {
			return agentoffice.Caller{}, errors.New("role tools answer the owner or a platform session, and this API key call names no session")
		}
		return agentoffice.Caller{Session: session, Identity: id.Key}, nil
	default:
		return agentoffice.Caller{}, errors.New("role tools answer the owner or a platform session, and this caller is neither")
	}
}

// officeFor is what every role tool needs before it asks agent-office.
func (h *Handler) officeFor(ctx context.Context) (agentoffice.Caller, error) {
	if h.office == nil {
		return agentoffice.Caller{}, agentoffice.NotConfigured{}
	}
	return roleCaller(ctx)
}

func (h *Handler) roleGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok && !isNullArg(raw) {
		return nil, errf(-32602, "arguments must be an object")
	}
	req := agentoffice.ReadRequest{Tools: Tools()}
	if role := optionalString(obj, "role"); role != nil {
		req.Role = *role
	} else if obj["role"] != nil {
		return nil, errf(-32602, "role must be a non-empty string")
	}
	if v := obj["version"]; v != nil {
		if req.Version, ok = intValue(v); !ok || req.Version < 1 {
			return nil, errf(-32602, "version must be a positive integer")
		}
		if req.Role == "" {
			return nil, errf(-32602, "version needs role")
		}
	}
	var err error
	if req.Caller, err = h.officeFor(ctx); err != nil {
		return toolError(ctx, err), nil
	}
	out, err := h.office.Read(ctx, req)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(out), nil
}

func (h *Handler) roleSessionStart(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	for _, key := range []string{"workType", "workloadType"} {
		if optionalString(obj, key) == nil {
			return nil, errf(-32602, "%s is required", key)
		}
	}
	var prompt string
	if v := obj["prompt"]; v != nil {
		if prompt, ok = v.(string); !ok || strings.TrimSpace(prompt) == "" {
			return nil, errf(-32602, "prompt must be a non-empty string")
		}
	}
	create, rerr := createRequestArgs(obj)
	if rerr != nil {
		return nil, rerr
	}
	caller, err := h.officeFor(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	req := agentoffice.StartRequest{
		Caller: caller, WorkType: *optionalString(obj, "workType"), Name: create.Name, WorkloadType: create.WorkloadType,
		Prompt: prompt, Model: create.Model, Plugins: create.Plugins, MemoryMultiplier: create.MemoryMultiplier,
	}
	known := map[string]any{"workType": req.WorkType}
	return h.provision(ctx, "role_session_start", create, known, func(ctx context.Context) (*sessionplatform.Session, map[string]any, error) {
		out, err := h.office.Start(ctx, req)
		if err != nil {
			return nil, nil, err
		}
		// The session goes through this server's own fields, as session_list
		// shows it; the rest of the answer is agent-office's.
		created := &sessionplatform.Session{}
		encoded, err := json.Marshal(out["session"])
		if err == nil {
			err = json.Unmarshal(encoded, created)
		}
		if err != nil {
			return nil, nil, err
		}
		delete(out, "session")
		return created, out, nil
	}), nil
}

func (h *Handler) roleChangeRequest(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	var args struct {
		Role      string         `json:"role"`
		Kind      string         `json:"kind"`
		Content   string         `json:"content"`
		Tools     []string       `json:"tools"`
		Grades    map[string]int `json:"grades"`
		Rationale string         `json:"rationale"`
	}
	if rerr := decodeStrict(raw, &args); rerr != nil {
		return nil, rerr
	}
	caller, err := h.officeFor(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	out, err := h.office.Change(ctx, agentoffice.ChangeRequest{
		Caller: caller, Role: args.Role, Kind: args.Kind, Content: args.Content,
		Tools: args.Tools, Grades: args.Grades, Rationale: args.Rationale,
	})
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(out), nil
}

func (h *Handler) roleTaskCreate(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	var args struct {
		WorkType         string   `json:"workType"`
		Goal             string   `json:"goal"`
		Criteria         []string `json:"criteria"`
		SkipVerification bool     `json:"skipVerification"`
		MemoryMultiplier int      `json:"memoryMultiplier"`
	}
	if rerr := decodeStrict(raw, &args); rerr != nil {
		return nil, rerr
	}
	caller, err := h.officeFor(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	out, err := h.office.GiveTask(ctx, agentoffice.TaskRequest{
		Caller: caller, WorkType: args.WorkType, Goal: args.Goal, Criteria: args.Criteria,
		SkipVerification: args.SkipVerification, MemoryMultiplier: args.MemoryMultiplier,
	})
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(out), nil
}

func (h *Handler) roleTaskGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	var args struct {
		ID *int64 `json:"id"`
	}
	if !isNullArg(raw) {
		if rerr := decodeStrict(raw, &args); rerr != nil {
			return nil, rerr
		}
	}
	query := agentoffice.TaskQuery{}
	if args.ID != nil {
		if query.ID = *args.ID; query.ID < 1 {
			return nil, errf(-32602, "id must be a positive integer")
		}
	}
	var err error
	if query.Caller, err = h.officeFor(ctx); err != nil {
		return toolError(ctx, err), nil
	}
	out, err := h.office.Tasks(ctx, query)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(out), nil
}

func decodeStrict(raw json.RawMessage, into any) *rpcErr {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return errf(-32602, "arguments: %v", err)
	}
	return nil
}
