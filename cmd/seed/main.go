// Command seed inserts the demo organisations, users, customers and orders.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/swarn002/orders-api/internal/database"
	"github.com/swarn002/orders-api/internal/seed"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed failed:", err)
		os.Exit(1)
	}
}

func run() error {
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	password := os.Getenv("SEED_PASSWORD")
	if password == "" {
		return fmt.Errorf("SEED_PASSWORD is required (minimum 8 characters)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool); err != nil {
		return err
	}
	if err := seed.Run(ctx, pool, password); err != nil {
		return err
	}

	fmt.Println("Seed complete: 2 organisations, 4 users, 6 customers and 9 sample orders.")
	fmt.Println("Demo users (all use the password from SEED_PASSWORD):")
	for _, email := range []string{
		"admin@northwind.test",
		"viewer@northwind.test",
		"admin@acme.test",
		"viewer@acme.test",
	} {
		fmt.Println("  -", email)
	}
	return nil
}
