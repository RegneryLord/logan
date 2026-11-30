package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"logan/internal/metrics"
	"logan/internal/parser"
	"logan/internal/storage"
)

func init() {
	rootCmd.AddCommand(newMetricsCmd())
}

// newMetricsCmd создаёт подкоманду "logan metrics <путь_к_файлу>".
func newMetricsCmd() *cobra.Command {
	var (
		save   bool
		dbPath string
	)

	cmd := &cobra.Command{
		Use:   "metrics <путь_к_файлу>",
		Short: "Посчитать сводные метрики полёта",
		Long: "Читает CSV-лог (time, altitude, speed, voltage) или бинарный ULog PX4\n" +
			"и печатает длительность полёта, максимальную высоту,\n" +
			"максимальную и среднюю скорость, минимальное напряжение.\n" +
			"Формат определяется автоматически по содержимому файла.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMetrics(cmd, args[0], save, dbPath)
		},
	}

	cmd.Flags().BoolVar(&save, "save", false, "сохранить сводку в базу SQLite")
	cmd.Flags().StringVar(&dbPath, "db", defaultDBPath, "путь к базе SQLite (используется с --save)")

	return cmd
}

// runMetrics считает сводку и печатает её таблицей.
func runMetrics(cmd *cobra.Command, path string, save bool, dbPath string) error {
	summary, notes, err := calculateSummary(path)
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Сводка по файлу: %s\n\n", path)
	printMetricsTable(cmd, summary)
	for _, note := range notes {
		fmt.Fprintf(cmd.OutOrStdout(), "\nВнимание: %s.\n", note)
	}

	if save {
		return saveSummary(cmd, path, dbPath, summary)
	}

	return nil
}

// calculateSummary определяет формат файла и считает метрики:
// ULog разбирается декодером, CSV — простым парсером.
func calculateSummary(path string) (metrics.Summary, []string, error) {
	isULog, err := detectULog(path)
	if err != nil {
		return metrics.Summary{}, nil, err
	}

	if isULog {
		return calculateULogSummary(path)
	}

	records, err := loadRecords(path)
	if err != nil {
		return metrics.Summary{}, nil, err
	}

	summary, err := metrics.Calculate(records)
	if err != nil {
		return metrics.Summary{}, nil, fmt.Errorf("%s: %w", path, err)
	}

	return summary, nil, nil
}

// calculateULogSummary декодирует ULog-файл и считает метрики по всем 'D'.
func calculateULogSummary(path string) (metrics.Summary, []string, error) {
	f, err := openLogFile(path)
	if err != nil {
		return metrics.Summary{}, nil, err
	}
	defer f.Close()

	data, err := parser.NewULogData(f)
	if err != nil {
		return metrics.Summary{}, nil, fmt.Errorf("%s: %w", path, err)
	}

	summary, err := metrics.CalculateULogMetrics(data)
	if err != nil {
		return metrics.Summary{}, nil, fmt.Errorf("%s: %w", path, err)
	}

	var notes []string
	if data.Truncated() {
		notes = append(notes, "файл обрывается на середине сообщения")
	}
	if problems := data.Problems(); problems > 0 {
		notes = append(notes, fmt.Sprintf("проблем при декодировании: %d", problems))
	}

	return summary, notes, nil
}

// saveSummary сохраняет сводку в базу SQLite.
func saveSummary(cmd *cobra.Command, path string, dbPath string, summary metrics.Summary) error {
	store, err := storage.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
	defer cancel()

	flight := storage.Flight{
		FileName:    filepath.Base(path),
		Date:        summary.Start,
		Duration:    summary.Duration,
		MaxAltitude: summary.MaxAltitude,
		MaxSpeed:    summary.MaxSpeed,
		MinVoltage:  summary.MinVoltage,
		AvgSpeed:    summary.AvgSpeed,
	}

	samples := make([]storage.Sample, 0, len(summary.Samples))
	for _, sample := range summary.Samples {
		samples = append(samples, storage.Sample{
			Offset:   sample.Offset,
			Altitude: sample.Altitude,
		})
	}

	id, err := store.SaveFlightWithSamples(ctx, flight, samples)
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(), "\nСводка сохранена в %s (id=%d).\n", dbPath, id)
	return nil
}

// printMetricsTable рисует сводку в виде таблицы с рамкой.
func printMetricsTable(cmd *cobra.Command, s metrics.Summary) {
	rows := [][2]string{
		{"Записей", fmt.Sprintf("%d", s.Records)},
		{"Длительность полёта", formatDuration(s.Duration)},
		{"Максимальная высота", fmt.Sprintf("%.2f м", s.MaxAltitude)},
		{"Максимальная скорость", fmt.Sprintf("%.2f м/с", s.MaxSpeed)},
		{"Средняя скорость", fmt.Sprintf("%.2f м/с", s.AvgSpeed)},
		{"Минимальное напряжение", fmt.Sprintf("%.2f В", s.MinVoltage)},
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
