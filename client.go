// Package glassbox is the Go SDK for GlassBox: microVM sandboxes for AI agents, each with
// its own kernel, a record of what ran inside, and egress rules you can change while it
// runs. It wraps the public API at glassbox-api.bytehooks.com/glassbox.
//
//	gb := glassbox.New(os.Getenv("GLASSBOX_API_KEY"))
//	sbx, err := gb.CreateSandbox(ctx, glassbox.CreateSandboxOptions{Image: "python:3.12-slim"})
//	...
//	sbx, err = gb.WaitUntilRunning(ctx, sbx.ID, 10*time.Minute)
//	out, err := gb.Exec(ctx, sbx.ID, glassbox.ExecOptions{Command: "python3", Args: []string{"-c", "print(1+1)"}})
package glassbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the public GlassBox API.
	DefaultBaseURL         = "https://glassbox-api.bytehooks.com/glassbox"
	defaultTimeout         = 30 * time.Second
	defaultExecTimeoutSecs = 300
	fileTimeout            = 3 * time.Minute
)

// Client calls the GlassBox API with one API key (create one at
// platform.bytehooks.com/keys). Sandboxes belong to the key's user. A Client is safe for
// concurrent use.
type Client struct {
	// HTTPClient sends the requests; replace it to add a proxy or transport.
	HTTPClient *http.Client
	baseURL    string
	apiKey     string
	timeout    time.Duration
}

// New returns a client for the public API.
func New(apiKey string) *Client {
	return NewWithBaseURL(apiKey, DefaultBaseURL)
}

// NewWithBaseURL returns a client for another deployment of the API.
func NewWithBaseURL(apiKey, baseURL string) *Client {
	return &Client{
		HTTPClient: &http.Client{},
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		timeout:    defaultTimeout,
	}
}

func sbxPath(id, rest string) string { return "/sandboxes/" + url.PathEscape(id) + rest }

// ListSandboxes returns your sandboxes (the API key's user).
func (c *Client) ListSandboxes(ctx context.Context) ([]Sandbox, error) {
	var resp struct {
		Sandboxes []Sandbox `json:"sandboxes"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/sandboxes", nil, c.timeout, &resp); err != nil {
		return nil, err
	}
	return resp.Sandboxes, nil
}

// CreateSandbox returns at once with status "starting"; call WaitUntilRunning before Exec.
func (c *Client) CreateSandbox(ctx context.Context, opts CreateSandboxOptions) (*Sandbox, error) {
	var resp struct {
		Sandbox Sandbox `json:"sandbox"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/sandboxes", opts, c.timeout, &resp); err != nil {
		return nil, err
	}
	return &resp.Sandbox, nil
}

func (c *Client) GetSandbox(ctx context.Context, id string) (*Sandbox, error) {
	var resp struct {
		Sandbox Sandbox `json:"sandbox"`
	}
	if err := c.doJSON(ctx, http.MethodGet, sbxPath(id, ""), nil, c.timeout, &resp); err != nil {
		return nil, err
	}
	return &resp.Sandbox, nil
}

// RemoveSandbox stops and deletes the sandbox. Sandboxes are single-use and cannot be
// restarted.
func (c *Client) RemoveSandbox(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, sbxPath(id, ""), nil, c.timeout, nil)
}

// PauseSandbox suspends the sandbox's microVM, keeping its memory and running processes.
// While paused it is billed for memory only, its lifetime clock stops, and commands and
// files are refused until ResumeSandbox. Open network connections may time out.
func (c *Client) PauseSandbox(ctx context.Context, id string) (*Sandbox, error) {
	return c.sandboxAction(ctx, id, "pause")
}

// ForkSandbox copies a forkable sandbox while it runs (or is paused): memory, running
// processes and files. It returns the copy with status "starting"; wait for it with
// WaitUntilRunning. The copy runs on the same host, keeps the source's settings and is
// billed as a new sandbox; its network rules are fixed. It fails while a command started
// with Exec is still running. name may be empty.
func (c *Client) ForkSandbox(ctx context.Context, id, name string) (*Sandbox, error) {
	var resp struct {
		Sandbox Sandbox `json:"sandbox"`
	}
	body := map[string]string{}
	if name != "" {
		body["name"] = name
	}
	if err := c.doJSON(ctx, http.MethodPost, sbxPath(id, "/fork"), body, 6*time.Minute, &resp); err != nil {
		return nil, err
	}
	return &resp.Sandbox, nil
}

// ResumeSandbox resumes a paused sandbox where it left off.
func (c *Client) ResumeSandbox(ctx context.Context, id string) (*Sandbox, error) {
	return c.sandboxAction(ctx, id, "resume")
}

func (c *Client) sandboxAction(ctx context.Context, id, verb string) (*Sandbox, error) {
	var resp struct {
		Sandbox Sandbox `json:"sandbox"`
	}
	if err := c.doJSON(ctx, http.MethodPost, sbxPath(id, "/"+verb), nil, c.timeout, &resp); err != nil {
		return nil, err
	}
	return &resp.Sandbox, nil
}

