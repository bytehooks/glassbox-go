package glassbox

// Wire shapes of the public GlassBox API (glassbox-api.bytehooks.com/glassbox).

// SandboxStatus is "starting" while the image is pulled and the microVM boots, and
// "removed" once the sandbox is deleted or its lifetime ends.
type SandboxStatus string

const (
	StatusStarting SandboxStatus = "starting"
	StatusRunning  SandboxStatus = "running"
	StatusPaused   SandboxStatus = "paused"
	StatusFailed   SandboxStatus = "failed"
	StatusRemoved  SandboxStatus = "removed"
)

// Egress modes for NetworkPolicy.
const (
	// EgressPublic (the default) allows the public internet; private ranges and cloud
	// metadata stay blocked, and Deny blocks hosts by name.
	EgressPublic = "public"
	// EgressAllowlist allows only DNS and the hosts in Allow. The request's host must
	// match, so raw IPs and spoofed Host headers fail.
	EgressAllowlist = "allowlist"
	// EgressNone allows no egress at all.
	EgressNone = "none"
)

// NetworkPolicy holds egress rules, enforced outside the VM. Entries are host names
// (api.github.com), wildcards (*.pypi.org, which also matches pypi.org), IPs or CIDRs.
type NetworkPolicy struct {
	Egress string   `json:"egress"`
	Allow  []string `json:"allow,omitempty"`
	Deny   []string `json:"deny,omitempty"`
}

// FilePolicy holds absolute paths in the image, fixed at create. ReadOnly paths are
// mounted read-only; Hidden paths are removed before boot.
type FilePolicy struct {
	ReadOnly []string `json:"read_only,omitempty"`
	Hidden   []string `json:"hidden,omitempty"`
}

type Sandbox struct {
	ID string `json:"id"`
	// MsbName is the name given at create, or the ID.
	MsbName         string        `json:"msb_name"`
	Image           string        `json:"image"`
	Status          SandboxStatus `json:"status"`
	CreatedAtUnixMs int64         `json:"created_at_unix_ms"`
	HostPID         *int          `json:"host_pid"`
	LastError       *string       `json:"last_error"`
	// TimeoutS is the lifetime in seconds; 0 for an always-on sandbox.
	TimeoutS int `json:"timeout_s"`
	// AlwaysOn: no lifetime, runs until removed.
	AlwaysOn bool `json:"always_on"`
	// Forkable: can be forked with its memory and processes.
	Forkable bool `json:"forkable"`
	// ParentID is the sandbox this one was forked from.
	ParentID *string `json:"parent_id"`
	// Network is nil for the defaults (public egress).
	Network *NetworkPolicy `json:"network"`
	Files   *FilePolicy    `json:"files"`
}

// CreateSandboxOptions configures a new sandbox. Only Image is required.
type CreateSandboxOptions struct {
	// Image is an OCI image reference, e.g. "python:3.12-slim".
	Image string `json:"image"`
	Name  string `json:"name,omitempty"`
	// CPUs is 1-8, default 1.
	CPUs int `json:"cpus,omitempty"`
	// MemoryMiB is 128-16384, default 512.
	MemoryMiB int `json:"memory_mib,omitempty"`
	// TimeoutS is the lifetime in seconds (60-86400, default 3600).
	TimeoutS int `json:"timeout_s,omitempty"`
	// AlwaysOn gives the sandbox no lifetime: it runs until you remove it, billed for every
	// second it runs, and stops if your credit runs out. TimeoutS is ignored.
	AlwaysOn bool `json:"always_on,omitempty"`
	// Forkable boots the sandbox so it can be forked later (ForkSandbox), with its memory
	// and running processes. Allowlist egress rules can't be forked yet.
	Forkable bool `json:"forkable,omitempty"`
	// Env is set for the workload and every exec.
	Env map[string]string `json:"env,omitempty"`
	// Capture records what runs inside: processes, file changes, connections, HTTPS and
	// LLM calls. Read it with Activity.
	Capture bool `json:"capture,omitempty"`
	// RunAsRoot runs the workload and every exec as root inside the microVM.
	RunAsRoot bool           `json:"run_as_root,omitempty"`
	Network   *NetworkPolicy `json:"network,omitempty"`
	Files     *FilePolicy    `json:"files,omitempty"`
}

type ExecOptions struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	// Cwd is the working directory inside the sandbox.
	Cwd string `json:"cwd,omitempty"`
	// TimeoutSecs defaults to 300.
	TimeoutSecs int `json:"timeout_secs,omitempty"`
}

