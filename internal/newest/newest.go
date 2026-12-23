// Package newest asks GitHub for the version of the latest release of Ground Control. The request has nothing in it about the person or the
// computer: no credential, no id and not even the version that runs here. Nothing is downloaded or updated.
package newest

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Releases is the page with all releases.
const Releases = "https://github.com/micah-williamson/cloudready-ground-control/releases"

// wait is how long "status" can take longer for this, such as without a connection.
const wait = 3 * time.Second

// Release gives the version of the latest release, such as "1.2.3". releases is Releases, except in tests. GitHub sends "latest" on to the
// page of that release, so the version is in the address. That needs no login, and no answer has to be read.
func Release(ctx context.Context, releases string) (string, error) {
	ctx, done := context.WithTimeout(ctx, wait)
	defer done()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "ground-control")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := client.Do(request)
	if err != nil {
		return "", err
	}
	answer.Body.Close()
	_, version, found := strings.Cut(answer.Header.Get("Location"), "/releases/tag/v")
	if _, ok := read(version); !found || !ok {
		return "", errors.New("there is no release to compare with")
	}
	return version, nil
}

// pattern is a version as releases have it: three numbers, and for a release candidate something after a "-".
var pattern = regexp.MustCompile(`^([0-9]{1,9})\.([0-9]{1,9})\.([0-9]{1,9})(-[0-9A-Za-z.]+)?$`)

type version struct {
	numbers [3]int
	early   bool // a release candidate or a build from source, which comes before the release with the same numbers
}

func read(text string) (version, bool) {
	parts := pattern.FindStringSubmatch(text)
	if parts == nil {
		return version{}, false
	}
	v := version{early: parts[4] != ""}
	for i := range v.numbers {
		v.numbers[i], _ = strconv.Atoi(parts[i+1])
	}
	return v, true
}

// FromSource says that this version isn't one of a release, so there is nothing to compare it with.
func FromSource(own string) bool { return strings.HasSuffix(own, "-dev") }

// Newer says whether latest is a newer version than own.
func Newer(latest, own string) bool {
	l, ok := read(latest)
	o, fine := read(own)
	if !ok || !fine {
		return false
	}
	for i := range l.numbers {
		if l.numbers[i] != o.numbers[i] {
			return l.numbers[i] > o.numbers[i]
		}
	}
	return o.early && !l.early
}
