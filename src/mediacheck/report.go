package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tools.local/src/internal/cli"
)

var labels = [5]string{"Видео", "Аудио", "Субтитры", "Основное аудио", "Основные субтитры"}

func line(format string, args ...any) {
	if !*cli.Quiet {
		fmt.Println(cli.Clean(fmt.Sprintf(format, args...)))
	}
}
func finding(msg string) {
	if *cli.Quiet {
		return
	}
	mark, body, _ := strings.Cut(msg, " ")
	color := "33"
	if mark == "✗" {
		color = "31"
	}
	fmt.Println("  " + cli.Color(os.Stdout, color, mark) + " " + cli.Clean(body))
}

func report(files []item) error {
	groups := map[int][]*item{}
	hashes := map[string]string{}
	var seasons []int
	var size int64
	for i := range files {
		f := &files[i]
		if f.digest != "" {
			if orig, ok := hashes[f.digest]; ok {
				f.issue(true, "дубликат по содержимому — %s", orig)
			} else {
				hashes[f.digest] = f.path
			}
		}
		size += f.size
		if groups[f.season] == nil {
			seasons = append(seasons, f.season)
		}
		groups[f.season] = append(groups[f.season], f)
	}
	sort.Ints(seasons)
	cwd, _ := os.Getwd()
	failed := false
	for _, season := range seasons {
		group := groups[season]
		numbers := map[int]string{}
		last := *episodes
		for _, f := range group {
			if f.num < 0 {
				f.issue(false, "не удалось определить номер серии")
				continue
			}
			if old, ok := numbers[f.num]; ok {
				f.issue(true, "номер серии %02d повторяется — %s", f.num, old)
			}
			numbers[f.num] = f.path
			if *episodes == 0 {
				last = max(last, f.num)
			} else if f.num > *episodes {
				f.issue(false, "номер за пределами сезона")
			}
		}
		line("%s · сезон %02d · %s", filepath.Base(cwd), season, cli.Amount(len(group), "файл", "файла", "файлов"))
		for i, label := range labels {
			counts := map[string]int{}
			typical := ""
			for _, f := range group {
				if s := f.profile[i]; s != "" {
					counts[s]++
				}
			}
			for _, f := range group {
				if s := f.profile[i]; counts[s] > counts[typical] {
					typical = s
				}
			}
			if typical == "" {
				continue
			}
			if i < 3 || *cli.Full {
				line("  %-19s %s", label, typical)
			}
			for _, f := range group {
				if s := f.profile[i]; s != "" && s != typical {
					f.issue(false, "%s — %s (обычно %s)", label, s, typical)
				}
			}
		}
		issues := 0
		for n := 1; n <= last; n++ {
			if _, ok := numbers[n]; ok {
				continue
			}
			first := n
			for n < last && numbers[n+1] == "" {
				n++
			}
			if first == n {
				finding(fmt.Sprintf("✗ Отсутствует серия %02d", n))
			} else {
				finding(fmt.Sprintf("✗ Отсутствуют серии %02d–%02d", first, n))
			}
			failed = true
			issues++
		}
		for _, f := range group {
			if *cli.Full && f.profile[0] != "" {
				line("  %s · %s · %s", f.path, cli.LocalSize(f.size), strings.Join(f.profile[:3], " / "))
			}
			for _, msg := range f.issues {
				mark, body, _ := strings.Cut(msg, " ")
				finding(mark + " " + f.path + " — " + body)
				issues++
			}
			failed = failed || f.failed
		}
		if issues == 0 {
			line("  ✓ Отклонений нет")
		}
	}
	line("Проверено %s · %s", cli.Amount(len(files), "файл", "файла", "файлов"), cli.LocalSize(size))
	if failed {
		return cli.ErrReported
	}
	return nil
}
