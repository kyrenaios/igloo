package ig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"
)

// ErrNoSession means no cookies have been imported yet.
var ErrNoSession = errors.New("not logged in")

func SessionPath(stateDir string) string { return filepath.Join(stateDir, "session.json") }

func statePath(stateDir string) string { return filepath.Join(stateDir, "page-state.json") }

// parseCookies reads a name-to-value object, the list of cookie objects that
// browser extensions export, or a Netscape cookies.txt. Its errors never contain
// cookie values.
func parseCookies(data []byte) (*cookies.Cookies, error) {
	values := map[cookies.MetaCookieName]string{}
	var plain map[string]string
	var list []struct {
		Name, Value, Domain string
	}
	if json.Unmarshal(data, &plain) == nil {
		for name, value := range plain {
			values[cookies.MetaCookieName(name)] = value
		}
	} else if json.Unmarshal(data, &list) == nil {
		for _, c := range list {
			if c.Domain == "" || isInstagram(c.Domain) {
				values[cookies.MetaCookieName(c.Name)] = c.Value
			}
		}
	} else if !parseNetscape(data, values) {
		return nil, errors.New("not a JSON or Netscape cookie file")
	}
	c := &cookies.Cookies{Platform: types.Instagram}
	c.UpdateValues(values)
	if missing := c.GetMissingCookieNames(); len(missing) > 0 {
		return nil, fmt.Errorf("missing cookies: %v", missing)
	}
	return c, nil
}

// parseNetscape adds Instagram's cookies from a cookies.txt, as browser extensions,
// curl and yt-dlp write it, to values. It reports whether data is such a file.
func parseNetscape(data []byte, values map[cookies.MetaCookieName]string) bool {
	found := false
	for line := range strings.Lines(strings.TrimPrefix(string(data), "\ufeff")) {
		line = strings.TrimRight(line, "\r\n")
		// This prefix marks a cookie hidden from scripts, such as sessionid. Any
		// other # starts a comment.
		line = strings.TrimPrefix(line, "#HttpOnly_")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// domain, include subdomains, path, secure, expiry, name, value
		fields := strings.Split(line, "\t")
		if len(fields) == 6 {
			fields = append(fields, "") // an empty value whose tab was trimmed
		}
		if len(fields) != 7 {
			return false
		}
		found = true
		if isInstagram(fields[0]) {
			values[cookies.MetaCookieName(fields[5])] = fields[6]
		}
	}
	return found
}

func isInstagram(domain string) bool {
	return domain == "instagram.com" || strings.HasSuffix(domain, ".instagram.com")
}

func loadCookies(stateDir string) (*cookies.Cookies, error) {
	data, err := os.ReadFile(SessionPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	} else if err != nil {
		return nil, err
	}
	return parseCookies(data)
}

func saveCookies(stateDir string, c *cookies.Cookies) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writePrivate(SessionPath(stateDir), data)
}

// writePrivate replaces a file atomically, readable only by the user.
func writePrivate(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Import copies cookies from a file into the app's private session file.
func Import(source, stateDir string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	c, err := parseCookies(data)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	// The saved page belongs to the old session.
	if err = os.Remove(statePath(stateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return saveCookies(stateDir, c)
}
