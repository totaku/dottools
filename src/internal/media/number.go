package media

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	tags     = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
	explicit = regexp.MustCompile(`(?i)(?:^|[ ._-])s(\d{1,2})[ ._-]*e(\d{1,4})(?:$|[ ._-])`)
	episode  = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:ep(?:isode)?|e|серия)[ ._-]*(\d{1,4})(?:$|[ ._-])`)
	chapter  = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:c|ch(?:apter)?|глава)[ ._-]*(\d{1,5}(?:\.\d+)?)(?:$|[ ._-])`)
	volume   = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:v(?:ol(?:ume)?)?|том)[ ._-]*(\d{1,4})(?:$|[ ._-])`)
	trailing = regexp.MustCompile(`(?:^|[ ._-])(\d{1,4})(?:v\d+)?$`)
	decimal  = regexp.MustCompile(`(?:^|[ _-])(\d{1,5}(?:\.\d+)?)$`)
	quality  = regexp.MustCompile(`(?i)[ ._-]+(?:\d{3,4}[pi]|web-dl|bluray|[xh]26[45]|hevc|aac|[0-9a-f]{8})$`)
)

// Number возвращает сезон и номер серии, главы или тома без форматирования.
func Number(stem, mode string, season int) (int, string) {
	s := strings.TrimSpace(tags.ReplaceAllString(stem, " "))
	for {
		cleaned := quality.ReplaceAllString(s, "")
		if cleaned == s {
			break
		}
		s = cleaned
	}
	n := season
	if mode == "episode" {
		if m := explicit.FindStringSubmatch(s); m != nil {
			n, _ = strconv.Atoi(m[1])
			return n, m[2]
		}
	}
	marker := map[string]*regexp.Regexp{"episode": episode, "chapter": chapter, "volume": volume}[mode]
	if m := marker.FindStringSubmatch(s); m != nil {
		return n, m[1]
	}
	if chapter.MatchString(s) || volume.MatchString(s) || explicit.MatchString(s) || episode.MatchString(s) {
		return n, ""
	}
	re := trailing
	if mode == "chapter" {
		re = decimal
	}
	if m := re.FindStringSubmatch(s); m != nil {
		if len(m[1]) == 4 && m[1] >= "1900" && m[1] <= "2099" {
			return n, ""
		}
		return n, m[1]
	}
	return n, ""
}
