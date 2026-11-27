package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"logan/internal/storage"
)

// fakeLister подменяет базу данных в тестах.
type fakeLister struct {
	flights []storage.Flight
	err     error
}

func (f fakeLister) ListFlights(context.Context) ([]storage.Flight, error) {
	return f.flights, f.err
}

func newTestServer(t *testing.T, lister FlightLister) http.Handler {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := NewServer(lister, logger)
	if err != nil {
		t.Fatalf("не удалось собрать сервер: %v", err)
	}

	return srv.Handler()
}

func TestIndexRendersFlights(t *testing.T) {
	handler := newTestServer(t, fakeLister{flights: []storage.Flight{
		{
			ID:          1,
			FileName:    "flight_01.csv",
			Date:        time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC),
			Duration:    90 * time.Second,
			MaxAltitude: 125.2,
			MaxSpeed:    16.9,
			MinVoltage:  12.45,
			AvgSpeed:    16.06,
		},
	}})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"flight_01.csv",
		"1m30s",
		"125.20",
		"16.90",
		"16.06",
		"12.45",
		"Всего полётов: 1",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("в ответе нет %q", want)
		}
	}
}

func TestIndexEmptyState(t *testing.T) {
	handler := newTestServer(t, fakeLister{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "Полётов пока нет") {
		t.Errorf("нет сообщения о пустом списке: %s", body)
	}
}

func TestIndexEscapesFileName(t *testing.T) {
	handler := newTestServer(t, fakeLister{flights: []storage.Flight{
		{ID: 7, FileName: `<script>alert("x")</script>.csv`},
	}})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	body := rec.Body.String()
	if strings.Contains(body, `<script>alert`) {
		t.Error("имя файла не экранировано")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("не нашли экранированное имя: %s", body)
	}
}

func TestIndexStorageError(t *testing.T) {
	handler := newTestServer(t, fakeLister{err: errors.New("db is broken")})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("код ответа = %d, хотели 500", rec.Code)
	}
}

func TestUnknownPath(t *testing.T) {
	handler := newTestServer(t, fakeLister{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("код ответа = %d, хотели 404", rec.Code)
	}
}

func TestWrongMethod(t *testing.T) {
	handler := newTestServer(t, fakeLister{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("код ответа = %d, хотели 405", rec.Code)
	}
}
