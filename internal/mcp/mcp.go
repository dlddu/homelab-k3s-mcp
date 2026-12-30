// Package mcp implements the JSON-RPC MCP endpoint and its tools.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/approvalgate"
	"github.com/dlddu/homelab-k3s-mcp/internal/awsconfig"
	"github.com/dlddu/homelab-k3s-mcp/internal/drop"
	"github.com/dlddu/homelab-k3s-mcp/internal/eventlog"
	"github.com/dlddu/homelab-k3s-mcp/internal/github"
	"github.com/dlddu/homelab-k3s-mcp/internal/grafana"
	"github.com/dlddu/homelab-k3s-mcp/internal/k8s"
	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
	"github.com/dlddu/homelab-k3s-mcp/internal/toolscope"
	"github.com/dlddu/homelab-k3s-mcp/internal/version"
)

const (
	protocolVersion = "2025-06-18"

	dearBabyDefaultSelector  = "app=dear-baby"
	dearBabyDefaultContainer = "backend"
	dearBabyResetBin         = "/reset-user"

	// defaultSensitiveKind mirrors RESOURCE_GATED_KINDS' default.
	defaultSensitiveKind = "v1/Secret"
)

// Handler serves the MCP JSON-RPC endpoint.
type Handler struct {
	k8s             k8s.Service
	github          github.Service
	aws             awsconfig.Service
	grafana         grafana.Service
	opensearch      opensearch.Service
	sql             opensearch.SQLService
	sessionPlatform sessionplatform.Service
	pocketAide      pocketaide.Service
	drop            drop.Service
	// roles is nil on a deployment that keeps none.
	roles RoleStore

	// gate is never nil — an unconfigured deployment gets a gate that refuses.
	gate approvalgate.Gate

	// gateReader is separate from the k8s service; k8s.TargetReader holds why.
	// Never nil — a deployment without a cluster client gets one that refuses.
	gateReader k8s.TargetReader

	// gateCollectionReader is the plural of gateReader. Never nil.
	gateCollectionReader k8s.CollectionTargetReader

	sensitiveKinds []string

	// registry is the dispatchable tool set. Held on the Handler rather than
	// read from the package global so a test can dispatch against a tool that
	// production does not ship.
	registry map[string]toolEntry

	// events nil means eventlog.Log — the field exists so a test can read
	// records as values instead of scraping the log.
	events eventlog.Sink

	sessionCreateWait  time.Duration
	sessionArchiveWait time.Duration
	sessionRestoreWait time.Duration
	creates            *createTracker
}

const (
	// Must stay under the public edge's 30s idle timeout (AC7).
	defaultSessionCreateWait = 20 * time.Second
	// Same edge bound as defaultSessionCreateWait (prd-session-archive AC2).
	defaultSessionArchiveWait = 20 * time.Second
	// Same edge bound again (prd-session-restore AC2).
	defaultSessionRestoreWait = 20 * time.Second
	// The control plane's 5-minute pod-ready bound plus a node scale-up's head start.
	sessionCreatePendingHorizon = 6 * time.Minute
)

// WithSessionCreateWait sets how long session_create waits before answering pending (AC7).
func WithSessionCreateWait(d time.Duration) Option {
	return func(h *Handler) { h.sessionCreateWait = d }
}

