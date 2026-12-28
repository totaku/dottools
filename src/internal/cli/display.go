package cli

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Display struct {
	Full, Quiet             bool
	Live                    bool
	Cols, rows, drawn, tick int
	resized                 time.Time
}

func NewDisplay(full, quiet bool) *Display {
	u := &Display{Full: full, Quiet: quiet}
	if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && !quiet {
		u.resize()
		u.Live = u.Cols >= 24 && u.rows >= 4
	}
	return u
}
func (u *Display) resize() {
	cmd := exec.Command("/bin/stty", "size")
	cmd.Stdin = os.Stdout
	data, err := cmd.Output()
	var rows, cols int
	if err == nil {
		if _, err = fmt.Sscan(string(data), &rows, &cols); err == nil && cols > 0 && rows > 0 {
			u.Cols = cols - 1
			u.rows = rows
		}
	}
	u.resized = time.Now()
}

func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// Сокращаем середину имени, чтобы сохранить номер эпизода и расширение.
func cells(r rune) int {
	if unicode.Is(unicode.Mn, r) || r == 0x200d {
		return 0
	}
	if r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 || r >= 0xf900 && r <= 0xfaff || r >= 0xff01 && r <= 0xff60 || r >= 0x1f000) {
		return 2
	}
	return 1
}
func Length(s string) int {
	n := 0
	for _, r := range s {
		n += cells(r)
	}
	return n
}
func Fit(s string, w int) string {
	if w < 1 {
		return ""
	}
	if Length(s) <= w {
		return s
	}
	right := (w - 1) / 2
	end := len(s)
	for end > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:end])
		if cells(r) > right {
			break
		}
		right -= cells(r)
		end -= n
	}
	left := w - 1 - Length(s[end:])
	start := 0
	for start < end {
		r, n := utf8.DecodeRuneInString(s[start:])
		if cells(r) > left {
			break
		}
		start += n
		left -= cells(r)
	}
	return s[:start] + "…" + s[end:]
}
func Clock(seconds float64) string {
	t := int(math.Round(seconds))
	if t >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	return fmt.Sprintf("%02d:%02d", t/60, t%60)
}
func Duration(d time.Duration) string {
	if d < time.Millisecond {
		return "<1 мс"
	}
	if d < time.Second {
		return fmt.Sprintf("%d мс", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1f с", d.Seconds())
	}
	return Clock(d.Seconds())
}
func Amount(n int, one, few, many string) string {
	word := many
	if n%100 < 11 || n%100 > 14 {
		switch n % 10 {
		case 1:
			word = one
		case 2, 3, 4:
			word = few
		}
	}
	return fmt.Sprintf("%d %s", n, word)
}
func LocalSize(n int64) string {
	return strings.NewReplacer(" GB", " ГБ", " MB", " МБ", " KB", " КБ", " B", " Б").Replace(Size(n))
}
func PathText(p string) string {
	p = filepath.Clean(p)
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+"/") {
		p = "~" + p[len(home):]
	}
	return Clean(p)
}
func (u *Display) Rule() {
	if u.Full && u.Live {
		fmt.Println(Color(os.Stdout, "2", strings.Repeat("─", min(74, u.Cols))))
	}
}
func (u *Display) Field(key, val string) {
	val = Clean(val)
	if u.Live && Length(val)+18 > u.Cols {
		if key == "Источник" || key == "Назначение" {
			val = Fit(val, u.Cols-18)
		} else {
			fmt.Printf("  %s\n    %s\n", Color(os.Stdout, "2", key), val)
			return
		}
	}
	fmt.Printf("  %s %s\n", Color(os.Stdout, "2", fmt.Sprintf("%-15s", key)), val)
}
func (u *Display) clear() {
	if u.drawn > 0 {
		fmt.Printf("\r\033[%dA\033[J", u.drawn)
		u.drawn = 0
	}
}
func bar(w int, f float64) string {
	used := int(f * float64(w))
	return strings.Repeat("█", used) + strings.Repeat("░", w-used)
}
func (u *Display) redraw(active []*Job, finished, total, failed int, start time.Time) {
	if time.Since(u.resized) > time.Second {
		u.resize()
	}
	u.tick++
	spinner := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	var lines []string
	processed := float64(finished)
	for slot, j := range active {
		if j == nil {
			if slot < u.rows-3 {
				lines = append(lines, "")
			}
			continue
		}
		p := j.state.Load()
		if p != nil {
			processed += p.overall
		}
		if len(lines) >= u.rows-3 {
			continue
		}
		prefix := fmt.Sprintf("  %c %02d  ", spinner[u.tick%len(spinner)], j.Number)
		suffix := ""
		if p != nil {
			if p.fraction > 0 {
				suffix = fmt.Sprintf("  %3d%%", int(p.fraction*100))
				if u.Cols > 46 {
					suffix = "  " + bar(min(20, u.Cols/4), p.fraction) + suffix
				}
				if p.caption != "" && Length(prefix+suffix+p.caption)+6 <= u.Cols {
					suffix = " " + p.caption + suffix
				}
			} else {
				suffix = "  " + p.stage
			}
		}
		name := Fit(Clean(filepath.Base(j.Path)), u.Cols-Length(prefix+suffix))
		pad := strings.Repeat(" ", max(0, u.Cols-Length(prefix+name+suffix)))
		lines = append(lines, Fit(prefix+name+pad+suffix, u.Cols))
	}
	f := processed / float64(total)
	label := fmt.Sprintf("%d/%d · %d%%", finished, total, int(f*100))
	if failed > 0 {
		label += fmt.Sprintf(" · ✗ %d", failed)
	}
	if eta := estimate(start, processed, total); Length(label+eta)+10 <= u.Cols {
		label += eta
	}
	if w := min(32, u.Cols-Length(label)-4); w >= 5 {
		label = bar(w, f) + "  " + label
	}
	lines = append(lines, Fit("  "+label, u.Cols))
	var b strings.Builder
	if u.drawn > 0 {
		fmt.Fprintf(&b, "\r\033[%dA\033[J", u.drawn)
	}
	for _, line := range lines {
		fmt.Fprintln(&b, Color(os.Stdout, "36", line))
	}
	fmt.Print(b.String())
	u.drawn = len(lines)
}

