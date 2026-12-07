package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

const adminUsage = `usage:
  pa admin token create --label <name>
  pa admin hash-password        (reads the password from stdin)`

// runAdmin runs `pa admin ...`.
func runAdmin(args []string) error {
	return adminCmd(args, os.Stdin, os.Stdout, os.Getenv)
}

func adminCmd(args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	switch {
	case len(args) >= 1 && args[0] == "hash-password":
		b, err := io.ReadAll(io.LimitReader(stdin, 1<<16))
		if err != nil {
			return err
		}
		pw := strings.TrimRight(string(b), "\r\n")
		if pw == "" {
			return errors.New("empty password on stdin")
		}
		h, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, h)
		return nil
	case len(args) >= 2 && args[0] == "token" && args[1] == "create":
		label := ""
		rest := args[2:]
		if len(rest) == 2 && rest[0] == "--label" {
			label = rest[1]
		} else if len(rest) == 1 && strings.HasPrefix(rest[0], "--label=") {
			label = strings.TrimPrefix(rest[0], "--label=")
		}
		if label == "" {
			return errors.New("--label is required\n" + adminUsage)
		}
		cfg, err := config.Load(getenv)
		if err != nil {
			return err
		}
		d, err := db.Open(cfg.DBPath)
		if err != nil {
			return err
		}
		defer d.Close()
		tok, err := auth.CreateToken(context.Background(), d, label)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, tok)
		return nil
	}
	return errors.New(adminUsage)
}