// SessionCreateWaitFromEnv reads the session_create wait cap from an environment
// value written as a Go duration ("1s", "500ms"). An empty value means "not
// configured" and an unparsable one is refused the same way, so a deployment that
// does not set it keeps defaultSessionCreateWait and the visible behaviour of
// session_create does not change. It exists so a test harness can stand up a
// deployment whose cap is shorter than the control plane's provisioning time.
func SessionCreateWaitFromEnv(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// WithSessionArchiveWait sets how long session_archive waits before answering pending.
func WithSessionArchiveWait(d time.Duration) Option {
	return func(h *Handler) { h.sessionArchiveWait = d }
}

// WithSessionRestoreWait sets how long session_restore waits before answering pending.
func WithSessionRestoreWait(d time.Duration) Option {
	return func(h *Handler) { h.sessionRestoreWait = d }
}

// Option customises a Handler at construction.
type Option func(*Handler)

// WithGate installs the approval gate.
func WithGate(gate approvalgate.Gate, sensitiveKinds []string) Option {
	return func(h *Handler) {
		if gate != nil {
			h.gate = gate
		}
		if len(sensitiveKinds) > 0 {
			h.sensitiveKinds = sensitiveKinds
		}
	}
}

// WithGateReader installs the reader the gate uses to describe a target. It is
// a separate option from WithGate because the gate and its reader fail
// independently: an approval backend can be up while the cluster client is not,
// and that combination has to refuse gated calls rather than describe them from
// nothing.
func WithGateReader(reader k8s.TargetReader) Option {
	return func(h *Handler) {
		if reader != nil {
			h.gateReader = reader
		}
	}
}

// WithGateCollectionReader installs the reader the gate uses to describe a
// collection target. Its own option rather than a second argument to
// WithGateReader because the failure is silent: a gate missing only this one
// still describes a collection delete, from arguments that do not say what
// will be deleted.
func WithGateCollectionReader(reader k8s.CollectionTargetReader) Option {
	return func(h *Handler) {
		if reader != nil {
			h.gateCollectionReader = reader
		}
	}
}

// WithPocketAide installs the PocketAide notification client.
func WithPocketAide(svc pocketaide.Service) Option {
	return func(h *Handler) {
		if svc != nil {
			h.pocketAide = svc
		}
	}
}

// WithSQL installs the client of the backend's SQL databases.
func WithSQL(svc opensearch.SQLService) Option {
	return func(h *Handler) {
		if svc != nil {
			h.sql = svc
		}
	}
}

// WithDrop 은 drop 토큰 교환 클라이언트를 설치한다.
func WithDrop(svc drop.Service) Option {
	return func(h *Handler) {
		if svc != nil {
			h.drop = svc
		}
	}
}

// WithEventSink routes tool-call records somewhere other than the default
// log.
func WithEventSink(sink eventlog.Sink) Option {
	return func(h *Handler) {
		if sink != nil {
			h.events = sink
		}
	}
}

// NewHandler builds an MCP handler backed by the given services.
func NewHandler(k8sSvc k8s.Service, ghSvc github.Service, awsSvc awsconfig.Service, grafanaSvc grafana.Service, osSvc opensearch.Service, sessionSvc sessionplatform.Service, opts ...Option) *Handler {
	h := &Handler{
		k8s:             k8sSvc,
		github:          ghSvc,
		aws:             awsSvc,
		grafana:         grafanaSvc,
		opensearch:      osSvc,
		sql:             opensearch.NewUnavailable(""),
		sessionPlatform: sessionSvc,
		pocketAide:      pocketaide.NewUnavailable(""),
		drop:            drop.NewUnavailable(""),
		gate:            approvalgate.NewUnavailable(nil),
		gateReader:      k8s.NewUnavailableTargetReader("the approval gate has no kubernetes client to read a target with"),
		sensitiveKinds:  []string{defaultSensitiveKind},
		registry:        toolRegistry,
		creates:         newCreateTracker(),
	}
	h.gateCollectionReader = k8s.NewUnavailableTargetReader(
		"the approval gate has no kubernetes client to read a selection with")
	for _, opt := range opts {
		opt(h)
	}
	return h
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcErrorBody   `json:"error,omitempty"`
}

type rpcErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// rpcErr is an internal carrier for a JSON-RPC error (code + message) and for
// what the record says about the refusal it is.
type rpcErr struct {
	code    int
	message string

	// reason is the refusal's reason when the site that produced the error
	// knows it; reasonOf fills the rest in from the code.
	reason eventlog.Reason
	gate   eventlog.Gate
}

func errf(code int, format string, args ...any) *rpcErr {
	return &rpcErr{code: code, message: fmt.Sprintf(format, args...)}
}

// reasonOf is the reason a JSON-RPC error records. -32602 is the arguments
// (a missing or unknown name, a coordinate that does not parse, a gate pair
// that cannot be named); every other code this dispatcher produces is the
// gate layer refusing before it could ask — a declaration the gate cannot
// work from, an execution step that found no approval on the context.
func (e *rpcErr) reasonOf() eventlog.Reason {
	if e.reason != "" {
		return e.reason
	}
	if e.code == -32602 {
		return eventlog.ReasonInvalidInput
	}
	return eventlog.ReasonGateUnconfigured
}

// afterVerdict marks a refusal that came after the gate had approved.
// The record keeps the backend's verdict and says the gate layer withheld the
// approval anyway — that is the case Reason and Gate.Decision differ for.
func (e *rpcErr) afterVerdict(decision *approvalgate.Decision) *rpcErr {
	e.reason = eventlog.ReasonGateRejected
	e.gate = gateOf(decision)
	return e
}

// gateRefusal turns the gate's answer into the JSON-RPC error the caller has
// always received, carrying the verdict for the record. A gate that answers
// with an untyped error gave no verdict, which is what unreachable means; a
// typed refusal without a verdict is a call whose approval context could not
// be built, and that is the call's own fault: its arguments named something
// that could not be read.
func gateRefusal(err error) *rpcErr {
	e := errf(-32603, "%s", err.Error())
	var refusal *approvalgate.Refusal
	if !errors.As(err, &refusal) {
		e.reason = eventlog.ReasonGateUnreachable
		return e
	}
	e.gate = eventlog.Gate{RequestID: refusal.RequestID, Decision: string(refusal.Verdict)}
	switch refusal.Verdict {
	case approvalgate.VerdictRejected:
		e.reason = eventlog.ReasonGateRejected
	case approvalgate.VerdictExpired:
		e.reason = eventlog.ReasonGateExpired
	case approvalgate.VerdictTimeout:
		e.reason = eventlog.ReasonGateTimeout
	case approvalgate.VerdictUnconfigured:
		e.reason = eventlog.ReasonGateUnconfigured
	case "":
		e.reason = eventlog.ReasonInvalidInput
	default:
		e.reason = eventlog.ReasonGateUnreachable
	}
	return e
}

func gateOf(decision *approvalgate.Decision) eventlog.Gate {
	if decision == nil {
		return eventlog.Gate{}
	}
	return eventlog.Gate{
		RequestID:    decision.RequestID,
		Decision:     string(approvalgate.VerdictApproved),
		AutoApproved: decision.AutoApproved,
	}
}

// callNote is what a call learns about itself on the way that the result
// alone does not say: the gate's answer on a gated path that returns a
// result, and a handler's failure being an integration that was never
// configured. It rides on the context because the handlers and the gated
// paths return the same (result, error) pair they always have — the record
// is the dispatcher's, and this is how the layers below tell it what they
// saw without writing records of their own.
type callNote struct {
	reason eventlog.Reason
	gate   eventlog.Gate

	// gateWait is the time the gate held this call, summed over every
	// Authorize a batch makes. askGate adds to it; the
	// dispatcher subtracts it from the call's own duration.
	gateWait time.Duration
}

type callNoteKey struct{}

func noteFrom(ctx context.Context) *callNote {
	note, _ := ctx.Value(callNoteKey{}).(*callNote)
	return note
}

func noteGate(ctx context.Context, decision *approvalgate.Decision) {
	if note := noteFrom(ctx); note != nil {
		g := gateOf(decision)
		if note.gate.RequestID != "" {
			g.RequestID = note.gate.RequestID + "," + g.RequestID
			g.AutoApproved = note.gate.AutoApproved && g.AutoApproved
		}
		note.gate = g
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeResponse(w, errorResponse(nullID(), -32700, "parse error"))
		return
	}
	if req.JSONRPC == "" {
		req.JSONRPC = "2.0"
	}

	id := req.ID
	if len(bytes.TrimSpace(id)) == 0 {
		id = nullID()
	}

	if req.JSONRPC != "2.0" {
		writeResponse(w, errorResponse(id, -32600, "invalid jsonrpc version"))
		return
	}

	ctx := withSessionID(r.Context(), r.Header.Get(SessionIDHeader))
	result, rerr := h.dispatch(ctx, req.Method, req.Params)
	if rerr != nil {
		writeResponse(w, errorResponse(id, rerr.code, rerr.message))
		return
	}
	writeResponse(w, successResponse(id, result))
}

func (h *Handler) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *rpcErr) {
	switch method {
	case "initialize":
		return initializeResult(), nil
	case "tools/list":
		return toolsList(ctx), nil
	case "tools/call":
		return h.toolsCall(ctx, params)
	case "ping":
		return map[string]any{}, nil
	default:
		return nil, errf(-32601, "method not found: %s", method)
	}
}

func initializeResult() any {
	return map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": version.Name, "version": version.Version},
	}
}