func estimate(start time.Time, processed float64, total int) string {
	elapsed := time.Since(start).Seconds()
	if elapsed < 2 || processed <= 0 {
		return ""
	}
	left := elapsed * (float64(total) - processed) / processed
	if left < 1 || math.IsInf(left, 0) {
		return ""
	}
	return " · осталось ≈ " + Clock(left)
}

// Header и Report используют ту же сетку, что и строки прогресса.
func (u *Display) Header(app, title, source, dest, unit string, n int) {
	if u.Quiet {
		return
	}
	fmt.Println("\n" + Color(os.Stdout, "1", app) + " · " + title)
	u.Rule()
	if u.Full {
		u.Field("Источник", PathText(source))
	}
	u.Field(unit, fmt.Sprint(n))
	u.Field("Назначение", PathText(dest))
}
func (u *Display) Report(j *Job, details bool) {
	name := Clean(filepath.Base(j.Path))
	if u.Live {
		name = Fit(name, max(10, u.Cols-9))
	}
	for _, warning := range j.Warnings {
		Warn("%s · %s", name, Clean(warning))
	}
	if j.Result.Err != nil {
		fmt.Fprintf(os.Stderr, "  %s %02d  %s\n        %s\n", Color(os.Stderr, "31", "✗"), j.Number, name, Clean(j.Result.Err.Error()))
	} else if !u.Quiet && (details || !u.Live) {
		mark := Color(os.Stdout, "32", "✓")
		status := LocalSize(j.Result.Bytes)
		if j.Result.Skipped {
			mark = Color(os.Stdout, "33", "–")
			status = "без изменений"
		} else if j.Result.Bytes == 0 {
			status = "проверено"
		}
		fmt.Printf("  %s %02d  %s · %s · %s\n", mark, j.Number, name, status, Duration(j.Elapsed))
	}
	if !u.Quiet && details && j.Details.Len() > 0 {
		for _, line := range strings.Split(strings.TrimSpace(j.Details.String()), "\n") {
			fmt.Println("        " + Clean(strings.TrimSpace(line)))
		}
		fmt.Println()
	}
}

type Totals struct {
	Success, Skipped, Failed, Count int
	Bytes                           int64
}

func (t *Totals) Add(r Result) {
	if r.Err != nil {
		t.Failed++
		return
	}
	if r.Skipped {
		t.Skipped++
		return
	}
	t.Success++
	t.Count += r.Count
	t.Bytes += r.Bytes
}
func (u *Display) Summary(t Totals, label, unit string, dry bool, elapsed time.Duration) {
	if u.Quiet {
		return
	}
	u.Rule()
	if u.Full {
		fmt.Println(Color(os.Stdout, "1", "  Итоги"))
	}
	u.Field(label, fmt.Sprintf("%d из %d", t.Success, t.Success+t.Failed+t.Skipped))
	if t.Skipped > 0 {
		u.Field("Без изменений", fmt.Sprint(t.Skipped))
	}
	if t.Failed > 0 {
		u.Field("Ошибок", fmt.Sprint(t.Failed))
	}
	if unit != "" {
		u.Field(unit, fmt.Sprint(t.Count))
	}
	if t.Bytes > 0 {
		u.Field("Общий размер", LocalSize(t.Bytes))
	}
	u.Field("Время", Duration(elapsed))
	if dry {
		fmt.Println("  Файлы не записаны.")
	}
}
