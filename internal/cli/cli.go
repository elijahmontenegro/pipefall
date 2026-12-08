// Package cli reads a pipefall command's arguments: positionals and
// `--name value` or `--name=value` options, in any order.
package cli

import (
	"errors"
	"fmt"
	"strings"
)

// ErrHelp is returned for -h or --help.
var ErrHelp = errors.New("help asked for")

// Args are a command's positionals and the options it was given.
type Args struct {
	Positional []string
	Options    map[string]string
	Flags      map[string]bool // options that take no value, given
}

// Parse reads args, knowing the options named.
func Parse(args []string, options ...string) (Args, error) {
	return ParseWith(args, options, nil)
}

// ParseWith reads args, knowing the options named, which take a value, and
// the flags named, which don't.
func ParseWith(args []string, options, flags []string) (Args, error) {
	known, flag := map[string]bool{}, map[string]bool{}
	for _, name := range options {
		known[name] = true
	}
	for _, name := range flags {
		flag[name] = true
	}
	a := Args{Options: map[string]string{}, Flags: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			a.Positional = append(a.Positional, args[i+1:]...)
			return a, nil
		case arg == "-h" || arg == "--help":
			return a, ErrHelp
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg[2:], "=")
			if flag[name] && !hasValue {
				a.Flags[name] = true
				continue
			}
			if !known[name] {
				return a, fmt.Errorf("unknown option --%s", name)
			}
			if !hasValue {
				if i+1 >= len(args) {
					return a, fmt.Errorf("--%s needs a value", name)
				}
				i++
				value = args[i]
			}
			a.Options[name] = value
		case strings.HasPrefix(arg, "-") && arg != "-":
			return a, fmt.Errorf("unknown option %s", arg)
		default:
			a.Positional = append(a.Positional, arg)
		}
	}
	return a, nil
}
