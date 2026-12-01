package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"logan/internal/batch"
	"logan/internal/metrics"
	"logan/internal/storage"
)

func init() {
	rootCmd.AddCommand(newMetricsCmd())
}

// newMetricsCmd создаёт подкоманду "logan metrics".
func newMetricsCmd() *cobra.Command {
	var (
		save   bool
		dbPath string
		dir    string
	)

	cmd := &cobra.Command{
		Use:   "metrics [путь_к_файлу]",
		Short: "Посчитать сводные метрики полёта или папки",
		Long: "Читает CSV-лог (time, altitude, speed, voltage) или бинарный ULog PX4\n" +
			"и печатает длительность полёта, максимальную высоту,\n" +
			"максимальную и среднюю скорость, минимальное напряжение.\n" +
			"Формат файла определяется автоматически.\n\n" +
			"С флагом --dir рекурсивно обрабатывает все .ulg и .csv в папке\n" +
			"параллельно, но не более чем в runtime.NumCPU() горутин.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case dir != "" && len(args) > 0:
				return errors.New("укажите либо файл, либо --dir, но не оба")
			case dir == "" && len(args) == 0:
				return errors.New("укажите путь к файлу или --dir")
			case dir != "":
				return runBatchMetrics(cmd, dir, save, dbPath)
			default:
				return runMetrics(cmd, args[0], save, dbPath)
			}
		},
	}

	cmd.Flags().BoolVar(&save, "save", false, "сохранить сводку в базу SQLite")
	cmd.Flags().StringVar(&dbPath, "db", defaultDBPath, "путь к базе SQLite (используется с --save)")
	cmd.Flags().StringVar(&dir, "dir", "", "рекурсивно обработать все .ulg и .csv в папке")

	return cmd
}

// runMetrics считает сводку одного файла и печатает её таблицей.
func runMetrics(cmd *cobra.Command, path string, save bool, dbPath string) error {
	fileSummary, err := batch.SummarizeFile(path)
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Сводка по файлу: %s\n\n", path)
	printMetricsTable(cmd, fileSummary.Summary)
	printAnomalies(cmd, fileSummary.Summary.Anomalies)
	for _, note := range fileSummary.Notes {
		fmt.Fprintf(out, "\nВнимание: %s.\n", note)
	}

	if save {
		return saveSummary(cmd, path, dbPath, fileSummary.Summary)
	}

	return nil
}

// runBatchMetrics обрабатывает папку пулом горутин.
func runBatchMetrics(cmd *cobra.Command, dir string, save bool, dbPath string) error {
	workers := runtime.NumCPU()
	opts := batch.Options{Dir: dir, Workers: workers}

	var store *storage.Store
	if save {
		s, err := storage.Open(dbPath)
		if err != nil {
			return err
		}
		defer s.Close()

		store = s
		opts.Save = func(ctx context.Context, path string, summary metrics.Summary) error {
			_, err := saveFlight(ctx, store, path, summary)
			return err
		}
	}

	report, err := batch.Run(commandContext(cmd), opts)
	if err != nil {
		return err
	}

	printBatchReport(cmd, dir, report, save, dbPath, workers)
	return nil
}

// commandContext возвращает контекст команды, подставляя фон при отсутствии.
func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

// printBatchReport печатает результаты по файлам и общую сводку.
func printBatchReport(cmd *cobra.Command, dir string, report batch.Report, save bool, dbPath string, workers int) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Пакетная обработка: %s\n", dir)
	fmt.Fprintf(out, "Воркеров: %d, найдено файлов: %d\n", workers, report.Total)

	if report.Total == 0 {
		fmt.Fprintln(out, "\nВ папке нет файлов .ulg или .csv.")
		return
	}

	fmt.Fprintln(out)
	for _, result := range report.Results {
		name := result.Path
		if rel, err := filepath.Rel(dir, result.Path); err == nil {
			name = rel
		}

		if result.Err != nil {
			// В ошибке SummarizeFile уже есть полный путь: заменяем его
			// на относительный, чтобы строка не дублировала каталог.
			message := strings.ReplaceAll(result.Err.Error(), result.Path, name)
			fmt.Fprintf(out, "  [err]  %-42s %s\n", name, message)
			continue
		}

		line := fmt.Sprintf("  [ok]   %-42s %s, высота %s, скорость %s",
			name,
			formatDuration(result.Summary.Duration),
			fmt.Sprintf("%.2f м", result.Summary.MaxAltitude),
			fmt.Sprintf("%.2f м/с", result.Summary.MaxSpeed),
		)
		if n := len(result.Summary.Anomalies); n > 0 {
			line += fmt.Sprintf("  %sаномалий: %d%s", ansiRed, n, ansiReset)
		}
		fmt.Fprintln(out, line)
	}

	fmt.Fprintf(out, "\nУспешно: %d\nС ошибками: %d\n", report.Succeeded, report.Failed)

	anomalous := 0
	for _, result := range report.Results {
		if len(result.Summary.Anomalies) > 0 {
			anomalous++
		}
	}
	if anomalous > 0 {
		fmt.Fprintf(out, "%sС аномалиями: %d%s\n", ansiRed, anomalous, ansiReset)
	}
	if save {
		fmt.Fprintf(out, "Сохранено в БД: %d (%s)\n", report.Saved, dbPath)
	}
}

