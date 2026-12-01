package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"logan/internal/storage"
)

// fakeStore подменяет базу данных в тестах.
type fakeStore struct {
	flights    []storage.Flight
	flight     storage.Flight
	samples    []storage.Sample
	listErr    error
	getErr     error
	samplesErr error
}

func (f fakeStore) ListFlights(context.Context) ([]storage.Flight, error) {
	return f.flights, f.listErr
}

func (f fakeStore) GetFlight(context.Context, int64) (storage.Flight, error) {
	if f.getErr != nil {
		return storage.Flight{}, f.getErr
	}
	return f.flight, nil
}

func (f fakeStore) ListFlightSamples(context.Context, int64) ([]storage.Sample, error) {
	return f.samples, f.samplesErr
}

func testFlight() storage.Flight {
	return storage.Flight{
		ID:          1,
		FileName:    "flight_01.csv",
		Date:        time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC),
		Duration:    90 * time.Second,
		MaxAltitude: 125.2,
		MaxSpeed:    16.9,
		MinVoltage:  12.45,
		AvgSpeed:    16.06,
	}
}

func newTestServer(t *testing.T, store FlightStore) http.Handler {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := NewServer(store, logger)
	if err != nil {
		t.Fatalf("не удалось собрать сервер: %v", err)
	}

	return srv.Handler()
}

func TestIndexRendersFlights(t *testing.T) {
	handler := newTestServer(t, fakeStore{flights: []storage.Flight{testFlight()}})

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
		"Всего полётов",
		"С аномалиями",
		"Общий налёт",
		`data-href="/flight/1"`,
		`href="/flight/1"`,
		"Норма",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("в ответе нет %q", want)
		}
	}
}

func TestIndexDashboardAndFilters(t *testing.T) {
	anomalous := testFlight()
	anomalous.ID = 1
	anomalous.FileName = "anomaly.csv"
	anomalous.Duration = time.Hour
	anomalous.Anomalies = "Просадка напряжения: 9.80 В ниже порога 10.5 В"

	cleanOne := testFlight()
	cleanOne.ID = 2
	cleanOne.FileName = "clean_one.csv"
	cleanOne.Duration = 30 * time.Minute

	cleanTwo := testFlight()
	cleanTwo.ID = 3
	cleanTwo.FileName = "clean_two.csv"
	cleanTwo.Duration = 30 * time.Minute

	handler := newTestServer(t, fakeStore{flights: []storage.Flight{anomalous, cleanOne, cleanTwo}})

	fetch := func(query string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: код ответа = %d", query, rec.Code)
		}
		return rec.Body.String()
	}

	all := fetch("/")
	if got := strings.Count(all, "data-href="); got != 3 {
		t.Errorf("на главной %d полётов, хотели 3", got)
	}
	for _, want := range []string{
		"Всего полётов",
		"С аномалиями",
		"Общий налёт",
		"2 ч 0 мин",
		`<span class="card-value">3</span>`,
		`<span class="card-value">1</span>`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("в панели нет %q", want)
		}
	}

	onlyAnomalies := fetch("/?filter=anomalies")
	if got := strings.Count(onlyAnomalies, "data-href="); got != 1 {
		t.Errorf("с аномалиями %d полётов, хотели 1", got)
	}
	if !strings.Contains(onlyAnomalies, "anomaly.csv") {
		t.Error("нет аномального полёта в фильтре")
	}
	if strings.Contains(onlyAnomalies, "clean_one.csv") {
		t.Error("чистый полёт попал в фильтр аномалий")
	}
	if !strings.Contains(onlyAnomalies, `class="active"`) {
		t.Error("активный фильтр не подсвечен")
	}

	onlyClean := fetch("/?filter=clean")
	if got := strings.Count(onlyClean, "data-href="); got != 2 {
		t.Errorf("чистых %d полётов, хотели 2", got)
	}
	if strings.Contains(onlyClean, "anomaly.csv") {
		t.Error("аномальный полёт попал в фильтр чистых")
	}

	if got := strings.Count(fetch("/?filter=unknown"), "data-href="); got != 3 {
		t.Errorf("неизвестный фильтр дал %d полётов, хотели 3", got)
	}
}

func TestIndexFilterEmpty(t *testing.T) {
	handler := newTestServer(t, fakeStore{flights: []storage.Flight{testFlight()}})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?filter=anomalies", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "По выбранному фильтру полётов нет") {
		t.Error("нет сообщения о пустом результате фильтра")
	}
	if strings.Contains(body, "data-href=") {
		t.Error("таблица не должна показываться при пустом фильтре")
	}
}