// toolsCall is the one place a tool call is recorded.
// The record is written here, after the outcome and around every exit, rather
// than by the handlers: a handler that writes its own record is a handler
// that can forget to, and a refusal that happens before any handler runs
// (an unknown name, a bad coordinate, the gate) has no handler to write one.
func (h *Handler) toolsCall(ctx context.Context, params json.RawMessage) (result any, rerr *rpcErr) {
	start := time.Now()
	record := eventlog.Record{Principal: eventlog.PrincipalFrom(ctx)}
	note := &callNote{}
	ctx = context.WithValue(ctx, callNoteKey{}, note)
	defer func() {
		record.Result, record.Reason, record.Gate = outcome(result, rerr, note)
		record.GateWait = note.gateWait
		record.Duration = time.Since(start) - note.gateWait
		h.sink().Emit(ctx, record)
	}()

	obj, ok := decodeObject(params)
	if !ok {
		return nil, errf(-32602, "missing tool name")
	}
	nameVal, ok := obj["name"]
	if !ok {
		return nil, errf(-32602, "missing tool name")
	}
	name, ok := nameVal.(string)
	if !ok {
		return nil, errf(-32602, "missing tool name")
	}
	record.Tool = name

	if !toolscope.Allows(ctx, name) {
		return nil, errf(-32602, "unknown tool: %s", name)
	}

	args := params
	rawArgs := extractArguments(args)

	entry, ok := h.registry[name]
	if !ok {
		return nil, errf(-32602, "unknown tool: %s", name)
	}
	if entry.decl.mayAskForApproval() {
		stripped, reason, rerr := splitReason(rawArgs)
		if rerr != nil {
			return nil, rerr
		}
		rawArgs = stripped
		ctx = withReason(ctx, reason)
		if rerr := h.requireReason(ctx, name, entry, rawArgs); rerr != nil {
			return nil, rerr
		}
	}
	if entry.decl.resolve != nil {
		record.Target = recordTarget(rawArgs)
	}

	// The gate runs here rather than inside the handlers. A handler that calls
	// the gate itself is a handler that can forget to.
	if entry.createBatch {
		return h.callCreateBatch(ctx, name, entry, rawArgs)
	}
	if entry.collectionGate {
		return h.callDeleteCollection(ctx, name, entry, rawArgs)
	}
	decision, approved, rerr := h.authorize(ctx, name, entry, rawArgs)
	if rerr != nil {
		return nil, rerr
	}
	if decision != nil {
		noteGate(ctx, decision)
	}
	if approved != nil {
		ctx = context.WithValue(ctx, approvedTargetKey{}, *approved)
	}

	result, rerr = h.invoke(ctx, name, entry, rawArgs)
	if rerr != nil {
		return nil, rerr
	}
	return annotateAutoApproval(result, decision), nil
}

// askGate is the one way a call reaches the gate, so the time the gate held
// it is measured once, here, whichever of the three gated paths asked.
// The gate's own answer is untouched — this only notes
// how long it took.
func (h *Handler) askGate(ctx context.Context, call approvalgate.Call) (*approvalgate.Decision, error) {
	begin := time.Now()
	decision, err := h.gate.Authorize(ctx, call)
	if note := noteFrom(ctx); note != nil {
		note.gateWait += time.Since(begin)
	}
	return decision, err
}

func (h *Handler) sink() eventlog.Sink {
	if h.events != nil {
		return h.events
	}
	return eventlog.Log{}
}

// outcome classifies a call's end for the record. A JSON-RPC error is always a refusal: every path that
// produces one — argument validation, the gate, an unknown name — returns
// before the handler runs, so nothing reached the cluster or an external
// system. A handler that ran and set isError reports an error — unless what
// failed was an integration nobody configured, which is a refusal too:
// nothing was sent there either. Anything else is success.
func outcome(result any, rerr *rpcErr, note *callNote) (eventlog.Result, eventlog.Reason, eventlog.Gate) {
	if rerr != nil {
		gate := rerr.gate
		if gate == (eventlog.Gate{}) {
			gate = note.gate
		}
		return eventlog.ResultRefused, rerr.reasonOf(), gate
	}
	if m, ok := result.(map[string]any); ok {
		if isErr, _ := m["isError"].(bool); isErr {
			if note.reason != "" {
				return eventlog.ResultRefused, note.reason, note.gate
			}
			return eventlog.ResultError, "", note.gate
		}
	}
	return eventlog.ResultSuccess, "", note.gate
}

// recordTarget reads the four coordinate fields off a generic tool's arguments,
// and only those four.
func recordTarget(rawArgs json.RawMessage) eventlog.Target {
	obj, ok := decodeObject(rawArgs)
	if !ok {
		return eventlog.Target{}
	}
	field := func(key string) string {
		s, _ := obj[key].(string)
		return s
	}
	return eventlog.Target{
		APIVersion: field("apiVersion"),
		Kind:       field("kind"),
		Namespace:  field("namespace"),
		Name:       field("name"),
	}
}

func extractArguments(params json.RawMessage) json.RawMessage {
	var p struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nullID()
	}
	if len(bytes.TrimSpace(p.Arguments)) == 0 {
		return nullID()
	}
	return p.Arguments
}

func (h *Handler) dearBabyResetUser(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	namespace := optionalString(obj, "namespace")
	if namespace == nil {
		return nil, errf(-32602, "namespace is required")
	}
	email := optionalString(obj, "email")
	if email == nil {
		return nil, errf(-32602, "email is required")
	}
	selector := dearBabyDefaultSelector
	if s := optionalString(obj, "selector"); s != nil {
		selector = *s
	}
	container := dearBabyDefaultContainer
	if c := optionalString(obj, "container"); c != nil {
		container = *c
	}

	command := []string{dearBabyResetBin, *email}
	outcome, err := h.k8s.ExecInPod(ctx, *namespace, selector, &container, command)
	if err != nil {
		return toolError(ctx, err), nil
	}

	payload := map[string]any{
		"namespace": *namespace,
		"email":     *email,
		"selector":  selector,
		"container": container,
		"pod":       outcome.Pod,
		"exitCode":  outcome.ExitCode,
		"stdout":    outcome.Stdout,
		"stderr":    outcome.Stderr,
		"success":   outcome.Success,
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": prettyJSON(payload)}},
		"structuredContent": payload,
		"isError":           !outcome.Success,
	}, nil
}

func (h *Handler) githubAppInstallationToken(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, isObject := decodeObject(raw)
	if !isObject && !isNullArg(raw) {
		return nil, errf(-32602, "arguments must be an object")
	}

	var repositories []string
	if rv, present := obj["repositories"]; present && rv != nil {
		arr, ok := rv.([]any)
		if !ok {
			return nil, errf(-32602, "repositories must be an array of strings")
		}
		repositories = make([]string, 0, len(arr))
		for _, item := range arr {
			s, ok := item.(string)
			if !ok {
				return nil, errf(-32602, "repositories must be an array of strings")
			}
			repositories = append(repositories, s)
		}
	}

	var permissions map[string]any
	if pv, present := obj["permissions"]; present && pv != nil {
		m, ok := pv.(map[string]any)
		if !ok {
			return nil, errf(-32602, "permissions must be an object")
		}
		permissions = m
	}

	repositories, permissions, capErr := applyTokenCaps(toolscope.TokenCapsFrom(ctx), repositories, permissions)
	if capErr != nil {
		return nil, capErr
	}
	if guardErr := guardSelfWorkflows(toolscope.SelfRepository(ctx), repositories, permissions); guardErr != nil {
		return nil, guardErr
	}

	token, err := h.github.CreateInstallationToken(ctx, repositories, permissions)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return installationTokenResult(token), nil
}

