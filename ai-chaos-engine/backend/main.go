package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	rdb := redis.NewClient(&redis.Options{
		Addr:         env("REDIS_ADDR", "localhost:6379"),
		PoolSize:     50,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
	})
	store := NewStore(rdb)
	if !store.Ping(context.Background()) {
		log.Printf("WARNING: Redis not reachable at %s. Proxy will fail open until it is.", env("REDIS_ADDR", "localhost:6379"))
	}

	upstream := env("UPSTREAM_URL", "mock")
	if upstream == "mock" {
		go runMock("127.0.0.1:9000")
		upstream = "http://127.0.0.1:9000"
	}
	up, err := url.Parse(upstream)
	if err != nil {
		log.Fatalf("bad UPSTREAM_URL: %v", err)
	}

	// No WriteTimeout on purpose: streamed responses can legitimately run long.
	proxySrv := &http.Server{Addr: env("PROXY_ADDR", ":8080"), Handler: NewProxy(store, up), ReadHeaderTimeout: 10 * time.Second}
	adminSrv := &http.Server{Addr: env("ADMIN_ADDR", ":8081"), Handler: NewAdmin(store), ReadHeaderTimeout: 10 * time.Second}

	go func() {
		log.Printf("chaos proxy  -> %s  (upstream %s)", proxySrv.Addr, upstream)
		if err := proxySrv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	go func() {
		log.Printf("admin API    -> %s", adminSrv.Addr)
		if err := adminSrv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = proxySrv.Shutdown(ctx)
	_ = adminSrv.Shutdown(ctx)
}
