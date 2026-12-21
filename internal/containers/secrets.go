package containers

import (
	"regexp"
)

// secretLine is a setting holding a password, key or token in a Compose file: KEY: value, or - KEY=value in a list
var secretLine = regexp.MustCompile(`(?m)^(\s*-?\s*)([A-Za-z0-9_]*(?i:password|passwd|secret|key|token)[A-Za-z0-9_]*)(\s*[:=]\s*)(.*)$`)

// keepSecrets gives the settings in yaml that hold passwords, keys or tokens the values they had in before, a deleted install of the same
// project. Data kept from that install (a database, encrypted files) only opens with them; a new random one would lock it out.
func keepSecrets(yaml, before string) string {
	old := map[string]string{}
	for _, m := range secretLine.FindAllStringSubmatch(before, -1) {
		if _, seen := old[m[2]]; !seen {
			old[m[2]] = m[4]
		}
	}
	return secretLine.ReplaceAllStringFunc(yaml, func(line string) string {
		m := secretLine.FindStringSubmatch(line)
		if v, ok := old[m[2]]; ok && v != "" {
			return m[1] + m[2] + m[3] + v
		}
		return line
	})
}