func guardSelfWorkflows(self string, repositories []string, permissions map[string]any) *rpcErr {
	if self == "" {
		return nil
	}
	_, workflows := permissions["workflows"]
	if permissions != nil && !workflows {
		return nil
	}
	if repositories != nil && !slices.ContainsFunc(repositories, func(r string) bool { return strings.EqualFold(r, self) }) {
		return nil
	}
	return errf(-32602, "a token with the workflows permission cannot include %s, the calling workflow's own repository: name the repositories without it, or pass permissions without workflows", self)
}

var permissionRank = map[string]int{"read": 1, "write": 2, "admin": 3}

func applyTokenCaps(caps []*toolscope.TokenCap, repositories []string, permissions map[string]any) ([]string, map[string]any, *rpcErr) {
	if len(caps) <= 1 {
		var only *toolscope.TokenCap
		if len(caps) == 1 {
			only = caps[0]
		}
		return applyTokenCap(only, repositories, permissions)
	}
	var fitting []*toolscope.TokenCap
	for _, c := range caps {
		if _, _, err := applyTokenCap(c, repositories, permissions); err == nil {
			fitting = append(fitting, c)
		}
	}
	if len(fitting) == 0 {
		return nil, nil, errf(-32602, "the request fits none of this caller's token scopes — it must fit one of them whole: %s", describeTokenCaps(caps))
	}
	if len(fitting) > 1 && (repositories == nil || permissions == nil) {
		return nil, nil, errf(-32602, "the request fits more than one of this caller's token scopes, so omitted repositories or permissions are ambiguous — name both: %s", describeTokenCaps(fitting))
	}
	return applyTokenCap(fitting[0], repositories, permissions)
}

func describeTokenCaps(caps []*toolscope.TokenCap) string {
	parts := make([]string, 0, len(caps))
	for _, c := range caps {
		perms := make([]string, 0, len(c.Permissions))
		for name, level := range c.Permissions {
			perms = append(perms, name+"="+level)
		}
		sort.Strings(perms)
		repos := strings.Join(c.Repositories, ", ")
		if c.ExcludeRepositories != nil {
			repos = "every repository except " + strings.Join(c.ExcludeRepositories, ", ")
		}
		permText := strings.Join(perms, ", ")
		if c.Permissions == nil {
			permText = "any permission"
		}
		parts = append(parts, fmt.Sprintf("[%s: %s]", repos, permText))
	}
	return strings.Join(parts, " ")
}

func applyTokenCap(tokenCap *toolscope.TokenCap, repositories []string, permissions map[string]any) ([]string, map[string]any, *rpcErr) {
	if tokenCap == nil {
		return repositories, permissions, nil
	}
	if tokenCap.ExcludeRepositories != nil {
		return applyExcludeCap(tokenCap, repositories, permissions)
	}
	allowedRepo := map[string]bool{}
	for _, repo := range tokenCap.Repositories {
		allowedRepo[repo] = true
	}
	if repositories == nil {
		repositories = append([]string(nil), tokenCap.Repositories...)
	} else {
		if len(repositories) == 0 {
			return nil, nil, errf(-32602, "repositories must not be empty for this caller: its rule limits tokens to %s", strings.Join(tokenCap.Repositories, ", "))
		}
		for _, repo := range repositories {
			if !allowedRepo[strings.ToLower(repo)] {
				return nil, nil, errf(-32602, "repository %q is outside this caller's token scope (%s)", repo, strings.Join(tokenCap.Repositories, ", "))
			}
		}
	}
	return capPermissions(tokenCap, repositories, permissions)
}

func applyExcludeCap(tokenCap *toolscope.TokenCap, repositories []string, permissions map[string]any) ([]string, map[string]any, *rpcErr) {
	excluded := strings.Join(tokenCap.ExcludeRepositories, ", ")
	if len(repositories) == 0 {
		return nil, nil, errf(-32602, "repositories must be named for this caller: its rule allows every repository except %s", excluded)
	}
	for _, repo := range repositories {
		if slices.Contains(tokenCap.ExcludeRepositories, strings.ToLower(repo)) {
			return nil, nil, errf(-32602, "repository %q is excluded from this caller's token scope (every repository except %s)", repo, excluded)
		}
	}
	if tokenCap.Permissions == nil {
		return repositories, permissions, nil
	}
	return capPermissions(tokenCap, repositories, permissions)
}

func capPermissions(tokenCap *toolscope.TokenCap, repositories []string, permissions map[string]any) ([]string, map[string]any, *rpcErr) {
	if permissions == nil {
		permissions = make(map[string]any, len(tokenCap.Permissions))
		for name, level := range tokenCap.Permissions {
			permissions[name] = level
		}
		return repositories, permissions, nil
	}
	if len(permissions) == 0 {
		return nil, nil, errf(-32602, "permissions must not be empty for this caller: its rule caps every token's permissions")
	}
	for name, raw := range permissions {
		level, ok := raw.(string)
		if !ok {
			return nil, nil, errf(-32602, "permission %s must be a string level", name)
		}
		limit, capped := tokenCap.Permissions[name]
		if !capped {
			return nil, nil, errf(-32602, "permission %s is outside this caller's token scope", name)
		}
		if permissionRank[level] == 0 || permissionRank[level] > permissionRank[limit] {
			return nil, nil, errf(-32602, "permission %s: %q exceeds this caller's limit %q", name, level, limit)
		}
	}
	return repositories, permissions, nil
}

func installationTokenResult(token *github.InstallationToken) any {
	return map[string]any{
		"content": []any{
			map[string]any{
				"type": "resource",
				"resource": map[string]any{
					"uri":      "file:///github-token.env",
					"mimeType": "text/plain",
					"text":     installationTokenEnv(token),
				},
			},
		},
		"isError": false,
	}
}

func installationTokenEnv(token *github.InstallationToken) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Expires at: %s\n", token.ExpiresAt)
	if token.RepositorySelection != "" {
		fmt.Fprintf(&b, "# Repository selection: %s\n", token.RepositorySelection)
	}
	if len(token.Permissions) > 0 {
		keys := make([]string, 0, len(token.Permissions))
		for k := range token.Permissions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			s, _ := token.Permissions[k].(string)
			parts = append(parts, k+"="+s)
		}
		fmt.Fprintf(&b, "# Permissions: %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(&b, "GITHUB_TOKEN=%s\n", token.Token)
	return b.String()
}