// WaitUntilRunning polls until the sandbox is running. It returns a *SandboxFailedError
// if the sandbox fails or is removed first.
func (c *Client) WaitUntilRunning(ctx context.Context, id string, timeout time.Duration) (*Sandbox, error) {
	deadline := time.Now().Add(timeout)
	for {
		sandbox, err := c.GetSandbox(ctx, id)
		if err != nil {
			return nil, err
		}
		switch sandbox.Status {
		case StatusRunning:
			return sandbox, nil
		case StatusFailed, StatusRemoved:
			lastErr := ""
			if sandbox.LastError != nil {
				lastErr = *sandbox.LastError
			}
			return nil, &SandboxFailedError{Status: sandbox.Status, LastError: lastErr}
		}
		if time.Now().After(deadline) {
			return nil, errors.New("glassbox: timed out waiting for the sandbox to start")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func execTimeout(opts *ExecOptions) time.Duration {
	if opts.TimeoutSecs == 0 {
		opts.TimeoutSecs = defaultExecTimeoutSecs
	}
	return time.Duration(opts.TimeoutSecs+30) * time.Second
}

// Exec runs a command and returns its output once it finishes or opts.TimeoutSecs passes.
func (c *Client) Exec(ctx context.Context, id string, opts ExecOptions) (*ExecOutcome, error) {
	timeout := execTimeout(&opts)
	var resp struct {
		Outcome ExecOutcome `json:"outcome"`
	}
	if err := c.doJSON(ctx, http.MethodPost, sbxPath(id, "/exec"), opts, timeout, &resp); err != nil {
		return nil, err
	}
	return &resp.Outcome, nil
}

// ExecStream runs a command and calls onOutput with each "stdout" and "stderr" event as it
// is written. It returns the exit code, or an *ExecFailedError if the command could not
// run to the end. Cancelling ctx stops the command.
func (c *Client) ExecStream(ctx context.Context, id string, opts ExecOptions, onOutput func(ExecEvent)) (int, error) {
	timeout := execTimeout(&opts)
	body, err := json.Marshal(opts)
	if err != nil {
		return 0, fmt.Errorf("glassbox: encoding request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := c.send(ctx, http.MethodPost, sbxPath(id, "/exec/stream"), bytes.NewReader(body), "application/json")
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev ExecEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return 0, fmt.Errorf("glassbox: decoding exec event: %w", err)
		}
		switch ev.Type {
		case "exited":
			return ev.Code, nil
		case "failed":
			return 0, &ExecFailedError{Message: ev.Data}
		default:
			if onOutput != nil {
				onOutput(ev)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return 0, fmt.Errorf("glassbox: reading exec stream: %w", err)
	}
	return 0, errors.New("glassbox: exec stream ended before the command finished")
}

// Activity returns what ran inside a sandbox created with Capture.
func (c *Client) Activity(ctx context.Context, id string) (*Activity, error) {
	var a Activity
	if err := c.doJSON(ctx, http.MethodGet, sbxPath(id, "/activity"), nil, time.Minute, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// ListFiles returns the entries of a directory in the sandbox ("" means /tmp).
func (c *Client) ListFiles(ctx context.Context, id, dir string) ([]FileEntry, error) {
	var resp struct {
		Entries []FileEntry `json:"entries"`
	}
	path := sbxPath(id, "/files?"+url.Values{"path": {dir}}.Encode())
	if err := c.doJSON(ctx, http.MethodGet, path, nil, c.timeout, &resp); err != nil {
		return nil, err
	}
	return resp.Entries, nil
}

// ReadFile returns a file's bytes.
func (c *Client) ReadFile(ctx context.Context, id, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fileTimeout)
	defer cancel()
	res, err := c.send(ctx, http.MethodGet, sbxPath(id, "/files/content?"+url.Values{"path": {path}}.Encode()), nil, "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("glassbox: reading file: %w", err)
	}
	return b, nil
}

// WriteFile creates or replaces a file, as the sandbox's user. The parent directory must
// exist.
func (c *Client) WriteFile(ctx context.Context, id, path string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, fileTimeout)
	defer cancel()
	res, err := c.send(ctx, http.MethodPut, sbxPath(id, "/files/content?"+url.Values{"path": {path}}.Encode()),
		bytes.NewReader(data), "application/octet-stream")
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// UpdateNetwork replaces the egress rules of a running sandbox. It takes effect at once:
// new connections follow the new rules, and open connections they no longer allow are
// closed. It returns the rules now in force.
func (c *Client) UpdateNetwork(ctx context.Context, id string, policy NetworkPolicy) (*NetworkPolicy, error) {
	var resp struct {
		Network NetworkPolicy `json:"network"`
	}
	if err := c.doJSON(ctx, http.MethodPut, sbxPath(id, "/network"), policy, c.timeout, &resp); err != nil {
		return nil, err
	}
	return &resp.Network, nil
}

// BlockedConnections returns recent connections the egress rules blocked, oldest first.
func (c *Client) BlockedConnections(ctx context.Context, id string) ([]BlockedConnection, error) {
	var resp struct {
		Blocked []BlockedConnection `json:"blocked"`
	}
	if err := c.doJSON(ctx, http.MethodGet, sbxPath(id, "/network/blocked"), nil, c.timeout, &resp); err != nil {
		return nil, err
	}
	return resp.Blocked, nil
}

// send performs a request and returns the response if it is 2xx, else an *APIError.
func (c *Client) send(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("glassbox: building request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("glassbox: request failed: %w", err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var parsed struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
		Error   string `json:"error"`
	}
	message := fmt.Sprintf("request failed with %d", res.StatusCode)
	if json.Unmarshal(respBody, &parsed) == nil {
		for _, m := range []string{parsed.Message, parsed.Detail, parsed.Error} {
			if m != "" {
				message = m
				break
			}
		}
	}
	return nil, &APIError{StatusCode: res.StatusCode, Message: message, Body: respBody}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, timeout time.Duration, out any) error {
	var reader io.Reader
	contentType := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("glassbox: encoding request: %w", err)
		}
		reader, contentType = bytes.NewReader(b), "application/json"
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := c.send(ctx, method, path, reader, contentType)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	respBody, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("glassbox: reading response: %w", err)
	}
	if out == nil || len(respBody) == 0 {
		return nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("glassbox: decoding response: %w", err)
	}
	return nil
}
