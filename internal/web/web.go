// Package web содержит минимальный HTTP-интерфейс для просмотра полётов.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"logan/internal/storage"
)

//go:embed templates/*.html
var templatesFS embed.FS

// FlightLister — источник полётов для страниц.
type FlightLister interface {
	ListFlights(ctx context.Context) ([]storage.Flight, error)
}

// Server — HTTP-приложение со списком полётов.
type Server struct {
	flights FlightLister
	tmpl    *template.Template
	log     *slog.Logger
}

// NewServer собирает сервер и разбирает встроенные шаблоны.
func NewServer(flights FlightLister, logger *slog.Logger) (*Server, error) {
	if flights == nil {
		return nil, errors.New("не передан источник полётов")
	}
	if logger == nil {
		logger = slog.Default()
	}

	tmpl, err := template.New("index.html").
		Funcs(template.FuncMap{
			"date":     formatDate,
			"duration": formatDuration,
			"num":      formatFloat,
		}).
		ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("разбор шаблонов: %w", err)
	}

	return &Server{flights: flights, tmpl: tmpl, log: logger}, nil
}

// Handler возвращает маршрутизатор сервера.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	return s.withLogging(mux)
}

// handleIndex рисует главную страницу со списком всех полётов.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	flights, err := s.flights.ListFlights(ctx)
	if err != nil {
		s.log.Error("не удалось получить список полётов", "error", err)
		http.Error(w, "Не удалось загрузить список полётов", http.StatusInternalServerError)
		return
	}

	data := struct {
		Flights []storage.Flight
		Now     time.Time
	}{
		Flights: flights,
		Now:     time.Now(),
	}

	// Рендерим в буфер, чтобы при ошибке шаблона не отдать половину HTML.
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, "index.html", data); err != nil {
		s.log.Error("ошибка шаблона", "error", err)
		http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Error("запись ответа", "error", err)
	}
}

// withLogging логирует каждый запрос и код ответа.
func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Info("запрос",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration", time.Since(start),
		)
	})
}

// statusRecorder запоминает код ответа для лога.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// formatDate печатает дату полёта в локальном времени.
func formatDate(t time.Time) string {
	return t.Local().Format("02.01.2006 15:04:05")
}

// formatDuration печатает длительность в читаемых единицах.
func formatDuration(d time.Duration) string {
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return fmt.Sprintf("%.3f с", d.Seconds())
}

// formatFloat печатает число с двумя знаками после запятой.
func formatFloat(v float64) string {
	return fmt.Sprintf("%.2f", v)
}