func (h *Handler) awsConfigGet(ctx context.Context) (any, *rpcErr) {
	obj, err := h.aws.GetConfig(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}

	payload := map[string]any{
		"bucket":       obj.Bucket,
		"key":          obj.Key,
		"content":      obj.Content,
		"contentType":  obj.ContentType,
		"etag":         obj.ETag,
		"lastModified": obj.LastModified,
		"size":         obj.Size,
	}
	text := obj.Content
	if text == "" {
		text = "(empty object)"
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": payload,
		"isError":           false,
	}, nil
}

// An empty list is what lets a caller tell "no sessions" from "the control
// plane is unreachable".
func (h *Handler) sessionList(ctx context.Context) (any, *rpcErr) {
	sessions, err := h.sessionPlatform.ListSessions(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	items := make([]any, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, sessionFields(s))
	}
	result := map[string]any{"sessions": items}
	if pending := h.creates.report(); len(pending) > 0 {
		result["pendingCreates"] = pending
	}
	return successResult(result), nil
}

// A snapshotted session has had its pods reclaimed, so the control plane omits
// `pod`; keep it omitted rather than reporting an empty name as if a pod
// existed.
func sessionFields(s sessionplatform.Session) map[string]any {
	fields := map[string]any{
		"id":           s.ID,
		"name":         s.Name,
		"workloadType": s.WorkloadType,
		"state":        s.State,
		"createdAt":    s.CreatedAt,
		"lastAccess":   s.LastAccess,
	}
	if s.Pod != "" {
		fields["pod"] = s.Pod
	}
	if len(s.Plugins) != 0 {
		fields["plugins"] = s.Plugins
	}
	if s.MemoryMultiplier > 1 {
		fields["memoryMultiplier"] = s.MemoryMultiplier
	}
	return fields
}

var turnKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func turnKeyArgument(obj map[string]any) (string, *rpcErr) {
	value, present := obj["turnKey"]
	if !present || value == nil {
		return "", nil
	}
	key, ok := value.(string)
	if !ok || !turnKeyPattern.MatchString(key) {
		return "", errf(-32602, "turnKey must be 1..128 letters, digits, _ or -")
	}
	return key, nil
}

func (h *Handler) sessionRead(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}

	var offset int64
	if ov, present := obj["offset"]; present && ov != nil {
		oi, ok := intValue(ov)
		if !ok {
			return nil, errf(-32602, "offset must be an integer")
		}
		if oi < 0 {
			return nil, errf(-32602, "offset must be >= 0")
		}
		offset = oi
	}

	read := sessionplatform.ReadRequest{Offset: offset}
	if value, present := obj["ticket"]; present {
		ticket, ok := value.(string)
		if !ok || strings.TrimSpace(ticket) == "" {
			return nil, errf(-32602, "ticket must be a non-empty string")
		}
		read.Ticket = ticket
	}
	turnKey, refused := turnKeyArgument(obj)
	if refused != nil {
		return nil, refused
	}
	if turnKey != "" && read.Ticket != "" {
		return nil, errf(-32602, "name the turn by ticket or by turnKey, not both")
	}
	read.TurnKey = turnKey
	if refusal := h.refuseSnapshot(ctx, *id, "read"); refusal != nil {
		return refusal, nil
	}

	result, err := h.sessionPlatform.ReadSession(ctx, *id, read)
	if err != nil {
		return toolError(ctx, err), nil
	}

	fields := map[string]any{
		"payload":    result.Payload,
		"nextOffset": result.NextOffset,
		"path":       result.Path,
		"session":    sessionFields(result.Session),
	}
	if result.Turn != nil {
		fields["turn"] = result.Turn
	}
	if result.Turns != nil {
		fields["turns"] = result.Turns
	}
	return successResult(fields), nil
}

// Both arguments are validated here so that a malformed call is refused before
// any request is issued — the same structural guarantee sessionRead makes for a bad cursor:
// nothing was sent, so the session cannot have been touched.
func (h *Handler) sessionWrite(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}
	pv, present := obj["payload"]
	if !present || pv == nil {
		return nil, errf(-32602, "payload is required")
	}
	payload, ok := pv.(string)
	if !ok {
		return nil, errf(-32602, "payload must be a string")
	}
	var opts sessionplatform.WriteOptions
	if v, present := obj["toolApprovals"]; present && v != nil {
		// false would be dropped from the request body and mean the same as
		// omitting it, so only a bool is taken and only true asks for it.
		ask, ok := v.(bool)
		if !ok {
			return nil, errf(-32602, "toolApprovals must be a boolean")
		}
		opts.ToolApprovals = ask
	}
	turnKey, refused := turnKeyArgument(obj)
	if refused != nil {
		return nil, refused
	}
	opts.TurnKey = turnKey

	if refusal := h.refuseSnapshot(ctx, *id, "write"); refusal != nil {
		return refusal, nil
	}

	result, err := h.sessionPlatform.WriteSession(ctx, *id, payload, opts)
	if err != nil {
		return toolError(ctx, err), nil
	}

	fields := map[string]any{"path": result.Path, "session": sessionFields(result.Session)}
	if result.Ticket != "" {
		fields["ticket"] = result.Ticket
	}
	if result.AcceptedSeq != nil {
		fields["accepted_seq"] = *result.AcceptedSeq
	}
	if result.TurnKey != "" {
		fields["turn_key"] = result.TurnKey
	}
	if result.Replayed {
		fields["replayed"] = true
	}
	return successResult(fields), nil
}

