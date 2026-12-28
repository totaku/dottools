package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"tools.local/src/internal/cli"
)

// Флаги командной строки
var (
	waitTime     = flag.Duration("wait", 500*time.Millisecond, "`ВРЕМЯ` Время ожидания между попытками найти файл")
	maxAttempts  = flag.Int("attempts", 10, "`N` Максимальное количество попыток найти файл")
	subsLang     = flag.String("lang", "rus", "`КОД` Язык субтитров (например: rus, eng)")
	trackName    = flag.String("track-name", "Russian", "`ИМЯ` Название дорожки субтитров")
	defaultTrack = flag.Bool("default-track", true, "Сделать новые субтитры основными и первыми в списке")
	fontsDir     = flag.String("fonts-dir", "fonts", "`ПАПКА` Директория со шрифтами")
	subsDir      = flag.String("subs-dir", "subs", "`ПАПКА` Директория с субтитрами")
	keepOriginal = flag.Bool("keep", false, "Сохранять MKV в отдельную папку. MP4 всегда остаются на месте")
	outputDir    = flag.String("out-dir", "conv", "`ПАПКА` Папка результата, включает --keep")
	testMode     = flag.Bool("test", false, "Тестовый режим (конвертировать только первый файл в папку test)")
)

// Проверяет существование файла с несколькими попытками
func waitForFile(path string, job *cli.Job) bool {
	for i := 0; i < *maxAttempts; i++ {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		job.Update(fmt.Sprintf("ожидание %d/%d", i+1, *maxAttempts), "", 0, 0)
		if i+1 < *maxAttempts {
			time.Sleep(*waitTime)
		}
	}
	return false
}

// mkvmergeTrack и mkvmergeInfo используются для парсинга вывода `mkvmerge -J`
type mkvmergeTrack struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	Properties struct {
		UID      uint64 `json:"uid"`
		Language string `json:"language"`
		Codec    string `json:"codec_id"`
		Default  *bool  `json:"default_track"`
	} `json:"properties"`
}

type mkvmergeInfo struct {
	Attachments []struct {
		Name string `json:"file_name"`
	} `json:"attachments"`
	Tracks []mkvmergeTrack `json:"tracks"`
}

