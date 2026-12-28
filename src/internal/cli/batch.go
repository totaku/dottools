package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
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

var ErrReported = errors.New("ошибка обработки")

func Exit(err error) {
	if err == ErrReported {
		os.Exit(1)
	}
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

func Notify(message string) {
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

type progress struct {
	stage, caption    string
	fraction, overall float64
}

// У задания один владелец. Во время обработки интерфейс читает только state.
type Job struct {
	Path     string
	Number   int
	Live     bool
	Result   Result
	Elapsed  time.Duration
	state    atomic.Pointer[progress]
	Details  strings.Builder
	Warnings []string
}

func (j *Job) Update(stage, caption string, fraction, overall float64) {
	if j != nil && j.Live {
		j.state.Store(&progress{stage, caption, min(1., max(0., fraction)), min(.99, max(0., overall))})
	}
}
func (j *Job) Warn(format string, args ...any) {
	j.Warnings = append(j.Warnings, fmt.Sprintf(format, args...))
}

// Run сохраняет высоту блока, пока есть задания. Только основной поток
// выводит результаты, в терминале — после очистки блока, в логе — сразу.
func (u *Display) Run(paths []string, workers int, process func(*Job) Result, report func(*Job)) time.Duration {
	start := time.Now()
	workers = min(workers, len(paths))
	done := make(chan *Job, workers)
	active := make([]*Job, workers)
	next := 0
	launch := func(slot int) {
		j := &Job{Path: paths[next], Number: next + 1, Live: u.Live}
		next++
		active[slot] = j
		go func() {
			t := time.Now()
			j.Result = process(j)
			j.Elapsed = time.Since(t)
			done <- j
		}()
	}
	for slot := range active {
		launch(slot)
	}
	var ordered []*Job
	if u.Live {
		ordered = make([]*Job, len(paths))
	}
	var refresh <-chan time.Time
	if u.Live {
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		refresh = ticker.C
	}
	failed := 0
	for finished := 0; finished < len(paths); {
		if u.Live {
			u.redraw(active, finished, len(paths), failed, start)
		}
		select {
		case <-refresh:
			continue
		case j := <-done:
			finished++
			if j.Result.Err != nil {
				failed++
			}
			if u.Live {
				ordered[j.Number-1] = j
			} else {
				report(j)
			}
			for slot, current := range active {
				if current == j {
					active[slot] = nil
					if next < len(paths) {
						launch(slot)
					}
					break
				}
			}
		}
	}
	elapsed := time.Since(start)
	u.clear()
	for _, j := range ordered {
		report(j)
	}
	return elapsed
}