// sessionGitHubCredentialsInstall has a claude-code or codex-task session's own
// pod issue a short-lived GitHub token and install it for its git and gh
// (session-platform AC-E10). The token is issued by that pod's K3s MCP sidecar
// and written in that pod; neither this server's caller nor this server sees
// it. The arguments are github_app_installation_token's, parsed the same way.
func (h *Handler) sessionGitHubCredentialsInstall(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}
	var req sessionplatform.GitHubCredentialsRequest
	if rv, present := obj["repositories"]; present && rv != nil {
		arr, ok := rv.([]any)
		if !ok {
			return nil, errf(-32602, "repositories must be an array of strings")
		}
		for _, item := range arr {
			s, ok := item.(string)
			if !ok {
				return nil, errf(-32602, "repositories must be an array of strings")
			}
			req.Repositories = append(req.Repositories, s)
		}
	}
	if pv, present := obj["permissions"]; present && pv != nil {
		m, ok := pv.(map[string]any)
		if !ok {
			return nil, errf(-32602, "permissions must be an object")
		}
		req.Permissions = make(map[string]string, len(m))
		for name, level := range m {
			s, ok := level.(string)
			if !ok {
				return nil, errf(-32602, "permissions must map each name to a string level")
			}
			req.Permissions[name] = s
		}
	}

	// Like session_write, an archived session is not restored here: the
	// restore can outlast the edge's idle timeout.
	sess, err := h.sessionPlatform.GetSession(ctx, *id)
	if err != nil {
		return toolError(ctx, err), nil
	}
	if sess.State == "snapshot" {
		return toolText(fmt.Sprintf("session %q is archived (state 'snapshot'): session_github_credentials_install "+
			"does not restore it. Call session_restore with this id first, then wait until session_list reports the "+
			"session 'active' and install again. Nothing was sent to the session.", *id), true), nil
	}

	result, err := h.sessionPlatform.InstallGitHubCredentials(ctx, *id, req)
	if err != nil {
		return toolError(ctx, err), nil
	}
	fields := map[string]any{
		"path":    result.Path,
		"session": sessionFields(result.Session),
		"files":   result.Files,
	}
	for key, value := range map[string]string{
		"expiresAt": result.ExpiresAt, "repositorySelection": result.RepositorySelection, "permissions": result.Permissions,
	} {
		if value != "" {
			fields[key] = value
		}
	}
	return successResult(fields), nil
}

// refuseSnapshot keeps session_read and session_write from restoring a frozen
// session as a side effect (prd-session-read AC2, prd-session-write AC2). The
// control plane would restore it inside the call, and a restore can outlast
// the edge's idle timeout, so the restore has one tool of its own that answers
// pending instead. It returns nil when the call may go ahead. The check is a
// passive read; a freeze that lands between it and the call still restores, as
// the control plane always has.
func (h *Handler) refuseSnapshot(ctx context.Context, id, verb string) any {
	sess, err := h.sessionPlatform.GetSession(ctx, id)
	if err != nil {
		return toolError(ctx, err)
	}
	if sess.State != "snapshot" {
		return nil
	}
	return toolText(fmt.Sprintf("session %q is archived (state 'snapshot'): session_%s does not restore it. "+
		"Call session_restore with this id first, then wait until session_list reports the session 'active' "+
		"and %s it again. Nothing was sent to the session.", id, verb, verb), true)
}

func (h *Handler) sessionCreate(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	req, rerr := createRequestArgs(obj)
	if rerr != nil {
		return nil, rerr
	}
	return h.provision(ctx, "session_create", req, nil, func(ctx context.Context) (*sessionplatform.Session, map[string]any, error) {
		created, err := h.sessionPlatform.CreateSession(ctx, req)
		return created, nil, err
	}), nil
}

// createRequestArgs reads the arguments session_create and role_session_start share.
func createRequestArgs(obj map[string]any) (sessionplatform.CreateRequest, *rpcErr) {
	var req sessionplatform.CreateRequest
	for key, dst := range map[string]*string{
		"name": &req.Name, "workloadType": &req.WorkloadType, "model": &req.Model,
	} {
		v, present := obj[key]
		if !present || v == nil {
			continue
		}
		str, ok := v.(string)
		if !ok {
			return req, errf(-32602, "%s must be a string", key)
		}
		*dst = str
	}
	if strings.TrimSpace(req.Name) == "" {
		return req, errf(-32602, "name is required and must contain a non-whitespace character")
	}
	memory, rerr := memoryMultiplierArg(obj)
	if rerr != nil {
		return req, rerr
	}
	if memory != nil {
		req.MemoryMultiplier = *memory
	}
	if v, present := obj["plugins"]; present && v != nil {
		list, ok := v.([]any)
		if !ok || len(list) == 0 {
			return req, errf(-32602, "plugins must be a non-empty array of plugin names")
		}
		req.Plugins = make([]string, 0, len(list))
		for _, item := range list {
			name, ok := item.(string)
			if !ok {
				return req, errf(-32602, "plugins must be a non-empty array of plugin names")
			}
			req.Plugins = append(req.Plugins, name)
		}
	}
	return req, nil
}

// provision runs create and answers pending when it outlasts the wait. known is
// what the answer says about the session either way; create adds what only the
// finished session can tell, which a pending answer leaves to session_list.
func (h *Handler) provision(ctx context.Context, tool string, req sessionplatform.CreateRequest, known map[string]any,
	create func(context.Context) (*sessionplatform.Session, map[string]any, error)) any {
	// Detached on purpose (AC7): when the edge cuts a slow call, a create still
	// riding the request's context is cancelled and the control plane reclaims
	// the half-made pod. WithoutCancel keeps the tenant identity in ctx.
	type outcome struct {
		session *sessionplatform.Session
		detail  map[string]any
		err     error
	}
	done := make(chan outcome, 1)
	started := time.Now()
	go func() {
		created, detail, err := create(context.WithoutCancel(ctx))
		done <- outcome{created, detail, err}
	}()

	wait := h.sessionCreateWait
	if wait <= 0 {
		wait = defaultSessionCreateWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case got := <-done:
		if got.err != nil {
			return toolError(ctx, got.err)
		}
		payload := map[string]any{"session": sessionFields(*got.session)}
		maps.Copy(payload, known)
		maps.Copy(payload, got.detail)
		return successResult(payload)
	case <-timer.C:
	case <-ctx.Done():
	}

	tracked := h.creates.add(strings.TrimSpace(req.Name), req.WorkloadType, started)
	go func() {
		got := <-done
		h.creates.finish(tracked, got.session, got.detail, got.err)
		elapsed := time.Since(started).Round(time.Millisecond)
		if got.err != nil {
			slog.Warn(tool+" finished after the tool answered", "name", req.Name,
				"workloadType", req.WorkloadType, "elapsed", elapsed, "result", "error", "error", got.err.Error())
			return
		}
		slog.Info(tool+" finished after the tool answered", "name", req.Name,
			"workloadType", req.WorkloadType, "elapsed", elapsed, "result", "success", "id", got.session.ID)
	}()
	payload := map[string]any{
		"pending": true,
		"session": map[string]any{
			"name":         strings.TrimSpace(req.Name),
			"workloadType": req.WorkloadType,
			"state":        "starting",
		},
		"message": fmt.Sprintf("The session is still starting after %s; the control plane keeps provisioning it "+
			"(a pod may be waiting for a node to scale up). Do not call %s again for it — poll "+
			"session_list for a session named %q, which appears there once it is active. Until then "+
			"session_list also reports this create under 'pendingCreates' with its state: 'starting', "+
			"'created' with the id, or 'failed' with the control plane's error, after which it is safe to "+
			"create again. If neither has changed within about %s, provisioning failed.",
			wait, tool, strings.TrimSpace(req.Name), sessionCreatePendingHorizon),
	}
	maps.Copy(payload, known)
	return successResult(payload)
}

