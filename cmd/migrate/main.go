package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/d-2000/confighunter/internal/config"
	"github.com/jackc/pgx/v5"
)

func main() {
	cfg, err := config.Load()
	if err != nil { log.Fatal(err) }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil { log.Fatalf("connect database: %v", err) }
	defer conn.Close(context.Background())
	sql, err := os.ReadFile("migrations/000001_initial.sql")
	if err != nil { log.Fatalf("read migration: %v", err) }
	if _, err := conn.Exec(ctx, string(sql)); err != nil { log.Fatalf("apply initial migration: %v", err) }
	fmt.Println("initial migration applied")
}
