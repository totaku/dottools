package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"tools.local/src/internal/cli"
	"tools.local/src/internal/media"
)

var (
	suffix = regexp.MustCompile(`(?i)\.(?:[a-z]{2,3}(?:-[a-z]{2,4})?|forced|default|signs|full|sdh)$`)
	fields = regexp.MustCompile(`\{[^{}]*\}`)
)

func validName(s string) bool {
	return s != "" && !strings.HasPrefix(s, ".") && utf8.ValidString(s) && !strings.Contains(s, "/") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func template() (string, error) {
	defaults := map[string]string{"episode": "{title} - S{season}E{episode}", "chapter": "{title} - Глава {chapter}", "volume": "{title} - Том {volume}"}
	t, ok := defaults[*mode]
	if !ok {
		return "", fmt.Errorf("--mode принимает episode, chapter или volume")
	}
	if !validName(*title) {
		return "", fmt.Errorf("укажите корректное название через --title")
	}
	if *season < 0 || *season > 99 || (*mode != "episode" && specified("season")) {
		return "", fmt.Errorf("--season принимает 0–99 только в режиме episode")
	}
	if specified("template") {
		t = *pattern
	}
	if !validName(t) || !strings.Contains(t, "{"+*mode+"}") || strings.ContainsAny(fields.ReplaceAllString(t, ""), "{}") {
		return "", fmt.Errorf("проверьте --template, обязательно поле {%s}", *mode)
	}
	for _, key := range fields.FindAllString(t, -1) {
		if key != "{title}" && key != "{"+*mode+"}" && !(key == "{season}" && *mode == "episode") {
			return "", fmt.Errorf("недоступное поле %s", key)
		}
	}
	return t, nil
}

func render(t, raw string, n int) string {
	whole, fraction, has := strings.Cut(raw, ".")
	value, _ := strconv.Atoi(whole)
	width := 2
	if *mode == "chapter" {
		width = 3
	}
	num := fmt.Sprintf("%0*d", width, value)
	if has {
		num += "." + fraction
	}
	return strings.NewReplacer("{title}", *title, "{season}", fmt.Sprintf("%02d", n), "{"+*mode+"}", num).Replace(t)
}

func skip(path, reason string) {
	if *cli.Full && !*cli.Quiet {
		fmt.Printf("Пропуск %s — %s\n", path, reason)
	}
}

type episodeKey struct {
	season, number int
}

type videoIndex struct {
	byName   map[string]string
	byNumber map[episodeKey][]string
}

func (v videoIndex) record(stem, base string, season int, raw string) {
	v.byName[stem] = base
	number, _ := strconv.Atoi(raw)
	// Сезон -1 объединяет кандидатов для субтитров без указания сезона.
	for _, n := range []int{season, -1} {
		key := episodeKey{n, number}
		v.byNumber[key] = append(v.byNumber[key], base)
	}
}

func (v videoIndex) subtitle(stem string, fallbackSeason int) (name string, ambiguous bool) {
	original := stem
	for {
		if base, ok := v.byName[stem]; ok {
			return base + original[len(stem):], false
		}
		shorter := suffix.ReplaceAllString(stem, "")
		if shorter == stem {
			break
		}
		stem = shorter
	}
	n, raw := media.Number(stem, "episode", fallbackSeason)
	if raw == "" {
		return "", false
	}
	number, _ := strconv.Atoi(raw)
	matches := v.byNumber[episodeKey{n, number}]
	if len(matches) != 1 {
		return "", len(matches) > 1
	}
	return matches[0] + original[len(stem):], false
}

func makePlan() ([]change, error) {
	t, err := template()
	if err != nil {
		return nil, err
	}
	var plan []change
	videos := videoIndex{byName: make(map[string]string), byNumber: make(map[episodeKey][]string)}
	type file struct{ path, stem, ext string }
	var subs []file
	add := func(f file, base string) error {
		name := base + f.ext
		if !validName(name) || len(name) > 255 {
			return fmt.Errorf("недопустимое имя %q", name)
		}
		dst := filepath.Join(filepath.Dir(f.path), name)
		if dst == f.path {
			skip(f.path, "имя уже подходит")
			return nil
		}
		id, err := identify(f.path)
		if err != nil {
			return err
		}
		plan = append(plan, change{f.path, dst, id})
		return nil
	}
	folders := []string{"."}
	if *mode == "episode" {
		info, err := os.Lstat("subs")
		if err == nil && info.IsDir() {
			folders = append(folders, "subs")
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	for _, folder := range folders {
		entries, err := os.ReadDir(folder)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if !e.Type().IsRegular() || !validName(name) {
				continue
			}
			ext := filepath.Ext(name)
			f := file{filepath.Join(folder, name), strings.TrimSuffix(name, ext), ext}
			switch strings.ToLower(ext) {
			case ".ass", ".srt", ".sub", ".vtt", ".ssa":
				if *mode == "episode" {
					subs = append(subs, f)
				}
				continue
			case ".mkv", ".mp4", ".avi", ".mov", ".webm", ".m4v":
				if *mode != "episode" || folder != "." {
					continue
				}
			case ".cbz", ".zip", ".cbr", ".rar", ".pdf":
				if *mode == "episode" {
					continue
				}
			default:
				continue
			}
			n, raw := media.Number(f.stem, *mode, *season)
			if raw == "" {
				skip(f.path, "нет номера")
				continue
			}
			base := render(t, raw, n)
			if *mode == "episode" {
				videos.record(f.stem, base, n, raw)
			}
			if err := add(f, base); err != nil {
				return nil, err
			}
		}
	}
	fallbackSeason := -1
	if specified("season") {
		fallbackSeason = *season
	}
	for _, f := range subs {
		name, ambiguous := videos.subtitle(f.stem, fallbackSeason)
		if ambiguous {
			if !*cli.Quiet {
				fmt.Printf("Пропуск %s — по номеру серии подходят несколько видео\n", f.path)
			}
			continue
		}
		if name == "" {
			skip(f.path, "нет парного видео")
			continue
		}
		if err := add(f, name); err != nil {
			return nil, err
		}
	}
	return plan, nil
}
