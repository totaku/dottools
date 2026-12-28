package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"tools.local/src/internal/cli"
)

var fontOverride = regexp.MustCompile(`\\fn([^\\}]+)`)

func family(s string) string { return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@")) }

func requiredFonts(subs []external) (map[string]bool, error) {
	names := map[string]bool{}
	for _, s := range subs {
		if !strings.EqualFold(filepath.Ext(s.path), ".ass") {
			continue
		}
		data, err := os.ReadFile(s.path)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Style:") {
				fields := strings.SplitN(line, ",", 3)
				if len(fields) > 1 {
					names[family(fields[1])] = true
				}
			}
			if strings.HasPrefix(line, "Dialogue:") {
				for _, match := range fontOverride.FindAllStringSubmatch(line, -1) {
					names[family(match[1])] = true
				}
			}
		}
	}
	delete(names, "")
	return names, nil
}

func (p *mergePlan) fonts(before *mkvmergeInfo, subs []external, job *cli.Job) error {
	job.Update("шрифты", "", 0, 0)
	needed, err := requiredFonts(subs)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(*fontsDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	attached := map[string]bool{}
	for _, a := range before.Attachments {
		attached[strings.ToLower(a.Name)] = true
	}
	found := map[string]bool{}
	types := map[string]string{".ttf": "application/x-font-ttf", ".otf": "application/x-font-opentype", ".woff": "application/font-woff", ".woff2": "application/font-woff2"}
	for _, e := range entries {
		mime, ok := types[strings.ToLower(filepath.Ext(e.Name()))]
		if !ok || !e.Type().IsRegular() {
			continue
		}
		file := filepath.Join(*fontsDir, e.Name())
		used := false
		if len(needed) > 0 {
			data, err := exec.Command("fc-scan", "--format", "%{family},", file).Output()
			if err != nil {
				if *smart {
					return fmt.Errorf("не удалось определить семейство %s через fc-scan: %w", file, err)
				}
				job.Warn("не удалось проверить шрифт %s: %v", file, err)
			}
			for _, f := range strings.Split(string(data), ",") {
				name := family(f)
				if needed[name] {
					used = true
					found[name] = true
				}
			}
		}
		if (*smart && !used) || attached[strings.ToLower(e.Name())] {
			continue
		}
		p.args = append(p.args, "--attachment-mime-type", mime, "--attach-file", file)
		p.notes = append(p.notes, "шрифт "+e.Name())
		p.attachments++
		p.changed = true
	}
	var missing []string
	for name := range needed {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		job.Warn("%s: в %s не найдены семейства %s", subs[0].path, *fontsDir, strings.Join(missing, ", "))
	}
	return nil
}
