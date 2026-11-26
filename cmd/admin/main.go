package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Mauraza/academic-manager/internal/app"
	"golang.org/x/term"
)

func run() error {
	action := flag.String("action", "create", "create or reset-password")
	email := flag.String("email", "", "account email")
	name := flag.String("name", "", "display name for a new account")
	role := flag.String("role", "organizer", "organizer or speaker")
	flag.Parse()
	if *email == "" || (*action != "create" && *action != "reset-password") {
		return fmt.Errorf("provide -email and -action create or reset-password")
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("run admin in a terminal to securely enter the password")
	}
	fmt.Fprint(os.Stderr, "Password (12-72 bytes): ")
	password, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(password)
	fmt.Fprint(os.Stderr, "Confirm password: ")
	confirm, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(confirm)
	if subtle.ConstantTimeCompare(password, confirm) != 1 {
		return fmt.Errorf("passwords do not match")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := app.OpenStore(ctx, url)
	if err != nil {
		return err
	}
	defer store.DB.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
	}
	if *action == "reset-password" {
		if err := store.ResetPassword(ctx, *email, string(password)); err != nil {
			return err
		}
		fmt.Println("Password reset; existing sessions invalidated.")
		return nil
	}
	if _, err := store.CreateUser(ctx, *email, *name, string(password), *role); err != nil {
		return err
	}
	fmt.Println("Account created.")
	return nil
}

func main() {
	if err := run(); err != nil {
		var validation *app.ValidationError
		if errors.As(err, &validation) {
			slog.Error("invalid account input", "fields", validation.Fields)
		} else {
			slog.Error("admin command failed", "error", err)
		}
		os.Exit(1)
	}
}
