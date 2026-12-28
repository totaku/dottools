package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"tools.local/src/internal/cli"
)

type display struct{ *cli.Display }

func frames(n int) string { return cli.Amount(n, "кадр", "кадра", "кадров") }
func (u *display) header(files []string, s sampling, cwd string, workers int) {
	if *cli.Quiet {
		return
	}
	title := "Извлечение кадров"
	if *cli.Dry {
		title = "Проверка без записи"
	}
	fmt.Println("\n" + cli.Color(os.Stdout, "1", "shot") + " · " + title)
	u.Rule()
	info := strconv.Itoa(len(files))
	if *cli.Full {
		var bytes int64
		for _, file := range files {
			if f, err := os.Stat(file); err == nil {
				bytes += f.Size()
			}
		}
		info += " · " + cli.LocalSize(bytes)
		u.Field("Источник", cli.PathText(cwd))
	}
	u.Field("Видео", info)
	u.Field("Назначение", cli.PathText(*outputDir))
	kind := strings.ToUpper(*format)
	if *format == "jpeg" {
		kind += " · качество " + *quality
	}
	if *sheet {
		kind += " · листы миниатюр"
	}
	if *timestamps {
		kind += " · метки времени"
	}
	u.Field("Формат", kind)
	if *cli.Full || *width > 0 {
		res := "исходное"
		if *width > 0 {
			res = fmt.Sprintf("ширина %d px", *width)
		}
		u.Field("Разрешение", res)
	}
	switch {
	case *scene:
		u.Field("Отбор", "первый кадр и смены сцен")
	case *count > 0:
		u.Field("Отбор", frames(*count)+" равномерно")
	case s.rate < 1:
		u.Field("Интервал", fmt.Sprintf("1 кадр за %.4g с", 1/s.rate))
	default:
		u.Field("Частота", fmt.Sprintf("%.4g кадр/с", s.rate))
	}
	if s.start > 0 || s.end > 0 {
		end := *until
		if end == "" {
			end = "конец"
		}
		u.Field("Фрагмент", *from+" → "+end)
	}
	if *cli.Full || workers > 1 {
		mode := "последовательно"
		if workers > 1 {
			mode = cli.Amount(workers, "процесс", "процесса", "процессов")
			if !u.Live || u.Cols >= 48 {
				mode = "параллельно · " + mode
			}
		}
		u.Field("Обработка", mode)
	}
	u.Rule()
	fmt.Println()
}

func (u *display) completed(j *task) {
	name := cli.Clean(filepath.Base(j.Path))
	if u.Live {
		name = cli.Fit(name, max(10, u.Cols-9))
	}
	if err := j.Result.Err; err != nil {
		msg := strings.TrimSpace(err.Error())
		if errors.Is(err, context.DeadlineExceeded) {
			msg = "обработка заняла больше 30 минут"
		}
		if strings.Contains(msg, "Invalid data found") || strings.Contains(msg, "moov atom not found") {
			msg = "не удалось прочитать видеопоток. Проверьте целостность файла"
		}
		msg = strings.ReplaceAll(msg, j.Path, filepath.Base(j.Path))
		fmt.Fprintf(os.Stderr, "  %s %02d  %s\n        %s\n", cli.Color(os.Stderr, "31", "✗"), j.Number, name, cli.Clean(msg))
		return
	}
	if *cli.Quiet {
		return
	}
	status := fmt.Sprintf("  %s %02d  %s", cli.Color(os.Stdout, "32", "✓"), j.Number, name)
	info := frames(j.Result.Count) + " · " + cli.LocalSize(j.Result.Bytes)
	if j.sheets > 0 {
		info += fmt.Sprintf(" · листов: %d", j.sheets)
	}
	if *cli.Dry {
		info = fmt.Sprintf("проверено · img-e%02d-…", j.Number)
	}
	if *cli.Full {
		fmt.Println(status)
		m := j.meta
		var parts []string
		if m.duration > 0 {
			parts = append(parts, cli.Clock(m.duration))
		}
		if m.width > 0 {
			parts = append(parts, fmt.Sprintf("%d×%d", m.width, m.height))
		}
		if m.codec != "" {
			parts = append(parts, m.codec)
		}
		if len(parts) > 0 {
			fmt.Println("        " + cli.Color(os.Stdout, "2", strings.Join(parts, " · ")))
		}
		elapsed := cli.Duration(j.Elapsed)
		if u.Live && cli.Length(info+elapsed)+11 > u.Cols {
			fmt.Printf("        %s\n        %s\n", info, elapsed)
		} else {
			fmt.Printf("        %s · %s\n", info, elapsed)
		}
		fmt.Println()
	} else if u.Live && cli.Length(name+info)+10 > u.Cols {
		fmt.Println(status + "\n        " + info)
	} else {
		fmt.Println(status + "  " + info)
	}
}

func (u *display) finish(t summary, elapsed time.Duration) {
	if *cli.Quiet {
		return
	}
	if !*cli.Full {
		fmt.Println()
	}
	u.Rule()
	label := "Обработано"
	if *cli.Dry {
		label = "Проверено"
	}
	if *cli.Full {
		fmt.Println(cli.Color(os.Stdout, "1", "  Итоги"))
	}
	u.Field(label, fmt.Sprintf("%d из %d", t.success, t.success+t.failed))
	if t.failed > 0 {
		u.Field("Ошибок", strconv.Itoa(t.failed))
	}
	if *cli.Dry {
		fmt.Println("  Файлы не записаны.")
	} else {
		u.Field("Кадров", strconv.Itoa(t.count))
		if t.sheets > 0 {
			u.Field("Листов", strconv.Itoa(t.sheets))
		}
		u.Field("Общий размер", cli.LocalSize(t.bytes))
		if *cli.Full && t.count > 0 {
			u.Field("Средний кадр", cli.LocalSize(t.frameBytes/int64(t.count)))
		}
	}
	u.Field("Время", cli.Duration(elapsed))
	if !*cli.Dry && t.success > 0 {
		path, _ := filepath.Abs(*outputDir)
		dest := cli.PathText(path)
		if u.Live {
			dest = cli.Fit(dest, u.Cols-14)
		}
		fmt.Println("\n  Сохранено в " + dest)
	}
}
