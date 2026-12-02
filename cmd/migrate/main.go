package main

import (
	"context"
	"log"
	"time"

	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer conn.Close(context.Background())

	if err := migrate.AcquireLock(ctx, conn); err != nil {
		log.Fatal(err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		if err := migrate.ReleaseLock(unlockCtx, conn); err != nil {
			log.Printf("warning: release migration lock: %v", err)
		}
	}()

	runner := migrate.Runner{Files: migrations.Files}
	if err := runner.Apply(ctx, conn); err != nil {
		log.Fatal(err)
	}
	log.Print("database migrations are up to date")
}
