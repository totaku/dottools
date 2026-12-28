package media

import (
	"regexp"
	"strings"
)

var fontOverride = regexp.MustCompile(`\\fn([^\\}]+)`)

func Family(s string) string { return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@")) }

func CollectFonts(data []byte, names map[string]bool) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Style:") {
			fields := strings.SplitN(line, ",", 3)
			if len(fields) > 1 {
				names[Family(fields[1])] = true
			}
		}
		if strings.HasPrefix(line, "Dialogue:") {
			for _, match := range fontOverride.FindAllStringSubmatch(line, -1) {
				names[Family(match[1])] = true
			}
		}
	}
	delete(names, "")
}
