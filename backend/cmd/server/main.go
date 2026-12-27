package main

import (
	"context"
	"github.com/redis/go-redis/v9"
	"goravel/bootstrap"
	"goravel/internal/daftar"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	// Goravel Lite initializes configuration and its service container; the API uses Go's HTTP server.
	app := bootstrap.Boot()
	_ = app
	store, e := daftar.Open(daftar.Env("DATABASE_DSN", "daftar:daftar-local@tcp(127.0.0.1:33306)/daftar?parseTime=true&charset=utf8mb4&loc=UTC"))
	if e != nil {
		log.Fatal(e)
	}
	defer store.DB.Close()
	if os.Getenv("MIGRATE") == "1" {
		if e = store.Migrate(context.Background()); e != nil {
			log.Fatal(e)
		}
	}
	rc := redis.NewClient(&redis.Options{Addr: daftar.Env("REDIS_ADDR", "127.0.0.1:36379"), DialTimeout: time.Second, ReadTimeout: time.Second})
	defer rc.Close()
	api := &daftar.Server{Store: store, Redis: rc, Origin: daftar.Env("APP_ORIGIN", "http://localhost:5173"), SecureCookies: os.Getenv("COOKIE_SECURE") == "true", OperatorToken: os.Getenv("PLATFORM_OPERATOR_TOKEN")}
	server := &http.Server{Addr: daftar.Env("HTTP_ADDR", "127.0.0.1:8080"), Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-done
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	log.Printf("Daftar API on http://%s", server.Addr)
	if e = server.ListenAndServe(); e != http.ErrServerClosed {
		log.Fatal(e)
	}
}