// saveSummary сохраняет сводку одного файла в базу SQLite.
func saveSummary(cmd *cobra.Command, path string, dbPath string, summary metrics.Summary) error {
	store, err := storage.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(commandContext(cmd), 30*time.Second)
	defer cancel()

	id, err := saveFlight(ctx, store, path, summary)
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(), "\nСводка сохранена в %s (id=%d).\n", dbPath, id)
	return nil
}

// saveFlight записывает полёт и точки графика в БД.
// Вызывается либо из saveSummary, либо из пакетного режима под мьютексом.
func saveFlight(ctx context.Context, store *storage.Store, path string, summary metrics.Summary) (int64, error) {
	flight := storage.Flight{
		FileName:    filepath.Base(path),
		Date:        summary.Start,
		Duration:    summary.Duration,
		MaxAltitude: summary.MaxAltitude,
		MaxSpeed:    summary.MaxSpeed,
		MinVoltage:  summary.MinVoltage,
		AvgSpeed:    summary.AvgSpeed,
	}

	anomalyTexts := make([]string, 0, len(summary.Anomalies))
	for _, anomaly := range summary.Anomalies {
		anomalyTexts = append(anomalyTexts, anomaly.Description)
	}
	flight.Anomalies = strings.Join(anomalyTexts, ", ")

	samples := make([]storage.Sample, 0, len(summary.Samples))
	for _, sample := range summary.Samples {
		samples = append(samples, storage.Sample{
			Offset:   sample.Offset,
			Altitude: sample.Altitude,
		})
	}

	return store.SaveFlightWithSamples(ctx, flight, samples)
}

// ANSI-коды для выделения аномалий красным в терминале.
const (
	ansiRed   = "\x1b[31m"
	ansiReset = "\x1b[0m"
)

// printAnomalies печатает найденные проблемы красным после таблицы.
func printAnomalies(cmd *cobra.Command, anomalies []metrics.Anomaly) {
	if len(anomalies) == 0 {
		return
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "\n%sНайдены аномалии (%d):%s\n", ansiRed, len(anomalies), ansiReset)
	for _, anomaly := range anomalies {
		fmt.Fprintf(out, "%s  • %s%s\n", ansiRed, anomaly.Description, ansiReset)
	}
}

// printMetricsTable рисует сводку в виде таблицы с рамкой.
func printMetricsTable(cmd *cobra.Command, s metrics.Summary) {
	rows := [][2]string{
		{"Записей", fmt.Sprintf("%d", s.Records)},
		{"Длительность полёта", formatDuration(s.Duration)},
		{"Максимальная высота", fmt.Sprintf("%.2f м", s.MaxAltitude)},
		{"Максимальная скорость", fmt.Sprintf("%.2f м/с", s.MaxSpeed)},
		{"Средняя скорость", fmt.Sprintf("%.2f м/с", s.AvgSpeed)},
		{"Минимальное напряжение", formatVoltage(s.MinVoltage)},
	}

	keyW := utf8.RuneCountInString("МЕТРИКА")
	valW := utf8.RuneCountInString("ЗНАЧЕНИЕ")
	for _, row := range rows {
		keyW = max(keyW, utf8.RuneCountInString(row[0]))
		valW = max(valW, utf8.RuneCountInString(row[1]))
	}

	border := "+" + strings.Repeat("-", keyW+2) + "+" + strings.Repeat("-", valW+2) + "+"

	out := cmd.OutOrStdout()
	fmt.Fprintln(out, border)
	fmt.Fprintf(out, "| %-*s | %-*s |\n", keyW, "МЕТРИКА", valW, "ЗНАЧЕНИЕ")
	fmt.Fprintln(out, border)
	for _, row := range rows {
		fmt.Fprintf(out, "| %-*s | %*s |\n", keyW, row[0], valW, row[1])
	}
	fmt.Fprintln(out, border)
}

// formatDuration печатает длительность в читаемых единицах.
func formatDuration(d time.Duration) string {
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return fmt.Sprintf("%.3f с", d.Seconds())
}

// formatVoltage печатает напряжение, подставляя прочерк при отсутствии данных
// (например, в ULog нет топика battery_status).
func formatVoltage(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f В", v)
}
