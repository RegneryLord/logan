// Package batch обходит папку с логами и считает сводки параллельно.
package batch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"logan/internal/metrics"
	"logan/internal/parser"
)

// FileSummary — результат обработки одного файла.
type FileSummary struct {
	Summary metrics.Summary
	Notes   []string
}

// Result — итог обработки одного файла в пакетном режиме.
type Result struct {
	// Path — путь к файлу.
	Path string
	// Summary — сводка (заполнена, если Err == nil).
	Summary metrics.Summary
	// Notes — предупреждения разбора (обрезанный ULog и т.п.).
	Notes []string
	// Err — ошибка обработки файла.
	Err error
	// Saved — сохранён ли полёт в БД.
	Saved bool
}

// Report — общая сводка пакетной обработки.
type Report struct {
	// Total — число найденных логов.
	Total int
	// Succeeded — успешно обработанные файлы.
	Succeeded int
	// Failed — файлы с ошибками.
	Failed int
	// Saved — файлы, сохранённые в БД.
	Saved int
	// Results — результаты по каждому файлу, отсортированные по пути.
	Results []Result
}

// Options — настройки пакетной обработки.
type Options struct {
	// Dir — папка для рекурсивного поиска .ulg и .csv.
	Dir string
	// Workers — максимальное число параллельных обработок; 0 = runtime.NumCPU().
	Workers int
	// Save вызывается для каждой успешной сводки. Batch сериализует эти
	// вызовы мьютексом, чтобы SQLite не писала из нескольких горутин сразу.
	Save func(ctx context.Context, path string, summary metrics.Summary) error
}

// SummarizeFile определяет формат файла и считает по нему сводку.
func SummarizeFile(path string) (FileSummary, error) {
	info, err := os.Stat(path)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return FileSummary{}, fmt.Errorf("файл не найден: %s", path)
		case errors.Is(err, os.ErrPermission):
			return FileSummary{}, fmt.Errorf("нет доступа к файлу: %s", path)
		default:
			return FileSummary{}, fmt.Errorf("не удалось проверить файл %s: %w", path, err)
		}
	}
	if info.IsDir() {
		return FileSummary{}, fmt.Errorf("указан каталог, а не файл: %s", path)
	}

	f, err := os.Open(path)
	if err != nil {
		return FileSummary{}, fmt.Errorf("не удалось открыть файл %s: %w", path, err)
	}
	defer f.Close()

	isULog, err := parser.DetectULog(f)
	if err != nil {
		return FileSummary{}, fmt.Errorf("чтение %s: %w", path, err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return FileSummary{}, fmt.Errorf("перемотка %s: %w", path, err)
	}

	if isULog {
		return summarizeULog(path, f)
	}
	return summarizeCSV(path, f)
}

// summarizeCSV считает сводку по CSV-логу.
func summarizeCSV(path string, r io.Reader) (FileSummary, error) {
	var p parser.Parser = parser.NewCSVParser()

	records, err := p.Parse(r)
	if err != nil {
		if errors.Is(err, parser.ErrEmptySource) {
			return FileSummary{}, fmt.Errorf("%s: файл пуст", path)
		}
		return FileSummary{}, fmt.Errorf("ошибка разбора %s: %w", path, err)
	}

	summary, err := metrics.Calculate(records)
	if err != nil {
		return FileSummary{}, fmt.Errorf("%s: %w", path, err)
	}

	return FileSummary{Summary: summary}, nil
}

// summarizeULog считает сводку по бинарному логу PX4.
func summarizeULog(path string, r io.Reader) (FileSummary, error) {
	data, err := parser.NewULogData(r)
	if err != nil {
		return FileSummary{}, fmt.Errorf("%s: %w", path, err)
	}

	summary, err := metrics.CalculateULogMetrics(data)
	if err != nil {
		return FileSummary{}, fmt.Errorf("%s: %w", path, err)
	}

	var notes []string
	if data.Truncated() {
		notes = append(notes, "файл обрывается на середине сообщения")
	}
	if problems := data.Problems(); problems > 0 {
		notes = append(notes, fmt.Sprintf("проблем при декодировании: %d", problems))
	}

	return FileSummary{Summary: summary, Notes: notes}, nil
}

// Run рекурсивно находит логи в opts.Dir и обрабатывает их пулом горутин.
// Ошибка одного файла не прерывает остальные: она попадает в Report.
func Run(ctx context.Context, opts Options) (Report, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return Report{}, errors.New("не указана папка для пакетной обработки")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers < 1 {
		workers = 1
	}

	files, err := findLogs(opts.Dir)
	if err != nil {
		return Report{}, err
	}

	report := Report{Total: len(files)}
	if len(files) == 0 {
		return report, nil
	}

	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(workers)

	for _, file := range files {
		file := file
		g.Go(func() error {
			result := Result{Path: file}

			if err := gctx.Err(); err != nil {
				result.Err = err
			} else if summary, err := SummarizeFile(file); err != nil {
				result.Err = err
			} else {
				result.Summary = summary.Summary
				result.Notes = summary.Notes

				if opts.Save != nil {
					// SQLite плохо переносит параллельную запись, поэтому
					// все сохранения идут строго по одному.
					mu.Lock()
					saveErr := opts.Save(gctx, file, summary.Summary)
					mu.Unlock()

					if saveErr != nil {
						result.Err = fmt.Errorf("сохранение в БД: %w", saveErr)
					} else {
						result.Saved = true
					}
				}
			}

			mu.Lock()
			report.Results = append(report.Results, result)
			if result.Err != nil {
				report.Failed++
			} else {
				report.Succeeded++
			}
			if result.Saved {
				report.Saved++
			}
			mu.Unlock()

			// Ошибки файлов уже сохранены в отчёте: errgroup не должен
			// отменять обработку остальных файлов.
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}

	sort.Slice(report.Results, func(i, j int) bool {
		return report.Results[i].Path < report.Results[j].Path
	})

	return report, nil
}

// findLogs рекурсивно собирает .ulg и .csv, сортируя пути для стабильности.
func findLogs(dir string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("папка не найдена: %s", dir)
		case errors.Is(err, os.ErrPermission):
			return nil, fmt.Errorf("нет доступа к папке: %s", dir)
		default:
			return nil, fmt.Errorf("не удалось проверить папку %s: %w", dir, err)
		}
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("не каталог: %s", dir)
	}

	var files []string
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".ulg", ".csv":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("обход папки %s: %w", dir, err)
	}

	sort.Strings(files)

	return files, nil
}