type ExecOutcome struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timed_out"`
	// Truncated means the output was longer than the server keeps; use ExecStream for
	// large output.
	Truncated  bool  `json:"truncated"`
	DurationMs int64 `json:"duration_ms"`
}

// ExecEvent is one line of a streamed exec: Type is "stdout" or "stderr" (with Data),
// then "exited" (with Code) or "failed" (with Data).
type ExecEvent struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Code int    `json:"code,omitempty"`
}

type FileEntry struct {
	Path string `json:"path"`
	// Kind is "file", "directory", "symlink" or "other".
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	// Modified is RFC 3339.
	Modified string `json:"modified"`
}

// BlockedConnection is a connection the egress rules refused or closed.
type BlockedConnection struct {
	T      string `json:"t"`
	IP     string `json:"ip"`
	Port   int    `json:"port,omitempty"`
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason"`
}

type ActivityStats struct {
	Processes    int   `json:"processes"`
	Failed       int   `json:"failed"`
	FilesChanged int   `json:"files_changed"`
	FilesRead    int   `json:"files_read"`
	Connections  int   `json:"connections"`
	HTTPCalls    int   `json:"http_calls"`
	LLMCalls     int   `json:"llm_calls"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

type ActivityProcess struct {
	ID int `json:"id"`
	// Parent is the ID of the parent entry, -1 for a root.
	Parent     int      `json:"parent"`
	PID        int      `json:"pid"`
	Comm       string   `json:"comm"`
	Command    string   `json:"command"`
	File       string   `json:"file,omitempty"`
	StartMs    float64  `json:"start_ms"`
	EndMs      *float64 `json:"end_ms,omitempty"`
	ExitCode   *int     `json:"exit_code,omitempty"`
	DurationMs *int64   `json:"duration_ms,omitempty"`
	PeakKB     *int64   `json:"peak_kb,omitempty"`
}

type ActivityFile struct {
	Path string `json:"path"`
	// Op is write, create_dir, rename, delete, truncate, read or list.
	Op    string  `json:"op"`
	PID   int     `json:"pid"`
	Comm  string  `json:"comm"`
	Count int     `json:"count"`
	Bytes int64   `json:"bytes,omitempty"`
	TMs   float64 `json:"t_ms"`
}

type ActivityConnection struct {
	// Kind is connect, listen or bind.
	Kind  string  `json:"kind"`
	Dest  string  `json:"dest"`
	Host  string  `json:"host,omitempty"`
	PID   int     `json:"pid"`
	Comm  string  `json:"comm"`
	Count int     `json:"count"`
	TMs   float64 `json:"t_ms"`
}

type ActivityLLM struct {
	Provider     string `json:"provider"`
	Model        string `json:"model,omitempty"`
	InputTokens  int64  `json:"input_tokens,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	Stream       bool   `json:"stream,omitempty"`
}

type ActivityHTTP struct {
	TMs             float64           `json:"t_ms"`
	DurationMs      float64           `json:"duration_ms,omitempty"`
	PID             int               `json:"pid"`
	Comm            string            `json:"comm"`
	Method          string            `json:"method"`
	Host            string            `json:"host"`
	Path            string            `json:"path"`
	Status          int               `json:"status,omitempty"`
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	RequestBody     string            `json:"request_body,omitempty"`
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`
	ResponseBody    string            `json:"response_body,omitempty"`
	RequestBytes    int64             `json:"request_bytes"`
	ResponseBytes   int64             `json:"response_bytes"`
	Truncated       bool              `json:"truncated,omitempty"`
	LLM             *ActivityLLM      `json:"llm,omitempty"`
}

// Activity is what ran inside a sandbox created with Capture.
type Activity struct {
	Enabled   bool `json:"enabled"`
	Available bool `json:"available"`
	// Live means the sandbox is still running, so more may come.
	Live      bool                 `json:"live"`
	Message   string               `json:"message,omitempty"`
	StartedAt string               `json:"started_at,omitempty"`
	UpdatedAt string               `json:"updated_at,omitempty"`
	Truncated bool                 `json:"truncated,omitempty"`
	Stats     ActivityStats        `json:"stats"`
	Processes []ActivityProcess    `json:"processes"`
	Files     []ActivityFile       `json:"files"`
	Network   []ActivityConnection `json:"network"`
	HTTP      []ActivityHTTP       `json:"http"`
}
