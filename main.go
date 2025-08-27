package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"tailscale.com/tsnet"
)

var (
	addr      = flag.String("addr", "0.0.0.0:9555", "Address to listen on")
	tsAuthKey = flag.String("ts-authkey", "", "Tailscale auth key")
)

const MAX_TIMEOUT = 10 * time.Second

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	flag.Parse()

	srv := new(tsnet.Server)
	srv.AuthKey = *tsAuthKey
	defer srv.Close()
	_, err := srv.Up(context.Background())
	if err != nil {
		slog.Error("failed to start tailscale", "error", err)
		os.Exit(1)
	}
	client := srv.HTTPClient()
	client.Timeout = MAX_TIMEOUT
	mux := http.NewServeMux()

	handler := func(w http.ResponseWriter, r *http.Request) {
		target := r.URL.Query().Get("target")
		if target == "" {
			http.Error(w, "missing 'target' parameter", http.StatusBadRequest)
			return
		}
		format := r.URL.Query().Get("format")
		if format == "" {
			format = "http"
		}
		metrics_path := r.URL.Query().Get("metrics_path")
		if metrics_path == "" {
			metrics_path = "/metrics"
		}

		// Build the target url
		// <http>://<host:port></metrics>
		url := fmt.Sprintf("%s://%s%s", format, target, metrics_path)
		resp, err := client.Get(url)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer resp.Body.Close()

		if len(resp.Header) > 0 {
			for key, values := range resp.Header {
				w.Header()[key] = values
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, err = io.Copy(w, resp.Body)
		if err != nil {
			slog.Error("error with target response", "error", err)
			return
		}
	}

	loggingHandler := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w}
			h(sw, r)
			slog.Info("request completed",
				"method", r.Method,
				"path", r.URL.String(),
				"remote_addr", r.RemoteAddr,
				"status", sw.status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}
	}
	mux.HandleFunc("GET /metrics", loggingHandler(handler))
	mux.HandleFunc("GET /", loggingHandler(http.NotFound))

	slog.Info("server starting", "addr", *addr)
	http.ListenAndServe(*addr, mux)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
