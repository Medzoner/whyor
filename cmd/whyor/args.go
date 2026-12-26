package main

import (
	"fmt"
	"strings"
)

// validateArgs checks the documented command grammar before loading packages or
// writing files. Options precede positional arguments; Go tool flags are not
// forwarded. Paths beginning with a dash can be written with a ./ prefix.
func validateArgs(command string, args []string) error {
	switch command {
	case "init":
		if len(args) > 1 {
			return fmt.Errorf("init accepts at most one directory")
		}
	case "show":
		var err error
		args, err = validateShowArgs(args)
		if err != nil {
			return err
		}
	case "gen", "migrate":
		if len(args) > 0 && args[0] == "-w" {
			args = args[1:]
		}
		if command == "migrate" && len(args) > 1 {
			return fmt.Errorf("migrate accepts at most one directory")
		}
	case "check", "unused":
	default:
		return fmt.Errorf("unknown command %q\n%s", command, usage)
	}
	for _, arg := range args {
		if arg == "" {
			return fmt.Errorf("%s: empty argument", command)
		}
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("%s: unsupported or misplaced option %q", command, arg)
		}
	}
	return nil
}

func validateShowArgs(args []string) ([]string, error) {
	if len(args) == 0 || args[0] != "-f" {
		return args, nil
	}
	if len(args) < 2 {
		return nil, fmt.Errorf("show: -f requires tree, mermaid, dot or json")
	}
	switch args[1] {
	case "tree", "mermaid", "dot", "json":
		return args[2:], nil
	default:
		return nil, fmt.Errorf("show: unsupported format %q", args[1])
	}
}
