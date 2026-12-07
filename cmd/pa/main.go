// Command pa is the Personal Artifacts server and CLI.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ianwijma/personal-artifact/internal/cli"
)

// version and commit are set at build time via
// -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "version":
			return printVersion(args[1:])
		case "serve":
			return report(runServe(args[1:]))
		case "admin":
			return report(runAdmin(args[1:]))
		}
	}
	return cli.Run(args, os.Stdin, os.Stdout, os.Stderr, os.Getenv)
}

func printVersion(args []string) int {
	for _, a := range args {
		if a == "--json" {
			b, _ := json.Marshal(map[string]string{"version": version, "commit": commit})
			fmt.Println(string(b))
			return 0
		}
	}
	fmt.Println(version)
	return 0
}

func report(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