func (h *Handler) sessionDelete(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}

	if err := h.sessionPlatform.DeleteSession(ctx, *id); err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{"id": *id, "deleted": true}), nil
}

// memoryTiers are the memory tiers the control plane offers, mirrored here so
// a value it would refuse is refused before any call. The list, the three
// tools' schema enums and the refusal message are the same contract, so they
// are written once and read from here (TestToolsListAdvertisesSessionCreate
// pins the schema against it).
var memoryTiers = []int64{1, 2, 4, 8, 16, 32}

// memoryTiersMessage renders memoryTiers for the refusal message: "1, 2, 4, 8,
// 16, 32".
func memoryTiersMessage() string {
	parts := make([]string, len(memoryTiers))
	for i, t := range memoryTiers {
		parts[i] = strconv.FormatInt(t, 10)
	}
	return strings.Join(parts, ", ")
}

// memoryMultiplierArg reads the optional memoryMultiplier of session_create,
// session_restore and session_recover: one of the control plane's tiers.
func memoryMultiplierArg(obj map[string]any) (*int, *rpcErr) {
	v, present := obj["memoryMultiplier"]
	if !present || v == nil {
		return nil, nil
	}
	n, ok := intValue(v)
	if !ok || !slices.Contains(memoryTiers, n) {
		return nil, errf(-32602, "memoryMultiplier must be one of %s", memoryTiersMessage())
	}
	m := int(n)
	return &m, nil
}

// restoreOptions reads session_restore's and session_recover's optional
// memoryMultiplier. Unlike session_create, 1 is kept: it lowers the tier.
func restoreOptions(obj map[string]any) (sessionplatform.RestoreOptions, *rpcErr) {
	m, rerr := memoryMultiplierArg(obj)
	return sessionplatform.RestoreOptions{MemoryMultiplier: m}, rerr
}

func (h *Handler) sessionRecover(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}

	opts, bad := restoreOptions(obj)
	if bad != nil {
		return nil, bad
	}

	recovered, err := h.sessionPlatform.RecoverSession(ctx, *id, opts)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{"session": recovered}), nil
}

func (h *Handler) sessionArchive(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}

	// Detached for the same reason as session_create: a claude-code archive
	// can outlast the edge's idle timeout, and a cancelled request would make
	// the control plane abandon the freeze half way.
	type outcome struct {
		session *sessionplatform.Session
		err     error
	}
	done := make(chan outcome, 1)
	started := time.Now()
	go func() {
		archived, err := h.sessionPlatform.ArchiveSession(context.WithoutCancel(ctx), *id)
		done <- outcome{archived, err}
	}()

	wait := h.sessionArchiveWait
	if wait <= 0 {
		wait = defaultSessionArchiveWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case got := <-done:
		if got.err != nil {
			return toolError(ctx, got.err), nil
		}
		return successResult(map[string]any{"session": sessionFields(*got.session)}), nil
	case <-timer.C:
	case <-ctx.Done():
	}

	go func() {
		got := <-done
		elapsed := time.Since(started).Round(time.Millisecond)
		if got.err != nil {
			slog.Warn("session_archive finished after the tool answered", "id", *id,
				"elapsed", elapsed, "result", "error", "error", got.err.Error())
			return
		}
		slog.Info("session_archive finished after the tool answered", "id", *id,
			"elapsed", elapsed, "result", "success", "state", got.session.State)
	}()
	return successResult(map[string]any{
		"pending": true,
		"session": map[string]any{"id": *id, "state": "archiving"},
		"message": fmt.Sprintf("The archive is still running after %s (a claude-code session first waits for "+
			"its running turn to finish); the control plane keeps going. Do not call session_restore on it "+
			"meanwhile, since that would bring it back. Poll session_list: the session's "+
			"state turns 'snapshot' and its pod disappears once the archive is committed. If it is still "+
			"'active' after about 10 minutes, the archive failed and the session was left running.",
			wait),
	}), nil
}

func (h *Handler) sessionRestore(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}
	opts, bad := restoreOptions(obj)
	if bad != nil {
		return nil, bad
	}

	// Detached for the same reason as session_create and session_archive: a
	// restore waits for a fresh pod and the archive, which can outlast the
	// edge's idle timeout. The control plane keeps restoring after a caller
	// leaves (session-platform AC-A4); this keeps the call itself from failing.
	type outcome struct {
		session *sessionplatform.Session
		err     error
	}
	done := make(chan outcome, 1)
	started := time.Now()
	go func() {
		restored, err := h.sessionPlatform.RestoreSession(context.WithoutCancel(ctx), *id, opts)
		done <- outcome{restored, err}
	}()

	wait := h.sessionRestoreWait
	if wait <= 0 {
		wait = defaultSessionRestoreWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case got := <-done:
		if got.err != nil {
			return toolError(ctx, got.err), nil
		}
		return successResult(map[string]any{"session": sessionFields(*got.session)}), nil
	case <-timer.C:
	case <-ctx.Done():
	}

	go func() {
		got := <-done
		elapsed := time.Since(started).Round(time.Millisecond)
		if got.err != nil {
			slog.Warn("session_restore finished after the tool answered", "id", *id,
				"elapsed", elapsed, "result", "error", "error", got.err.Error())
			return
		}
		slog.Info("session_restore finished after the tool answered", "id", *id,
			"elapsed", elapsed, "result", "success", "state", got.session.State)
	}()
	return successResult(map[string]any{
		"pending": true,
		"session": map[string]any{"id": *id, "state": "restoring"},
		"message": fmt.Sprintf("The restore is still running after %s (a fresh pod may be pulling its image or "+
			"waiting for a node, then the archive is applied); the control plane keeps going. Do not call "+
			"session_restore again for it — poll session_list until the session's state turns 'active' and it "+
			"has a pod, then use session_read and session_write. If it is still 'snapshot' after about 15 "+
			"minutes, the restore failed and session_restore can be called again.",
			wait),
	}), nil
}

func (h *Handler) grafanaToken(ctx context.Context) (any, *rpcErr) {
	creds, err := h.grafana.CreateToken(ctx)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return grafanaTokenResult(creds), nil
}

func grafanaTokenResult(creds *grafana.Credentials) any {
	return map[string]any{
		"content": []any{
			map[string]any{
				"type": "resource",
				"resource": map[string]any{
					"uri":      "file:///grafana-token.env",
					"mimeType": "text/plain",
					"text":     grafanaTokenEnv(creds),
				},
			},
		},
		"isError": false,
	}
}