func identify(video string) (*mkvmergeInfo, error) {
	data, err := exec.Command("mkvmerge", "-J", video).Output()
	if err != nil {
		return nil, fmt.Errorf("не удалось проверить дорожки %s: %w", video, err)
	}
	var info mkvmergeInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (info *mkvmergeInfo) subtitles() []int {
	var ids []int
	for _, t := range info.Tracks {
		if t.Type == "subtitles" {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

func stem(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

func subtitle(name string, entries []os.DirEntry) (string, error) {
	var exact, variants []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".ass", ".srt", ".sub":
		default:
			continue
		}
		base := stem(e.Name())
		suffix, ok := strings.CutPrefix(base, name)
		if !ok {
			continue
		}
		if suffix == "" {
			exact = append(exact, e.Name())
		} else if strings.ContainsAny(suffix[:1], ". -_([") {
			variants = append(variants, e.Name())
		}
	}
	if len(exact) > 0 {
		variants = exact
	}
	if len(variants) == 0 {
		return "", fmt.Errorf("нет субтитров в %s", *subsDir)
	}
	if len(variants) > 1 {
		return "", fmt.Errorf("несколько подходящих субтитров: %s", strings.Join(variants, ", "))
	}
	return filepath.Join(*subsDir, variants[0]), nil
}

func mux(job *cli.Job, args []string) error {
	job.Update("сборка", "", 0, 0)
	cmd := exec.Command("mkvmerge", args...)
	var diagnostics bytes.Buffer
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = &diagnostics
	if err := cmd.Start(); err != nil {
		return err
	}
	var messages strings.Builder
	scan := bufio.NewScanner(pipe)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	for scan.Scan() {
		line := scan.Text()
		if pct, ok := strings.CutPrefix(line, "#GUI#progress "); ok {
			n, err := strconv.Atoi(strings.TrimSuffix(pct, "%"))
			if err == nil {
				f := float64(n) / 100
				job.Update("сборка", "", f, f)
			}
		} else {
			messages.WriteString(strings.TrimPrefix(line, "#GUI#") + "\n")
		}
	}
	if scan.Err() != nil {
		pipe.Close()
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("mkvmerge: %w %s", err, strings.TrimSpace(messages.String()+diagnostics.String()))
	}
	return scan.Err()
}

func merge(video, dest string, plan *mergePlan, job *cli.Job) (int64, error) {
	original, err := os.Stat(video)
	if err != nil {
		return 0, err
	}
	if video != dest {
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return 0, fmt.Errorf("проверьте путь, файл уже существует или недоступен: %s", dest)
		}
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp(dir, ".subs-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, "result.mkv")
	args := []string{"--output", out, "--gui-mode"}
	args = append(args, plan.args...)
	if err := mux(job, args); err != nil {
		return 0, err
	}
	job.Update("проверка MKV", "", 0, .99)
	if err := plan.verify(out); err != nil {
		return 0, err
	}
	info, err := os.Stat(out)
	if err != nil {
		return 0, err
	}
	if info.Size() == 0 {
		return 0, fmt.Errorf("пустой результат")
	}
	if video == dest {
		current, err := os.Lstat(video)
		if err != nil {
			return 0, err
		}
		if !os.SameFile(original, current) || original.Size() != current.Size() || !original.ModTime().Equal(current.ModTime()) {
			return 0, fmt.Errorf("исходный файл изменился")
		}
		if err := os.Chmod(out, original.Mode().Perm()); err != nil {
			return 0, err
		}
		err = os.Rename(out, dest)
		if err != nil {
			return 0, err
		}
	} else if err := os.Link(out, dest); err != nil {
		return 0, err
	}
	if (*testMode || *cli.Full) && !*cli.Quiet {
		if data, err := exec.Command("mkvmerge", "-i", dest).CombinedOutput(); err == nil {
			job.Details.Write(data)
		}
	}
	return info.Size(), nil
}

func run() error {
	if err := cli.Parse("mkvmerge", "  subs --test\n  subs --keep --dry-run\n  subs --keep --multi --audio-lang jpn\n  subs --default-first --dry-run"); err != nil {
		return err
	}
	if *maxAttempts < 1 || *waitTime < 0 {
		return fmt.Errorf("нужны --attempts >= 1 и --wait >= 0")
	}
	if !*keepOriginal && !*testMode {
		var custom bool
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "out-dir" {
				custom = true
			}
		})
		if custom {
			*keepOriginal = true
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if *testMode {
		*outputDir = "test"
	}
	for _, dir := range []*string{subsDir, fontsDir, outputDir} {
		if *dir == "" {
			return fmt.Errorf("пустой путь к папке")
		}
		*dir, err = filepath.Abs(*dir)
		if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		return err
	}
	var files []string
	hasComics := false
	destinations := map[string]string{}
	used := map[string]bool{}
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if e.Type().IsRegular() && (ext == ".cbz" || ext == ".cbr") {
			hasComics = true
		}
		if !e.Type().IsRegular() || (ext != ".mp4" && ext != ".mkv") {
			continue
		}
		if *defaultFirst && ext != ".mkv" {
			continue
		}
		video := filepath.Join(cwd, e.Name())
		dest := video
		if *keepOriginal || *testMode || ext == ".mp4" {
			dest = filepath.Join(*outputDir, stem(e.Name())+".mkv")
			if dest == video {
				return fmt.Errorf("выберите отдельную выходную папку")
			}
		}
		key := strings.ToLower(dest)
		if used[key] {
			return fmt.Errorf("два видео дают один файл %s", dest)
		}
		used[key] = true
		destinations[video] = dest
		files = append(files, video)
		if *testMode {
			break
		}
	}
	if err := validateOptions(); err != nil {
		return err
	}
	if len(files) == 0 {
		if !*cli.Quiet {
			if *defaultFirst {
				fmt.Printf("В папке «%s» нет видео MKV.\n", cwd)
			} else {
				fmt.Printf("В папке «%s» нет видео MKV или MP4.\n", cwd)
			}
			fmt.Println("Укажите папку с видео через --dir. Вложенные папки не проверяются.")
			if hasComics {
				fmt.Println("Здесь есть архивы комиксов. Для проверки сборки манги выполните manga --dry-run.")
			}
		}
		return nil
	}
	var subs []os.DirEntry
	if adding() {
		subs, err = os.ReadDir(*subsDir)
		switch {
		case os.IsNotExist(err):
			video := filepath.Base(files[0])
			return fmt.Errorf("— не найдена папка субтитров «%s».\nСоздайте её и добавьте субтитры для «%s», например «%s.srt».\nЕсли субтитры уже в другой папке, укажите её через --subs-dir", *subsDir, video, stem(video))
		case errors.Is(err, syscall.ENOTDIR):
			return fmt.Errorf("— «%s» не является папкой. Укажите папку с субтитрами через --subs-dir", *subsDir)
		case os.IsPermission(err):
			return fmt.Errorf("— нет доступа к папке субтитров «%s». Проверьте права на чтение", *subsDir)
		case err != nil:
			return fmt.Errorf("при чтении папки субтитров «%s»: %w", *subsDir, err)
		}
	}
	workers := min(*cli.Workers, len(files))
	ui := cli.NewDisplay(*cli.Full, *cli.Quiet)
	details := *cli.Full || *testMode || *cli.Dry
	title := "Сборка MKV"
	if *cli.Dry {
		title = "Проверка без записи"
	} else if *testMode {
		title = "Пробная сборка"
	}
	dest := *outputDir
	if !*keepOriginal && !*testMode {
		hasMP4, hasMKV := false, false
		for _, video := range files {
			if video == destinations[video] {
				hasMKV = true
			} else {
				hasMP4 = true
			}
		}
		if hasMKV {
			dest = "замена MKV на месте"
			if hasMP4 {
				dest += " · MP4 → conv/"
			}
		}
	}
	ui.Header("subs", title, cwd, dest, "Видео", len(files))
	if !*cli.Quiet {
		if adding() {
			ui.Field("Субтитры", cli.PathText(*subsDir))
		}
		if *audio != "" {
			ui.Field("Аудио", *audio)
		}
		if *remove != "" {
			ui.Field("Удалить", *remove)
		}
		if *defaultFirst {
			ui.Field("Режим", "основные субтитры первыми")
		}
		if *replace {
			ui.Field("Режим", "замена субтитров")
		}
		ui.Field("Обработка", cli.Amount(workers, "процесс", "процесса", "процессов"))
		ui.Rule()
		fmt.Println()
	}
	var totals cli.Totals
	elapsed := ui.Run(files, workers, func(job *cli.Job) cli.Result {
		video := job.Path
		job.Update("анализ", "", 0, 0)
		plan, err := prepare(video, subs, job)
		if err != nil {
			return cli.Result{Err: err}
		}
		if details && !*cli.Quiet {
			for _, note := range plan.notes {
				fmt.Fprintln(&job.Details, note)
			}
			if plan.changed {
				fmt.Fprintln(&job.Details, "→", cli.PathText(destinations[video]))
			}
		}
		if !plan.changed {
			return cli.Result{Skipped: true}
		}
		if video != destinations[video] {
			if _, err := os.Lstat(destinations[video]); !os.IsNotExist(err) {
				return cli.Result{Err: fmt.Errorf("проверьте путь: %s", destinations[video])}
			}
		}
		if *cli.Dry {
			return cli.Result{}
		}
		size, err := merge(video, destinations[video], plan, job)
		if err != nil {
			return cli.Result{Err: err}
		}
		return cli.Result{Count: 1, Bytes: size}
	}, func(job *cli.Job) {
		totals.Add(job.Result)
		ui.Report(job, details)
	})
	label := "Собрано MKV"
	if *cli.Dry {
		label = "К сборке"
	}
	ui.Summary(totals, label, "", *cli.Dry, elapsed)
	if !*cli.Dry {
		cli.Notify(fmt.Sprintf("Собрано MKV: %d · без изменений: %d · ошибок: %d", totals.Success, totals.Skipped, totals.Failed))
	}
	if totals.Failed > 0 {
		return cli.ErrReported
	}
	return nil
}
func main() { cli.Exit(run()) }
