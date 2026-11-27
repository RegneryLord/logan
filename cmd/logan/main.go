// Command logan — CLI-инструмент для анализа логов БПЛА.
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// rootCmd — корневая команда приложения. Подкоманды (parse, metrics,
// serve и т.д.) будут добавляться в неё через rootCmd.AddCommand.
var rootCmd = &cobra.Command{
	Use:   "logan",
	Short: "Анализ логов БПЛА",
	Long:  "logan — CLI-инструмент для парсинга, хранения и анализа логов БПЛА.",
	// Ошибки печатает Execute, а подсказку по использованию при ошибке
	// показывать не нужно.
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute запускает корневую команду и завершает процесс с кодом 1 при ошибке.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	Execute()
}
