package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"logan/internal/parser"
)

const (
	// sampleLimit — сколько первых сообщений топика показывать.
	sampleLimit = 5
	// Приоритетные топики для вывода.
	batteryTopic  = "battery_status"
	attitudeTopic = "vehicle_attitude"
)

func init() {
	rootCmd.AddCommand(newULogCmd())
}

// newULogCmd создаёт подкоманду "logan ulog <путь_к_файлу>".
func newULogCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ulog <путь_к_файлу>",
		Short: "Показать заголовок и данные ULog-файла",
		Long: "Читает бинарный лог PX4 ULog, разбирает форматы ('F'), подписки ('A')\n" +
			"и данные ('D'). Показывает первые 5 записей battery_status или\n" +
			"vehicle_attitude, а если таких топиков нет — любые первые записи.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runULog(cmd, args[0])
		},
	}
}

// runULog печатает заголовок, статистику сообщений и примеры данных.
func runULog(cmd *cobra.Command, path string) error {
	f, err := openLogFile(path)
	if err != nil {
		return err
	}
	defer f.Close()

	reader, err := parser.NewULogReader(f)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	out := cmd.OutOrStdout()
	header := reader.Header()
	fmt.Fprintf(out, "Файл: %s\n", path)
	fmt.Fprintf(out, "Магия: ULog (% x)\n", header.Magic)
	fmt.Fprintf(out, "Версия: %d\n", header.Version)
	fmt.Fprintf(out, "Начало лога: %s (%d мкс)\n\n",
		header.Time().Format("2006-01-02 15:04:05.000"), header.Timestamp)

	decoder := parser.NewDecoder()
	counts := make(map[parser.ULogMessageType]int)
	samples := make(map[string][]*parser.DecodedMessage)
	var fallback []*parser.DecodedMessage

	total := 0
	problems := 0
	truncated := false

	for {
		msg, err := reader.NextMessage()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// Обрыв на середине сообщения — допустимый конец файла.
			truncated = true
			break
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}

		counts[msg.Type]++
		total++

		switch msg.Type {
		case parser.MsgFormat:
			format, err := parser.ParseFormatMessage(msg.Data)
			if err != nil {
				problems++
				continue
			}
			decoder.AddFormat(format)

		case parser.MsgAddLogged:
			sub, err := parser.ParseSubscriptionMessage(msg.Data)
			if err != nil {
				problems++
				continue
			}
			decoder.AddSubscription(sub)

		case parser.MsgData:
			msgID, ok := dataMsgID(msg.Data)
			if !ok {
				problems++
				continue
			}

			// Декодируем только то, что понадобится для вывода: первые
			// записи приоритетных топиков и первые записи вообще.
			needed := len(fallback) < sampleLimit
			if sub, known := decoder.Subscription(msgID); known && len(samples[sub.Name]) < sampleLimit {
				needed = true
			}
			if !needed {
				continue
			}

			record, err := decoder.Decode(msgID, msg.Data[2:])
			if err != nil {
				problems++
				continue
			}
			if len(samples[record.Name]) < sampleLimit {
				samples[record.Name] = append(samples[record.Name], record)
			}
			if len(fallback) < sampleLimit {
				fallback = append(fallback, record)
			}
		}
	}

	fmt.Fprintf(out, "Сообщений: %d\n", total)

	types := make([]parser.ULogMessageType, 0, len(counts))
	for typ := range counts {
		types = append(types, typ)
	}
	sort.Slice(types, func(i, j int) bool { return byte(types[i]) < byte(types[j]) })
	for _, typ := range types {
		fmt.Fprintf(out, "  %c  %-18s %6d\n", byte(typ), typ.String(), counts[typ])
	}

	if truncated {
		fmt.Fprintln(out, "\nВнимание: файл обрывается на середине сообщения, хвост пропущен.")
	}
	if problems > 0 {
		fmt.Fprintf(out, "\nПроблем при разборе: %d\n", problems)
	}

	printDataSamples(out, samples, fallback)

	return nil
}

// dataMsgID читает msg_id из начала полезной нагрузки 'D'-сообщения.
func dataMsgID(payload []byte) (uint16, bool) {
	if len(payload) < 2 {
		return 0, false
	}
	return binary.LittleEndian.Uint16(payload[:2]), true
}

// printDataSamples выводит примеры данных: battery_status, vehicle_attitude
// или любые первые сообщения.
func printDataSamples(out io.Writer, samples map[string][]*parser.DecodedMessage, fallback []*parser.DecodedMessage) {
	switch {
	case len(samples[batteryTopic]) > 0:
		printBattery(out, samples[batteryTopic])
	case len(samples[attitudeTopic]) > 0:
		printAttitude(out, samples[attitudeTopic])
	case len(fallback) > 0:
		printFallback(out, fallback)
	default:
		fmt.Fprintln(out, "\nДанных ('D') не найдено или их не удалось декодировать.")
	}
}

