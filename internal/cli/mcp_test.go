package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/auth"
	"github.com/Kameleon21/oku/internal/config"
	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

// mcpHandshake is what an MCP client writes to a stdio server when it starts
// and uses it: the initialize request, the initialized notification, a
// tools/list, and a call of a local tool and of one that needs Hardcover.
const mcpHandshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reading_time","arguments":{}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_books","arguments":{"query":"dune"}}}
`

// mcpAnswers is how many of those messages the server answers.
const mcpAnswers = 4

// mcpRun is one `oku mcp` process as its client sees it.
type mcpRun struct {
	lines  []string // every line written to the command's standard output, by request id
	stderr string
	leaked string // anything written to the process's real standard output
	err    error  // what the command returned
}

// startMCP runs `oku mcp` through the root command the way an MCP client
// does: it writes the handshake to the server's standard input and reads
// standard output until every request is answered. It then ends the session by calling
// hangUp, which gets the server's input and the cancel function of its
// context, and waits for the command to return by itself.
//
// The keychain is the mock one, empty, and HARDCOVER_TOKEN is unset, so
// nobody is logged in and nothing can reach Hardcover. The process's real standard output is
// swapped for a file, so a stray print anywhere below the command shows up
// in leaked instead of going unnoticed.
func startMCP(t *testing.T, hangUp func(stdin io.Closer, cancel context.CancelFunc)) mcpRun {
	t.Helper()
	keyring.MockInit()
	t.Setenv("HARDCOVER_TOKEN", "")

	realStdout := os.Stdout
	capture, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = capture
	t.Cleanup(func() { os.Stdout = realStdout })

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var errOut bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := newRootCmd("test")
	cmd.SetIn(stdinR)
	cmd.SetOut(stdoutW)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"mcp"})

	done := make(chan error, 1)
	go func() {
		err := cmd.ExecuteContext(ctx)
		stdoutW.Close()
		done <- err
	}()
	go io.WriteString(stdinW, mcpHandshake)

	answered := make(chan []string, 1)
	go func() {
		var lines []string
		scanner := bufio.NewScanner(stdoutR)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
			if len(lines) == mcpAnswers {
				break
			}
		}
		// The server handles requests concurrently, so answers can arrive
		// in any order.
		slices.SortStableFunc(lines, func(a, b string) int { return cmp.Compare(responseID(a), responseID(b)) })
		answered <- lines
		io.Copy(io.Discard, stdoutR)
	}()

	deadline := time.After(10 * time.Second)
	var run mcpRun
	select {
	case run.lines = <-answered:
	case <-deadline:
		t.Fatalf("oku mcp did not answer the handshake\nstderr: %s", errOut.String())
	}

	hangUp(stdinW, cancel)
	select {
	case run.err = <-done:
	case <-deadline:
		t.Fatalf("oku mcp did not exit after its client hung up\nstdout so far: %q", run.lines)
	}

	run.stderr = errOut.String()
	leaked, err := os.ReadFile(capture.Name())
	if err != nil {
		t.Fatal(err)
	}
	run.leaked = string(leaked)
	return run
}

// responseID is the request a stdout line answers, 0 when it is none.
func responseID(line string) int {
	var msg struct {
		ID int `json:"id"`
	}
	_ = json.Unmarshal([]byte(line), &msg)
	return msg.ID
}

// closeInput ends the session the usual way: the client closes the pipe.
func closeInput(stdin io.Closer, _ context.CancelFunc) { stdin.Close() }

// runMCP is a whole session that must end cleanly, protocol messages only.
func runMCP(t *testing.T) mcpRun {
	t.Helper()
	run := startMCP(t, closeInput)
	if run.err != nil {
		t.Fatalf("oku mcp: %v\nstderr: %s", run.err, run.stderr)
	}
	assertOnlyProtocol(t, run)
	return run
}

// assertOnlyProtocol fails unless every line of stdout is a JSON-RPC message
// and nothing reached the process's real standard output: anything else on
// that stream breaks the client's connection.
func assertOnlyProtocol(t *testing.T, run mcpRun) {
	t.Helper()
	if run.leaked != "" {
		t.Errorf("printed to the real standard output: %q", run.leaked)
	}
	if len(run.lines) == 0 {
		t.Fatal("oku mcp wrote nothing to stdout")
	}
	for _, line := range run.lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("stdout line is not JSON: %q", line)
		}
		if msg["jsonrpc"] != "2.0" {
			t.Fatalf("stdout line is not a JSON-RPC message: %q", line)
		}
	}
}

func TestMCPServesReadingTimeOverStdioWithoutALogin(t *testing.T) {
	isolateConfig(t)

	run := runMCP(t)

	if len(run.lines) != mcpAnswers {
		t.Fatalf("got %d messages, want %d (initialize, tools/list, two tools/call): %q", len(run.lines), mcpAnswers, run.lines)
	}
	if !strings.Contains(run.lines[1], `"name":"reading_time"`) {
		t.Errorf("tools/list does not offer reading_time: %s", run.lines[1])
	}
	if call := run.lines[2]; !strings.Contains(call, `"total_minutes":0`) || strings.Contains(call, `"isError":true`) {
		t.Errorf("reading_time on a first run is not an empty result: %s", call)
	}
	if run.stderr != "" {
		t.Errorf("a clean session wrote to stderr: %q", run.stderr)
	}
}

func TestMCPStartsDespiteAConfigThatDoesNotLoad(t *testing.T) {
	isolateConfig(t)
	path, err := config.FilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("theme = \"no-such-theme\"\nthis is not toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := runMCP(t)

	if !strings.Contains(run.lines[1], `"name":"reading_time"`) {
		t.Errorf("tools/list does not offer reading_time: %s", run.lines[1])
	}
	if !strings.Contains(run.stderr, "config") {
		t.Errorf("the config problem is not mentioned on stderr: %q", run.stderr)
	}
}

func TestMCPStoppedBySignalIsNotAFailure(t *testing.T) {
	isolateConfig(t)

	// A signal reaches the command as its context being cancelled.
	run := startMCP(t, func(_ io.Closer, cancel context.CancelFunc) { cancel() })

	if run.err != nil {
		t.Errorf("being told to stop is reported as an error: %v", run.err)
	}
	assertOnlyProtocol(t, run)
}

func TestMCPSearchWithoutALoginNamesTheLoginCommand(t *testing.T) {
	isolateConfig(t)

	run := runMCP(t)

	if len(run.lines) != mcpAnswers {
		t.Fatalf("got %d messages, want %d: %q", len(run.lines), mcpAnswers, run.lines)
	}
	if call := run.lines[3]; !strings.Contains(call, `"isError":true`) || !strings.Contains(call, "oku auth login") {
		t.Errorf("search_books while logged out does not name the login command: %s", call)
	}
	if run.stderr != "" {
		t.Errorf("a clean session wrote to stderr: %q", run.stderr)
	}
}

// Logging in happens in another process while the server runs, so every
// attempt to connect has to read the keychain again.
func TestMCPLoginSeesACredentialStoredLater(t *testing.T) {
	isolateConfig(t)
	keyring.MockInit()
	t.Setenv("HARDCOVER_TOKEN", "")
	a, err := localApp(config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	login := mcpLogin(a)

	if _, err := login.Connect(); !errors.Is(err, auth.ErrNotLoggedIn) {
		t.Fatalf("connect while logged out: err = %v, want ErrNotLoggedIn", err)
	}
	if err := auth.SetToken(&oauth2.Token{AccessToken: "hc_pat_x", TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	// Building the client sends nothing.
	online, err := login.Connect()
	if err != nil {
		t.Fatalf("connect after logging in: %v", err)
	}
	if !online.(*app.App).Online() {
		t.Error("the connected backend is offline")
	}
	if a.Online() {
		t.Error("connecting changed the local app under tools already using it")
	}
}
