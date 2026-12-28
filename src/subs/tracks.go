package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"tools.local/src/internal/cli"
)

var (
	defaultFirst = flag.Bool("default-first", false, "Переместить основные субтитры MKV на первое место без внешних файлов")
	multi        = flag.Bool("multi", false, "Добавить несколько дорожек вида Серия.rus.ass, Серия.eng.srt")
	replace      = flag.Bool("replace-subs", false, "Заменить все субтитры языков добавляемых дорожек")
	remove       = flag.String("remove-subs", "", "`КОДЫ` Удалить субтитры по языкам, например eng,jpn или all")
	audio        = flag.String("audio-lang", "", "`КОД` Выбрать основное аудио по трёхбуквенному коду")
	audioOnly    = flag.Bool("audio-only", false, "Менять только основную аудиодорожку")
	smart        = flag.Bool("smart-fonts", false, "Приложить только шрифты, упомянутые в ASS")
)
var code = regexp.MustCompile("^[a-z]{3}$")

func adding() bool { return *remove == "" && !*audioOnly && !*defaultFirst }

func validateOptions() error {
	var invalid, conflict string
	flag.Visit(func(f *flag.Flag) {
		if *defaultFirst {
			switch f.Name {
			case "multi", "replace-subs", "remove-subs", "audio-lang", "audio-only", "smart-fonts", "lang", "track-name", "default-track", "fonts-dir", "subs-dir":
				conflict = f.Name
			}
		}
		if (f.Name == "remove-subs" || f.Name == "audio-lang") && f.Value.String() == "" {
			invalid = f.Name
		}
	})
	if conflict != "" {
		return fmt.Errorf("--default-first несовместим с --%s", conflict)
	}
	if invalid != "" {
		return fmt.Errorf("пустой параметр --%s", invalid)
	}
	if *audioOnly && *audio == "" {
		return fmt.Errorf("--audio-only требует --audio-lang")
	}
	if (*audioOnly && *remove != "") || (!adding() && (*multi || *replace || *smart)) {
		return fmt.Errorf("режимы добавления, удаления и --audio-only несовместимы")
	}
	if *audio != "" && !code.MatchString(*audio) {
		return fmt.Errorf("укажите код аудио, например jpn")
	}
	if adding() && (!code.MatchString(*subsLang) || *subsLang == "all") {
		return fmt.Errorf("укажите код субтитров, например rus")
	}
	if *remove != "" && *remove != "all" {
		for _, lang := range strings.Split(*remove, ",") {
			if !code.MatchString(lang) || lang == "all" {
				return fmt.Errorf("неверный код удаления %q", lang)
			}
		}
	}
	return nil
}

type external struct{ path, lang, name string }

func candidates(video string, entries []os.DirEntry) ([]external, error) {
	name := stem(filepath.Base(video))
	if !*multi {
		file, err := subtitle(name, entries)
		if err != nil {
			return nil, err
		}
		if *replace {
			suffix, ok := strings.CutPrefix(stem(filepath.Base(file)), name+".")
			if ok && code.MatchString(suffix) && suffix != *subsLang {
				return nil, fmt.Errorf("проверьте язык для %s или используйте --multi", file)
			}
		}
		return []external{{file, *subsLang, *trackName}}, nil
	}
	var primary, more []external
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
		lang := *subsLang
		if base != name {
			var ok bool
			lang, ok = strings.CutPrefix(base, name+".")
			if !ok || !code.MatchString(lang) || lang == "all" {
				continue
			}
		}
		sub := external{filepath.Join(*subsDir, e.Name()), lang, lang}
		if lang == *subsLang {
			sub.name = *trackName
			primary = append(primary, sub)
		} else {
			more = append(more, sub)
		}
	}
	if len(primary)+len(more) == 0 {
		return nil, fmt.Errorf("нет субтитров для %s", name)
	}
	return append(primary, more...), nil
}

// Сравниваем нормализованные реплики, разметку, стили и время, а не названия файлов.
func fingerprint(path, stream string) ([32]byte, error) {
	data, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-xerror", "-i", path, "-map", stream, "-c:s", "ass", "-f", "ass", "-").Output()
	if err != nil {
		return [32]byte{}, fmt.Errorf("проверка субтитров %s (%s): %w", path, stream, err)
	}
	var lines []string
	dialogue := false
	for _, row := range strings.Split(string(data), "\n") {
		row = strings.TrimSpace(row)
		if strings.HasPrefix(row, "Dialogue:") {
			dialogue = true
		}
		if strings.HasPrefix(row, "Style:") || strings.HasPrefix(row, "Dialogue:") {
			lines = append(lines, row)
		}
	}
	if !dialogue {
		return [32]byte{}, fmt.Errorf("нет реплик в %s (%s)", path, stream)
	}
	return sha256.Sum256([]byte(strings.Join(lines, "\n"))), nil
}

