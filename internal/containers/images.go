package containers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// pullWaits are the pauses before each new try. Registries such as Docker Hub now and then fail for a moment (a 502, a timeout);
// the layers already downloaded are kept, so trying again only fetches the rest.
var pullWaits = []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second}

// pulling lets one image download at a time
var pulling sync.Mutex

// Pull downloads an image; step reports progress from 0 to 100, and say receives the same output as docker pull, and may be nil.
// A brief registry or network failure is tried again.
func (d *Docker) Pull(ctx context.Context, ref string, step func(pct float64), say func(string)) error {
	// one download at a time: two images unpacking the same layer at once can break each other ("failed to Lchown … no such file")
	if !pulling.TryLock() {
		if say != nil {
			say("Waiting for another download to finish…")
		}
		pulling.Lock()
	}
	defer pulling.Unlock()
	best := 0.0
	ahead := func(p float64) { // a new try starts its count again; progress only moves forward
		if p > best {
			best = p
			step(p)
		}
	}
	for try := 0; ; try++ {
		err := d.pullOnce(ctx, ref, ahead, say)
		if err == nil || try == len(pullWaits) || !brief(err) || ctx.Err() != nil {
			return err
		}
		if say != nil {
			say(retryLine(try))
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pullWaits[try]):
		}
	}
}

// retryLine says a download stopped and when it is tried again
func retryLine(try int) string {
	return fmt.Sprintf("Download interrupted. Trying again in %d seconds (attempt %d of %d)…", int(pullWaits[try].Seconds()), try+2, len(pullWaits)+1)
}

// soon matches a registry that is crowded for a moment, such as "toomanyrequests: retry-after: 820.8µs, allowed: 44000/minute";
// an account's download quota has no such time and takes hours to come back
var soon = regexp.MustCompile(`retry-after: [0-9.]+(ns|[uµμ]s|ms|s)\b`)

// later: the image couldn't be downloaded now, but likely can be in a while. Not a missing image or no permission
func later(err error) bool {
	m := strings.ToLower(err.Error())
	return brief(err) || slices.ContainsFunc([]string{"toomanyrequests", "rate limit", "no such host", "connection refused", "unreachable", "deadline exceeded"},
		func(s string) bool { return strings.Contains(m, s) })
}

// brief: a registry or network failure that usually passes by itself. Not a missing image, no permission, or a used-up download quota
func brief(err error) bool {
	m := strings.ToLower(err.Error())
	if soon.MatchString(m) {
		return true
	}
	if strings.Contains(m, "toomanyrequests") || strings.Contains(m, "rate limit") {
		return false
	}
	for _, s := range []string{" 500 ", " 502", " 503", " 504", "bad gateway", "service unavailable", "gateway timeout", "internal server error", "timeout", "timed out",
		"connection reset", "unexpected eof", "tls handshake", "temporary failure", "broken pipe",
		"failed to extract layer", "failed to register layer"} { // unpacking that collided with another download
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

func (d *Docker) pullOnce(ctx context.Context, ref string, step func(pct float64), say func(string)) error {
	if name := ref[strings.LastIndex(ref, "/")+1:]; !strings.ContainsAny(name, ":@") {
		ref += ":latest"
	}
	head := http.Header{}
	if a := registryAuth(ref); a != "" {
		head["X-Registry-Auth"] = []string{a}
	}
	body, err := d.send(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {ref}}, head, nil)
	if errors.Is(err, errNotFound) {
		return errors.New("The image isn't in the registry, or you don't have permission to download it")
	}
	if err != nil {
		return err
	}
	defer body.Close()
	type layer struct{ done, total float64 }
	layers, best := map[string]layer{}, 0.0
	for dec := json.NewDecoder(body); ; {
		var m struct {
			ID, Status, Error string
			ProgressDetail    struct{ Current, Total float64 }
		}
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		switch m.Status {
		case "Downloading", "Extracting", "Waiting", "Verifying Checksum", "Pulling fs layer", "Download complete": // every layer has these, too many
		default:
			if say != nil && m.Status != "" {
				say(strings.TrimPrefix(m.ID+": "+m.Status, ": "))
			}
		}
		l := layers[m.ID]
		switch m.Status {
		case "Downloading":
			l = layer{m.ProgressDetail.Current, max(m.ProgressDetail.Total, l.total)}
		case "Download complete", "Pull complete":
			l.done = l.total
		default:
			continue
		}
		layers[m.ID] = l
		var done, total float64
		for _, x := range layers {
			done, total = done+x.done, total+x.total
		}
		// layers start one after another and the total grows; progress only moves forward
		if total > 0 && done/total*100 >= best+1 {
			best = done / total * 100
			step(min(best, 99))
		}
	}
}

// registryAuth uses the account saved by docker login, so private images can be downloaded too.
func registryAuth(ref string) string {
	host, _, ok := strings.Cut(ref, "/")
	if !ok || !strings.ContainsAny(host, ".:") {
		host = "https://index.docker.io/v1/"
	}
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, ".docker/config.json"))
	if err != nil {
		return ""
	}
	var conf struct {
		Auths map[string]struct{ Auth string }
	}
	if json.Unmarshal(b, &conf) != nil {
		return ""
	}
	plain, err := base64.StdEncoding.DecodeString(conf.Auths[host].Auth)
	user, pass, ok := strings.Cut(string(plain), ":")
	if err != nil || !ok {
		return ""
	}
	out, _ := json.Marshal(map[string]string{"username": user, "password": pass, "serveraddress": host})
	return base64.URLEncoding.EncodeToString(out)
}

