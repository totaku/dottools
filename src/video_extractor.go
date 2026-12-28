package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	frameRate = flag.String("rate", "1/10", "`ЧАСТОТА` Частота извлечения кадров (например, 1/10 - один кадр каждые 10 секунд)")
	outputDir = flag.String("outdir", "img", "`ПАПКА` Директория для сохранения кадров")
	quality   = flag.String("quality", "2", "`N` Качество JPEG (2-31, где 2 - лучшее, 31 - худшее)")
)

// Поддерживаемые расширения видеофайлов
var videoExtensions = []string{"avi", "mp4", "mkv", "mov", "flv", "wmv"}

// getVideoDuration получает длительность видео
func getVideoDuration(videoFile string) string {
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		videoFile,
	)
	output, err := cmd.Output()
	if err != nil {
		return "неизвестно"
	}
	duration, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil {
		return "неизвестно"
	}
	return fmt.Sprintf("%d:%02d", int(duration)/60, int(duration)%60)
}

func rateValue(value string) (float64, error) {
	parts := strings.Split(value, "/")
	if len(parts) > 2 {
		return 0, fmt.Errorf("ожидается число или дробь")
	}
	rate := 1.0
	for i, p := range parts {
		if p == "" || strings.Trim(p, "0123456789.") != "" {
			return 0, fmt.Errorf("неверное число %q", p)
		}
		n, err := strconv.ParseFloat(p, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("нужно положительное число")
		}
		if i == 0 {
			rate = n
		} else {
			rate /= n
		}
	}
	if rate <= 0 || math.IsInf(rate, 0) {
		return 0, fmt.Errorf("частота вне диапазона")
	}
	return rate, nil
}

func processVideo(video string, number int, rate float64) result {
	start := time.Now()
	prefix := fmt.Sprintf("img-e%02d-", number)
	first := filepath.Join(*outputDir, prefix+"001.jpg")
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		return result{err: fmt.Errorf("проверьте %s или задайте другую папку через --outdir", first)}
	}
	if *fullOutput {
		fmt.Printf("%s (%s) → %s\n", video, getVideoDuration(video), prefix)
	}
	tmp, err := os.MkdirTemp(*outputDir, ".frames-")
	if err != nil {
		return result{err: err}
	}
	defer os.RemoveAll(tmp)
	// Берём первый доступный кадр каждого интервала без дублирования при низкой частоте исходника.
	filter := fmt.Sprintf("setpts=PTS-STARTPTS,select='isnan(prev_selected_t)+gt(floor(t*%g),floor(prev_selected_t*%g))'", rate, rate)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-xerror", "-i", video, "-map", "0:V:0", "-vf", filter, "-fps_mode", "passthrough", "-q:v", *quality, prefix+"%03d.jpg")
	cmd.Dir = tmp
	if data, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return result{err: fmt.Errorf("обработка превысила 30 минут")}
		}
		return result{err: fmt.Errorf("ffmpeg: %w %s", err, data)}
	}
	frames, err := os.ReadDir(tmp)
	if err != nil {
		return result{err: err}
	}
	if len(frames) == 0 {
		return result{err: fmt.Errorf("не найдено кадров")}
	}
	var r result
	for _, f := range frames {
		info, err := f.Info()
		if err != nil {
			return result{err: err}
		}
		r.bytes += info.Size()
	}
	// Публикуем без перезаписи. При конфликте убираем только созданные нами ссылки.
	for i, f := range frames {
		if err := os.Link(filepath.Join(tmp, f.Name()), filepath.Join(*outputDir, f.Name())); err != nil {
			for _, done := range frames[:i] {
				dst := filepath.Join(*outputDir, done.Name())
				a, e1 := os.Stat(filepath.Join(tmp, done.Name()))
				b, e2 := os.Lstat(dst)
				if e1 == nil && e2 == nil && os.SameFile(a, b) {
					os.Remove(dst)
				}
			}
			return result{err: err}
		}
	}
	r.count = len(frames)
	if *fullOutput {
		fmt.Printf("%s: %d JPEG за %s\n", video, r.count, time.Since(start).Round(time.Millisecond))
	}
	return r
}

func run() error {
	if err := parseFlags("ffmpeg"); err != nil {
		return err
	}
	rate, err := rateValue(*frameRate)
	if err != nil {
		return fmt.Errorf("--rate: %w", err)
	}
	q, err := strconv.Atoi(*quality)
	if err != nil || q < 2 || q > 31 {
		return fmt.Errorf("--quality: укажите целое число от 2 до 31")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		return err
	}
	var files []string
	for _, ext := range videoExtensions {
		for _, e := range entries {
			if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), "."+ext) {
				files = append(files, filepath.Join(cwd, e.Name()))
			}
		}
	}
	if *outputDir == "" {
		return fmt.Errorf("пустой путь --outdir")
	}
	if err := os.MkdirAll(*outputDir, 0755); err != nil {
		return err
	}
	if *fullOutput {
		fmt.Printf("Частота: %g кадр/с, качество: %d, папка: %s, процессов: %d\n", rate, q, *outputDir, *maxWorkers)
	}
	return processBatch(files, func(video string, i int) result { return processVideo(video, i, rate) }, "Создано JPEG")
}
