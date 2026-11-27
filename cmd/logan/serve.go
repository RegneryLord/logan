package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"logan/internal/storage"
	"logan/internal/web"
)

// defaultDBPath — файл базы SQLite по умолчанию (в текущем каталоге).
const defaultDBPath = "logan.db"

func init() {
	rootCmd.AddCommand(newServeCmd())
}

// newServeCmd создаёт подкоманду "logan serve".
func newServeCmd() *cobra.Command {
	var (
		port   int
		dbPath string
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Запустить веб-интерфейс со списком полётов",
		Long: "Поднимает HTTP-сервер на localhost и показывает журнал полётов\n" +
			"из базы SQLite. Остановка — Ctrl+C.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServe(cmd, dbPath, port)
		},
	}

	cmd.Flags().IntVar(&port, "port", 8080, "порт HTTP-сервера")
	cmd.Flags().StringVar(&dbPath, "db", defaultDBPath, "путь к файлу базы SQLite")

	return cmd
}

// runServe открывает базу, собирает веб-сервер и работает до Ctrl+C.
func runServe(cmd *cobra.Command, dbPath string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("недопустимый порт: %d", port)
	}

	store, err := storage.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
	srv, err := web.NewServer(store, logger)
	if err != nil {
		return fmt.Errorf("сборка веб-сервера: %w", err)
	}

	httpSrv := &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		serverErr <- httpSrv.ListenAndServe()
	}()

	fmt.Fprintf(cmd.OutOrStdout(), "Сервер запущен: http://localhost:%d\n", port)
	fmt.Fprintf(cmd.OutOrStdout(), "База данных: %s\n", dbPath)
	fmt.Fprintln(cmd.OutOrStdout(), "Остановить: Ctrl+C")

	select {
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("HTTP-сервер: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("остановка сервера: %w", err)
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Сервер остановлен.")
		return nil
	}
}
