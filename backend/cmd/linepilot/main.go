package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"linepilot/internal/linepilot"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func main() {
	addr := flag.String("addr", env("LINE_PILOT_ADDR", "127.0.0.1:8787"), "HTTP listen address (default loopback)")
	dbPath := flag.String("db", env("LINE_PILOT_DB", "linepilot.db"), "SQLite database path")
	webDir := flag.String("web", env("LINE_PILOT_WEB", "frontend/dist"), "built frontend directory")
	solverPython := flag.String("solver-python", env("LINE_PILOT_SOLVER_PYTHON", "python3"), "Python interpreter for the solver")
	solverScript := flag.String("solver-script", env("LINE_PILOT_SOLVER_SCRIPT", "solver/solver.py"), "solver.py path")
	timeLimit := flag.Int("solve-seconds", envInt("LINE_PILOT_SOLVER_TIME_LIMIT", 5), "CP-SAT time limit in seconds")
	workers := flag.Int("solve-workers", envInt("LINE_PILOT_SOLVER_WORKERS", 1), "CP-SAT workers")
	seed := flag.Int("solve-seed", envInt("LINE_PILOT_SOLVER_SEED", 42), "CP-SAT random seed")
	flag.Parse()

	cfg := linepilot.SolverConfig{Python: *solverPython, Script: *solverScript, TimeLimitSec: *timeLimit, Workers: *workers, Seed: *seed}
	started := time.Now()
	manager, err := linepilot.NewManager(*dbPath, cfg)
	if err != nil {
		log.Fatalf("LinePilot startup failed: %v", err)
	}
	defer manager.Close()
	server := linepilot.NewServer(manager, *webDir)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		log.Printf("LinePilot stopping; closing HTTP listener")
		_ = httpSrv.Shutdown(shutdownCtx)
	}()
	log.Printf("LinePilot ready in %s · http://%s · db=%s · web=%s · solver=%s (CP-SAT limit %ds, workers=%d, seed=%d)",
		time.Since(started).Round(time.Millisecond), *addr, *dbPath, *webDir, *solverScript, *timeLimit, *workers, *seed)
	err = httpSrv.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("HTTP server failed: %v", err)
	}
	<-ctx.Done()
	manager.Close()
	fmt.Println("LinePilot stopped")
}
