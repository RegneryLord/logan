package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"logan/internal/parser"
)

// previewRows — сколько первых записей показывать после разбора.
const previewRows = 3

func init() {
	rootCmd.AddCommand(newParseCmd())
}

// newParseCmd создаёт подкоманду "logan parse <путь_к_файлу>".
func newParseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "parse <путь_к_файлу>",
		Short: "Разобрать CSV-лог и показать сводку",
		Long: "Читает CSV-лог с колонками time, altitude, speed, voltage\n" +
			"и выводит количество записей и первые три из них.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runParse(cmd, args[0])
		},
	}
}

// runParse загружает записи и печатает краткую сводку.
func runParse(cmd *cobra.Command, path string) error {
	records, err := loadRecords(path)
	if err != nil {
		return err
	}

	printSummary(cmd, records)
	return nil
}

// printSummary печатает число записей и первые previewRows из них.
func printSummary(cmd *cobra.Command, records []parser.Record) {
	out := cmd.OutOrStdout()

	fmt.Fprintf(out, "Прочитано строк: %d\n", len(records))
	if len(records) == 0 {
		fmt.Fprintln(out, "В файле нет записей.")
		return
	}

	n := min(previewRows, len(records))
	if n == 1 {
		fmt.Fprintln(out, "Первая запись:")
	} else {
		fmt.Fprintf(out, "Первые %d записи:\n", n)
	}
	fmt.Fprintf(out, "%-3s %-21s %10s %9s %9s\n", "#", "TIME", "ALTITUDE", "SPEED", "VOLTAGE")

	for i, rec := range records[:n] {
		fmt.Fprintf(out, "%-3d %-21s %10.2f %9.2f %9.2f\n",
			i+1,
			rec.Time.Format("2006-01-02 15:04:05"),
			rec.Altitude,
			rec.Speed,
			rec.Voltage,
		)
	}
}
