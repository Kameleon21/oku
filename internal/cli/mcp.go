package cli

import (
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Kameleon21/oku/internal/config"
	okumcp "github.com/Kameleon21/oku/internal/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

// newMCPCmd runs oku as a Model Context Protocol server on standard input
// and output, for an AI assistant to launch. Standard output is the protocol
// stream: one stray byte on it breaks the client's connection, so this
// command prints nothing itself and draws nothing (styles query the
// terminal's background first). Errors go to standard error.
func newMCPCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run oku as an MCP server on stdio, for AI assistants",
		Long: `Run oku as a Model Context Protocol (MCP) server on standard input and output.

An AI assistant starts this command itself; it is not meant to be run by hand.
Register it once, for example in Claude Code:

  claude mcp add --scope user oku -- oku mcp

The tools it offers read oku's local data and need no Hardcover login.`,
		Args: cobra.NoArgs,
		// Replaces the root's hook, which loads the config to apply its
		// theme: the server draws nothing, and a bad theme must not stop it.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			// The config holds nothing a tool reads (editor, picker, theme),
			// so one that does not load is no reason to refuse to start.
			cfg, err := config.Load()
			if err != nil {
				cfg = config.Defaults()
			}
			a, err := localApp(cfg)
			if err != nil {
				return err
			}
			defer a.Close()

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			return okumcp.Run(ctx, a, version, &sdk.IOTransport{
				Reader: io.NopCloser(cmd.InOrStdin()),
				Writer: nopWriteCloser{cmd.OutOrStdout()},
			})
		},
	}
}

// nopWriteCloser keeps the transport from closing the process's standard
// output when the client disconnects.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
