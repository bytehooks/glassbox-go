package glassbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func fakeAPI(t *testing.T) (*Client, map[string][]byte) {
	t.Helper()
	files := map[string][]byte{}
	mux := http.NewServeMux()
	sbx := Sandbox{ID: "sbx-1", MsbName: "sbx-1", Image: "alpine", Status: StatusRunning}
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /sandboxes", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bh_live_test" {
			writeJSON(w, 401, map[string]string{"error": "UNAUTHORIZED", "message": "bad key"})
			return
		}
		var o CreateSandboxOptions
		json.NewDecoder(r.Body).Decode(&o)
		s := sbx
		s.Status, s.Image, s.Network = StatusStarting, o.Image, o.Network
		writeJSON(w, 201, map[string]any{"sandbox": s})
	})
	mux.HandleFunc("GET /sandboxes/sbx-1", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"sandbox": sbx}) })
	mux.HandleFunc("GET /sandboxes/gone", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"sandbox": Sandbox{ID: "gone", Status: StatusFailed, LastError: ptr("image not found")}})
	})
	mux.HandleFunc("POST /sandboxes/sbx-1/exec", func(w http.ResponseWriter, r *http.Request) {
		var o ExecOptions
		json.NewDecoder(r.Body).Decode(&o)
		writeJSON(w, 200, map[string]any{"outcome": ExecOutcome{ExitCode: 0, Stdout: o.Cwd + "\n"}})
	})
	mux.HandleFunc("POST /sandboxes/sbx-1/exec/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		io.WriteString(w, `{"type":"stdout","data":"a"}`+"\n")
		w.(http.Flusher).Flush()
		io.WriteString(w, `{"type":"stderr","data":"b"}`+"\n"+`{"type":"exited","code":3}`+"\n")
	})
	mux.HandleFunc("POST /sandboxes/slow/exec/stream", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"type":"failed","data":"timed out"}`+"\n")
	})
	mux.HandleFunc("PUT /sandboxes/sbx-1/files/content", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		files[r.URL.Query().Get("path")] = b
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /sandboxes/sbx-1/files/content", func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Query().Get("path")]
		if !ok {
			writeJSON(w, 400, map[string]string{"detail": "read failed: no such file"})
			return
		}
		w.Write(b)
	})
	mux.HandleFunc("PUT /sandboxes/sbx-1/network", func(w http.ResponseWriter, r *http.Request) {
		var p NetworkPolicy
		json.NewDecoder(r.Body).Decode(&p)
		writeJSON(w, 200, map[string]any{"network": p})
	})
	mux.HandleFunc("GET /sandboxes/sbx-1/network/blocked", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"blocked": []BlockedConnection{{IP: "1.2.3.4", Port: 443, Host: "evil.com", Reason: "not in allow list"}}})
	})
	mux.HandleFunc("DELETE /sandboxes/sbx-1", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewWithBaseURL("bh_live_test", srv.URL+"/"), files
}

func ptr[T any](v T) *T { return &v }

func TestCreateExecRemove(t *testing.T) {
	c, _ := fakeAPI(t)
	ctx := context.Background()
	s, err := c.CreateSandbox(ctx, CreateSandboxOptions{Image: "alpine", Network: &NetworkPolicy{Egress: EgressAllowlist, Allow: []string{"pypi.org"}}})
	if err != nil || s.Status != StatusStarting || s.Network.Allow[0] != "pypi.org" {
		t.Fatalf("create: %+v %v", s, err)
	}
	if _, err := c.WaitUntilRunning(ctx, s.ID, time.Second); err != nil {
		t.Fatal(err)
	}
	out, err := c.Exec(ctx, s.ID, ExecOptions{Command: "pwd", Cwd: "/work"})
	if err != nil || out.Stdout != "/work\n" {
		t.Fatalf("exec: %+v %v", out, err)
	}
	if err := c.RemoveSandbox(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
}

func TestErrors(t *testing.T) {
	c, _ := fakeAPI(t)
	bad := NewWithBaseURL("nope", c.baseURL)
	_, err := bad.CreateSandbox(context.Background(), CreateSandboxOptions{Image: "x"})
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 401 || ae.Message != "bad key" {
		t.Fatalf("got %v", err)
	}
	_, err = c.ReadFile(context.Background(), "sbx-1", "/nope")
	if !errors.As(err, &ae) || ae.StatusCode != 400 || ae.Message != "read failed: no such file" {
		t.Fatalf("got %v", err)
	}
	_, err = c.WaitUntilRunning(context.Background(), "gone", time.Second)
	var fe *SandboxFailedError
	if !errors.As(err, &fe) || fe.LastError != "image not found" {
		t.Fatalf("got %v", err)
	}
}

func TestExecStream(t *testing.T) {
	c, _ := fakeAPI(t)
	var got []ExecEvent
	code, err := c.ExecStream(context.Background(), "sbx-1", ExecOptions{Command: "sh"}, func(e ExecEvent) { got = append(got, e) })
	want := []ExecEvent{{Type: "stdout", Data: "a"}, {Type: "stderr", Data: "b"}}
	if err != nil || code != 3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("code=%d err=%v events=%+v", code, err, got)
	}
	_, err = c.ExecStream(context.Background(), "slow", ExecOptions{Command: "sleep"}, nil)
	var xe *ExecFailedError
	if !errors.As(err, &xe) || xe.Message != "timed out" {
		t.Fatalf("got %v", err)
	}
}

func TestFilesAndNetwork(t *testing.T) {
	c, files := fakeAPI(t)
	ctx := context.Background()
	data := []byte{0, 255, '\n', '\r', 128}
	if err := c.WriteFile(ctx, "sbx-1", "/tmp/a b.bin", data); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(files["/tmp/a b.bin"], data) {
		t.Fatalf("server got %v", files)
	}
	got, err := c.ReadFile(ctx, "sbx-1", "/tmp/a b.bin")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %v %v", got, err)
	}
	p, err := c.UpdateNetwork(ctx, "sbx-1", NetworkPolicy{Egress: EgressNone})
	if err != nil || p.Egress != EgressNone {
		t.Fatalf("update %+v %v", p, err)
	}
	b, err := c.BlockedConnections(ctx, "sbx-1")
	if err != nil || len(b) != 1 || b[0].Host != "evil.com" {
		t.Fatalf("blocked %+v %v", b, err)
	}
}