func grafanaTokenEnv(creds *grafana.Credentials) string {
	var b strings.Builder
	if creds.ExpiresAt != "" {
		fmt.Fprintf(&b, "# token expires %s\n", creds.ExpiresAt)
	}
	fmt.Fprintf(&b, "GRAFANA_METRICS_URL=%s\n", creds.MetricsURL)
	fmt.Fprintf(&b, "GRAFANA_METRICS_USER=%s\n", creds.MetricsUser)
	fmt.Fprintf(&b, "GRAFANA_LOGS_URL=%s\n", creds.LogsURL)
	fmt.Fprintf(&b, "GRAFANA_LOGS_USER=%s\n", creds.LogsUser)
	if creds.TracesURL != "" {
		fmt.Fprintf(&b, "GRAFANA_TRACES_URL=%s\n", creds.TracesURL)
		fmt.Fprintf(&b, "GRAFANA_TRACES_USER=%s\n", creds.TracesUser)
	}
	fmt.Fprintf(&b, "# GRAFANA_TOKEN is the shared Basic-auth password for every *_USER value above\n")
	fmt.Fprintf(&b, "GRAFANA_TOKEN=%s\n", creds.Token)
	return b.String()
}

func (h *Handler) opensearchSearch(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	query := optionalString(obj, "query")
	if query == nil {
		return nil, errf(-32602, "query is required")
	}
	index := optionalString(obj, "index")

	var size *int64
	if v, present := obj["size"]; present {
		n, ok := intValue(v)
		if !ok {
			return nil, errf(-32602, "size must be an integer")
		}
		size = &n
	}

	result, err := h.opensearch.Search(ctx, *query, index, size)
	if err != nil {
		return toolError(ctx, err), nil
	}
	payload := map[string]any{
		"query": *query,
		"index": index,
		"total": result.Total,
		"hits":  result.Hits,
	}
	return successResult(payload), nil
}

func (h *Handler) opensearchDocumentPut(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	index := optionalString(obj, "index")
	if index == nil {
		return nil, errf(-32602, "index is required")
	}
	dv, present := obj["document"]
	if !present {
		return nil, errf(-32602, "document is required")
	}
	document, ok := dv.(map[string]any)
	if !ok {
		return nil, errf(-32602, "document must be an object")
	}
	id := optionalString(obj, "id")

	result, err := h.opensearch.PutDocument(ctx, *index, id, document)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{
		"index":  result.Index,
		"id":     result.ID,
		"result": result.Result,
	}), nil
}

func (h *Handler) opensearchDocumentDelete(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	index := optionalString(obj, "index")
	if index == nil {
		return nil, errf(-32602, "index is required")
	}
	id := optionalString(obj, "id")
	if id == nil {
		return nil, errf(-32602, "id is required")
	}

	result, err := h.opensearch.DeleteDocument(ctx, *index, *id)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{
		"index":  result.Index,
		"id":     result.ID,
		"result": result.Result,
	}), nil
}

func (h *Handler) dbQuery(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	database, statement, params, rerr := parseSQLArgs(raw)
	if rerr != nil {
		return nil, rerr
	}
	obj, _ := decodeObject(raw)
	var maxRows *int64
	if v, present := obj["max_rows"]; present {
		n, ok := intValue(v)
		if !ok {
			return nil, errf(-32602, "max_rows must be an integer")
		}
		maxRows = &n
	}

	result, err := h.sql.SQLQuery(ctx, database, statement, params, maxRows)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{
		"database":  database,
		"columns":   result.Columns,
		"rows":      result.Rows,
		"row_count": result.RowCount,
		"truncated": result.Truncated,
	}), nil
}

func (h *Handler) dbExec(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	database, statement, params, rerr := parseSQLArgs(raw)
	if rerr != nil {
		return nil, rerr
	}
	if obj, _ := decodeObject(raw); obj["max_rows"] != nil {
		return nil, errf(-32602, "max_rows applies to db_query only")
	}

	result, err := h.sql.SQLExec(ctx, database, statement, params)
	if err != nil {
		return toolError(ctx, err), nil
	}
	return successResult(map[string]any{
		"database":          database,
		"rows_affected":     result.RowsAffected,
		"last_insert_rowid": result.LastInsertRowID,
	}), nil
}

// parseSQLArgs keeps an omitted params (nil: db_exec runs a batch) apart from
// an empty one (one statement without placeholders).
func parseSQLArgs(raw json.RawMessage) (string, string, []any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return "", "", nil, errf(-32602, "arguments must be an object")
	}
	database := optionalString(obj, "database")
	if database == nil || *database == "" {
		return "", "", nil, errf(-32602, "database is required")
	}
	statement := optionalString(obj, "sql")
	if statement == nil || strings.TrimSpace(*statement) == "" {
		return "", "", nil, errf(-32602, "sql is required")
	}
	var params []any
	if v, present := obj["params"]; present {
		list, ok := v.([]any)
		if !ok {
			return "", "", nil, errf(-32602, "params must be an array")
		}
		params = list
	}
	return *database, *statement, params, nil
}

func optionalString(obj map[string]any, key string) *string {
	v, ok := obj[key]
	if !ok {
		return nil
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	return &s
}

func boolArg(obj map[string]any, key string) (value bool, present bool, rerr *rpcErr) {
	v, ok := obj[key]
	if !ok {
		return false, false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, true, errf(-32602, "%s must be a boolean", key)
	}
	return b, true, nil
}

func intValue(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

func isNullArg(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || string(t) == "null"
}

func decodeObject(raw json.RawMessage) (map[string]any, bool) {
	if isNullArg(raw) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

func successResult(payload map[string]any) any {
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": prettyJSON(payload)}},
		"structuredContent": payload,
		"isError":           false,
	}
}

func toolText(text string, isError bool) any {
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"isError": isError,
	}
}

// toolError renders a handler's failure for the client, and tells the record
// when that failure was an integration that is not configured: the response
// looks the same either way (the caller has always read the message), the
// record does not (the record counts an unconfigured refusal, not an error).
func toolError(ctx context.Context, err error) any {
	var u interface{ Unavailable() bool }
	if errors.As(err, &u) && u.Unavailable() {
		if note := noteFrom(ctx); note != nil {
			note.reason = eventlog.ReasonUnconfigured
		}
	}
	return toolText(err.Error(), true)
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		b2, _ := json.Marshal(v)
		return string(b2)
	}
	return string(b)
}

func nullID() json.RawMessage { return json.RawMessage("null") }

func successResponse(id json.RawMessage, result any) rpcResponse {
	b, err := json.Marshal(result)
	if err != nil {
		b = json.RawMessage("null")
	}
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: b}
}

func errorResponse(id json.RawMessage, code int, message string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcErrorBody{Code: code, Message: message}}
}

func writeResponse(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}