type mergePlan struct {
	args, notes               []string
	tracks, subs, attachments int
	primary, audioIndex       int // 1-based within the respective track type
	newStart                  int
	subtitleUIDs              []uint64
	changed                   bool
}

func prepare(video string, entries []os.DirEntry, job *cli.Job) (*mergePlan, error) {
	if !waitForFile(video, job) {
		return nil, fmt.Errorf("видео недоступно")
	}
	before, err := identify(video)
	if err != nil {
		return nil, err
	}
	p := &mergePlan{tracks: len(before.Tracks), attachments: len(before.Attachments)}
	var inputs []external
	if adding() {
		inputs, err = candidates(video, entries)
		if err != nil {
			return nil, err
		}
	}
	drop := map[string]bool{}
	if *remove != "" {
		for _, l := range strings.Split(*remove, ",") {
			drop[l] = true
		}
	}
	target := map[string]bool{}
	for _, s := range inputs {
		target[s.lang] = true
		if *replace {
			drop[s.lang] = true
		}
	}
	known := map[string]map[[32]byte]int{}
	for l := range target {
		known[l] = map[[32]byte]int{}
	}
	var keep, audios []string
	for _, t := range before.Tracks {
		lang := t.Properties.Language
		id := strconv.Itoa(t.ID)
		switch t.Type {
		case "audio":
			audios = append(audios, id)
			if lang == *audio && *audio != "" && p.audioIndex == 0 {
				p.audioIndex = len(audios)
			}
		case "subtitles":
			if drop[lang] || *remove == "all" {
				p.tracks--
				p.changed = true
				p.notes = append(p.notes, "удалить #"+id+" "+lang)
				continue
			}
			keep = append(keep, id)
			if *defaultFirst && t.Properties.Default != nil && *t.Properties.Default {
				if p.primary != 0 {
					return nil, fmt.Errorf("несколько основных дорожек субтитров, порядок не изменён")
				}
				p.primary = len(keep)
			}
			if target[lang] && strings.HasPrefix(t.Properties.Codec, "S_TEXT/") {
				job.Update("сравнение", "", 0, 0)
				key, err := fingerprint(video, "0:"+id)
				if err != nil {
					return nil, err
				}
				known[lang][key] = len(keep)
			}
		}
	}
	if *defaultFirst && p.primary == 0 {
		job.Warn("нет основной дорожки субтитров, файл пропущен")
	}
	if len(keep) != len(before.subtitles()) {
		if len(keep) == 0 {
			p.args = append(p.args, "--no-subtitles")
		} else {
			p.args = append(p.args, "--subtitle-tracks", strings.Join(keep, ","))
		}
	}
	if *audio != "" {
		if p.audioIndex == 0 {
			return nil, fmt.Errorf("нет аудио %s", *audio)
		}
		for i, id := range audios {
			p.args = append(p.args, "--default-track-flag", id+":"+yes(i+1 == p.audioIndex))
		}
		p.notes = append(p.notes, "аудио "+*audio)
		n := 0
		for _, track := range before.Tracks {
			if track.Type != "audio" {
				continue
			}
			n++
			if track.Properties.Default == nil || *track.Properties.Default != (n == p.audioIndex) {
				p.changed = true
			}
		}
	}
	var add []external
	for i, sub := range inputs {
		if !waitForFile(sub.path, job) {
			return nil, fmt.Errorf("нет %s", sub.path)
		}
		job.Update("субтитры", "", 0, 0)
		key, err := fingerprint(sub.path, "0:s:0")
		if err != nil {
			return nil, err
		}
		pos, exists := known[sub.lang][key]
		if exists {
			p.notes = append(p.notes, "уже есть "+filepath.Base(sub.path))
		} else {
			add = append(add, sub)
			pos = len(keep) + len(add)
			known[sub.lang][key] = pos
			p.notes = append(p.notes, "добавить "+filepath.Base(sub.path)+" ("+sub.lang+")")
			p.changed = true
		}
		if i == 0 && *defaultTrack {
			p.primary = pos
		}
	}
	if p.primary > 0 {
		n := 0
		for _, t := range before.Tracks {
			if t.Type != "subtitles" || drop[t.Properties.Language] || *remove == "all" {
				continue
			}
			n++
			want := n == p.primary
			if t.Properties.Default == nil || *t.Properties.Default != want {
				p.changed = true
			}
			p.args = append(p.args, "--default-track-flag", keep[n-1]+":"+yes(want))
		}
	}
	p.args = append(p.args, video)
	p.newStart = len(keep) + 1
	p.subs = len(keep) + len(add)
	p.tracks += len(add)
	for i, s := range add {
		p.args = append(p.args, "--language", "0:"+s.lang, "--track-name", "0:"+s.name, "--default-track-flag", "0:"+yes(p.primary == p.newStart+i), s.path)
	}
	if p.primary > 1 {
		p.moveFirst(before, keep, add, drop)
	}
	if len(inputs) > 0 {
		if err := p.fonts(before, inputs, job); err != nil {
			return nil, err
		}
	}
	if !p.changed {
		p.notes = append(p.notes, "без изменений")
	}
	return p, nil
}

