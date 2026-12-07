// Command pa is the Personal Artifacts server and CLI.
package main

import (
	"fmt"
	"os"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: pa <command>

commands:
  version   print the version
  serve     run the server
  admin     server administration (tokens, password hash)
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Println(version)
		return 0
	case "serve":
		return report(runServe(args[1:]))
	case "admin":
		return report(runAdmin(args[1:]))
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

func report(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
