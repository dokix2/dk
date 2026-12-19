package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/rpc"
	"github.com/dokix2/dk/internal/rpcapi"
)

const connectHelp = `dk connect [--request JSON]
Serve JSON-RPC 2.0 on stdin/stdout, one message per line until EOF.
--request handles one message and exits. Use hello for supported methods.
No background daemon is required.
  dk connect --request '{"jsonrpc":"2.0","id":1,"method":"hello"}'
Method reference  https://github.com/dokix2/dk/blob/main/docs/connect.md`

func connect(ctx context.Context, runtime app.Runtime, args []string, in io.Reader, out io.Writer) error {
	api := rpcapi.New(runtime)
	switch {
	case len(args) == 0:
		return rpc.Serve(ctx, api, in, out)
	case len(args) == 1 && (args[0] == "--help" || args[0] == "help" || args[0] == "-h"):
		_, err := fmt.Fprintln(out, connectHelp)
		return err
	case len(args) == 2 && args[0] == "--request":
		return rpc.RunMessage(ctx, api, []byte(args[1]), out)
	default:
		return errors.New("usage: dk connect [--request JSON]")
	}
}