// Номера в --track-order относятся к исходным файлам. Остальные дорожки
// mkvmerge дописывает в прежнем порядке после указанного префикса.
func (p *mergePlan) moveFirst(before *mkvmergeInfo, keep []string, add []external, drop map[string]bool) {
	var order []string
	for _, t := range before.Tracks {
		if t.Type == "subtitles" {
			if !drop[t.Properties.Language] {
				p.subtitleUIDs = append(p.subtitleUIDs, t.Properties.UID)
			}
		} else if len(p.subtitleUIDs) == 0 {
			order = append(order, fmt.Sprintf("0:%d", t.ID))
		}
	}
	// Для внешних файлов UID назначается только при сборке.
	p.subtitleUIDs = append(p.subtitleUIDs, make([]uint64, len(add))...)
	index := p.primary - 1
	uid := p.subtitleUIDs[index]
	copy(p.subtitleUIDs[1:index+1], p.subtitleUIDs[:index])
	p.subtitleUIDs[0] = uid
	if p.primary <= len(keep) {
		order = append(order, "0:"+keep[index])
	} else {
		order = append(order, fmt.Sprintf("%d:0", p.primary-len(keep)))
	}
	p.args = append([]string{"--track-order", strings.Join(order, ",")}, p.args...)
	p.notes = append(p.notes, fmt.Sprintf("основные субтитры: %d → 1", p.primary))
	p.primary = 1
	p.changed = true
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (p *mergePlan) verify(path string) error {
	for attempt := 0; attempt < 2; attempt++ {
		info, err := identify(path)
		if err != nil {
			return err
		}
		if len(info.Tracks) != p.tracks || len(info.subtitles()) != p.subs || len(info.Attachments) < p.attachments {
			return fmt.Errorf("неожиданное количество дорожек или вложений после сборки")
		}
		var edits []string
		a, s := 0, 0
		for _, t := range info.Tracks {
			var want bool
			var selector string
			switch t.Type {
			case "audio":
				a++
				if p.audioIndex == 0 {
					continue
				}
				want = a == p.audioIndex
				selector = fmt.Sprintf("track:a%d", a)
			case "subtitles":
				s++
				if len(p.subtitleUIDs) > 0 {
					if uid := p.subtitleUIDs[s-1]; uid != 0 && t.Properties.UID != uid {
						return fmt.Errorf("неожиданный порядок субтитров после сборки на позиции %d", s)
					}
				}
				if p.primary == 0 && s < p.newStart {
					continue
				}
				want = s == p.primary
				selector = fmt.Sprintf("track:s%d", s)
			default:
				continue
			}
			if got := t.Properties.Default; got == nil || *got != want {
				val := "0"
				if want {
					val = "1"
				}
				edits = append(edits, "--edit", selector, "--set", "flag-default="+val)
			}
		}
		if len(edits) == 0 {
			return nil
		}
		if attempt == 1 {
			break
		}
		if data, err := exec.Command("mkvpropedit", append([]string{path}, edits...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("mkvpropedit: %w %s", err, data)
		}
	}
	return fmt.Errorf("не удалось подтвердить флаги дорожек по умолчанию")
}
