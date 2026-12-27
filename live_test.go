package glassbox

// Live test against the real API: GLASSBOX_LIVE=1 GLASSBOX_API_KEY=bh_live_... go test -run Live -v

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLive(t *testing.T) {
	if os.Getenv("GLASSBOX_LIVE") == "" {
		t.Skip("set GLASSBOX_LIVE=1 and GLASSBOX_API_KEY")
	}
	c := New(os.Getenv("GLASSBOX_API_KEY"))
	if u := os.Getenv("GLASSBOX_BASE_URL"); u != "" {
		c = NewWithBaseURL(os.Getenv("GLASSBOX_API_KEY"), u)
	}
	ctx := context.Background()
	sbx, err := c.CreateSandbox(ctx, CreateSandboxOptions{
		Image: "alpine:3.20", Name: "sdk-live-go", MemoryMiB: 256, Capture: true,
		Network: &NetworkPolicy{Egress: EgressAllowlist, Allow: []string{"example.com"}},
		Files:   &FilePolicy{ReadOnly: []string{"/opt/ro"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.RemoveSandbox(ctx, sbx.ID); err != nil {
			t.Error(err)
		}
	}()
	if _, err := c.WaitUntilRunning(ctx, sbx.ID, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	out, err := c.Exec(ctx, sbx.ID, ExecOptions{Command: "pwd", Cwd: "/tmp"})
	if err != nil || strings.TrimSpace(out.Stdout) != "/tmp" {
		t.Fatalf("exec %+v %v", out, err)
	}
	var so, se strings.Builder
	code, err := c.ExecStream(ctx, sbx.ID, ExecOptions{Command: "sh", Args: []string{"-c", "echo out; echo err >&2; exit 3"}}, func(e ExecEvent) {
		map[string]*strings.Builder{"stdout": &so, "stderr": &se}[e.Type].WriteString(e.Data)
	})
	if err != nil || code != 3 || so.String() != "out\n" || se.String() != "err\n" {
		t.Fatalf("stream code=%d err=%v out=%q err=%q", code, err, so.String(), se.String())
	}
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	if err := c.WriteFile(ctx, sbx.ID, "/tmp/all bytes.bin", data); err != nil {
		t.Fatal(err)
	}
	if got, err := c.ReadFile(ctx, sbx.ID, "/tmp/all bytes.bin"); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %v %v", got, err)
	}
	entries, err := c.ListFiles(ctx, sbx.ID, "/tmp")
	found := false
	for _, e := range entries {
		found = found || (e.Path == "/tmp/all bytes.bin" && e.Size == 256 && e.Kind == "file")
	}
	if err != nil || !found {
		t.Fatalf("list %+v %v", entries, err)
	}
	var ae *APIError
	if err := c.WriteFile(ctx, sbx.ID, "/opt/ro/x", []byte("no")); !errors.As(err, &ae) || ae.StatusCode != 400 {
		t.Fatalf("read-only write: %v", err)
	}
	fetch := func(url string) int {
		out, err := c.Exec(ctx, sbx.ID, ExecOptions{Command: "wget", Args: []string{"-q", "-T", "10", "-O", "/dev/null", url}, TimeoutSecs: 30})
		if err != nil {
			t.Fatal(err)
		}
		return out.ExitCode
	}
	if fetch("https://example.com") != 0 || fetch("https://neverssl.com") == 0 {
		t.Fatal("allowlist not applied")
	}
	if p, err := c.UpdateNetwork(ctx, sbx.ID, NetworkPolicy{Egress: EgressNone}); err != nil || p.Egress != EgressNone {
		t.Fatalf("update %+v %v", p, err)
	}
	if fetch("https://example.com") == 0 {
		t.Fatal("egress none not applied")
	}
	blocked, err := c.BlockedConnections(ctx, sbx.ID)
	found = false
	for _, b := range blocked {
		found = found || b.Host == "neverssl.com"
	}
	if err != nil || !found {
		t.Fatalf("blocked %+v %v", blocked, err)
	}
	act, err := c.Activity(ctx, sbx.ID)
	if err != nil || !act.Enabled || act.Stats.Processes == 0 {
		t.Fatalf("activity %+v %v", act, err)
	}
}
