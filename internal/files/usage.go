package files

import (
	"regexp"
	"strings"
)

// These folders on the system drive belong to the system and programs, and are not classified by type
var systemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64", "/opt", "/proc", "/root", "/run", "/sbin", "/snap", "/sys", "/tmp", "/usr", "/var"}

// Same as the classification in api/files.ts on the web page, plus VMs
var kinds = []struct {
	name string
	re   *regexp.Regexp
}{
	{"vm", regexp.MustCompile(`(?i)\.(qcow2?|vmdk|vdi|vhdx?|raw)$`)},
	{"disc", regexp.MustCompile(`(?i)\.(iso|img|dmg)$`)},
	{"image", regexp.MustCompile(`(?i)\.(jpe?g|png|gif|webp|heic|heif|avif|bmp|tiff?|svg|arw|dng|cr2|nef)$`)},
	{"video", regexp.MustCompile(`(?i)\.(mp4|mov|mkv|avi|webm|m4v|ts|m2ts|wmv|flv)$`)},
	{"audio", regexp.MustCompile(`(?i)\.(mp3|flac|m4a|aac|wav|ogg|opus)$`)},
	{"doc", regexp.MustCompile(`(?i)\.(pdf|docx?|xlsx?|pptx?|key|pages|numbers|md|txt|epub)$`)},
	{"zip", regexp.MustCompile(`(?i)\.(zip|rar|7z|tar|t?gz|xz|zst)$`)},
}

// TrashName is the trash folder in each storage.
const TrashName = trashName

// Kind classifies by name and size; others are empty.
func Kind(name string, size int64) string { return kindOf(name, size) }

func kindOf(name string, size int64) string {
	for _, k := range kinds {
		// videos and TypeScript code have the same extension, and small ones are code; camera photos are also called raw, and are much smaller than virtual drives
		if !k.re.MatchString(name) || k.name == "video" && size < 1<<20 && strings.HasSuffix(strings.ToLower(name), ".ts") {
			continue
		}
		if k.name == "vm" && size < 256<<20 && strings.HasSuffix(strings.ToLower(name), ".raw") {
			return "image"
		}
		return k.name
	}
	return ""
}

// KindPattern is the regular expression for the names of a kind's files, empty for an unknown kind. Kind still has to confirm a match by size.
func KindPattern(kind string) string {
	if kind == "image" { // small .raw files are camera photos
		return `(?i)\.(jpe?g|png|gif|webp|heic|heif|avif|bmp|tiff?|svg|arw|dng|cr2|nef|raw)$`
	}
	for _, k := range kinds {
		if k.name == kind {
			return k.re.String()
		}
	}
	return ""
}
