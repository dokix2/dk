package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/dokix2/dk/internal/app"
	"github.com/dokix2/dk/internal/commands"
	"github.com/dokix2/dk/internal/rpc"
	wire "github.com/dokix2/dk/protocol/commandv1"
)

const pluginCallHelp = `dk plugin call ID ACTION [--input JSON | --stdin] [--yes --plan-id ID] [--json]
Use plugin list --json to discover installed actions. Reads run immediately.
Review actions return a plan. Repeat the same input with both approval flags.
--stdin reads one finite input object. Do not pass credentials on the command line.`

func pluginCall(ctx context.Context, runtime app.Runtime, args []string, in io.Reader, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("plugin call", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() { fmt.Fprintln(errOut, pluginCallHelp) }
	stdin := flags.Bool("stdin", false, "")
	input := flags.String("input", "", "")
	asJSON := flags.Bool("json", false, "")
	yes := flags.Bool("yes", false, "")
	id := flags.String("plan-id", "", "")
	words, err := parseInterleaved(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil || len(words) != 2 || *stdin && *input != "" || *yes != (*id != "") {
		return errors.New(pluginCallHelp)
	}
	request := commands.Call{Name: words[0], Action: words[1]}
	in, out, release, err := rpc.WatchStreams(ctx, in, out)
	if err != nil {
		return err
	}
	defer release()
	if *stdin {
		if in == nil {
			return commands.ErrInvalid
		}
		b, e := io.ReadAll(io.LimitReader(in, wire.InputLimit+1))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil || len(b) == 0 || len(b) > wire.InputLimit {
			return commands.ErrInvalid
		}
		request.Input = b
	} else if *input != "" {
		request.Input = json.RawMessage(*input)
	}
	result, err := runtime.Commands.Execute(ctx, request, *yes, *id)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if !*asJSON {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(result); err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return ExitCode(result.ExitCode)
	}
	return nil
}
