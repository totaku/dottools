package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Флаги командной строки
var (
	waitTime     = flag.Duration("wait", 500*time.Millisecond, "`ВРЕМЯ` Время ожидания между попытками найти файл")
	maxAttempts  = flag.Int("attempts", 10, "`N` Максимальное количество попыток найти файл")
	subsLang     = flag.String("lang", "rus", "`КОД` Язык субтитров (например: rus, eng)")
	trackName    = flag.String("track-name", "Russian", "`ИМЯ` Название дорожки субтитров")
	defaultTrack = flag.Bool("default-track", true, "Назначить новые субтитры основными")
	fontsDir     = flag.String("fonts-dir", "fonts", "`ПАПКА` Директория со шрифтами")
	subsDir      = flag.String("subs-dir", "subs", "`ПАПКА` Директория с субтитрами")
	keepOriginal = flag.Bool("keep", false, "Сохранять MKV в отдельную папку. MP4 всегда остаются на месте")
	outputDir    = flag.String("out-dir", "conv", "`ПАПКА` Директория для выходных файлов (используется только с --keep)")
	testMode     = flag.Bool("test", false, "Тестовый режим (конвертировать только первый файл в папку test)")
)

// Проверяет существование файла с несколькими попытками
func waitForFile(path string, quiet bool) bool {
	for i := 0; i < *maxAttempts; i++ {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if !quiet {
			fmt.Printf("Попытка %d/%d: Ожидание файла %s...\n", i+1, *maxAttempts, path)
		}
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
		Default *bool `json:"default_track"`
	} `json:"properties"`
}

type mkvmergeInfo struct {
	Attachments []json.RawMessage `json:"attachments"`
	Tracks      []mkvmergeTrack   `json:"tracks"`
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

// mkvmerge добавляет внешний файл последним. mkvpropedit нумерует
// субтитры отдельно от звука и видео, начиная с единицы.
func (info *mkvmergeInfo) defaultEdits() []string {
	total := len(info.subtitles())
	var edits []string
	n := 0
	for _, track := range info.Tracks {
		if track.Type != "subtitles" {
			continue
		}
		n++
		if !*defaultTrack && n != total {
			continue
		}
		want := *defaultTrack && n == total
		if got := track.Properties.Default; got != nil && *got == want {
			continue
		}
		flagValue := "flag-default=0"
		if want {
			flagValue = "flag-default=1"
		}
		edits = append(edits, "--edit", fmt.Sprintf("track:s%d", n), "--set", flagValue)
	}
	return edits
}

func verifyOutput(path string, before *mkvmergeInfo) error {
	for attempt := 0; attempt < 2; attempt++ {
		after, err := identify(path)
		if err != nil {
			return err
		}
		if len(after.Tracks) != len(before.Tracks)+1 || len(after.subtitles()) != len(before.subtitles())+1 || len(after.Attachments) < len(before.Attachments) {
			return fmt.Errorf("неожиданное количество дорожек или вложений после сборки")
		}
		edits := after.defaultEdits()
		if len(edits) == 0 {
			return nil
		}
		if attempt == 1 {
			break
		}
		if data, err := exec.Command("mkvpropedit", append([]string{path}, edits...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("не удалось исправить флаги субтитров через mkvpropedit: %w %s", err, data)
		}
	}
	return fmt.Errorf("не удалось подтвердить флаги субтитров по умолчанию")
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

func fontArguments() ([]string, error) {
	entries, err := os.ReadDir(*fontsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	types := map[string]string{".ttf": "application/x-font-ttf", ".otf": "application/x-font-opentype", ".woff": "application/font-woff", ".woff2": "application/font-woff2"}
	var args []string
	for _, e := range entries {
		if mime, ok := types[strings.ToLower(filepath.Ext(e.Name()))]; ok && e.Type().IsRegular() {
			args = append(args, "--attachment-mime-type", mime, "--attach-file", filepath.Join(*fontsDir, e.Name()))
		}
	}
	return args, nil
}

func merge(video, sub, dest string, fonts []string) (int64, error) {
	if !waitForFile(video, *quietMode) || !waitForFile(sub, *quietMode) {
		return 0, fmt.Errorf("видео или субтитры недоступны")
	}
	original, err := os.Stat(video)
	if err != nil {
		return 0, err
	}
	if video != dest {
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return 0, fmt.Errorf("проверьте путь, файл уже существует или недоступен: %s", dest)
		}
	}
	before, err := identify(video)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp(dir, ".conv-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, "result.mkv")
	args := []string{"--output", out}
	selected := "no"
	if *defaultTrack {
		selected = "yes"
		for _, id := range before.subtitles() {
			args = append(args, "--default-track-flag", fmt.Sprintf("%d:no", id))
		}
	}
	args = append(args, video, "--language", "0:"+*subsLang, "--track-name", "0:"+*trackName, "--default-track-flag", "0:"+selected, sub)
	args = append(args, fonts...)
	if !*quietMode {
		fmt.Printf("%s + %s → %s\n", filepath.Base(video), sub, dest)
	}
	if data, err := exec.Command("mkvmerge", args...).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("mkvmerge: %w\n%s", err, data)
	}
	if err := verifyOutput(out, before); err != nil {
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
	if *fullOutput || (*testMode && !*quietMode) {
		fmt.Printf("%s: %s\n", dest, formatSize(info.Size()))
		if data, err := exec.Command("mkvmerge", "-i", dest).CombinedOutput(); err == nil {
			fmt.Println(string(data))
		}
	}
	return info.Size(), nil
}

func run() error {
	if err := parseFlags("mkvmerge"); err != nil {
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
			return fmt.Errorf("используйте --out-dir вместе с --keep")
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
	destinations := map[string]string{}
	used := map[string]bool{}
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !e.Type().IsRegular() || (ext != ".mp4" && ext != ".mkv") {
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
	subs, err := os.ReadDir(*subsDir)
	if err != nil {
		return err
	}
	fonts, err := fontArguments()
	if err != nil {
		return err
	}
	return processBatch(files, func(video string, _ int) result {
		sub, err := subtitle(stem(filepath.Base(video)), subs)
		if err != nil {
			return result{err: err}
		}
		size, err := merge(video, sub, destinations[video], fonts)
		if err != nil {
			return result{err: err}
		}
		return result{count: 1, bytes: size}
	}, "Создано MKV")
}