func TestFormatTotalFlightTime(t *testing.T) {
	tests := []struct {
		duration time.Duration
		want     string
	}{
		{0, "0 мин"},
		{45 * time.Minute, "45 мин"},
		{time.Hour, "1 ч 0 мин"},
		{90 * time.Minute, "1 ч 30 мин"},
		{2*time.Hour + 5*time.Minute, "2 ч 5 мин"},
	}

	for _, tc := range tests {
		if got := formatTotalFlightTime(tc.duration); got != tc.want {
			t.Errorf("formatTotalFlightTime(%v) = %q, хотели %q", tc.duration, got, tc.want)
		}
	}
}

func TestFormatVoltage(t *testing.T) {
	if got := formatVoltage(0); got != "—" {
		t.Errorf("formatVoltage(0) = %q, хотели прочерк", got)
	}
	if got := formatVoltage(12.345); got != "12.35 В" {
		t.Errorf("formatVoltage(12.345) = %q", got)
	}
}

func TestIndexAnomalyBadge(t *testing.T) {
	flight := testFlight()
	flight.Anomalies = "Просадка напряжения: 9.80 В ниже порога 10.5 В"

	handler := newTestServer(t, fakeStore{flights: []storage.Flight{flight}})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	body := rec.Body.String()
	if !strings.Contains(body, "Аномалия!") {
		t.Error("нет плашки «Аномалия!»")
	}
	if !strings.Contains(body, flight.Anomalies) {
		t.Error("нет описания аномалии во всплывающей подсказке")
	}
	if strings.Contains(body, ">Норма<") {
		t.Error("для аномального полёта показана плашка «Норма»")
	}
}

func TestFlightPageAnomalies(t *testing.T) {
	flight := testFlight()
	flight.Anomalies = "Перегрев: 91.5 °C выше порога 80 °C"

	handler := newTestServer(t, fakeStore{flight: flight})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flight/1", nil))

	body := rec.Body.String()
	if !strings.Contains(body, "Аномалии") || !strings.Contains(body, flight.Anomalies) {
		t.Error("в карточке нет блока аномалий")
	}
}

func TestIndexEmptyState(t *testing.T) {
	handler := newTestServer(t, fakeStore{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "Полётов пока нет") {
		t.Errorf("нет сообщения о пустом списке")
	}
}

func TestIndexEscapesFileName(t *testing.T) {
	flight := testFlight()
	flight.FileName = `<script>alert("x")</script>.csv`
	handler := newTestServer(t, fakeStore{flights: []storage.Flight{flight}})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	body := rec.Body.String()
	if strings.Contains(body, `<script>alert`) {
		t.Error("имя файла не экранировано")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("не нашли экранированное имя")
	}
}

func TestIndexStorageError(t *testing.T) {
	handler := newTestServer(t, fakeStore{listErr: context.DeadlineExceeded})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("код ответа = %d, хотели 500", rec.Code)
	}
}

func TestFlightPage(t *testing.T) {
	store := fakeStore{
		flight: testFlight(),
		samples: []storage.Sample{
			{Offset: 0, Altitude: 10},
			{Offset: 1500 * time.Millisecond, Altitude: 12.5},
		},
	}
	handler := newTestServer(t, store)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flight/1", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"flight_01.csv",
		"Полёт №1",
		"1m30s",
		"125.20 м",
		"16.90 м/с",
		"16.06 м/с",
		"12.45 В",
		"cdn.jsdelivr.net/npm/chart.js",
		"altitudeChart",
		`[{"x":0,"y":10},{"x":1.5,"y":12.5}]`,
		"← К журналу полётов",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("в ответе нет %q", want)
		}
	}
}

func TestFlightPageNotFound(t *testing.T) {
	handler := newTestServer(t, fakeStore{getErr: storage.ErrFlightNotFound})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flight/42", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("код ответа = %d, хотели 404", rec.Code)
	}
}

func TestFlightPageInvalidID(t *testing.T) {
	handler := newTestServer(t, fakeStore{flight: testFlight()})

	for _, path := range []string{"/flight/abc", "/flight/0", "/flight/-3"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: код ответа = %d, хотели 400", path, rec.Code)
		}
	}
}

func TestFlightPageWithoutSamples(t *testing.T) {
	handler := newTestServer(t, fakeStore{flight: testFlight()})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flight/1", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("код ответа = %d, хотели 200", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "нет точек высоты") {
		t.Error("нет сообщения об отсутствии точек")
	}
	if strings.Contains(body, "cdn.jsdelivr.net") {
		t.Error("Chart.js не должен подключаться без данных")
	}
}

func TestFlightPageSamplesError(t *testing.T) {
	handler := newTestServer(t, fakeStore{
		flight:     testFlight(),
		samplesErr: context.DeadlineExceeded,
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flight/1", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("код ответа = %d, хотели 500", rec.Code)
	}
}

func TestUnknownPath(t *testing.T) {
	handler := newTestServer(t, fakeStore{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("код ответа = %d, хотели 404", rec.Code)
	}
}

func TestWrongMethod(t *testing.T) {
	handler := newTestServer(t, fakeStore{})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("код ответа = %d, хотели 405", rec.Code)
	}
}
