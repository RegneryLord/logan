// Package web содержит HTTP-интерфейс для просмотра полётов.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"logan/internal/storage"
)

//go:embed templates/*.html
var templatesFS embed.FS

// FlightStore — данные, которые нужны страницам.
type FlightStore interface {
	ListFlights(ctx context.Context) ([]storage.Flight, error)
	GetFlight(ctx context.Context, id int64) (storage.Flight, error)
	ListFlightSamples(ctx context.Context, flightID int64) ([]storage.Sample, error)
}

// Server — HTTP-приложение со списком полётов и карточкой полёта.
type Server struct {
	store FlightStore
	tmpl  *template.Template
	log   *slog.Logger
}

// chartPoint — точка графика в формате Chart.js ({x, y}).
type chartPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// NewServer собирает сервер и разбирает встроенные шаблоны.
func NewServer(store FlightStore, logger *slog.Logger) (*Server, error) {
	if store == nil {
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
			"voltage":  formatVoltage,
		}).
		ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("разбор шаблонов: %w", err)
	}

	return &Server{store: store, tmpl: tmpl, log: logger}, nil
}

// Handler возвращает маршрутизатор сервера.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /flight/{id}", s.handleFlight)
	return s.withLogging(mux)
}

// indexData — данные главной страницы с приборной панелью.
type indexData struct {
	Flights      []storage.Flight
	AllCount     int
	AnomalyCount int
	TotalTime    string
	Filter       string
	Now          time.Time
}

// handleIndex рисует приборную панель со статистикой и списком полётов.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	flights, err := s.store.ListFlights(ctx)
	if err != nil {
		s.log.Error("не удалось получить список полётов", "error", err)
		http.Error(w, "Не удалось загрузить список полётов", http.StatusInternalServerError)
		return
	}

	filter := normalizeFilter(r.URL.Query().Get("filter"))

	var (
		anomalyCount int
		totalTime    time.Duration
		filtered     = make([]storage.Flight, 0, len(flights))
	)
	for _, flight := range flights {
		totalTime += flight.Duration
		if flight.Anomalies != "" {
			anomalyCount++
		}
		if matchesFilter(flight, filter) {
			filtered = append(filtered, flight)
		}
	}

	s.render(w, "index.html", indexData{
		Flights:      filtered,
		AllCount:     len(flights),
		AnomalyCount: anomalyCount,
		TotalTime:    formatTotalFlightTime(totalTime),
		Filter:       filter,
		Now:          time.Now(),
	})
}

// normalizeFilter приводит GET-параметр к известному фильтру.
func normalizeFilter(raw string) string {
	switch raw {
	case "anomalies", "clean":
		return raw
	default:
		return "all"
	}
}

// matchesFilter проверяет, попадает ли полёт в выбранный фильтр.
func matchesFilter(flight storage.Flight, filter string) bool {
	switch filter {
	case "anomalies":
		return flight.Anomalies != ""
	case "clean":
		return flight.Anomalies == ""
	default:
		return true
	}
}

// formatTotalFlightTime печатает суммарный налёт в часах и минутах.
func formatTotalFlightTime(total time.Duration) string {
	if total <= 0 {
		return "0 мин"
	}

	hours := int(total / time.Hour)
	minutes := int((total % time.Hour) / time.Minute)
	if hours == 0 {
		return fmt.Sprintf("%d мин", minutes)
	}
	return fmt.Sprintf("%d ч %d мин", hours, minutes)
}

// formatVoltage печатает напряжение, подставляя прочерк при отсутствии данных.
func formatVoltage(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f В", v)
}

// handleFlight рисует карточку полёта с графиком высоты.
func (s *Server) handleFlight(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Некорректный идентификатор полёта", http.StatusBadRequest)
		return
	}

	flight, err := s.store.GetFlight(ctx, id)
	if errors.Is(err, storage.ErrFlightNotFound) {
		http.Error(w, "Полёт не найден", http.StatusNotFound)
		return
	}
	if err != nil {
		s.log.Error("не удалось загрузить полёт", "id", id, "error", err)
		http.Error(w, "Не удалось загрузить полёт", http.StatusInternalServerError)
		return
	}

	samples, err := s.store.ListFlightSamples(ctx, id)
	if err != nil {
		s.log.Error("не удалось загрузить точки полёта", "id", id, "error", err)
		http.Error(w, "Не удалось загрузить данные для графика", http.StatusInternalServerError)
		return
	}

	points := make([]chartPoint, 0, len(samples))
	for _, sample := range samples {
		points = append(points, chartPoint{
			X: sample.Offset.Seconds(),
			Y: sample.Altitude,
		})
	}

	rawPoints, err := json.Marshal(points)
	if err != nil {
		s.log.Error("не удалось собрать JSON графика", "id", id, "error", err)
		http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
		return
	}

	s.render(w, "flight.html", struct {
		Flight   storage.Flight
		Points   template.JS
		HasChart bool
		Now      time.Time
	}{
		Flight:   flight,
		Points:   template.JS(rawPoints),
		HasChart: len(points) > 0,
		Now:      time.Now(),
	})
}

// render рендерит шаблон в буфер, чтобы при ошибке не отдать половину HTML.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("ошибка шаблона", "template", name, "error", err)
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
