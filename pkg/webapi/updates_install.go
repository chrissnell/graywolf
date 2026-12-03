package webapi

import (
	"errors"
	"strings"
)

var errInstallUnsupported = errors.New("direct install is supported on Windows desktop and Android app")

func sanitizeUpdateVersion(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	cleaned := b.String()
	for strings.Contains(cleaned, "..") {
		cleaned = strings.ReplaceAll(cleaned, "..", ".")
	}
	cleaned = strings.Trim(cleaned, ".")
	if cleaned == "" {
		return "latest"
	}
	return cleaned
}

func verifyUpdateMagic(ext string, header []byte) bool {
	switch strings.ToLower(ext) {
	case ".exe":
		return len(header) >= 2 && header[0] == 'M' && header[1] == 'Z'
	case ".zip":
		return len(header) >= 4 && header[0] == 0x50 && header[1] == 0x4b && header[2] == 0x03 && header[3] == 0x04
	default:
		return false
	}
}
