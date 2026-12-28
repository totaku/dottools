package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

var (
	parallel   = flag.Bool("parallel", false, "Использовать параллельную обработку файлов")
	maxWorkers = flag.Int("workers", 4, "`N` Максимальное количество параллельных процессов")
	quietMode  = flag.Bool("quiet", false, "Тихий режим (минимальный вывод)")
	fullOutput = flag.Bool("full", false, "Показывать подробную информацию о процессе")
)

// Форматирует размер в байтах в читаемый вид
func formatSize(size int64) string {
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
	if err := cmd.Run(); err != nil && !*quietMode {
		fmt.Fprintln(os.Stderr, "Ошибка уведомления:", err)
	}
}

// Go принимает оба варианта написания. В справке используем длинные ключи с --.
func printUsage() {
	fmt.Printf("%s [параметры]\n", filepath.Base(os.Args[0]))
	flag.VisitAll(func(f *flag.Flag) {
		arg, desc := flag.UnquoteUsage(f)
		key := "--" + f.Name
		if arg != "" {
			key += " " + arg
			desc = strings.TrimPrefix(desc, arg+" ")
			desc += " (по умолчанию " + f.DefValue + ")"
		} else if f.DefValue == "true" {
			desc += " (отключить через " + key + "=false)"
		}
		fmt.Printf("  %-24s %s\n", key, desc)
	})
	fmt.Printf("  %-24s %s\n", "-h, --help", "Показать справку")
}

func parseFlags(tool string) error {
	flag.Usage = printUsage
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("указывайте только параметры. Для выбора папки перейдите в неё перед запуском")
	}
	if *maxWorkers < 1 {
		return fmt.Errorf("--workers должен быть больше нуля")
	}
	if !*parallel {
		*maxWorkers = 1
	}
	if *quietMode {
		*fullOutput = false
	}
	if _, err := exec.LookPath(tool); err != nil {
		return fmt.Errorf("%s не найден в PATH", tool)
	}
	return nil
}

type result struct {
	count int
	bytes int64
	err   error
}

// Каждый обработчик пишет только в свою ячейку. Итоги читаем после Wait.
func processBatch(files []string, process func(string, int) result, unit string) error {
	if len(files) == 0 {
		if !*quietMode {
			fmt.Println("Видео не найдены")
		}
		return nil
	}
	results := make([]result, len(files))
	slots := make(chan struct{}, min(*maxWorkers, len(files)))
	var wg sync.WaitGroup
	for i, file := range files {
		slots <- struct{}{}
		wg.Add(1)
		go func(file string, i int) {
			defer wg.Done()
			defer func() { <-slots }()
			r := process(file, i+1)
			results[i] = r
			if r.err != nil {
				fmt.Fprintf(os.Stderr, "✗ %s: %v\n", file, r.err)
			} else if !*quietMode {
				fmt.Println("✓", file)
			}
		}(file, i)
	}
	wg.Wait()
	failed, count := 0, 0
	var size int64
	for _, r := range results {
		if r.err != nil {
			failed++
		}
		count += r.count
		size += r.bytes
	}
	message := fmt.Sprintf("Обработано видео: %d, ошибок: %d. %s: %d (%s)", len(files)-failed, failed, unit, count, formatSize(size))
	if !*quietMode {
		fmt.Println(message)
	}
	notify(message)
	if failed > 0 {
		return fmt.Errorf("ошибок обработки: %d", failed)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