// printBattery печатает напряжение и ток из battery_status.
func printBattery(out io.Writer, msgs []*parser.DecodedMessage) {
	fmt.Fprintf(out, "\nДанные: %s (первые %d)\n", batteryTopic, len(msgs))

	for i, msg := range msgs {
		var parts []string
		if ts, ok := msg.Field("timestamp"); ok {
			parts = append(parts, "timestamp="+formatValue(ts.Value))
		}
		if multi := msg.MultiID; multi > 0 {
			parts = append(parts, fmt.Sprintf("multi_id=%d", multi))
		}

		var power []string
		for _, field := range msg.Fields {
			if field.Name == "timestamp" {
				continue
			}
			lower := strings.ToLower(field.Name)
			if strings.Contains(lower, "voltage") || strings.Contains(lower, "current") {
				power = append(power, fmt.Sprintf("%s=%s", field.Name, formatValue(field.Value)))
			}
		}
		if len(power) == 0 {
			power = append(power, "нет полей voltage/current")
		}

		fmt.Fprintf(out, "  #%d  %s  %s\n", i+1, strings.Join(parts, "  "), strings.Join(power, "  "))
	}
}

// printAttitude печатает углы крена и тангажа, посчитанные из кватерниона.
func printAttitude(out io.Writer, msgs []*parser.DecodedMessage) {
	fmt.Fprintf(out, "\nДанные: %s (первые %d)\n", attitudeTopic, len(msgs))

	for i, msg := range msgs {
		var parts []string
		if ts, ok := msg.Field("timestamp"); ok {
			parts = append(parts, "timestamp="+formatValue(ts.Value))
		}

		if q, ok := msg.Field("q"); ok {
			roll, pitch, ok := quatRollPitch(q.Value)
			if ok {
				parts = append(parts,
					fmt.Sprintf("roll=%.2f°", roll),
					fmt.Sprintf("pitch=%.2f°", pitch),
				)
			} else {
				parts = append(parts, "q не декодирован")
			}
		} else {
			parts = append(parts, "нет поля q")
		}

		fmt.Fprintf(out, "  #%d  %s\n", i+1, strings.Join(parts, "  "))
	}
}

// printFallback печатает первые сообщения любых топиков.
func printFallback(out io.Writer, msgs []*parser.DecodedMessage) {
	fmt.Fprintf(out, "\nДанные: первые %d %s любых топиков\n",
		len(msgs), plural(len(msgs), "сообщение", "сообщения", "сообщений"))

	for i, msg := range msgs {
		var parts []string
		for j, field := range msg.Fields {
			if j >= 6 {
				parts = append(parts, "…")
				break
			}
			parts = append(parts, fmt.Sprintf("%s=%s", field.Name, formatValue(field.Value)))
		}
		fmt.Fprintf(out, "  #%d  [%s]  %s\n", i+1, msg.Name, strings.Join(parts, "  "))
	}
}

// plural выбирает форму слова для русского числа.
func plural(n int, one, few, many string) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return one
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 10 || n%100 >= 20):
		return few
	default:
		return many
	}
}

// quatRollPitch считает крен и тангаж (в градусах) из кватерниона wxyz.
func quatRollPitch(value any) (roll, pitch float64, ok bool) {
	array, ok := value.([]any)
	if !ok || len(array) < 4 {
		return 0, 0, false
	}

	q := make([]float64, 4)
	for i := 0; i < 4; i++ {
		v, ok := array[i].(float64)
		if !ok {
			return 0, 0, false
		}
		q[i] = v
	}

	w, x, y, z := q[0], q[1], q[2], q[3]
	roll = math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y))

	sinPitch := 2 * (w*y - z*x)
	if sinPitch > 1 {
		sinPitch = 1
	}
	if sinPitch < -1 {
		sinPitch = -1
	}
	pitch = math.Asin(sinPitch)

	const radToDeg = 180 / math.Pi
	return roll * radToDeg, pitch * radToDeg, true
}

// formatValue печатает декодированное значение поля.
func formatValue(value any) string {
	switch v := value.(type) {
	case float64:
		return strconv.FormatFloat(v, 'g', 6, 64)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case bool:
		return strconv.FormatBool(v)
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, formatValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []parser.FieldValue:
		parts := make([]string, 0, len(v))
		for _, field := range v {
			parts = append(parts, fmt.Sprintf("%s=%s", field.Name, formatValue(field.Value)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return fmt.Sprint(v)
	}
}
