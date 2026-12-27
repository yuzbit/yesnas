package containers

import (
	"errors"
	"testing"

	"yesnas/internal/i18n"
)

func TestBrief(t *testing.T) {
	for msg, want := range map[string]bool{
		"failed to copy: httpReadSeeker: failed open: unexpected status from GET request to https://registry-1.docker.io/v2/x/manifests/sha256:1: 502 Bad Gateway":                                     true,
		"Get \"https://registry-1.docker.io/v2/\": net/http: TLS handshake timeout":                                                                                                                    true,
		"read tcp 1.2.3.4:5->6.7.8.9:443: read: connection reset by peer":                                                                                                                              true,
		"toomanyrequests: You have reached your pull rate limit":                                                                                                                                       false,
		"toomanyrequests: retry-after: 820.815µs, allowed: 44000/minute":                                                                                                                               true,
		"error pulling image configuration: download failed after attempts=1: toomanyrequests: retry-after: 1.145124ms, allowed: 44000/minute":                                                         true,
		"The image isn't in the registry, or you don't have permission to download it":                                                                                                                 false,
		"failed to extract layer (application/vnd.oci.image.layer.v1.tar+gzip sha256:3f63) to overlayfs as \"extract-1\": failed to Lchown \"/var/lib/x\" for UID 0, GID 0: no such file or directory": true,
		"manifest unknown": false,
	} {
		if got := brief(errors.New(msg)); got != want {
			t.Errorf("brief(%q) = %v, want %v", msg, got, want)
		}
	}
	if retryLine(0) != "Download interrupted. Trying again in 3 seconds (attempt 2 of 4)…" {
		t.Error(retryLine(0))
	}
	if zh := i18n.T("zh", retryLine(1)); zh != "下载中断，10 秒后重试（第 3 次，共 4 次）…" {
		t.Error(zh)
	}
}
