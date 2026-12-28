package cli

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var Version = "dev"
var BuildDate = "локальная сборка"

func PrintVersion() { fmt.Printf("%s %s · %s\n", filepath.Base(os.Args[0]), Version, BuildDate) }
func Color(out *os.File, code, value string) string {
	info, err := out.Stat()
	if _, no := os.LookupEnv("NO_COLOR"); no || err != nil || info.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "dumb" {
		return value
	}
	return "\033[" + code + "m" + value + "\033[0m"
}
func Exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, Color(os.Stderr, "31", "Ошибка"), err)
		os.Exit(1)
	}
}
func Warn(format string, args ...any) {
	fmt.Fprintln(os.Stderr, Color(os.Stderr, "33", "!"), fmt.Sprintf(format, args...))
}

var examples string
var (
	Dry      = flag.Bool("dry-run", false, "Проверить план без записи результата")
	version  = flag.Bool("version", false, "Версия и дата сборки")
	dir      = flag.String("dir", ".", "`ПАПКА` Рабочая папка")
	parallel = flag.Bool("parallel", false, "Использовать параллельную обработку файлов")
	Workers  = flag.Int("workers", 4, "`N` Максимальное количество параллельных процессов")
	Quiet    = flag.Bool("quiet", false, "Тихий режим (минимальный вывод)")
	Full     = flag.Bool("full", false, "Показывать подробную информацию о процессе")
)

// Форматирует размер в байтах в читаемый вид
func Size(size int64) string {
	const (
		B  = 1
		KB = 1024 * B
		MB = 1024 * KB
		GB = 1024 * MB
	)

	switch {
	case size >= GB:
		return fmt.Sprintf("%.2f GB", float64(size)/float64(GB))
	case size >= MB:
		return fmt.Sprintf("%.2f MB", float64(size)/float64(MB))
	case size >= KB:
		return fmt.Sprintf("%.2f KB", float64(size)/float64(KB))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func notify(message string) {
	var cmd *exec.Cmd
	if _, err := exec.LookPath("terminal-notifier"); err == nil {
		cmd = exec.Command("terminal-notifier", "-title", filepath.Base(os.Args[0]), "-message", message, "-sound", "default")
	} else if _, err := exec.LookPath("osascript"); err == nil {
		cmd = exec.Command("osascript", "-e", fmt.Sprintf("display notification %q with title %q", message, filepath.Base(os.Args[0])))
	} else {
		return
	}
	if err := cmd.Run(); err != nil && !*Quiet {
		fmt.Fprintln(os.Stderr, "Ошибка уведомления:", err)
	}
}

// Go принимает оба варианта написания. В справке используем длинные ключи с --.
func printUsage() {
	fmt.Printf("%s [параметры]\n", filepath.Base(os.Args[0]))
	fmt.Println(examples)
	flag.VisitAll(func(f *flag.Flag) {
		if f.Name == "d" || f.Name == "outdir" {
			return
		}
		arg, desc := flag.UnquoteUsage(f)
		key := "--" + f.Name
		if f.Name == "dir" {
			key = "-d, --dir"
		}
		if arg != "" {
			key += " " + arg
			desc = strings.TrimPrefix(desc, arg+" ")
			if f.DefValue != "" {
				desc += " (по умолчанию " + f.DefValue + ")"
			}
		} else if f.DefValue == "true" {
			desc += " (отключить через " + key + "=false)"
		}
		fmt.Printf("  %-24s %s\n", key, desc)
	})
	fmt.Printf("  %-24s %s\n", "-h, --help", "Показать справку")
}

func Parse(tool, usage string) error {
	examples = usage
	flag.StringVar(dir, "d", ".", "Рабочая папка")
	flag.Usage = printUsage
	flag.Parse()
	if *version {
		PrintVersion()
		os.Exit(0)
	}
	if err := os.Chdir(*dir); err != nil {
		return err
	}
	if flag.NArg() != 0 {
		return fmt.Errorf("указывайте только параметры. Для выбора папки используйте --dir")
	}
	if *Workers < 1 {
		return fmt.Errorf("--workers должен быть больше нуля")
	}
	if !*parallel {
		*Workers = 1
	}
	if *Quiet {
		*Full = false
	}
	if _, err := exec.LookPath(tool); err != nil {
		return fmt.Errorf("%s не найден в PATH", tool)
	}
	return nil
}

type Result struct {
	Count   int
	Bytes   int64
	Err     error
	Skipped bool
}

func Batch(files []string, process func(string, int) Result, unit string) error {
	if len(files) == 0 {
		if !*Quiet {
			fmt.Println("Видео не найдены")
		}
		return nil
	}
	start := time.Now()
	results := make([]Result, len(files))
	slots := make(chan struct{}, min(*Workers, len(files)))
	var wg sync.WaitGroup
	for i, file := range files {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			t := time.Now()
			r := process(file, i+1)
			results[i] = r
			line := fmt.Sprintf("[%02d/%02d] %s", i+1, len(files), filepath.Base(file))
			if r.Err != nil {
				fmt.Fprintf(os.Stderr, "%s  %s  %v\n", line, Color(os.Stderr, "31", "✗"), r.Err)
			} else if !*Quiet {
				status := Color(os.Stdout, "32", "✓") + "  " + Size(r.Bytes)
				if *Dry {
					status = "проверено"
				}
				if r.Skipped {
					status = "без изменений"
				}
				fmt.Printf("%s  %s  %s\n", line, status, time.Since(t).Round(time.Millisecond))
			}
		}()
	}
	wg.Wait()
	failed, count, skipped := 0, 0, 0
	var size int64
	for _, r := range results {
		if r.Err != nil {
			failed++
		}
		if r.Skipped {
			skipped++
		}
		count += r.Count
		size += r.Bytes
	}
	message := fmt.Sprintf("Обработано видео: %d, без изменений: %d, ошибок: %d. %s: %d (%s)", len(files)-failed-skipped, skipped, failed, unit, count, Size(size))
	if *Dry {
		message = fmt.Sprintf("Проверено видео: %d, ошибок: %d. Файлы не записаны", len(files), failed)
	}
	message += fmt.Sprintf(" · %s", time.Since(start).Round(time.Millisecond))
	if !*Quiet {
		fmt.Println(message)
	}
	if !*Dry {
		notify(message)
	}
	if failed > 0 {
		return fmt.Errorf("ошибок обработки: %d", failed)
	}
	return nil
}
