package ui

import (
	"strings"
	"testing"
)

func flat(lines [][]span) string {
	names := []struct {
		f format
		n string
	}{{bold, "b"}, {italic, "i"}, {strike, "s"}, {code, "c"}, {mention, "@"}, {link, "l"}, {quote, "q"}}
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('|')
		}
		for _, s := range line {
			tag := ""
			for _, n := range names {
				if s.f&n.f != 0 {
					tag += n.n
				}
			}
			if tag == "" {
				b.WriteString(s.text)
			} else {
				b.WriteString("<" + tag + ":" + s.text + ">")
			}
		}
	}
	return b.String()
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"*bold* and _it_ ~no~ `x*y*`":         "<b:bold> and <i:it> <s:no> <c:x*y*>",
		"*a _b_ c*":                           "<b:a ><bi:b><b: c>",
		"2*3*4 snake_case_name * x *":         "2*3*4 snake_case_name * x *",
		"*open":                               "*open",
		"é*x*":                                "é*x*",
		"**":                                  "**",
		"hi @ana.b, see https://a.b/c_d_e?x.": "hi <@:@ana.b>, see <l:https://a.b/c_d_e?x>.",
		"mail a@b.c @":                        "mail a@b.c @",
		"> quoted\nnot":                       "<q:▎ ><q:quoted>|not",
		"```\na *b*\n```\nc":                  "<c:a *b*>|c",
		"```one```":                           "<c:one>",
		"":                                    "",
	} {
		if got := flat(parse(in)); got != want {
			t.Errorf("parse(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	if got := clean("a\x1b]52;c;x\x07b\u202ec\u009bd\te"); got != "a]52;c;xbcd e" {
		t.Errorf("%q", got)
	}
	if got := clean("👨‍👩‍👧👍🏽❤️"); got != "👨👩👧👍❤" {
		t.Errorf("%q", got)
	}
}

func TestWrap(t *testing.T) {
	for _, w := range []int{1, 2, 3, 7, 20, 200} {
		for _, text := range []string{"hello wide world of words", "明日は何時に会いますか？", "👨👩👧 ok", strings.Repeat("x", 50), "", " ", "a  b"} {
			for _, line := range wrap([]span{{text, 0}}, w) {
				if got := spansWidth(line); got > max(w, 2) {
					t.Errorf("wrap(%q, %d): line is %d wide", text, w, got)
				}
			}
		}
	}
	if got := flat(wrap([]span{{"one two three", 0}}, 7)); got != "one two|three" {
		t.Error(got)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("*a* _b_ `c` @d https://e")
	f.Fuzz(func(t *testing.T, s string) {
		for _, line := range parse(s) {
			wrap(line, 10)
		}
	})
}

func TestThumb(t *testing.T) {
	for total := 1; total < 300; total += 7 {
		for top := 0; top <= max(0, total-20); top++ {
			pos, size := thumb(20, top, 20, total)
			if pos < 0 || pos+size > 20 {
				t.Fatalf("thumb outside the track: %d+%d", pos, size)
			}
		}
		if pos, size := thumb(20, total-20, 20, total); total > 20 && pos+size != 20 {
			t.Fatal("doesn't reach the end")
		}
	}
}

func TestPlain(t *testing.T) {
	if got := plain("*Yes.* see\n> a _b_\n```\nx*y*\n```"); got != "Yes. see a b x*y*" {
		t.Errorf("%q", got)
	}
}