func (d *Docker) imageID(ctx context.Context, ref string) (string, error) {
	var img struct{ ID string }
	return img.ID, d.get(ctx, "/images/"+ref+"/json", nil, &img)
}

// Found is an image found on Docker Hub.
type Found struct {
	Name     string `json:"name"`
	Desc     string `json:"desc"`
	Stars    int    `json:"stars"`
	Official bool   `json:"official"`
}

func (d *Docker) search(ctx context.Context, term string) ([]Found, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var raw []struct {
		Name, Description string
		Stars             int  `json:"star_count"`
		Official          bool `json:"is_official"`
	}
	if err := d.get(ctx, "/images/search", url.Values{"term": {term}, "limit": {"25"}}, &raw); err != nil {
		return nil, err
	}
	out := make([]Found, 0, len(raw))
	for _, r := range raw {
		out = append(out, Found{r.Name, strings.TrimSpace(r.Description), r.Stars, r.Official})
	}
	// official ones first, the rest by stars
	slices.SortStableFunc(out, func(a, b Found) int {
		if a.Official != b.Official {
			if a.Official {
				return -1
			}
			return 1
		}
		return b.Stars - a.Stars
	})
	return out, nil
}

// Space is the space used by each part of Docker (in bytes).
type Space struct {
	Images     uint64           `json:"images"`
	Containers uint64           `json:"containers"`
	Volumes    map[string]int64 `json:"volumes"`
}

func (d *Docker) space(ctx context.Context) (Space, error) {
	var raw struct {
		LayersSize uint64
		Containers []struct{ SizeRw uint64 }
		Volumes    []struct {
			Name      string
			UsageData struct{ Size int64 }
		}
	}
	// the newer API has a different format; always use this version
	if err := d.get(ctx, "/v1.44/system/df", nil, &raw); err != nil {
		return Space{}, err
	}
	s := Space{Images: raw.LayersSize, Volumes: map[string]int64{}}
	for _, c := range raw.Containers {
		s.Containers += c.SizeRw
	}
	for _, v := range raw.Volumes {
		s.Volumes[v.Name] = max(v.UsageData.Size, 0)
	}
	return s, nil
}

// pruneUntagged deletes images that have no tag (what an old version becomes when its tag moves to a new one)
// and that no container uses, and returns the number of bytes freed. Tagged images are never touched.
func (d *Docker) pruneUntagged(ctx context.Context) (uint64, error) {
	body, err := d.do(ctx, http.MethodPost, "/images/prune", url.Values{"filters": {`{"dangling":["true"]}`}})
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var out struct{ SpaceReclaimed uint64 }
	return out.SpaceReclaimed, json.NewDecoder(body).Decode(&out)
}

// prune deletes images no container uses and returns the number of bytes freed.
func (d *Docker) prune(ctx context.Context) (uint64, error) {
	body, err := d.do(ctx, http.MethodPost, "/images/prune", url.Values{"filters": {`{"dangling":["false"]}`}})
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var out struct{ SpaceReclaimed uint64 }
	return out.SpaceReclaimed, json.NewDecoder(body).Decode(&out)
}
