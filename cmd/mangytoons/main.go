// Comando mangytoons: o site, o painel e as tarefas de apoio.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/davidkukert/mangytoons-v2/internal/auth"
	"github.com/davidkukert/mangytoons-v2/internal/config"
	"github.com/davidkukert/mangytoons-v2/internal/demo"
	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/push"
	"github.com/davidkukert/mangytoons-v2/internal/store"
	"github.com/davidkukert/mangytoons-v2/internal/web"
)

const usage = `Uso: mangytoons <comando>

  serve         inicia o servidor (aplica as migrações antes)
  demo          põe obras de exemplo em um banco vazio, só fora de produção
  healthcheck   consulta /readyz do servidor local`

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "healthcheck":
		return healthcheck()
	case "serve", "demo":
	default:
		return errors.New("comando desconhecido\n\n" + usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	files, err := media.Open(cfg)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrações: %w", err)
	}
	if command == "demo" {
		if cfg.Secure() {
			return errors.New("os exemplos são só para desenvolvimento, com APP_URL em http")
		}
		return demo.Load(ctx, st, files)
	}
	return serve(ctx, cfg, st, files)
}

func serve(ctx context.Context, cfg *config.Config, st *store.Store, files media.Storage) error {
	login, err := auth.New(cfg)
	if err != nil {
		return err
	}
	sender, err := push.New(ctx, st, cfg.AppURL)
	if err != nil {
		return err
	}
	site, err := web.New(cfg, st, login, files, sender)
	if err != nil {
		return err
	}
	// O prazo de leitura é longo por causa do envio de páginas em conexões lentas.
	srv := &http.Server{Addr: cfg.Listen, Handler: site.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute,
		WriteTimeout: 6 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}

	go sender.Run(ctx)
	go func() {
		for {
			if err := st.Cleanup(ctx, files.Delete); err != nil && ctx.Err() == nil {
				slog.Error("falha na limpeza", "erro", err)
			}
			select {
			case <-time.After(time.Hour):
			case <-ctx.Done():
				return
			}
		}
	}()

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("servidor no ar", "endereço", cfg.Listen, "url", cfg.AppURL)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stopping, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = srv.Shutdown(stopping)
	site.Wait()
	return err
}

func healthcheck() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://127.0.0.1:" + port + "/readyz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}
