package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"tools.local/src/internal/cli"
	"tools.local/src/internal/media"
)

type stream struct {
	Index         int
	Codec         string `json:"codec_name"`
	Kind          string `json:"codec_type"`
	Width, Height int
	Tags          struct{ Language, Filename string }
	Disposition   struct {
		Default int
		Cover   int `json:"attached_pic"`
	}
}

func (f *item) inspect(ctx context.Context, j *cli.Job) error {
	path := "./" + f.path
	data, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_streams", "-of", "json", path).Output()
	var info struct{ Streams []stream }
	if err != nil || json.Unmarshal(data, &info) != nil {
		return fmt.Errorf("ffprobe не смог прочитать файл")
	}
	video := -1
	var audioTracks, subs, ass, fonts []stream
	for _, s := range info.Streams {
		switch s.Kind {
		case "video":
			if video < 0 && s.Disposition.Cover == 0 {
				video = s.Index
				f.profile[0] = fmt.Sprintf("%d×%d · %s", s.Width, s.Height, strings.ToUpper(s.Codec))
			}
		case "audio":
			audioTracks = append(audioTracks, s)
		case "subtitle":
			subs = append(subs, s)
			if s.Codec == "ass" || s.Codec == "ssa" {
				ass = append(ass, s)
			}
		case "attachment":
			switch strings.ToLower(filepath.Ext(s.Tags.Filename)) {
			case ".ttf", ".ttc", ".otf", ".woff", ".woff2":
				fonts = append(fonts, s)
			}
		}
	}
	if video < 0 {
		return fmt.Errorf("нет видеодорожки")
	}
	f.profile[1], f.profile[3] = f.tracks(audioTracks, "аудио", *audio)
	f.profile[2], f.profile[4] = f.tracks(subs, "субтитры", *sub)
	j.Update("тайминги", "", 0, .15)
	f.timeline(ctx, path, video, subs)
	if len(ass) > 0 {
		j.Update("шрифты", "", 0, .55)
		if err := f.fonts(ctx, path, ass, fonts); err != nil {
			f.issue(true, "проверка шрифтов: %v", err)
		}
	}
	if *deep {
		j.Update("декодирование", "", 0, .7)
		cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-i", path, "-map", fmt.Sprintf("0:%d", video), "-map", "0:a?", "-f", "null", "-")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("ошибка декодирования видео или аудио: %w", err)
		}
	}
	return nil
}

func (f *item) tracks(list []stream, label, want string) (string, string) {
	var all, defaults []string
	found := false
	for _, s := range list {
		lang := s.Tags.Language
		if lang == "" {
			lang = "und"
		}
		if lang == want {
			found = true
		}
		t := lang + " · " + strings.ToUpper(s.Codec)
		all = append(all, t)
		if s.Disposition.Default != 0 {
			defaults = append(defaults, t)
			if want != "" && want != lang {
				f.issue(false, "%s по умолчанию — %s, ожидается %s", label, lang, want)
			}
		}
	}
	if want != "" && !found {
		f.issue(true, "нет дорожки «%s» на языке %s", label, want)
	}
	if len(list) == 0 {
		if label == "аудио" && want == "" {
			f.issue(false, "нет аудио")
		}
		return "нет", "—"
	}
	if len(defaults) > 1 {
		f.issue(false, "%s — несколько основных дорожек (%d)", label, len(defaults))
	}
	if len(defaults) == 0 {
		if want != "" && found {
			f.issue(false, "%s — не выбрана основная дорожка", label)
		}
		defaults = append(defaults, "нет")
	}
	sort.Strings(all)
	sort.Strings(defaults)
	return strings.Join(all, ", "), strings.Join(defaults, ", ")
}

// ffprobe может вернуть код 0 даже при ошибках чтения отдельных пакетов.
// Запоминаем сам факт ошибки без накопления вывода для длинных файлов.
type diagnostics bool

func (d *diagnostics) Write(p []byte) (int, error) {
	*d = true
	return len(p), nil
}

// Длительность контейнера может включать последнюю реплику за концом видео.
// Читаем метки пакетов потоком, чтобы не хранить их для всего сезона.
func (f *item) timeline(ctx context.Context, path string, video int, subs []stream) {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "packet=stream_index,pts_time,duration_time", "-of", "csv=p=0", path)
	var errors diagnostics
	cmd.Stderr = &errors
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		f.issue(true, "не удалось запустить проверку пакетов")
		return
	}
	end := map[int]float64{}
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), ",", 4)
		if len(parts) < 3 {
			continue
		}
		index, e := strconv.Atoi(parts[0])
		pts, e2 := strconv.ParseFloat(parts[1], 64)
		if e != nil || e2 != nil {
			continue
		}
		dur, _ := strconv.ParseFloat(parts[2], 64)
		end[index] = max(end[index], pts+dur)
	}
	out.Close()
	if err := cmd.Wait(); err != nil || scanner.Err() != nil || errors {
		f.issue(true, "ошибка чтения пакетов")
		return
	}
	if end[video] <= 0 {
		f.issue(true, "не удалось определить конец видеодорожки")
		return
	}
	for _, s := range subs {
		if _, ok := end[s.Index]; !ok {
			f.issue(false, "субтитры #%d — нет пакетов с временными метками", s.Index)
			continue
		}
		if delta := end[s.Index] - end[video]; delta > .1 {
			f.issue(false, "субтитры #%d заканчиваются на %.2f с позже видео", s.Index, delta)
		}
	}
}

func (f *item) fonts(ctx context.Context, path string, ass, fonts []stream) error {
	dir, err := os.MkdirTemp("", "mediacheck-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	target := func(s stream) string { return filepath.Join(dir, strconv.Itoa(s.Index)) }
	args := []string{"-nostdin", "-v", "error"}
	for _, s := range fonts {
		args = append(args, "-dump_attachment:"+strconv.Itoa(s.Index), target(s))
	}
	args = append(args, "-i", path)
	for _, s := range ass {
		args = append(args, "-map", "0:"+strconv.Itoa(s.Index), "-c", "copy", "-f", "ass", target(s))
	}
	if err := exec.CommandContext(ctx, "ffmpeg", args...).Run(); err != nil {
		return fmt.Errorf("ffmpeg не смог извлечь вложения и ASS: %w", err)
	}
	needed := map[string]bool{}
	for _, s := range ass {
		data, err := os.ReadFile(target(s))
		if err != nil {
			return err
		}
		media.CollectFonts(data, needed)
	}
	for _, s := range fonts {
		data, err := exec.CommandContext(ctx, "fc-scan", "--format", "%{family},", target(s)).Output()
		if err != nil {
			return fmt.Errorf("fc-scan не смог проверить %s: %w", s.Tags.Filename, err)
		}
		for _, name := range strings.Split(string(data), ",") {
			delete(needed, media.Family(name))
		}
	}
	var missing []string
	for name := range needed {
		missing = append(missing, name)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		f.issue(false, "не вложены шрифты: %s", strings.Join(missing, ", "))
	}
	return nil
}
