package ig

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"

	"igloo/internal/model"
)

func TestFindMentions(t *testing.T) {
	chat := model.Chat{Group: true, Key: 9, Members: []model.User{{ID: 1, Username: "ana.b"}, {ID: 2, Username: "bo"}}}
	// The emoji takes two UTF-16 units.
	m, c := findMentions("😀 @ana.b, mail x@bo and @Bo. @everyone", chat)
	if len(m) != 2 || m[0].FBID != 1 || m[0].Offset != 3 || m[0].Length != 6 || m[1].FBID != 2 || m[1].Offset != 25 || m[1].Length != 3 {
		t.Errorf("mentions: %+v", m)
	}
	if len(c) != 1 || c[0].Offset != 30 || c[0].Length != 9 || c[0].UserOrThreadFBID != 9 {
		t.Errorf("commands: %+v", c)
	}
	chat.Group = false
	if _, c = findMentions("@everyone", chat); len(c) != 0 {
		t.Error("@everyone in a DM")
	}
}

func TestWebLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://l.instagram.com/?u=https%3A%2F%2Fexample.com%2Fa%3Fb%3D1&e=x": "https://example.com/a?b=1",
		"https://www.instagram.com/reel/Cx_1/":                                 "https://www.instagram.com/reel/Cx_1/",
		"javascript:alert(1)":                                                  "",
		"file:///etc/passwd":                                                   "",
		"instagram://user?x":                                                   "",
		"":                                                                     "",
	} {
		if got := webLink(in); got != want {
			t.Errorf("webLink(%q) = %q", in, got)
		}
	}
	if !isStory("https://www.instagram.com/stories/ana/123?reel_id=5") || isStory("https://www.instagram.com/stories/ana/") ||
		isStory("https://evil.com/stories/ana/123") {
		t.Error("isStory")
	}
}

func TestLogRedaction(t *testing.T) {
	var out bytes.Buffer
	l := &logSink{out: &out}
	l.setSecrets([]string{"s3cretsession", "ab"})
	_, _ = l.Write([]byte(`{"level":"debug","message":"never written"}` + "\n"))
	_, _ = l.Write([]byte(`{"level":"error","url":"https://x.com/up?fb_dtsg=TOKEN1&a=TOKEN2","error":"sessionid=TOKEN3; csrftoken=TOKEN4 s3cretsession {\"fb_dtsg\":\"TOKEN5\"}","frame":"PRIVATE","message":"abacus"}` + "\n"))
	got := out.String()
	for _, bad := range []string{"TOKEN", "s3cret", "PRIVATE", "never written"} {
		if strings.Contains(got, bad) {
			t.Errorf("log contains %q: %s", bad, got)
		}
	}
	if !strings.Contains(got, "abacus") {
		t.Error("log lost its message: " + got)
	}
}

func TestImport(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in.json")
	write := func(s string) {
		if err := os.WriteFile(src, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loadCookies(dir); err != ErrNoSession {
		t.Fatalf("got %v", err)
	}
	write(`{"sessionid":"SECRETVALUE","csrftoken":"b"}`)
	if err := Import(src, dir); err == nil || !strings.Contains(err.Error(), "ds_user_id") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("got %v", err)
	}
	write(`SECRETVALUE`)
	if err := Import(src, dir); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("got %v", err)
	}
	if err := writePrivate(statePath(dir), []byte("old page")); err != nil {
		t.Fatal(err)
	}
	write(`{"sessionid":"SECRETVALUE","csrftoken":"b","ds_user_id":"1","mid":"m"}`)
	if err := Import(src, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statePath(dir)); !os.IsNotExist(err) {
		t.Error("kept the old session's page")
	}
	info, err := os.Stat(SessionPath(dir))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	c, err := loadCookies(dir)
	if err != nil || c.Get(cookies.MetaCookieName("mid")) != "m" {
		t.Fatal(err)
	}
	write(`[{"name":"sessionid","value":"a","domain":".instagram.com"},{"name":"csrftoken","value":"b"},{"name":"ds_user_id","value":"2"},{"name":"sessionid","value":"wrong","domain":".example.com"}]`)
	if err := Import(src, dir); err != nil {
		t.Fatal(err)
	}
	if c, _ = loadCookies(dir); c.Get("sessionid") != "a" {
		t.Error("took a cookie from another site")
	}
}

func TestImportNetscape(t *testing.T) {
	const good = "# Netscape HTTP Cookie File\n# https://curl.se/docs/http-cookies.html\n\n" +
		"#HttpOnly_.instagram.com\tTRUE\t/\tTRUE\t1800000000\tsessionid\t5%3Aa%3D\n" +
		".instagram.com\tTRUE\t/\tTRUE\t0\tcsrftoken\tb\n" +
		"www.instagram.com\tFALSE\t/\tTRUE\t0\tds_user_id\t5\n" +
		".instagram.com\tTRUE\t/\tTRUE\t0\trur\n" +
		".example.com\tTRUE\t/\tTRUE\t0\tsessionid\twrong\n" +
		"notinstagram.com\tFALSE\t/\tTRUE\t0\tsessionid\twrong\n"
	for name, data := range map[string]string{
		"plain":   good,
		"windows": "\ufeff" + strings.ReplaceAll(good, "\n", "\r\n"),
	} {
		dir := t.TempDir()
		src := filepath.Join(dir, "cookies.txt")
		if err := os.WriteFile(src, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Import(src, dir); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		c, err := loadCookies(dir)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for cookie, want := range map[string]string{"sessionid": "5%3Aa%3D", "csrftoken": "b", "ds_user_id": "5"} {
			if got := c.Get(cookies.MetaCookieName(cookie)); got != want {
				t.Errorf("%s: %s is %q, want %q", name, cookie, got, want)
			}
		}
	}
	for data, want := range map[string]string{
		"":                              "not a JSON or Netscape",
		"# Netscape HTTP Cookie File\n": "not a JSON or Netscape",
		".instagram.com TRUE / TRUE 0 sessionid SECRET\n":       "not a JSON or Netscape",
		".instagram.com\tTRUE\t/\tTRUE\t0\tsessionid\tSECRET\n": "ds_user_id",
	} {
		if _, err := parseCookies([]byte(data)); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: got %v", data, err)
		}
	}
}
