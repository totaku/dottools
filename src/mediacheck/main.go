package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tools.local/src/internal/cli"
	"tools.local/src/internal/media"
)

var (
	episodes = flag.Int("episodes", 0, "`N` Ожидаемое число серий в каждом сезоне (0 — до последнего номера)")
	audio    = flag.String("audio-lang", "", "`КОД` Ожидаемый язык аудио, например jpn")
	sub      = flag.String("sub-lang", "", "`КОД` Ожидаемый язык субтитров, например rus")
	deep     = flag.Bool("deep", false, "Полностью декодировать видео и аудио")
)

type item struct {
	path        string
	size        int64
	season, num int
	digest      string
	profile     [5]string
	issues      []string
	failed      bool
}

func (f *item) issue(fatal bool, format string, args ...any) {
	mark := "!"
	if fatal {
		mark = "✗"
		f.failed = true
	}
	f.issues = append(f.issues, mark+" "+fmt.Sprintf(format, args...))
}

func main() { cli.Exit(run()) }

func run() error {
	if err := cli.Parse("ffprobe", `  mediacheck
  mediacheck --episodes 28 --audio-lang jpn --sub-lang rus
  mediacheck --deep --parallel --workers 2

Проверяет файлы без изменения. --dry-run показывает только список файлов.`); err != nil {
		return err
	}
	if *episodes < 0 || *episodes > 9999 {
		return fmt.Errorf("--episodes принимает число от 0 до 9999")
	}
	code := regexp.MustCompile("^[a-z]{3}$")
	for _, v := range []string{*audio, *sub} {
		if v != "" && !code.MatchString(v) {
			return fmt.Errorf("нужен трёхбуквенный код языка в нижнем регистре")
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		return err
	}
	var paths []string
	var files []item
	sizes := map[int64]int{}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}
		ext := filepath.Ext(name)
		switch strings.ToLower(ext) {
		case ".mkv", ".mp4", ".mov", ".m4v", ".avi", ".webm":
		default:
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		season, raw := media.Number(strings.TrimSuffix(name, ext), "episode", 1)
		n := -1
		if raw != "" {
			n, _ = strconv.Atoi(raw)
		}
		paths = append(paths, name)
		files = append(files, item{path: name, size: info.Size(), season: season, num: n})
		sizes[info.Size()]++
	}
	if len(paths) == 0 {
		return fmt.Errorf("нет видео для проверки")
	}
	if *cli.Dry {
		if !*cli.Quiet {
			for _, p := range paths {
				fmt.Println(cli.Clean(p))
			}
		}
		return nil
	}
	display := cli.NewDisplay(*cli.Full, *cli.Quiet)
	display.Run(paths, *cli.Workers, func(j *cli.Job) cli.Result {
		f := &files[j.Number-1]
		j.Update("дорожки", "", 0, 0)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		if err := f.inspect(ctx, j); err != nil {
			f.issue(true, "%v", err)
		}
		if sizes[f.size] > 1 {
			j.Update("дубликаты", "", 0, .9)
			hash, err := digest(f.path)
			if err != nil {
				f.issue(true, "не удалось сравнить содержимое: %v", err)
			} else {
				f.digest = hash
			}
		}
		if f.failed {
			return cli.Result{Err: cli.ErrReported}
		}
		return cli.Result{}
	}, func(*cli.Job) {})
	return report(files)
}

func digest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, file)
	return string(sum.Sum(nil)), err
}
