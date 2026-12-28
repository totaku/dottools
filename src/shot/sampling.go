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
)

type sampling struct{ start, end, rate float64 }

func seconds(s string) (float64, error) {
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, fmt.Errorf("неверное время %q", s)
	}
	total := 0.0
	for i, p := range parts {
		n, err := strconv.ParseFloat(p, 64)
		if err != nil || strings.Trim(p, "0123456789.") != "" || (i > 0 && n >= 60) || (i < len(parts)-1 && strings.Contains(p, ".")) {
			return 0, fmt.Errorf("неверное время %q", s)
		}
		total = total*60 + n
	}
	if total > 1e9 {
		return 0, fmt.Errorf("слишком большое время")
	}
	return total, nil
}

func parseSampling() (sampling, error) {
	var s sampling
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["out-dir"] && set["outdir"] {
		return s, fmt.Errorf("укажите только --out-dir")
	}
	if set["count"] && *count <= 0 {
		return s, fmt.Errorf("--count должен быть больше нуля")
	}
	if (*scene && *count > 0) || (set["rate"] && (*scene || *count > 0)) {
		return s, fmt.Errorf("выберите один режим: --count, --scene или --rate")
	}
	var err error
	if s.rate, err = rateValue(*frameRate); err != nil {
		return s, fmt.Errorf("--rate: %w", err)
	}
	if s.start, err = seconds(*from); err != nil {
		return s, err
	}
	if *until != "" {
		if s.end, err = seconds(*until); err != nil {
			return s, err
		}
		if s.end <= s.start {
			return s, fmt.Errorf("--end должен быть позже --start")
		}
	}
	if *width < 0 || *width > 32768 {
		return s, fmt.Errorf("неверная ширина")
	}
	q, err := strconv.Atoi(*quality)
	if err != nil || q < 2 || q > 31 {
		return s, fmt.Errorf("--quality: укажите целое число от 2 до 31")
	}
	*format = strings.ToLower(*format)
	switch *format {
	case "jpg":
		*format = "jpeg"
	case "jpeg", "png":
	case "webp":
		if _, err := exec.LookPath("cwebp"); err != nil {
			return s, fmt.Errorf("для WebP нужен cwebp (brew install webp)")
		}
	default:
		return s, fmt.Errorf("выберите jpeg, png или webp")
	}
	return s, nil
}

func ffmpeg(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-nostdin", "-loglevel", "error", "-xerror"}, args...)...)
	cmd.Dir = dir
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("ffmpeg: %w %s", err, data)
	}
	return string(data), nil
}

func (s sampling) filter(ctx context.Context, video string) (string, error) {
	base := fmt.Sprintf("setpts=PTS-STARTPTS,trim=start=%f", s.start)
	if s.end > 0 {
		base += fmt.Sprintf(":end=%f", s.end)
	}
	var expr string
	switch {
	case *scene:
		expr = "eq(n,0)+gt(scene,0.35)"
	case *count > 0:
		// Считаем декодированные кадры фрагмента, включая ролики с переменным FPS.
		progress, err := ffmpeg(ctx, "", "-i", video, "-map", "0:V:0", "-vf", base, "-fps_mode", "passthrough", "-progress", "pipe:1", "-f", "null", "-")
		if err != nil {
			return "", err
		}
		total := 0
		for _, line := range strings.Split(progress, "\n") {
			if v, ok := strings.CutPrefix(line, "frame="); ok {
				total, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if total < *count {
			return "", fmt.Errorf("во фрагменте %d кадров, запрошено %d", total, *count)
		}
		if *count == 1 {
			expr = fmt.Sprintf("eq(n,%d)", total/2)
		} else {
			expr = fmt.Sprintf("eq(n,round(selected_n*%d/%d))", total-1, *count-1)
		}
	default:
		expr = fmt.Sprintf("isnan(prev_selected_t)+gt(floor((t-%.9f)*%g),floor((prev_selected_t-%.9f)*%g))", s.start, s.rate, s.start, s.rate)
	}
	filter := base + ",select='" + expr + "'"
	if *width > 0 {
		filter += fmt.Sprintf(",scale=%d:-1", *width)
	}
	if *timestamps {
		filter += ",metadata=mode=add:key=sample:value=1,metadata=mode=print:key=sample:file=times"
	}
	return filter, nil
}

func readTimes(tmp string) ([]string, error) {
	path := filepath.Join(tmp, "times")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var times []string
	for _, line := range strings.Split(string(data), "\n") {
		if _, val, ok := strings.Cut(line, "pts_time:"); ok {
			t, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			if err != nil {
				return nil, err
			}
			ms := int64(math.Round(t * 1000))
			times = append(times, fmt.Sprintf("-%02d-%02d-%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000))
		}
	}
	return times, os.Remove(path)
}

func (s sampling) extract(ctx context.Context, video, tmp, prefix string, job *task) error {
	if *count > 0 {
		job.update("подсчёт", 0)
	}
	filter, err := s.filter(ctx, video)
	if err != nil {
		return err
	}
	ext := ".png"
	args := []string{"-i", video, "-map", "0:V:0", "-vf", filter, "-fps_mode", "passthrough"}
	if *format == "jpeg" {
		ext = ".jpg"
		args = append(args, "-q:v", *quality)
	}
	pattern := "%09d" + ext
	job.update("извлечение", 0)
	if err = job.extractFrames(ctx, tmp, s, append(args, pattern)...); err != nil {
		return err
	}
	var times []string
	if *timestamps {
		if times, err = readTimes(tmp); err != nil {
			return err
		}
	}
	frames, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	n := len(frames)
	if n == 0 || (*count > 0 && n != *count) || (*timestamps && len(times) != n) {
		return fmt.Errorf("неожиданное количество кадров: %d", n)
	}
	if *sheet {
		job.update("миниатюры", 0)
		cols := min(5, n)
		rows := min(20, (n+cols-1)/cols)
		tile := fmt.Sprintf("scale=320:180:force_original_aspect_ratio=decrease,pad=320:180:(ow-iw)/2:(oh-ih)/2,tile=%dx%d:padding=2", cols, rows)
		if _, err = ffmpeg(ctx, tmp, "-i", pattern, "-vf", tile, "-q:v", "2", prefix+"sheet-%03d.jpg"); err != nil {
			return err
		}
	}
	for i, f := range frames {
		name := fmt.Sprintf("%s%03d", prefix, i+1)
		if *timestamps {
			name += times[i]
		}
		src := filepath.Join(tmp, f.Name())
		dst := filepath.Join(tmp, name)
		if *format == "webp" {
			job.update("WebP", float64(i)/float64(n))
			if msg, err := exec.CommandContext(ctx, "cwebp", "-quiet", "-lossless", src, "-o", dst+".webp").CombinedOutput(); err != nil {
				return fmt.Errorf("cwebp: %w %s", err, msg)
			}
			if err := os.Remove(src); err != nil {
				return err
			}
		} else if err := os.Rename(src, dst+ext); err != nil {
			return err
		}
	}
	return nil
}
