// Package serve is the long-lived service behind `ai-rulez serve`: the content
// scan, resolve, graph and lint API of pkg/airulez kept warm behind a socket, for
// consumers that are not written in Go.
//
// The wire protocol is newline-delimited JSON-RPC 2.0: a client writes one JSON
// request per line and reads one JSON response per line, in any order, matched by
// id. The operations, their parameters and their results are described by
// schema/serve.v1.schema.json and, for people, by the "Service mode" page of the
// website.
//
// The service reads nothing the request does not name. A directory or repository
// must lie below a root the operator listed at startup, git runs through a runner
// that allows three read-only subcommands, and every request is bounded in size,
// time, concurrency and result size. A limit or a parse failure is an error
// result; the process keeps serving.
package serve

import (
	"encoding/json"
	"fmt"
)

// ProtocolVersion is the version of the wire protocol; it is reported by the
// version operation and changes only with an incompatible change.
const ProtocolVersion = 1

// jsonRPCVersion is the value of the jsonrpc member of every message.
const jsonRPCVersion = "2.0"

// Methods the service answers.
const (
	MethodScan         = "scan"
	MethodResolve      = "resolve"
	MethodResolveBatch = "resolve_batch"
	MethodGraph        = "graph"
	MethodLint         = "lint"
	MethodSARIF        = "sarif"
	MethodHealth       = "health"
	MethodVersion      = "version"
	MethodCancel       = "cancel"
)

// Kind classifies a failed request. It is stable and is what a client switches
// on; Message is for people.
type Kind string

// The kinds of error a request can fail with.
const (
	KindParse            Kind = "parse_error"
	KindInvalidRequest   Kind = "invalid_request"
	KindMethodNotFound   Kind = "method_not_found"
	KindInvalidParams    Kind = "invalid_params"
	KindRequestTooLarge  Kind = "request_too_large"
	KindResultTooLarge   Kind = "result_too_large"
	KindBusy             Kind = "busy"
	KindTimeout          Kind = "timeout"
	KindCanceled         Kind = "canceled"
	KindWorkspaceDenied  Kind = "workspace_denied"
	KindWorkspaceInvalid Kind = "workspace_invalid"
	KindLimitExceeded    Kind = "limit_exceeded"
	KindUnsupported      Kind = "unsupported"
	KindFailed           Kind = "failed"
	KindInternal         Kind = "internal"
)

// rpcCode is the JSON-RPC error code of a Kind: the reserved codes where
// JSON-RPC defines one, the implementation-defined range otherwise.
func rpcCode(kind Kind) int {
	return map[Kind]int{
		KindParse:            -32700,
		KindInvalidRequest:   -32600,
		KindMethodNotFound:   -32601,
		KindInvalidParams:    -32602,
		KindInternal:         -32603,
		KindRequestTooLarge:  -32001,
		KindResultTooLarge:   -32002,
		KindBusy:             -32003,
		KindTimeout:          -32004,
		KindCanceled:         -32005,
		KindWorkspaceDenied:  -32006,
		KindWorkspaceInvalid: -32007,
		KindLimitExceeded:    -32008,
		KindUnsupported:      -32009,
		KindFailed:           -32010,
	}[kind]
}

// Request is one client message. A message without an id is a notification and
// is not answered.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is the answer to one request: exactly one of Result and Error is set.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is the structured error of a failed request.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    Data   `json:"data"`
}

// Data is the machine-readable part of an Error.
type Data struct {
	Kind Kind `json:"kind"`
	// Limit names the bound that was hit, for the kinds that report one.
	Limit string `json:"limit,omitempty"`
	// Max is the value of that bound.
	Max int64 `json:"max,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Data.Kind, e.Message) }

// newError builds the Error of a kind.
func newError(kind Kind, format string, args ...any) *Error {
	return &Error{Code: rpcCode(kind), Message: fmt.Sprintf(format, args...), Data: Data{Kind: kind}}
}

// limitError is an Error that names the bound that was hit.
func limitError(kind Kind, limit string, maxValue int64, format string, args ...any) *Error {
	e := newError(kind, format, args...)
	e.Data.Limit, e.Data.Max = limit, maxValue
	return e
}

// WorkspaceRef names the content a request works on: exactly one of Dir, Git and
// Files.
type WorkspaceRef struct {
	// Dir is a directory below one of the roots the service was started with.
	Dir string `json:"dir,omitempty"`
	// Git is a revision of a repository below one of the roots; nothing is
	// checked out.
	Git *GitRef `json:"git,omitempty"`
	// Files is a tree held in the request: slash-separated relative path to
	// content.
	Files map[string]string `json:"files,omitempty"`
}

// GitRef is a revision of a repository.
type GitRef struct {
	Repo string `json:"repo"`
	Rev  string `json:"rev"`
}

// Common is what every operation that works on a workspace accepts.
type Common struct {
	Workspace WorkspaceRef `json:"workspace"`
	// TimeoutMS bounds the request; zero uses the service default and a larger
	// value is lowered to the service maximum.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// ScanParams are the parameters of scan, resolve, resolve_batch and graph.
type ScanParams struct {
	Common
	// Limits lowers the scan bounds; a field above the service's own is lowered
	// to it, zero keeps it.
	Limits  LimitsParams `json:"limits,omitempty"`
	Presets []string     `json:"presets,omitempty"`
	Exclude []string     `json:"exclude,omitempty"`
}

// LimitsParams are the scan bounds a client may lower.
type LimitsParams struct {
	MaxItems       int   `json:"max_items,omitempty"`
	MaxFileBytes   int64 `json:"max_file_bytes,omitempty"`
	MaxDepth       int   `json:"max_depth,omitempty"`
	MaxEntries     int   `json:"max_entries,omitempty"`
	MaxImportDepth int   `json:"max_import_depth,omitempty"`
	MaxImports     int   `json:"max_imports,omitempty"`
}

// ResolveParams are the parameters of resolve.
type ResolveParams struct {
	ScanParams
	Path string `json:"path"`
	ResolveOptionsParams
}

// ResolveBatchParams are the parameters of resolve_batch.
type ResolveBatchParams struct {
	ScanParams
	Paths []string `json:"paths"`
	ResolveOptionsParams
}

// ResolveOptionsParams mirror content.ResolveOptions.
type ResolveOptionsParams struct {
	Agent      string   `json:"agent,omitempty"`
	MaxEntries int      `json:"max_entries,omitempty"`
	MaxBytes   int      `json:"max_bytes,omitempty"`
	Kinds      []string `json:"kinds,omitempty"`
}

// LintParams are the parameters of lint and sarif: a directory workspace, or one
// document.
type LintParams struct {
	Common
	Document *DocumentParams `json:"document,omitempty"`
	Options  LintOptions     `json:"options,omitempty"`
}

// DocumentParams is one item held in the request.
type DocumentParams struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

// LintOptions is the subset of airulez.LintOptions a request may set. Nothing
// that reads a baseline, starts a scanner or reaches the network is offered.
type LintOptions struct {
	Only         []string          `json:"only,omitempty"`
	Skip         []string          `json:"skip,omitempty"`
	Severity     map[string]string `json:"severity,omitempty"`
	Analyzers    []string          `json:"analyzers,omitempty"`
	SecurityOnly bool              `json:"security_only,omitempty"`
	Profile      string            `json:"profile,omitempty"`
	BlockOn      string            `json:"block_on,omitempty"`
	FailOn       string            `json:"fail_on,omitempty"`
}

// CancelParams are the parameters of cancel.
type CancelParams struct {
	ID json.RawMessage `json:"id"`
}
