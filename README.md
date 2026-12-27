# GlassBox Go SDK

Go SDK for [GlassBox](https://bytehooks.com/glassbox): sandboxes for AI agents. Each sandbox is a microVM
with its own kernel. GlassBox records what ran inside it, and you can change what it can reach while it
runs. No dependencies outside the standard library.

```sh
go get github.com/bytehooks/glassbox-go
```

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	glassbox "github.com/bytehooks/glassbox-go"
)

func main() {
	ctx := context.Background()
	gb := glassbox.New(os.Getenv("GLASSBOX_API_KEY"))

	sbx, err := gb.CreateSandbox(ctx, glassbox.CreateSandboxOptions{
		Image:   "python:3.12-slim",
		Network: &glassbox.NetworkPolicy{Egress: glassbox.EgressAllowlist, Allow: []string{"pypi.org", "*.pythonhosted.org"}},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer gb.RemoveSandbox(ctx, sbx.ID)

	if _, err := gb.WaitUntilRunning(ctx, sbx.ID, 10*time.Minute); err != nil {
		log.Fatal(err)
	}
	out, err := gb.Exec(ctx, sbx.ID, glassbox.ExecOptions{Command: "python3", Args: []string{"-c", "print(6 * 7)"}})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(out.Stdout) // 42
}
```

Create an API key at [platform.bytehooks.com/keys](https://platform.bytehooks.com/keys).

## Stream output

```go
code, err := gb.ExecStream(ctx, sbx.ID, glassbox.ExecOptions{Command: "sh", Args: []string{"-c", "pip install requests"}},
	func(ev glassbox.ExecEvent) { fmt.Print(ev.Data) }) // ev.Type is "stdout" or "stderr"
```

It returns the exit code, or an `*ExecFailedError` if the command could not run to the end. Cancelling
`ctx` stops the command.

## Files

```go
err := gb.WriteFile(ctx, sbx.ID, "/tmp/main.py", []byte("print('hi')"))
data, err := gb.ReadFile(ctx, sbx.ID, "/tmp/main.py")
entries, err := gb.ListFiles(ctx, sbx.ID, "/tmp")
```

## Control what it can reach

```go
sbx, err := gb.CreateSandbox(ctx, glassbox.CreateSandboxOptions{
	Image:   "node:22-slim",
	Network: &glassbox.NetworkPolicy{Egress: glassbox.EgressAllowlist, Allow: []string{"registry.npmjs.org"}},
	Files:   &glassbox.FilePolicy{ReadOnly: []string{"/app/config"}, Hidden: []string{"/root/.ssh"}},
})

// Later, while it runs: cut the network. Open connections are closed.
_, err = gb.UpdateNetwork(ctx, sbx.ID, glassbox.NetworkPolicy{Egress: glassbox.EgressNone})

blocked, err := gb.BlockedConnections(ctx, sbx.ID) // [{T, IP, Port, Host, Reason}]
```

## Pause and resume

```go
_, err = gb.PauseSandbox(ctx, sbx.ID)  // memory and processes kept; billed for memory only
_, err = gb.ResumeSandbox(ctx, sbx.ID) // carries on where it left off
```

While paused, the lifetime clock stops and Exec, files and network changes are refused.

## Fork

Create the sandbox with `Forkable: true`, then `gb.ForkSandbox(ctx, id, "")` copies it with its memory, running
processes and files; wait for the copy with `WaitUntilRunning`. The copy runs on the same host and is billed as a new
sandbox. Its network rules are fixed (public with a deny list, or none; allowlists can't be forked yet).

## See what ran inside

Create the sandbox with `Capture: true`, then call `gb.Activity(ctx, id)` to get the processes, file
changes, connections, and HTTPS and LLM calls.

## Errors

API failures are `*glassbox.APIError` (`StatusCode`, `Message`, `Body`). `WaitUntilRunning` returns
`*SandboxFailedError` if the sandbox fails or is removed first.

## License

MIT
