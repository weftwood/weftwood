package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/weftwood/weftwood/internal/uikit"
)

func runUI(command string, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", ".", "application directory")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if command == "add" && flags.NArg() == 0 {
		fmt.Fprintln(stderr, "weft add: expected at least one component")
		return 2
	}
	if command != "add" && flags.NArg() > 1 {
		fmt.Fprintf(stderr, "weft %s: expected at most one component\n", command)
		return 2
	}
	if err := uikit.Run(command, *dir, flags.Args(), stdout); err != nil {
		fmt.Fprintf(stderr, "weft %s: %v\n", command, err)
		return 1
	}
	return 0
}
