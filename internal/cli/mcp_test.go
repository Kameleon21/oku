package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/config"
)

// mcpHandshake is what an MCP client writes to a stdio server when it starts:
// the initialize request, the initialized notification, and a tools/list.
const mcpHandshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
`

// runMCP runs `oku mcp` through the root command the way an MCP client does:
// it writes the handshake to the server's standard input, reads standard
// output until the tools/list answer arrives, then closes the input and waits
// for the command to return. It returns every line the server wrote to
// standard output.
func runMCP(t *testing.T) []string {
	t.Helper()
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var errOut bytes.Buffer

	cmd := newRootCmd("test")
	cmd.SetIn(stdinR)
	cmd.SetOut(stdoutW)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"mcp"})

	done := make(chan error, 1)
	go func() {
		err := cmd.Execute()
		stdoutW.Close()
		done <- err
	}()
	go io.WriteString(stdinW, mcpHandshake)

	var lines []string
	scanner := bufio.NewScanner(stdoutR)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if strings.Contains(scanner.Text(), `"id":2`) {
			break
		}
	}

	// The client hangs up; the server must notice and return by itself.
	stdinW.Close()
	go io.Copy(io.Discard, stdoutR)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("oku mcp: %v\nstderr: %s", err, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("oku mcp did not exit after its input closed\nstdout so far: %q", lines)
	}
	return lines
}

// assertOnlyProtocol fails unless every line of stdout is a JSON-RPC message:
// anything else on that stream breaks the client's connection.
func assertOnlyProtocol(t *testing.T, lines []string) {
	t.Helper()
	if len(lines) == 0 {
		t.Fatal("oku mcp wrote nothing to stdout")
	}
	for _, line := range lines {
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
	t.Setenv("HARDCOVER_TOKEN", "")

	lines := runMCP(t)

	assertOnlyProtocol(t, lines)
	if len(lines) != 2 {
		t.Fatalf("got %d messages, want 2 (initialize, tools/list): %q", len(lines), lines)
	}
	if !strings.Contains(lines[1], `"name":"reading_time"`) {
		t.Errorf("tools/list does not offer reading_time: %s", lines[1])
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

	lines := runMCP(t)

	assertOnlyProtocol(t, lines)
	if last := lines[len(lines)-1]; !strings.Contains(last, `"name":"reading_time"`) {
		t.Errorf("tools/list does not offer reading_time: %s", last)
	}
}
