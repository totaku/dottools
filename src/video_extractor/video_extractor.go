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
	"tools.local/src/internal/cli"
)

var (
	format     = flag.String("format", "jpeg", "`ФОРМАТ` jpeg, png или webp")
	width      = flag.Int("width", 0, "`PX` Ширина с сохранением пропорций, 0 — исходная")
	from       = flag.String("start", "0", "`ВРЕМЯ` Начало в секундах или ЧЧ:ММ:СС")
	until      = flag.String("end", "", "`ВРЕМЯ` Конец фрагмента, не включая границу")
	count      = flag.Int("count", 0, "`N` Равномерно выбрать N кадров вместо частоты")
	scene      = flag.Bool("scene", false, "Первый кадр и смены сцен")
	timestamps = flag.Bool("timestamps", false, "Добавить время кадра к имени")
	sheet      = flag.Bool("contact-sheet", false, "Дополнительно сохранить листы миниатюр")

	frameRate = flag.String("rate", "1/10", "`ЧАСТОТА` Частота извлечения кадров (например, 1/10 - один кадр каждые 10 секунд)")
	outputDir = flag.String("out-dir", "img", "`ПАПКА` Директория для сохранения кадров")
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

func processVideo(video string, number int, selection sampling) cli.Result {
	prefix := fmt.Sprintf("img-e%02d-", number)
	ext := *format
	if ext == "jpeg" {
		ext = "jpg"
	}
	if !*timestamps {
		first := filepath.Join(*outputDir, prefix+"001."+ext)
		if _, err := os.Lstat(first); !os.IsNotExist(err) {
			return cli.Result{Err: fmt.Errorf("проверьте %s или выберите другую папку через --out-dir", first)}
		}
	}
	if *cli.Full || *cli.Dry && !*cli.Quiet {
		fmt.Printf("%s (%s) → %s, %s\n", video, getVideoDuration(video), filepath.Join(*outputDir, prefix), *format)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if *cli.Dry {
		if data, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "V:0", "-show_entries", "stream=duration", "-of", "csv=p=0", video).Output(); err != nil || len(data) == 0 {
			return cli.Result{Err: fmt.Errorf("нет доступного видеопотока")}
		} else if duration, e := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); e == nil && selection.start >= duration {
			return cli.Result{Err: fmt.Errorf("начало фрагмента за пределами видео")}
		}
		if *count > 0 {
			_, err := selection.filter(ctx, video)
			if err != nil {
				return cli.Result{Err: err}
			}
		}
		return cli.Result{}
	}
	tmp, err := os.MkdirTemp(*outputDir, ".frames-")
	if err != nil {
		return cli.Result{Err: err}
	}
	defer os.RemoveAll(tmp)
	if err := selection.extract(ctx, video, tmp, prefix); err != nil {
		return cli.Result{Err: err}
	}
	frames, err := os.ReadDir(tmp)
	if err != nil {
		return cli.Result{Err: err}
	}
	var r cli.Result
	for _, f := range frames {
		info, err := f.Info()
		if err != nil {
			return cli.Result{Err: err}
		}
		r.Bytes += info.Size()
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
			return cli.Result{Err: err}
		}
	}
	r.Count = len(frames)
	return r
}
func run() error {
	flag.StringVar(outputDir, "outdir", "img", "Совместимость с --out-dir")
	if err := cli.Parse("ffmpeg", "  video_extractor --count 12 --contact-sheet\n  video_extractor -d ~/Movies --rate 1/10 --format png"); err != nil {
		return err
	}
	selection, err := parseSampling()
	if err != nil {
		return err
	}
	if (*cli.Full || *cli.Dry) && !*cli.Quiet {
		mode := "частота " + *frameRate
		if *scene {
			mode = "смены сцен"
		} else if *count > 0 {
			mode = fmt.Sprintf("%d кадров", *count)
		}
		end := *until
		if end == "" {
			end = "конец"
		}
		fmt.Printf("%s · %s → %s · %s · процессов: %d\n", mode, *from, end, *outputDir, *cli.Workers)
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
		return fmt.Errorf("пустой путь --out-dir")
	}
	if !*cli.Dry {
		if err := os.MkdirAll(*outputDir, 0755); err != nil {
			return err
		}
	}
	unit := "Создано " + strings.ToUpper(*format)
	if *sheet {
		unit = "Создано изображений"
	}
	return cli.Batch(files, func(video string, i int) cli.Result { return processVideo(video, i, selection) }, unit)
}
func main() { cli.Exit(run()) }
