package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"tools.local/src/internal/cli"
)

type metadata struct {
	duration      float64
	width, height int
	codec         string
}

func probe(ctx context.Context, path string) (metadata, error) {
	data, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "V:0", "-show_entries", "stream=width,height,codec_name,duration:format=duration", "-of", "json", path).Output()
	var info struct {
		Streams []struct {
			Width, Height int
			Codec         string `json:"codec_name"`
			Duration      string
		}
		Format struct{ Duration string }
	}
	if err != nil || json.Unmarshal(data, &info) != nil || len(info.Streams) == 0 {
		return metadata{}, errors.New("не удалось прочитать видеопоток")
	}
	stream := info.Streams[0]
	duration, _ := strconv.ParseFloat(stream.Duration, 64)
	if duration <= 0 {
		duration, _ = strconv.ParseFloat(info.Format.Duration, 64)
	}
	return metadata{duration, stream.Width, stream.Height, strings.ToUpper(stream.Codec)}, nil
}

type progress struct {
	stage    string
	fraction float64
}

type task struct {
	*cli.Job
	meta       metadata
	sheets     int
	frameBytes int64
}

func (j *task) update(stage string, fraction float64) {
	p := progress{stage, min(0.99, max(0., fraction))}
	caption := ""
	if stage == "WebP" {
		caption = stage
	}
	j.Update(stage, caption, p.fraction, p.overall())
}

// FFmpeg пишет служебные данные в stdout. Ошибки идут отдельно в stderr.
func (j *task) extractFrames(ctx context.Context, tmp string, s sampling, args ...string) error {
	if !j.Live {
		_, err := ffmpeg(ctx, tmp, args...)
		return err
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-nostdin", "-v", "error", "-xerror", "-nostats", "-stats_period", "0.3", "-progress", "pipe:1"}, args...)...)
	cmd.Dir = tmp
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	end := j.meta.duration
	if s.end > 0 && (end <= 0 || s.end < end) {
		end = s.end
	}
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		if text, ok := strings.CutPrefix(scanner.Text(), "out_time_us="); ok && end > s.start {
			if us, err := strconv.ParseInt(text, 10, 64); err == nil {
				j.update("извлечение", (float64(us)/1e6-s.start)/(end-s.start))
			}
		}
	}
	if scanner.Err() != nil {
		pipe.Close()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("ffmpeg: %w %s", err, stderr.String())
	}
	return scanner.Err()
}

func runBatch(files []string, s sampling, cwd string) error {
	ui := display{cli.NewDisplay(*cli.Full, *cli.Quiet)}
	workers := min(*cli.Workers, len(files))
	ui.header(files, s, cwd, workers)
	tasks := make([]task, len(files))
	var totals summary
	elapsed := ui.Run(files, workers, func(job *cli.Job) cli.Result {
		j := &tasks[job.Number-1]
		j.Job = job
		return processVideo(job.Path, job.Number, s, j)
	}, func(job *cli.Job) {
		j := &tasks[job.Number-1]
		totals.add(j)
		if !ui.Live || *cli.Full || *cli.Dry || j.Result.Err != nil {
			ui.completed(j)
		}
	})
	ui.finish(totals, elapsed)
	if !*cli.Dry {
		cli.Notify(fmt.Sprintf("Видео: %d из %d · %s · %s", len(files)-totals.failed, len(files), frames(totals.count), cli.Clock(elapsed.Seconds())))
	}
	if totals.failed > 0 {
		return cli.ErrReported
	}
	return nil
}

type summary struct {
	count, sheets, failed, success int
	bytes, frameBytes              int64
}

func (t *summary) add(j *task) {
	if j.Result.Err != nil {
		t.failed++
		return
	}
	t.success++
	t.count += j.Result.Count
	t.bytes += j.Result.Bytes
	t.frameBytes += j.frameBytes
	t.sheets += j.sheets
}

func (p *progress) overall() float64 {
	if p == nil || p.stage == "подсчёт" {
		return 0
	}
	if p.stage == "WebP" {
		return .8 + .2*p.fraction
	}
	if p.stage == "миниатюры" {
		return .8
	}
	f := p.fraction
	if *count > 0 {
		f = .5 + .5*f
	}
	if *sheet || *format == "webp" {
		f *= .8
	}
	return f
}
